package thumbs

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

var (
	red   = color.RGBA{R: 255, A: 255}
	green = color.RGBA{G: 255, A: 255}
	blue  = color.RGBA{B: 255, A: 255}
	white = color.RGBA{R: 255, G: 255, B: 255, A: 255}
)

// quadrants is red, green, blue and white from the top left, row by row.
func quadrants(w, h int) image.Image {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			c := [2][2]color.RGBA{{red, green}, {blue, white}}[y*2/h][x*2/w]
			img.SetRGBA(x, y, c)
		}
	}
	return img
}

// checkCorners compares the quadrants from the top left, row by row.
func checkCorners(t *testing.T, img image.Image, size image.Point, want ...color.RGBA) {
	t.Helper()
	// Scaling may round either way.
	got := img.Bounds().Size()
	if max(got.X-size.X, size.X-got.X) > 1 || max(got.Y-size.Y, size.Y-got.Y) > 1 {
		t.Fatalf("got size %v, want %v", got, size)
	}
	for i, c := range want {
		r, g, b, _ := img.At(got.X*(1+2*(i%2))/4, got.Y*(1+2*(i/2))/4).RGBA()
		if (r > 0x8000) != (c.R > 0) || (g > 0x8000) != (c.G > 0) || (b > 0x8000) != (c.B > 0) {
			t.Errorf("quadrant %d: got %d %d %d, want %v", i, r>>8, g>>8, b>>8, c)
		}
	}
}

// sipsConvert writes img as name in the given sips format, tagged with an EXIF
// orientation.
func sipsConvert(t *testing.T, dir, name, format string, img image.Image, orientation byte) {
	t.Helper()
	if _, err := os.Stat("/usr/bin/sips"); err != nil {
		t.Skip("sips is needed to create test pictures")
	}
	var data bytes.Buffer
	if err := jpeg.Encode(&data, img, &jpeg.Options{Quality: 95}); err != nil {
		t.Fatal(err)
	}
	segment := append([]byte("Exif\x00\x00MM\x00*\x00\x00\x00\x08\x00\x01"+
		"\x01\x12\x00\x03\x00\x00\x00\x01\x00"), orientation, 0, 0, 0, 0, 0, 0)
	tagged := append([]byte{0xff, 0xd8, 0xff, 0xe1, 0, byte(len(segment) + 2)}, segment...)
	tagged = append(tagged, data.Bytes()[2:]...)
	source := filepath.Join(t.TempDir(), "source.jpg")
	if err := os.WriteFile(source, tagged, 0600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("/usr/bin/sips", "-s", "format", format, source, "--out", filepath.Join(dir, name))
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Skipf("sips cannot write %s: %v: %s", format, err, output)
	}
}

// rotateAVIF turns the picture a quarter turn clockwise through its irot box.
// sips does not set it from EXIF when writing AVIF.
func rotateAVIF(t *testing.T, path string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	i := bytes.Index(data, []byte("irot"))
	if i < 0 {
		t.Skip("sips wrote no irot box")
	}
	data[i+4] = 3 // quarter turns anticlockwise
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
}

func TestHEIFThumbnails(t *testing.T) {
	root, dir := testRoot(t)
	// Large enough to be stored as tiles, like phone photos.
	sipsConvert(t, dir, "tiled.heic", "heic", quadrants(3000, 2000), 1)
	sipsConvert(t, dir, "turned.HEIF", "heic", quadrants(3000, 2000), 6)
	sipsConvert(t, dir, "upside.heic", "heic", quadrants(3000, 2000), 3)
	sipsConvert(t, dir, "turned.avif", "avif", quadrants(1200, 800), 1)
	rotateAVIF(t, filepath.Join(dir, "turned.avif"))
	sipsConvert(t, dir, "small.heic", "heic", quadrants(320, 200), 1)
	// Untiled pictures take a different route through ffmpeg.
	sipsConvert(t, dir, "small-turned.heic", "heic", quadrants(320, 200), 6)

	for _, tool := range []string{"sips", "ffmpeg"} {
		t.Run(tool, func(t *testing.T) {
			g := Generator{CacheDir: t.TempDir()}
			none := filepath.Join(t.TempDir(), "none")
			if tool == "sips" {
				g.candidates = func() []string { return nil }
			} else {
				g.sipsPath = none
				if g.ffmpeg() == "" {
					t.Skip("ffmpeg is not installed")
				}
			}
			get := func(name string) image.Image { return decodeJPEG(t, thumbnail(t, &g, root, name)) }
			checkCorners(t, get("tiled.heic"), image.Pt(640, 426), red, green, blue, white)
			checkCorners(t, get("turned.HEIF"), image.Pt(426, 640), blue, red, white, green)
			checkCorners(t, get("upside.heic"), image.Pt(640, 426), white, blue, green, red)
			checkCorners(t, get("turned.avif"), image.Pt(426, 640), blue, red, white, green)
			checkCorners(t, get("small.heic"), image.Pt(320, 200), red, green, blue, white)

			checkCorners(t, get("small-turned.heic"), image.Pt(200, 320), blue, red, white, green)

			entries, err := os.ReadDir(g.CacheDir)
			if err != nil || len(entries) != 6 {
				t.Fatalf("temporary files left behind: %v, %v", entries, err)
			}
		})
	}
}

