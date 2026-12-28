package thumbs

import (
	"context"
	"errors"
	"image"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// fakeFFmpeg writes a shell script that logs each invocation and runs body.
func fakeFFmpeg(t *testing.T, body string) (path, log string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("fake ffmpeg is a shell script")
	}
	dir := t.TempDir()
	path, log = filepath.Join(dir, "ffmpeg"), filepath.Join(dir, "log")
	script := "#!/bin/sh\necho \"$@\" >> '" + log + "'\n" + body + "\n"
	if err := os.WriteFile(path, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	return path, log
}

func calls(t *testing.T, log string) []string {
	t.Helper()
	data, err := os.ReadFile(log)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
}

func saveVideo(t *testing.T, dir, name string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte("video"), 0600); err != nil {
		t.Fatal(err)
	}
}

func wantUnsupported(t *testing.T, g *Generator, root *os.Root, name string) {
	t.Helper()
	if _, err := g.GetThumbnail(context.Background(), root, "test-root", name); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("%s: got %v", name, err)
	}
}

func TestVideoSeekLadderAndRememberedFailure(t *testing.T) {
	root, dir := testRoot(t)
	saveVideo(t, dir, "bad.mkv")
	ffmpeg, log := fakeFFmpeg(t, "exit 1")
	g := Generator{CacheDir: t.TempDir(), FFmpegPath: ffmpeg}
	wantUnsupported(t, &g, root, "bad.mkv")
	got := calls(t, log)
	if len(got) != 4 {
		t.Fatalf("expected four attempts, got %q", got)
	}
	for i, seek := range []string{"300", "60", "10", "0"} {
		want := "-noaccurate_seek -ss " + seek + " -i file:" + filepath.Join(dir, "bad.mkv") + " "
		if !strings.Contains(got[i], want) {
			t.Errorf("attempt %d: %q does not contain %q", i, got[i], want)
		}
	}
	wantUnsupported(t, &g, root, "bad.mkv")
	if got := calls(t, log); len(got) != 4 {
		t.Fatalf("failed video was retried: %d attempts", len(got))
	}
	// A changed file is a new video.
	if err := os.WriteFile(filepath.Join(dir, "bad.mkv"), []byte("replaced video"), 0600); err != nil {
		t.Fatal(err)
	}
	wantUnsupported(t, &g, root, "bad.mkv")
	if got := calls(t, log); len(got) != 8 {
		t.Fatalf("changed video was not retried: %d attempts", len(got))
	}
}

func TestRememberedFailuresAreBounded(t *testing.T) {
	var g Generator
	for i := range maxRememberedFails + 1 {
		g.rememberFailure([32]byte{byte(i), byte(i >> 8)})
	}
	if len(g.failed) != maxRememberedFails || len(g.failedOrder) != maxRememberedFails {
		t.Fatalf("unbounded: %d, %d", len(g.failed), len(g.failedOrder))
	}
	if g.hasFailed([32]byte{}) {
		t.Fatal("oldest failure was not dropped")
	}
}

func TestCancellationAndTimeoutAreNotRemembered(t *testing.T) {
	root, dir := testRoot(t)
	saveVideo(t, dir, "slow.mkv")
	ffmpeg, log := fakeFFmpeg(t, "exec sleep 30")

	g := Generator{CacheDir: t.TempDir(), FFmpegPath: ffmpeg}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := g.GetThumbnail(ctx, root, "test-root", "slow.mkv")
		done <- err
	}()
	deadline := time.Now().Add(10 * time.Second)
	for {
		if data, _ := os.ReadFile(log); len(data) != 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("ffmpeg did not start")
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v", err)
	}
	if len(g.failed) != 0 {
		t.Fatal("cancellation was remembered")
	}

	timing := Generator{CacheDir: t.TempDir(), FFmpegPath: ffmpeg, attemptTimeout: 50 * time.Millisecond}
	wantUnsupported(t, &timing, root, "slow.mkv")
	if len(timing.failed) != 0 {
		t.Fatal("timeout was remembered")
	}
}

func TestMissingFFmpegIsFoundLater(t *testing.T) {
	root, dir := testRoot(t)
	saveVideo(t, dir, "clip.mkv")
	ffmpeg, log := fakeFFmpeg(t, "exit 1")
	installed := filepath.Join(t.TempDir(), "ffmpeg")
	g := Generator{CacheDir: t.TempDir(), candidates: func() []string { return []string{installed} }}
	wantUnsupported(t, &g, root, "clip.mkv")
	if len(g.failed) != 0 {
		t.Fatal("missing ffmpeg was remembered")
	}
	if err := os.Rename(ffmpeg, installed); err != nil {
		t.Fatal(err)
	}
	wantUnsupported(t, &g, root, "clip.mkv")
	if got := calls(t, log); len(got) != 4 {
		t.Fatalf("installed ffmpeg was not used: %q", got)
	}
	// Removal after a successful lookup must not be blamed on the video.
	saveVideo(t, dir, "other.mkv")
	if err := os.Remove(installed); err != nil {
		t.Fatal(err)
	}
	before := len(g.failed)
	wantUnsupported(t, &g, root, "other.mkv")
	if len(g.failed) != before || g.foundFFmpeg != "" {
		t.Fatal("removed ffmpeg was remembered or kept")
	}
}

func TestVideoConfinement(t *testing.T) {
	root, dir := testRoot(t)
	outside := t.TempDir()
	saveVideo(t, outside, "outside.mkv")
	if err := os.Symlink(filepath.Join(outside, "outside.mkv"), filepath.Join(dir, "link.mkv")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	ffmpeg, log := fakeFFmpeg(t, "exit 1")
	g := Generator{CacheDir: t.TempDir(), FFmpegPath: ffmpeg}
	if _, err := g.GetThumbnail(context.Background(), root, "test-root", "link.mkv"); err == nil {
		t.Fatal("accepted escaping symlink")
	}
	if got := calls(t, log); got != nil {
		t.Fatalf("ffmpeg ran for an escaping symlink: %q", got)
	}

	// The path handed to ffmpeg must still be the file opened through the root.
	saveVideo(t, dir, "inside.mkv")
	opened, err := os.Stat(filepath.Join(dir, "inside.mkv"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := confinedPath(dir, "inside.mkv", opened); err != nil {
		t.Fatal(err)
	}
	if _, err := confinedPath(dir, "link.mkv", opened); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("swapped file accepted: %v", err)
	}
}

func TestShortVideoWithFFmpeg(t *testing.T) {
	var g Generator
	ffmpeg := g.ffmpeg()
	if ffmpeg == "" {
		t.Skip("ffmpeg is not installed")
	}
	root, dir := testRoot(t)
	// Characters ffmpeg could otherwise treat as a protocol or pattern.
	name := "a %d [x].mkv"
	cmd := exec.Command(ffmpeg, "-nostdin", "-v", "error", "-f", "lavfi",
		"-i", "testsrc=duration=2:size=1280x720:rate=10", "-c:v", "mpeg4", "file:"+filepath.Join(dir, name))
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Skipf("cannot create test clip: %v: %s", err, output)
	}
	g.CacheDir = t.TempDir()
	img := decodeJPEG(t, thumbnail(t, &g, root, name))
	if img.Bounds() != image.Rect(0, 0, 640, 360) {
		t.Fatalf("got bounds %v", img.Bounds())
	}
}
