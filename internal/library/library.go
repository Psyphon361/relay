package library

import (
	"context"
	"fmt"
	"io/fs"
	"mime"
	"net/url"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"relay/internal/config"
)

type Snapshot struct {
	NodeID      string       `json:"nodeId"`
	NodeName    string       `json:"nodeName"`
	ScannedAt   time.Time    `json:"scannedAt"`
	Movies      []MediaItem  `json:"movies"`
	Shows       []Show       `json:"shows"`
	Photos      []MediaItem  `json:"photos"`
	PhotoAlbums []PhotoAlbum `json:"photoAlbums"`
	Other       []MediaItem  `json:"other"`
}

type MediaItem struct {
	ID                string    `json:"id"`
	NodeID            string    `json:"nodeId"`
	RootID            string    `json:"rootId"`
	RelPath           string    `json:"relPath"`
	Album             string    `json:"album,omitempty"`
	Name              string    `json:"name"`
	Title             string    `json:"title"`
	Kind              string    `json:"kind"`
	Ext               string    `json:"ext"`
	Mime              string    `json:"mime"`
	Size              int64     `json:"size"`
	ModTime           time.Time `json:"modTime"`
	Season            int       `json:"season,omitempty"`
	Episode           int       `json:"episode,omitempty"`
	StreamURL         string    `json:"streamUrl"`
	DownloadURL       string    `json:"downloadUrl"`
	ThumbURL          string    `json:"thumbUrl"`
	ExternalStreamURL string    `json:"externalStreamUrl,omitempty"`
}

type Show struct {
	ID           string        `json:"id"`
	NodeID       string        `json:"nodeId"`
	RootID       string        `json:"rootId"`
	RelPath      string        `json:"relPath"`
	Title        string        `json:"title"`
	EpisodeCount int           `json:"episodeCount"`
	ThumbURL     string        `json:"thumbUrl"`
	Seasons      []SeasonGroup `json:"seasons"`
}

type SeasonGroup struct {
	Season   int         `json:"season"`
	Label    string      `json:"label"`
	Episodes []MediaItem `json:"episodes"`
}

type PhotoAlbum struct {
	RootID        string `json:"rootId"`
	RelPath       string `json:"relPath"`
	Title         string `json:"title"`
	Count         int    `json:"count"`
	CoverThumbURL string `json:"coverThumbUrl"`
	ZipURL        string `json:"zipUrl"`
}

type Indexer struct {
	nodeID   string
	nodeName string
	pin      bool
	roots    *config.RootManager
	current  atomic.Pointer[Snapshot]
	mu       sync.Mutex
	inflight *refresh
}

type refresh struct {
	done     chan struct{}
	snapshot *Snapshot
	err      error
}

func NewIndexer(cfg *config.Config, roots *config.RootManager) *Indexer {
	indexer := &Indexer{nodeID: cfg.NodeID, nodeName: cfg.NodeName, pin: cfg.PIN != "", roots: roots}
	indexer.current.Store(indexer.emptySnapshot())
	return indexer
}

func (i *Indexer) emptySnapshot() *Snapshot {
	return &Snapshot{
		NodeID: i.nodeID, NodeName: i.nodeName,
		Movies: []MediaItem{}, Shows: []Show{}, Photos: []MediaItem{},
		PhotoAlbums: []PhotoAlbum{}, Other: []MediaItem{},
	}
}

// Snapshot returns the last successfully published index. Callers must treat it as read-only.
func (i *Indexer) Snapshot() *Snapshot {
	return i.current.Load()
}

// Refresh coalesces overlapping scans. A failed scan leaves the previous index intact.
func (i *Indexer) Refresh(ctx context.Context) (*Snapshot, error) {
	if err := ctx.Err(); err != nil {
		return i.Snapshot(), err
	}
	i.mu.Lock()
	if pending := i.inflight; pending != nil {
		i.mu.Unlock()
		select {
		case <-pending.done:
			return pending.snapshot, pending.err
		case <-ctx.Done():
			return i.Snapshot(), ctx.Err()
		}
	}
	pending := &refresh{done: make(chan struct{})}
	i.inflight = pending
	i.mu.Unlock()

	snapshot, err := i.scan(ctx)
	i.mu.Lock()
	if err == nil {
		i.current.Store(snapshot)
	} else {
		snapshot = i.Snapshot()
	}
	pending.snapshot, pending.err = snapshot, err
	i.inflight = nil
	close(pending.done)
	i.mu.Unlock()
	return snapshot, err
}

