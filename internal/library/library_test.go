package library

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"

	"relay/internal/config"
)

func fixture(t *testing.T, pin string, files ...string) (*Indexer, *config.RootManager, string) {
	t.Helper()
	dir := t.TempDir()
	for _, file := range files {
		fullPath := filepath.Join(dir, filepath.FromSlash(file))
		if err := os.MkdirAll(filepath.Dir(fullPath), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(fullPath, []byte("media"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	cfg := &config.Config{
		NodeID: "node-id", NodeName: "Test node", PIN: pin,
		Roots: []config.RootConfig{{ID: "media", Name: "Media", Path: dir}},
	}
	roots, err := config.NewRootManager(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { roots.Close() })
	return NewIndexer(cfg, roots), roots, dir
}

func TestIndexClassification(t *testing.T) {
	index, _, dir := fixture(t, "",
		"Film #1.MP4",
		"Show/Season 2/Show S02E10.mp4",
		"Show/Season 2/Show S02E02.mkv",
		"Show/Show 1x03.webm",
		"Show/Season 1/Episode 2.avi",
		"Another.Show.S01E01.mov",
		"Trips/Goa & friends/IMG #1.JPG",
		"Trips/Goa & friends/IMG #2.heic",
		"root.png",
		"notes.txt",
		".hidden.mp4",
		".hidden_dir/hidden.jpg",
		"Show/.relay-part-hidden.mp4",
	)
	if runtime.GOOS != "windows" {
		if err := os.WriteFile(filepath.Join(dir, `a\b.mp4`), []byte("invalid path"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	outside := filepath.Join(t.TempDir(), "outside.mp4")
	if err := os.WriteFile(outside, []byte("secret"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "escape.mp4")); err == nil {
		if err := os.Symlink(filepath.Dir(outside), filepath.Join(dir, "escape-dir")); err != nil {
			t.Fatal(err)
		}
	} else {
		t.Logf("symlinks unavailable: %v", err)
	}
	snapshot, err := index.Refresh(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if snapshot != index.Snapshot() || snapshot.ScannedAt.IsZero() || snapshot.NodeID != "node-id" ||
		snapshot.NodeName != "Test node" {
		t.Fatalf("incorrect snapshot metadata: %#v", snapshot)
	}
	if len(snapshot.Movies) != 1 || len(snapshot.Shows) != 2 || len(snapshot.Photos) != 3 ||
		len(snapshot.Other) != 1 || len(snapshot.PhotoAlbums) != 2 {
		t.Fatalf("unexpected classification: %#v", snapshot)
	}
	movie := snapshot.Movies[0]
	stream := "/api/v1/stream/media/Film%20%231.MP4"
	if movie.ID != "node-id:media:Film #1.MP4" || movie.Ext != ".mp4" || movie.Mime != "video/mp4" ||
		movie.Title != "Film #1" || movie.Size != 5 || movie.StreamURL != stream ||
		movie.DownloadURL != stream+"?download=1" || movie.ExternalStreamURL != stream ||
		movie.ThumbURL != "/api/v1/thumb/media/Film%20%231.MP4" {
		t.Fatalf("incorrect movie: %#v", movie)
	}
	flat := snapshot.Shows[0]
	if flat.Title != "Another Show" || flat.EpisodeCount != 1 {
		t.Fatalf("incorrect flat show: %#v", flat)
	}
	show := snapshot.Shows[1]
	if show.ID != "node-id:media:Show" || show.RelPath != "Show" || show.Title != "Show" ||
		show.EpisodeCount != 4 || len(show.Seasons) != 2 {
		t.Fatalf("incorrect show: %#v", show)
	}
	got := []int{}
	for n, season := range show.Seasons {
		if season.Season != n+1 || len(season.Episodes) != 2 {
			t.Fatalf("incorrect season: %#v", season)
		}
		for _, episode := range season.Episodes {
			if episode.Season != season.Season {
				t.Fatalf("incorrect episode season: %#v", episode)
			}
			got = append(got, episode.Episode)
		}
	}
	if !reflect.DeepEqual(got, []int{2, 3, 2, 10}) {
		t.Fatalf("episode order = %v", got)
	}
	if show.ThumbURL != show.Seasons[0].Episodes[0].ThumbURL {
		t.Fatalf("incorrect show thumbnail: %s", show.ThumbURL)
	}
	photo := snapshot.Photos[0]
	if photo.Album != "Trips/Goa & friends" || photo.Mime != "image/jpeg" ||
		photo.StreamURL != "/api/v1/stream/media/Trips/Goa%20&%20friends/IMG%20%231.JPG" {
		t.Fatalf("incorrect photo: %#v", photo)
	}
	root, album := snapshot.PhotoAlbums[0], snapshot.PhotoAlbums[1]
	if root.RelPath != "" || root.Title != "Media" || root.Count != 1 || root.ZipURL != "/api/v1/zip?root=media&path=" {
		t.Fatalf("incorrect root album: %#v", root)
	}
	if album.RelPath != photo.Album || album.Count != 2 || album.Title != "Goa & friends" ||
		album.CoverThumbURL != photo.ThumbURL || album.ZipURL != "/api/v1/zip?root=media&path=Trips%2FGoa+%26+friends" {
		t.Fatalf("incorrect album: %#v", album)
	}
	if snapshot.Other[0].Kind != "other" || snapshot.Other[0].Name != "notes.txt" {
		t.Fatalf("incorrect other: %#v", snapshot.Other)
	}
}

func TestIncompleteAndClutterFilesAreSkipped(t *testing.T) {
	index, _, _ := fixture(t, "",
		"movie.mkv.part", "a.CRDOWNLOAD", "b.partial", "c.download", "d.!ut", "e.!qB", "f.tmp",
		"Film/Film.nfo", "Film/Thumbs.db", "Film/Desktop.INI",
		"notes.txt", "library.db", "settings.ini",
	)
	snapshot, err := index.Refresh(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	names := []string{}
	for _, item := range snapshot.Other {
		names = append(names, item.Name)
	}
	want := []string{"library.db", "notes.txt", "settings.ini"}
	if !reflect.DeepEqual(names, want) || len(snapshot.Movies) != 0 {
		t.Fatalf("listed %v and %d movies", names, len(snapshot.Movies))
	}
}

func TestUnreadableFoldersAreSkipped(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs directory permissions to be enforced")
	}
	index, _, dir := fixture(t, "", "locked/secret.mp4", "open.mp4", "zeta/last.mp4")
	lock := func(path string) {
		t.Helper()
		if err := os.Chmod(path, 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.Chmod(path, 0700) })
	}
	names := func() []string {
		t.Helper()
		snapshot, err := index.Refresh(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		found := []string{}
		for _, item := range snapshot.Movies {
			found = append(found, item.RelPath)
		}
		return found
	}
	lock(filepath.Join(dir, "locked"))
	if got, want := names(), []string{"open.mp4", "zeta/last.mp4"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("with a locked folder: %v", got)
	}
	lock(dir)
	if got := names(); len(got) != 0 {
		t.Fatalf("with an unavailable root: %v", got)
	}
}

func TestUnavailableRootDoesNotFreezeOthers(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("an open root cannot be removed")
	}
	first, second := t.TempDir(), filepath.Join(t.TempDir(), "drive")
	if err := os.Mkdir(second, 0700); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{NodeID: "node-id", NodeName: "Test node", Roots: []config.RootConfig{
		{ID: "gone", Name: "Gone", Path: second}, {ID: "kept", Name: "Kept", Path: first},
	}}
	roots, err := config.NewRootManager(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { roots.Close() })
	index := NewIndexer(cfg, roots)
	if err := os.Remove(second); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(first, "new.mp4"), []byte("media"), 0600); err != nil {
		t.Fatal(err)
	}
	snapshot, err := index.Refresh(context.Background())
	if err != nil || len(snapshot.Movies) != 1 || snapshot.Movies[0].RootID != "kept" {
		t.Fatalf("scan with a removed root: %v", err)
	}
}

func TestRefreshPreservesSnapshots(t *testing.T) {
	index, roots, dir := fixture(t, "1234", "video.mp4")
	initial, err := json.Marshal(index.Snapshot())
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"movies", "shows", "photos", "photoAlbums", "other"} {
		if !strings.Contains(string(initial), `"`+name+`":[]`) {
			t.Fatalf("missing empty array %q: %s", name, initial)
		}
	}
	first, err := index.Refresh(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if first.Movies[0].ExternalStreamURL != "" {
		t.Fatal("external URL must be signed later when PIN is required")
	}
	if err := os.WriteFile(filepath.Join(dir, "new.mp4"), []byte("new"), 0600); err != nil {
		t.Fatal(err)
	}
	second, err := index.Refresh(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Movies) != 1 || len(second.Movies) != 2 || first == second {
		t.Fatal("refresh mutated the old snapshot")
	}
	if err := roots.Close(); err != nil {
		t.Fatal(err)
	}
	if got, err := index.Refresh(context.Background()); err == nil || got != second || index.Snapshot() != second {
		t.Fatalf("failed refresh did not preserve snapshot: %v", err)
	}
}

func TestSubtitleSidecars(t *testing.T) {
	index, _, dir := fixture(t, "",
		"Films & TV/Film #1.MP4",
		"Films & TV/Film #1.SRT",
		"Films & TV/Film #1.English.vtt",
		"Films & TV/Film #1.en.srt",
		"Films & TV/Film #1.eng.VTT",
		"Films & TV/Film #1.en.forced.srt",
		"Films & TV/Film #1.zzz.srt",
		"Films & TV/Film #1.commentary_track.srt",
		"Films & TV/Film #1.extended.mkv",
		"Films & TV/Film #1.extended.en.srt",
		"Films & TV/Film #10.srt",
		"Show/Season 1/Show S01E01.mp4",
		"Show/Season 1/Show S01E01.fr.vtt",
		"Show/Season 1/Show S01E02.mp4",
		"Show/Season 2/Show S01E02.srt",
		"orphan.srt",
		"poster.jpg",
	)
	first, err := index.Refresh(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Movies) != 2 || len(first.Shows) != 1 || len(first.Other) != 3 {
		t.Fatalf("unexpected classification: %#v", first)
	}
	movie := first.Movies[0]
	type trackDetails struct {
		file, label, lang string
	}
	want := []trackDetails{
		{"Film #1.SRT", "Default", ""},
		{"Film #1.English.vtt", "English", "en"},
		{"Film #1.commentary_track.srt", "commentary track", ""},
		{"Film #1.en.forced.srt", "en (forced)", "en"},
		{"Film #1.en.srt", "en", "en"},
		{"Film #1.eng.VTT", "eng", "eng"},
		{"Film #1.zzz.srt", "zzz", ""},
	}
	if len(movie.Subtitles) != len(want) {
		t.Fatalf("subtitle tracks = %#v", movie.Subtitles)
	}
	for n, expected := range want {
		track := movie.Subtitles[n]
		rel := "Films & TV/" + expected.file
		url := "/api/v1/subtitles/media/Films%20&%20TV/" + strings.ReplaceAll(strings.ReplaceAll(expected.file, " ", "%20"), "#", "%23")
		if track.RelPath != rel || track.ID != "node-id:media:"+rel || track.URL != url ||
			track.Label != expected.label || track.Lang != expected.lang {
			t.Errorf("subtitle %d = %#v, expected %v", n, track, expected)
		}
	}
	if tracks := first.Movies[1].Subtitles; len(tracks) != 1 || tracks[0].RelPath != "Films & TV/Film #1.extended.en.srt" {
		t.Fatalf("longest video basename did not match: %#v", tracks)
	}
	episodes := first.Shows[0].Seasons[0].Episodes
	if len(episodes) != 2 || len(episodes[0].Subtitles) != 1 || episodes[0].Subtitles[0].Lang != "fr" ||
		len(episodes[1].Subtitles) != 0 {
		t.Fatalf("unexpected episode tracks: %#v", episodes)
	}
	var others []string
	for _, item := range first.Other {
		others = append(others, item.RelPath)
	}
	if expected := []string{"Films & TV/Film #10.srt", "Show/Season 2/Show S01E02.srt", "orphan.srt"}; !reflect.DeepEqual(others, expected) {
		t.Fatalf("other paths = %v, want %v", others, expected)
	}
	data, err := json.Marshal(movie.Subtitles[0])
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]string
	if err := json.Unmarshal(data, &fields); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(fields, map[string]string{
		"id": movie.Subtitles[0].ID, "label": "Default", "relPath": movie.Subtitles[0].RelPath,
		"url": movie.Subtitles[0].URL,
	}) {
		t.Fatalf("unexpected subtitle JSON: %s", data)
	}
	data, err = json.Marshal(first.Photos[0])
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), `"subtitles"`) {
		t.Fatalf("empty subtitle list was serialized: %s", data)
	}

	if err := os.Remove(filepath.Join(dir, filepath.FromSlash("Films & TV/Film #1.SRT"))); err != nil {
		t.Fatal(err)
	}
	second, err := index.Refresh(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Movies[0].Subtitles) != len(want) || len(second.Movies[0].Subtitles) != len(want)-1 ||
		first.Movies[0].Subtitles[0].Label != "Default" {
		t.Fatal("refresh mutated previously published subtitle tracks")
	}
}

// A gated context pauses the scanner at the second context check, after it has
// published its in-flight refresh. A waiter context signals when it starts waiting.
type gatedContext struct {
	context.Context
	mu      sync.Mutex
	checks  int
	started chan struct{}
	release chan struct{}
}

func (c *gatedContext) Err() error {
	c.mu.Lock()
	c.checks++
	check := c.checks
	c.mu.Unlock()
	if check == 2 {
		close(c.started)
		<-c.release
	}
	return c.Context.Err()
}

type waiterContext struct {
	context.Context
	waiting chan struct{}
}

func (c *waiterContext) Done() <-chan struct{} {
	close(c.waiting)
	return c.Context.Done()
}

func TestConcurrentRefreshCoalesced(t *testing.T) {
	index, _, _ := fixture(t, "", "film.mp4")
	leader := &gatedContext{Context: context.Background(), started: make(chan struct{}), release: make(chan struct{})}
	type result struct {
		snapshot *Snapshot
		err      error
	}
	scan := make(chan result, 1)
	go func() {
		snapshot, err := index.Refresh(leader)
		scan <- result{snapshot, err}
	}()
	<-leader.started

	waiter := &waiterContext{Context: context.Background(), waiting: make(chan struct{})}
	wait := make(chan result, 1)
	go func() {
		snapshot, err := index.Refresh(waiter)
		wait <- result{snapshot, err}
	}()
	<-waiter.waiting

	cancelCtx, cancel := context.WithCancel(context.Background())
	cancelWaiter := &waiterContext{Context: cancelCtx, waiting: make(chan struct{})}
	cancelResult := make(chan result, 1)
	go func() {
		snapshot, err := index.Refresh(cancelWaiter)
		cancelResult <- result{snapshot, err}
	}()
	<-cancelWaiter.waiting
	cancel()
	if got := <-cancelResult; !errors.Is(got.err, context.Canceled) || got.snapshot != index.Snapshot() {
		t.Errorf("canceled waiter: %#v", got)
	}
	close(leader.release)
	first, second := <-scan, <-wait
	if first.err != nil || second.err != nil || first.snapshot != second.snapshot ||
		index.Snapshot() != first.snapshot {
		t.Fatalf("refresh was not coalesced: %#v, %#v", first, second)
	}
}
