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