type showGroup struct {
	show    Show
	seasons map[int][]MediaItem
}

func (i *Indexer) scan(ctx context.Context) (*Snapshot, error) {
	snapshot := i.emptySnapshot()
	shows := make(map[string]*showGroup)
	albums := make(map[string]*PhotoAlbum)
	for _, rootConfig := range i.roots.Roots() {
		root, _, err := i.roots.OpenRoot(rootConfig.ID)
		if err != nil {
			return nil, err
		}
		err = fs.WalkDir(root.FS(), ".", func(rel string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			if rel == "." {
				return nil
			}
			validated, err := config.SanitizeRelPath(rel)
			if strings.HasPrefix(entry.Name(), ".") || err != nil || validated != rel {
				if entry.IsDir() {
					return fs.SkipDir
				}
				return nil
			}
			if entry.IsDir() || entry.Type()&fs.ModeSymlink != 0 {
				return nil
			}
			info, err := entry.Info()
			if err != nil {
				return err
			}
			if !info.Mode().IsRegular() {
				return nil
			}
			item := i.media(rootConfig.ID, rel, info)
			switch item.Kind {
			case "video":
				showPath, season, episode, ok := episodeLocation(rel, item.Title)
				if !ok {
					snapshot.Movies = append(snapshot.Movies, item)
					return nil
				}
				item.Season, item.Episode = season, episode
				id := i.identity(rootConfig.ID, showPath)
				group := shows[id]
				if group == nil {
					group = &showGroup{
						show: Show{ID: id, NodeID: i.nodeID, RootID: rootConfig.ID,
							RelPath: showPath, Title: folderTitle(rootConfig, showPath)},
						seasons: make(map[int][]MediaItem),
					}
					shows[id] = group
				}
				group.seasons[season] = append(group.seasons[season], item)
				group.show.EpisodeCount++
			case "photo":
				item.Album = parentPath(rel)
				snapshot.Photos = append(snapshot.Photos, item)
				id := i.identity(rootConfig.ID, item.Album)
				album := albums[id]
				if album == nil {
					album = &PhotoAlbum{RootID: rootConfig.ID, RelPath: item.Album,
						Title: folderTitle(rootConfig, item.Album), CoverThumbURL: item.ThumbURL,
						ZipURL: "/api/v1/zip?root=" + url.QueryEscape(rootConfig.ID) +
							"&path=" + url.QueryEscape(item.Album)}
					albums[id] = album
				}
				album.Count++
			default:
				snapshot.Other = append(snapshot.Other, item)
			}
			return nil
		})
		if err != nil {
			return nil, fmt.Errorf("scan root %q: %w", rootConfig.ID, err)
		}
	}
	for _, group := range shows {
		for season, episodes := range group.seasons {
			sort.Slice(episodes, func(a, b int) bool {
				if episodes[a].Episode != episodes[b].Episode {
					return episodes[a].Episode < episodes[b].Episode
				}
				return episodes[a].RelPath < episodes[b].RelPath
			})
			group.show.Seasons = append(group.show.Seasons, SeasonGroup{
				Season: season, Label: fmt.Sprintf("Season %d", season), Episodes: episodes,
			})
		}
		sort.Slice(group.show.Seasons, func(a, b int) bool {
			return group.show.Seasons[a].Season < group.show.Seasons[b].Season
		})
		group.show.ThumbURL = group.show.Seasons[0].Episodes[0].ThumbURL
		snapshot.Shows = append(snapshot.Shows, group.show)
	}
	for _, album := range albums {
		snapshot.PhotoAlbums = append(snapshot.PhotoAlbums, *album)
	}
	sortItems(snapshot.Movies)
	sortItems(snapshot.Photos)
	sortItems(snapshot.Other)
	sort.Slice(snapshot.Shows, func(a, b int) bool {
		return snapshot.Shows[a].ID < snapshot.Shows[b].ID
	})
	sort.Slice(snapshot.PhotoAlbums, func(a, b int) bool {
		left, right := snapshot.PhotoAlbums[a], snapshot.PhotoAlbums[b]
		if left.RootID != right.RootID {
			return left.RootID < right.RootID
		}
		return left.RelPath < right.RelPath
	})
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	snapshot.ScannedAt = time.Now().UTC()
	return snapshot, nil
}

