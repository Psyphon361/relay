package thumbs

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func testRoot(t *testing.T) (*os.Root, string) {
	t.Helper()
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Close() })
	return root, dir
}

func photo(w, h int) image.Image {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			c := color.RGBA{R: 255, A: 255}
			if x >= w/2 {
				c = color.RGBA{B: 255, A: 255}
			}
			img.SetRGBA(x, y, c)
		}
	}
	return img
}

func savePhoto(t *testing.T, dir, name string, img image.Image) {
	t.Helper()
	var data bytes.Buffer
	var err error
	if filepath.Ext(name) == ".png" {
		err = png.Encode(&data, img)
	} else {
		err = jpeg.Encode(&data, img, nil)
	}
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), data.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
}

func thumbnail(t *testing.T, g *Generator, root *os.Root, name string) []byte {
	t.Helper()
	data, err := g.GetThumbnail(context.Background(), root, "test-root", name)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func decodeJPEG(t *testing.T, data []byte) image.Image {
	t.Helper()
	img, err := jpeg.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	return img
}

func TestResizeJPEGAndPNG(t *testing.T) {
	root, dir := testRoot(t)
	g := Generator{CacheDir: t.TempDir(), MaxDimension: 80}
	for _, name := range []string{"wide.jpg", "wide.png"} {
		savePhoto(t, dir, name, photo(200, 100))
		if got := decodeJPEG(t, thumbnail(t, &g, root, name)).Bounds(); got != image.Rect(0, 0, 80, 40) {
			t.Errorf("%s: got bounds %v", name, got)
		}
	}
	savePhoto(t, dir, "tall.png", photo(80, 200))
	if got := decodeJPEG(t, thumbnail(t, &g, root, "tall.png")).Bounds(); got != image.Rect(0, 0, 32, 80) {
		t.Errorf("tall.png: got bounds %v", got)
	}
	savePhoto(t, dir, "small.png", photo(20, 10))
	if got := decodeJPEG(t, thumbnail(t, &g, root, "small.png")).Bounds(); got != image.Rect(0, 0, 20, 10) {
		t.Errorf("small.png: got bounds %v", got)
	}
}

func TestEXIFOrientation(t *testing.T) {
	root, dir := testRoot(t)
	var jpegData bytes.Buffer
	if err := jpeg.Encode(&jpegData, photo(80, 40), nil); err != nil {
		t.Fatal(err)
	}
	for _, order := range []binary.ByteOrder{binary.LittleEndian, binary.BigEndian} {
		t.Run(order.String(), func(t *testing.T) {
			segment := make([]byte, 32)
			copy(segment, "Exif\x00\x00")
			tiff := segment[6:]
			if order == binary.LittleEndian {
				copy(tiff, "II")
			} else {
				copy(tiff, "MM")
			}
			order.PutUint16(tiff[2:], 42)
			order.PutUint32(tiff[4:], 8)
			order.PutUint16(tiff[8:], 1)
			order.PutUint16(tiff[10:], 0x0112)
			order.PutUint16(tiff[12:], 3)
			order.PutUint32(tiff[14:], 1)
			order.PutUint16(tiff[18:], 6)
			data := append([]byte{0xff, 0xd8, 0xff, 0xe1, 0, byte(len(segment) + 2)}, segment...)
			data = append(data, jpegData.Bytes()[2:]...)
			name := order.String() + ".jpg"
			if err := os.WriteFile(filepath.Join(dir, name), data, 0600); err != nil {
				t.Fatal(err)
			}
			g := Generator{CacheDir: t.TempDir(), MaxDimension: 60}
			img := decodeJPEG(t, thumbnail(t, &g, root, name))
			if img.Bounds() != image.Rect(0, 0, 30, 60) {
				t.Fatalf("rotated bounds: %v", img.Bounds())
			}
			r, _, b, _ := img.At(15, 5).RGBA()
			if r <= b {
				t.Error("top of oriented image should be red")
			}
			r, _, b, _ = img.At(15, 55).RGBA()
			if b <= r {
				t.Error("bottom of oriented image should be blue")
			}
		})
	}
}

func TestAllOrientations(t *testing.T) {
	img := image.NewGray(image.Rect(0, 0, 3, 2))
	for i := range img.Pix {
		img.Pix[i] = byte(i + 1)
	}
	wants := [][]byte{
		{1, 2, 3, 4, 5, 6}, {3, 2, 1, 6, 5, 4},
		{6, 5, 4, 3, 2, 1}, {4, 5, 6, 1, 2, 3},
		{1, 4, 2, 5, 3, 6}, {4, 1, 5, 2, 6, 3},
		{6, 3, 5, 2, 4, 1}, {3, 6, 2, 5, 1, 4},
	}
	for i, want := range wants {
		oriented := orient(img, i+1)
		var got []byte
		for y := 0; y < oriented.Bounds().Dy(); y++ {
			for x := 0; x < oriented.Bounds().Dx(); x++ {
				got = append(got, color.GrayModel.Convert(oriented.At(x, y)).(color.Gray).Y)
			}
		}
		if !bytes.Equal(got, want) {
			t.Errorf("orientation %d: got %v, want %v", i+1, got, want)
		}
	}
}

func TestCacheReuseAndEviction(t *testing.T) {
	root, dir := testRoot(t)
	cache := t.TempDir()
	for _, name := range []string{"one.png", "two.png", "three.png"} {
		savePhoto(t, dir, name, photo(40, 20))
	}
	g := Generator{CacheDir: cache}
	first := thumbnail(t, &g, root, "one.png")
	entries, err := os.ReadDir(cache)
	if err != nil || len(entries) != 1 {
		t.Fatalf("expected one cache entry, got %v, %v", entries, err)
	}
	firstPath := filepath.Join(cache, entries[0].Name())
	// A separate instance shares the on-disk cache and can enforce a smaller limit.
	g2 := Generator{CacheDir: cache, MaxCacheBytes: 2 * int64(len(first))}
	thumbnail(t, &g2, root, "two.png")
	oldTime := time.Now().Add(-time.Hour)
	if err := os.Chtimes(firstPath, oldTime, oldTime); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(firstPath)
	if err != nil {
		t.Fatal(err)
	}
	if got := thumbnail(t, &g2, root, "one.png"); !bytes.Equal(got, first) {
		t.Fatal("cache hit differs from original thumbnail")
	}
	info, err := os.Stat(firstPath)
	if err != nil || !info.ModTime().After(oldTime) {
		t.Fatalf("cache hit did not update LRU time: %v, %v", info, err)
	}
	if !os.SameFile(before, info) {
		t.Fatal("cache hit replaced existing file")
	}
	entries, err = os.ReadDir(cache)
	if err != nil || len(entries) != 2 {
		t.Fatalf("expected two cache entries, got %v, %v", entries, err)
	}
	var secondPath string
	for _, entry := range entries {
		path := filepath.Join(cache, entry.Name())
		if path != firstPath {
			secondPath = path
		}
	}
	if err := os.Chtimes(secondPath, oldTime, oldTime); err != nil {
		t.Fatal(err)
	}
	thumbnail(t, &g2, root, "three.png")
	if _, err := os.Stat(secondPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("oldest cache entry was not evicted: %v", err)
	}
	if _, err := os.Stat(firstPath); err != nil {
		t.Fatal(err)
	}
	entries, err = os.ReadDir(cache)
	if err != nil || len(entries) != 2 {
		t.Fatalf("expected two cache entries after eviction, got %v, %v", entries, err)
	}
}

func TestUnsupportedAndConfinement(t *testing.T) {
	root, dir := testRoot(t)
	g := Generator{CacheDir: t.TempDir(), FFmpegPath: filepath.Join(t.TempDir(), "missing-ffmpeg")}
	for _, name := range []string{"video.mp4", "photo.heic", "photo.raw"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("unsupported"), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := g.GetThumbnail(context.Background(), root, "test-root", name); !errors.Is(err, ErrUnsupported) {
			t.Errorf("%s: got %v", name, err)
		}
	}
	if _, err := g.GetThumbnail(context.Background(), root, "test-root", "../outside.jpg"); err == nil {
		t.Fatal("accepted traversal")
	}
	outside := t.TempDir()
	savePhoto(t, outside, "outside.jpg", photo(40, 20))
	if err := os.Symlink(filepath.Join(outside, "outside.jpg"), filepath.Join(dir, "link.jpg")); err == nil {
		if _, err := g.GetThumbnail(context.Background(), root, "test-root", "link.jpg"); err == nil {
			t.Fatal("accepted escaping symlink")
		}
	}
}

func TestConcurrentDefaults(t *testing.T) {
	root, dir := testRoot(t)
	savePhoto(t, dir, "photo.jpg", photo(800, 400))
	g := Generator{CacheDir: t.TempDir()}
	var wg sync.WaitGroup
	for i := 0; i < 12; i++ {
		wg.Go(func() {
			data, err := g.GetThumbnail(context.Background(), root, "test-root", "photo.jpg")
			if err != nil {
				t.Error(err)
				return
			}
			img, err := jpeg.Decode(bytes.NewReader(data))
			if err != nil || img.Bounds() != image.Rect(0, 0, 640, 320) {
				t.Errorf("unexpected thumbnail: %v", err)
			}
		})
	}
	wg.Wait()
}