// fakeHEIF is just enough of a container to reach the converters.
func fakeHEIF(t *testing.T, dir, name string) {
	t.Helper()
	data := []byte("\x00\x00\x00\x10ftypheic\x00\x00\x00\x00" +
		"\x00\x00\x00\x20meta\x00\x00\x00\x00" +
		"\x00\x00\x00\x14ispe\x00\x00\x00\x00\x00\x00\x0f\xc0\x00\x00\x0b\xd0")
	if err := os.WriteFile(filepath.Join(dir, name), data, 0600); err != nil {
		t.Fatal(err)
	}
}

func TestHEIFSize(t *testing.T) {
	_, dir := testRoot(t)
	fakeHEIF(t, dir, "a.heic")
	data, err := os.ReadFile(filepath.Join(dir, "a.heic"))
	if err != nil {
		t.Fatal(err)
	}
	if w, h, ok := heifSize(bytes.NewReader(data)); !ok || w != 4032 || h != 3024 {
		t.Fatalf("got %d x %d, %v", w, h, ok)
	}
	for _, bad := range [][]byte{nil, []byte("%PDF-1.7 ispe"), data[:20], data[:30]} {
		if _, _, ok := heifSize(bytes.NewReader(bad)); ok {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestHEIFFailuresRemembered(t *testing.T) {
	root, dir := testRoot(t)
	fakeHEIF(t, dir, "bad.heic")
	failing, log := fakeFFmpeg(t, "exit 1")
	slow, _ := fakeFFmpeg(t, "exec sleep 30")
	missing := filepath.Join(t.TempDir(), "missing")

	for _, test := range []struct {
		name, sips, ffmpeg string
		remembered         bool
	}{
		{"both fail", failing, failing, true},
		{"ffmpeg missing", failing, missing, false},
		{"sips missing", missing, failing, false},
		{"sips timeout", slow, failing, false},
		{"ffmpeg timeout", failing, slow, false},
	} {
		g := Generator{CacheDir: t.TempDir(), sipsPath: test.sips, attemptTimeout: 2 * time.Second,
			candidates: func() []string { return []string{test.ffmpeg} }}
		wantUnsupported(t, &g, root, "bad.heic")
		if got := len(g.failed) == 1; got != test.remembered {
			t.Errorf("%s: remembered = %v", test.name, got)
		}
		if entries, err := os.ReadDir(g.CacheDir); err != nil || len(entries) != 0 {
			t.Errorf("%s: files left behind: %v, %v", test.name, entries, err)
		}
	}
	if len(calls(t, log)) == 0 {
		t.Fatal("converter did not run")
	}

	g := Generator{CacheDir: t.TempDir(), sipsPath: slow}
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	if _, err := g.GetThumbnail(ctx, root, "test-root", "bad.heic"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("got %v", err)
	}
	if len(g.failed) != 0 {
		t.Fatal("cancellation was remembered")
	}
}

// ffmpeg without tile grid support returns one tile, which must not be shown.
func TestHEIFTileRejected(t *testing.T) {
	root, dir := testRoot(t)
	fakeHEIF(t, dir, "tiled.heic")
	var tile bytes.Buffer
	if err := png.Encode(&tile, quadrants(512, 512)); err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(t.TempDir(), "tile.png")
	if err := os.WriteFile(source, tile.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	ffmpeg, _ := fakeFFmpeg(t, "cat '"+source+"'")
	g := Generator{CacheDir: t.TempDir(), FFmpegPath: ffmpeg, sipsPath: filepath.Join(t.TempDir(), "none")}
	wantUnsupported(t, &g, root, "tiled.heic")
}