func (i *Indexer) identity(rootID, rel string) string {
	return i.nodeID + ":" + rootID + ":" + rel
}

func sortItems(items []MediaItem) {
	sort.Slice(items, func(a, b int) bool { return items[a].ID < items[b].ID })
}

func parentPath(rel string) string {
	parent := path.Dir(rel)
	if parent == "." {
		return ""
	}
	return parent
}

func folderTitle(root config.RootConfig, rel string) string {
	if rel != "" {
		return path.Base(rel)
	}
	if root.Name != "" {
		return root.Name
	}
	return root.ID
}

var videoTypes = map[string]string{
	".mp4": "video/mp4", ".mkv": "video/x-matroska", ".webm": "video/webm",
	".mov": "video/quicktime", ".m4v": "video/x-m4v", ".avi": "video/x-msvideo",
	".ts": "video/mp2t", ".m2ts": "video/mp2t",
}

var photoTypes = map[string]string{
	".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".png": "image/png",
	".webp": "image/webp", ".gif": "image/gif", ".heic": "image/heic",
	".heif": "image/heif", ".avif": "image/avif", ".bmp": "image/bmp",
}

func (i *Indexer) media(rootID, rel string, info fs.FileInfo) MediaItem {
	name := path.Base(rel)
	ext := strings.ToLower(path.Ext(name))
	kind, contentType := "other", mime.TypeByExtension(ext)
	if video, ok := videoTypes[ext]; ok {
		kind, contentType = "video", video
	} else if photo, ok := photoTypes[ext]; ok {
		kind, contentType = "photo", photo
	}
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	segments := strings.Split(rel, "/")
	for position, segment := range segments {
		segments[position] = url.PathEscape(segment)
	}
	suffix := url.PathEscape(rootID) + "/" + strings.Join(segments, "/")
	stream := "/api/v1/stream/" + suffix
	item := MediaItem{
		ID: i.identity(rootID, rel), NodeID: i.nodeID, RootID: rootID,
		RelPath: rel, Name: name, Title: strings.TrimSuffix(name, path.Ext(name)),
		Kind: kind, Ext: ext, Mime: contentType, Size: info.Size(), ModTime: info.ModTime().UTC(),
		StreamURL: stream, DownloadURL: stream + "?download=1", ThumbURL: "/api/v1/thumb/" + suffix,
	}
	if !i.pin {
		item.ExternalStreamURL = stream
	}
	return item
}

var (
	episodePattern = regexp.MustCompile(`(?i)(?:^|[^a-z0-9])s([0-9]+)[ ._-]*e([0-9]+)(?:[^0-9]|$)`)
	crossPattern   = regexp.MustCompile(`(?i)(?:^|[^a-z0-9])([0-9]+)x([0-9]+)(?:[^0-9]|$)`)
	seasonFolder   = regexp.MustCompile(`(?i)^season[ ._-]*([0-9]+)$`)
	episodeNumber  = regexp.MustCompile(`(?i)^(?:episode[ ._-]*|e)?([0-9]+)(?:[^0-9]|$)`)
)

func episodeLocation(rel, title string) (showPath string, season, episode int, ok bool) {
	parent := parentPath(rel)
	folderSeason := false
	for folder := parent; folder != ""; folder = parentPath(folder) {
		if matches := seasonFolder.FindStringSubmatch(path.Base(folder)); matches != nil {
			number, err := strconv.Atoi(matches[1])
			if err == nil {
				season, showPath, folderSeason = number, parentPath(folder), true
				break
			}
		}
	}
	for _, pattern := range []*regexp.Regexp{episodePattern, crossPattern} {
		if match := pattern.FindStringSubmatchIndex(title); match != nil {
			number, seasonErr := strconv.Atoi(title[match[2]:match[3]])
			ep, episodeErr := strconv.Atoi(title[match[4]:match[5]])
			if seasonErr != nil || episodeErr != nil {
				continue
			}
			if !folderSeason {
				showPath = parent
				if showPath == "" {
					showPath = strings.Trim(title[:match[0]], " ._-")
					showPath = strings.ReplaceAll(showPath, ".", " ")
				}
			}
			return showPath, number, ep, true
		}
	}
	if folderSeason {
		if matches := episodeNumber.FindStringSubmatch(title); matches != nil {
			episode, _ = strconv.Atoi(matches[1])
		}
		return showPath, season, episode, true
	}
	return "", 0, 0, false
}
