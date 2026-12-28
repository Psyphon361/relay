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
	Nodes       []Node       `json:"nodes"`
	ScannedAt   time.Time    `json:"scannedAt"`
	Movies      []MediaItem  `json:"movies"`
	Shows       []Show       `json:"shows"`
	Photos      []MediaItem  `json:"photos"`
	PhotoAlbums []PhotoAlbum `json:"photoAlbums"`
	Other       []MediaItem  `json:"other"`
}

type Node struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Local   bool   `json:"local"`
	Online  bool   `json:"online"`
	BaseURL string `json:"baseUrl,omitempty"`
}

type MediaItem struct {
	ID                string          `json:"id"`
	NodeID            string          `json:"nodeId"`
	NodeName          string          `json:"nodeName"`
	RootID            string          `json:"rootId"`
	RelPath           string          `json:"relPath"`
	Album             string          `json:"album,omitempty"`
	Name              string          `json:"name"`
	Title             string          `json:"title"`
	Kind              string          `json:"kind"`
	Ext               string          `json:"ext"`
	Mime              string          `json:"mime"`
	Size              int64           `json:"size"`
	ModTime           time.Time       `json:"modTime"`
	Season            int             `json:"season,omitempty"`
	Episode           int             `json:"episode,omitempty"`
	StreamURL         string          `json:"streamUrl"`
	DownloadURL       string          `json:"downloadUrl"`
	ThumbURL          string          `json:"thumbUrl"`
	ExternalStreamURL string          `json:"externalStreamUrl,omitempty"`
	Subtitles         []SubtitleTrack `json:"subtitles,omitempty"`
}

type SubtitleTrack struct {
	ID      string `json:"id"`
	Label   string `json:"label"`
	Lang    string `json:"lang,omitempty"`
	RelPath string `json:"relPath"`
	URL     string `json:"url"`
}

type Show struct {
	ID           string        `json:"id"`
	NodeID       string        `json:"nodeId"`
	NodeName     string        `json:"nodeName"`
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
	NodeID        string `json:"nodeId"`
	NodeName      string `json:"nodeName"`
	RootID        string `json:"rootId"`
	RelPath       string `json:"relPath"`
	Title         string `json:"title"`
	Count         int    `json:"count"`
	CoverThumbURL string `json:"coverThumbUrl"`
	ZipURL        string `json:"zipUrl"`
}

type Indexer struct {
	roots    *config.RootManager
	current  atomic.Pointer[Snapshot]
	mu       sync.Mutex
	cfg      *scanConfig
	inflight *refresh
}

// Each scan uses an immutable copy of the configuration relevant to indexing.
type scanConfig struct {
	nodeID   string
	nodeName string
	pin      bool
	roots    []config.RootConfig
}

type refresh struct {
	done     chan struct{}
	snapshot *Snapshot
	err      error
}

func NewIndexer(cfg *config.Config, roots *config.RootManager) *Indexer {
	indexer := &Indexer{roots: roots}
	indexer.SetConfig(cfg)
	return indexer
}

// SetConfig invalidates the index and any in-flight scan using the old config.
func (i *Indexer) SetConfig(cfg *config.Config) {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.cfg = &scanConfig{
		nodeID: cfg.NodeID, nodeName: cfg.NodeName, pin: cfg.PIN != "",
		roots: append([]config.RootConfig(nil), cfg.Roots...),
	}
	i.inflight = nil
	i.current.Store(i.cfg.emptySnapshot())
}

func (cfg *scanConfig) emptySnapshot() *Snapshot {
	return &Snapshot{
		NodeID: cfg.nodeID, NodeName: cfg.nodeName,
		Nodes:  []Node{{ID: cfg.nodeID, Name: cfg.nodeName, Local: true, Online: true}},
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
	cfg := i.cfg
	i.mu.Unlock()

	snapshot, err := i.scan(ctx, cfg)
	i.mu.Lock()
	if i.inflight != pending {
		err = fmt.Errorf("index configuration changed during scan")
	} else {
		i.inflight = nil
	}
	if err == nil {
		i.current.Store(snapshot)
	} else {
		snapshot = i.Snapshot()
	}
	pending.snapshot, pending.err = snapshot, err
	close(pending.done)
	i.mu.Unlock()
	return snapshot, err
}

type showGroup struct {
	show    Show
	seasons map[int][]MediaItem
}

func (i *Indexer) scan(ctx context.Context, cfg *scanConfig) (*Snapshot, error) {
	snapshot := cfg.emptySnapshot()
	shows := make(map[string]*showGroup)
	albums := make(map[string]*PhotoAlbum)
	for _, expectedRoot := range cfg.roots {
		if err := i.scanRoot(ctx, cfg, expectedRoot, snapshot, shows, albums); err != nil {
			return nil, err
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

func (i *Indexer) scanRoot(ctx context.Context, cfg *scanConfig, expectedRoot config.RootConfig, snapshot *Snapshot, shows map[string]*showGroup, albums map[string]*PhotoAlbum) error {
	lease, err := i.roots.AcquireRoot(expectedRoot.ID)
	if err != nil {
		return err
	}
	defer lease.Release()
	rootConfig := lease.Config
	if rootConfig != expectedRoot {
		return fmt.Errorf("root %q configuration changed during scan", rootConfig.ID)
	}
	var videos, sidecars []MediaItem
	// Unreadable or vanished entries are left out rather than failing the scan.
	// An unavailable root lists nothing, so the other roots still update.
	err = fs.WalkDir(lease.Root.FS(), ".", func(rel string, entry fs.DirEntry, walkErr error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if walkErr != nil {
			// Only a directory reports an error; entry is nil for the root itself.
			return fs.SkipDir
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
		if entry.IsDir() || entry.Type()&fs.ModeSymlink != 0 || isIgnoredFile(entry.Name()) {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return nil
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		item := cfg.media(rootConfig.ID, rel, info)
		switch item.Kind {
		case "video":
			videos = append(videos, item)
		case "photo":
			item.Album = parentPath(rel)
			snapshot.Photos = append(snapshot.Photos, item)
			id := cfg.identity(rootConfig.ID, item.Album)
			album := albums[id]
			if album == nil {
				album = &PhotoAlbum{NodeID: cfg.nodeID, NodeName: cfg.nodeName, RootID: rootConfig.ID, RelPath: item.Album,
					Title: folderTitle(rootConfig, item.Album), CoverThumbURL: item.ThumbURL,
					ZipURL: "/api/v1/zip?root=" + url.QueryEscape(rootConfig.ID) +
						"&path=" + url.QueryEscape(item.Album)}
				albums[id] = album
			}
			album.Count++
		default:
			if item.Ext == ".srt" || item.Ext == ".vtt" {
				sidecars = append(sidecars, item)
			} else {
				snapshot.Other = append(snapshot.Other, item)
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("scan root %q: %w", rootConfig.ID, err)
	}
	unmatched, err := matchSubtitles(ctx, videos, sidecars)
	if err != nil {
		return err
	}
	snapshot.Other = append(snapshot.Other, unmatched...)
	for _, item := range videos {
		if err := ctx.Err(); err != nil {
			return err
		}
		showPath, season, episode, ok := episodeLocation(item.RelPath, item.Title)
		if !ok {
			snapshot.Movies = append(snapshot.Movies, item)
			continue
		}
		item.Season, item.Episode = season, episode
		id := cfg.identity(rootConfig.ID, showPath)
		group := shows[id]
		if group == nil {
			group = &showGroup{
				show: Show{ID: id, NodeID: cfg.nodeID, NodeName: cfg.nodeName, RootID: rootConfig.ID,
					RelPath: showPath, Title: folderTitle(rootConfig, showPath)},
				seasons: make(map[int][]MediaItem),
			}
			shows[id] = group
		}
		group.seasons[season] = append(group.seasons[season], item)
		group.show.EpisodeCount++
	}
	return nil
}

// isIgnoredFile reports incomplete downloads and clutter that are never listed.
func isIgnoredFile(name string) bool {
	name = strings.ToLower(name)
	switch path.Ext(name) {
	case ".part", ".crdownload", ".partial", ".download", ".!ut", ".!qb", ".tmp", ".nfo":
		return true
	}
	return name == "thumbs.db" || name == "desktop.ini"
}

// Match against complete relative basenames, including the directory, and
// remove suffix components one at a time to prioritize the longest match.
func matchSubtitles(ctx context.Context, videos, sidecars []MediaItem) ([]MediaItem, error) {
	if len(sidecars) == 0 {
		return nil, ctx.Err()
	}
	videoBases := make(map[string][]int)
	for index, video := range videos {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		base := strings.TrimSuffix(video.RelPath, path.Ext(video.RelPath))
		videoBases[base] = append(videoBases[base], index)
	}
	var unmatched []MediaItem
	for _, sidecar := range sidecars {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		stem := strings.TrimSuffix(sidecar.RelPath, path.Ext(sidecar.RelPath))
		base := stem
		for len(videoBases[base]) == 0 {
			dot := strings.LastIndex(base, ".")
			if dot <= strings.LastIndex(base, "/") {
				break
			}
			base = base[:dot]
		}
		indices := videoBases[base]
		if len(indices) == 0 {
			unmatched = append(unmatched, sidecar)
			continue
		}
		label, lang := subtitleLabel(strings.TrimPrefix(stem[len(base):], "."))
		track := SubtitleTrack{
			ID: sidecar.ID, Label: label, Lang: lang, RelPath: sidecar.RelPath,
			URL: "/api/v1/subtitles/" + mediaPathSuffix(sidecar.RootID, sidecar.RelPath),
		}
		for _, index := range indices {
			videos[index].Subtitles = append(videos[index].Subtitles, track)
		}
	}
	for index := range videos {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		tracks := videos[index].Subtitles
		if len(tracks) < 2 {
			continue
		}
		sort.Slice(tracks, func(a, b int) bool {
			leftDefault := tracks[a].Label == "Default"
			rightDefault := tracks[b].Label == "Default"
			if leftDefault != rightDefault {
				return leftDefault
			}
			return tracks[a].RelPath < tracks[b].RelPath
		})
	}
	return unmatched, nil
}

func subtitleLabel(suffix string) (label, lang string) {
	if suffix == "" {
		return "Default", ""
	}
	parts := strings.FieldsFunc(suffix, func(r rune) bool {
		return r == '.' || r == '_' || r == '-'
	})
	if len(parts) == 0 {
		return suffix, ""
	}
	first := strings.ToLower(parts[0])
	lang = subtitleLanguage(first)
	if lang != "" && len(parts) > 1 {
		return parts[0] + " (" + strings.Join(parts[1:], " ") + ")", lang
	}
	return strings.Join(parts, " "), lang
}

var subtitleLanguageNames = map[string]string{
	"arabic": "ar", "bengali": "bn", "chinese": "zh", "czech": "cs",
	"danish": "da", "dutch": "nl", "english": "en", "finnish": "fi",
	"french": "fr", "german": "de", "greek": "el", "hebrew": "he",
	"hindi": "hi", "hungarian": "hu", "indonesian": "id", "italian": "it",
	"japanese": "ja", "kannada": "kn", "korean": "ko", "malay": "ms",
	"malayalam": "ml", "marathi": "mr", "norwegian": "no", "persian": "fa",
	"polish": "pl", "portuguese": "pt", "romanian": "ro", "russian": "ru",
	"spanish": "es", "swedish": "sv", "tamil": "ta", "telugu": "te",
	"thai": "th", "turkish": "tr", "ukrainian": "uk", "urdu": "ur",
	"vietnamese": "vi",
}

// ISO 639-1 codes and commonly used ISO 639-2 codes (including bibliographic
// aliases) are recognized without accepting arbitrary two- or three-letter
// suffixes.
const subtitleLanguageCodes = " aa ab ae af ak am an ar as av ay az ba be bg bh bi bm bn bo br bs ca ce ch co cr cs cu cv cy da de dv dz ee el en eo es et eu fa ff fi fj fo fr fy ga gd gl gn gu gv ha he hi ho hr ht hu hy hz ia id ie ig ii ik io is it iu ja jv ka kg ki kj kk kl km kn ko kr ks ku kv kw ky la lb lg li ln lo lt lu lv mg mh mi mk ml mn mr ms mt my na nb nd ne ng nl nn no nr nv ny oc oj om or os pa pi pl ps pt qu rm rn ro ru rw sa sc sd se sg si sk sl sm sn so sq sr ss st su sv sw ta te tg th ti tk tl tn to tr ts tt tw ty ug uk ur uz ve vi vo wa wo xh yi yo za zh zu " +
	"aar abk ace ach ada afr alb amh ara arg arm asm aze bak bal bam baq bel ben bod bos bre bul bur cat ces chi cym cze dan deu div dut dzo ell eng epo est eus fas fij fil fin fra fre fry geo ger gle glg gre grn guj hat hau heb hin hrv hun hye ice ind isl ita jav jpn kal kan kat kaz khm kin kir kor kur lao lat lav lit ltz mac mal mao mar may mkd mlg mlt mon mri msa mya nep nld nno nob nor ori pan per pol por pus ron rum rus san sin slk slo slv som spa sqi srp swa swe tam tel tgk tgl tha tib tir tur uig ukr urd uzb vie wel yid zul zho "

func subtitleLanguage(code string) string {
	if lang := subtitleLanguageNames[code]; lang != "" {
		return lang
	}
	if len(code) == 2 || len(code) == 3 {
		if strings.Contains(subtitleLanguageCodes, " "+code+" ") {
			return code
		}
	}
	return ""
}

func (cfg *scanConfig) identity(rootID, rel string) string {
	return cfg.nodeID + ":" + rootID + ":" + rel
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

func (cfg *scanConfig) media(rootID, rel string, info fs.FileInfo) MediaItem {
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
	suffix := mediaPathSuffix(rootID, rel)
	stream := "/api/v1/stream/" + suffix
	item := MediaItem{
		ID: cfg.identity(rootID, rel), NodeID: cfg.nodeID, NodeName: cfg.nodeName, RootID: rootID,
		RelPath: rel, Name: name, Title: strings.TrimSuffix(name, path.Ext(name)),
		Kind: kind, Ext: ext, Mime: contentType, Size: info.Size(), ModTime: info.ModTime().UTC(),
		StreamURL: stream, DownloadURL: stream + "?download=1", ThumbURL: "/api/v1/thumb/" + suffix,
	}
	if !cfg.pin {
		item.ExternalStreamURL = stream
	}
	return item
}

func mediaPathSuffix(rootID, rel string) string {
	segments := strings.Split(rel, "/")
	for position, segment := range segments {
		segments[position] = url.PathEscape(segment)
	}
	return url.PathEscape(rootID) + "/" + strings.Join(segments, "/")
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
