package thumbs

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	_ "golang.org/x/image/bmp"
	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
	"relay/internal/config"
)

var ErrUnsupported = errors.New("thumbnail unsupported")

// Generator creates and caches JPEG thumbnails. Configure it before its first use.
type Generator struct {
	CacheDir      string
	MaxCacheBytes int64
	MaxWorkers    int
	MaxDimension  int
	FFmpegPath    string

	once    sync.Once
	initErr error
	workers chan struct{}
	cacheMu sync.Mutex
}

func (g *Generator) initialize() {
	if g.MaxCacheBytes <= 0 {
		g.MaxCacheBytes = 256 * 1024 * 1024
	}
	if g.MaxWorkers <= 0 {
		g.MaxWorkers = 4
	}
	if g.MaxDimension <= 0 {
		g.MaxDimension = 480
	}
	if g.FFmpegPath == "" {
		g.FFmpegPath, _ = exec.LookPath("ffmpeg")
	}
	if g.CacheDir == "" {
		g.CacheDir, g.initErr = config.DefaultCacheDir()
		if g.initErr != nil {
			return
		}
	}
	g.workers = make(chan struct{}, g.MaxWorkers)
	g.initErr = os.MkdirAll(g.CacheDir, 0700)
}

// GetThumbnail loads a file through its shared root and returns a JPEG thumbnail.
func (g *Generator) GetThumbnail(ctx context.Context, root *os.Root, rootID, relPath string) ([]byte, error) {
	relPath, err := config.SanitizeRelPath(relPath)
	if err != nil {
		return nil, err
	}
	ext := strings.ToLower(filepath.Ext(relPath))
	var video bool
	switch ext {
	case ".jpg", ".jpeg", ".png", ".webp", ".gif", ".bmp":
	case ".mp4", ".mkv", ".webm", ".mov", ".m4v", ".avi", ".ts", ".m2ts":
		video = true
	default:
		return nil, ErrUnsupported
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	file, err := root.Open(filepath.FromSlash(relPath))
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, ErrUnsupported
	}
	g.once.Do(g.initialize)
	if g.initErr != nil {
		return nil, g.initErr
	}
	key := sha256.Sum256([]byte(fmt.Sprintf("%q\n%q\n%d\n%d", rootID, relPath, info.Size(), info.ModTime().UnixNano())))
	cachePath := filepath.Join(g.CacheDir, fmt.Sprintf("%x.jpg", key))
	if data, err := g.readCache(cachePath); !errors.Is(err, os.ErrNotExist) {
		return data, err
	}
	select {
	case g.workers <- struct{}{}:
		defer func() { <-g.workers }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if data, err := g.readCache(cachePath); !errors.Is(err, os.ErrNotExist) {
		return data, err
	}
	var img image.Image
	orientation := 1
	if video {
		img, err = g.videoFrame(ctx, file, ext)
	} else {
		if ext == ".jpg" || ext == ".jpeg" {
			orientation = jpegOrientation(file)
			if _, err := file.Seek(0, io.SeekStart); err != nil {
				return nil, err
			}
		}
		img, _, err = image.Decode(file)
		if err != nil {
			err = ErrUnsupported
		}
	}
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	img = orient(resize(img, g.MaxDimension), orientation)
	var result bytes.Buffer
	if err := jpeg.Encode(&result, img, &jpeg.Options{Quality: 82}); err != nil {
		return nil, err
	}
	if err := g.writeCache(cachePath, result.Bytes()); err != nil {
		return nil, err
	}
	return result.Bytes(), nil
}

func resize(img image.Image, limit int) image.Image {
	bounds := img.Bounds()
	w, h := bounds.Dx(), bounds.Dy()
	if w <= limit && h <= limit {
		return img
	}
	if w >= h {
		h = max(1, int(float64(h)*float64(limit)/float64(w)))
		w = limit
	} else {
		w = max(1, int(float64(w)*float64(limit)/float64(h)))
		h = limit
	}
	result := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.CatmullRom.Scale(result, result.Bounds(), img, bounds, draw.Src, nil)
	return result
}

// jpegOrientation scans JPEG metadata for the APP1 EXIF TIFF orientation tag.
func jpegOrientation(r io.Reader) int {
	var marker [2]byte
	if _, err := io.ReadFull(r, marker[:]); err != nil || marker != [2]byte{0xff, 0xd8} {
		return 1
	}
	for {
		if _, err := io.ReadFull(r, marker[:]); err != nil || marker[0] != 0xff {
			return 1
		}
		for marker[1] == 0xff {
			if _, err := io.ReadFull(r, marker[1:]); err != nil {
				return 1
			}
		}
		code := marker[1]
		if code == 0xda || code == 0xd9 || code == 0 {
			return 1
		}
		if code == 0x01 || (code >= 0xd0 && code <= 0xd7) {
			continue
		}
		if _, err := io.ReadFull(r, marker[:]); err != nil {
			return 1
		}
		length := int(binary.BigEndian.Uint16(marker[:])) - 2
		if length < 0 {
			return 1
		}
		if code == 0xe1 {
			segment := make([]byte, length)
			if _, err := io.ReadFull(r, segment); err != nil {
				return 1
			}
			if bytes.HasPrefix(segment, []byte("Exif\x00\x00")) {
				if orientation := exifOrientation(segment[6:]); orientation != 0 {
					return orientation
				}
			}
		} else if _, err := io.CopyN(io.Discard, r, int64(length)); err != nil {
			return 1
		}
	}
}

func exifOrientation(tiff []byte) int {
	if len(tiff) < 8 {
		return 0
	}
	var order binary.ByteOrder
	switch string(tiff[:2]) {
	case "II":
		order = binary.LittleEndian
	case "MM":
		order = binary.BigEndian
	default:
		return 0
	}
	if order.Uint16(tiff[2:4]) != 42 {
		return 0
	}
	offset := uint64(order.Uint32(tiff[4:8]))
	if offset < 8 || offset+2 > uint64(len(tiff)) {
		return 0
	}
	count := int(order.Uint16(tiff[offset : offset+2]))
	entries := tiff[offset+2:]
	if count > len(entries)/12 {
		return 0
	}
	for i := 0; i < count; i++ {
		entry := entries[i*12 : (i+1)*12]
		if order.Uint16(entry[0:2]) == 0x0112 && order.Uint16(entry[2:4]) == 3 && order.Uint32(entry[4:8]) == 1 {
			value := int(order.Uint16(entry[8:10]))
			if value >= 1 && value <= 8 {
				return value
			}
		}
	}
	return 0
}

func orient(img image.Image, orientation int) image.Image {
	if orientation <= 1 || orientation > 8 {
		return img
	}
	bounds := img.Bounds()
	w, h := bounds.Dx(), bounds.Dy()
	width, height := w, h
	if orientation >= 5 {
		width, height = h, w
	}
	result := image.NewRGBA(image.Rect(0, 0, width, height))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			dx, dy := x, y
			switch orientation {
			case 2:
				dx = w - 1 - x
			case 3:
				dx, dy = w-1-x, h-1-y
			case 4:
				dy = h - 1 - y
			case 5:
				dx, dy = y, x
			case 6:
				dx, dy = h-1-y, x
			case 7:
				dx, dy = h-1-y, w-1-x
			case 8:
				dx, dy = y, w-1-x
			}
			result.Set(dx, dy, img.At(bounds.Min.X+x, bounds.Min.Y+y))
		}
	}
	return result
}

type contextReader struct {
	ctx context.Context
	r   io.Reader
}

func (r contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(p)
}

func (g *Generator) videoFrame(ctx context.Context, source *os.File, ext string) (image.Image, error) {
	if g.FFmpegPath == "" {
		return nil, ErrUnsupported
	}
	// Copy the already-open source to a private directory for FFmpeg's seekable input.
	dir, err := os.MkdirTemp(g.CacheDir, ".video-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "input"+ext)
	tmp, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return nil, err
	}
	_, copyErr := io.Copy(tmp, contextReader{ctx, source})
	if err := errors.Join(copyErr, tmp.Close()); err != nil {
		return nil, err
	}
	filter := fmt.Sprintf("scale=w='min(iw,%d)':h='min(ih,%d)':force_original_aspect_ratio=decrease", g.MaxDimension, g.MaxDimension)
	for _, seek := range []string{"2", "0"} {
		attempt, cancel := context.WithTimeout(ctx, 15*time.Second)
		cmd := exec.CommandContext(attempt, g.FFmpegPath,
			"-nostdin", "-v", "error", "-protocol_whitelist", "file,pipe",
			"-format_whitelist", "mov,mp4,m4a,3gp,3g2,mj2,matroska,webm,avi,mpegts",
			"-ss", seek, "-i", path, "-map", "0:v:0", "-frames:v", "1",
			"-vf", filter, "-threads", "1", "-f", "image2pipe", "-c:v", "png", "pipe:1")
		data, err := cmd.Output()
		cancel()
		if err == nil {
			if img, _, err := image.Decode(bytes.NewReader(data)); err == nil {
				return img, nil
			}
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}
	return nil, ErrUnsupported
}

func (g *Generator) readCache(path string) ([]byte, error) {
	g.cacheMu.Lock()
	defer g.cacheMu.Unlock()
	data, err := os.ReadFile(path)
	if err == nil {
		now := time.Now()
		_ = os.Chtimes(path, now, now)
	}
	return data, err
}

func (g *Generator) writeCache(path string, data []byte) error {
	g.cacheMu.Lock()
	defer g.cacheMu.Unlock()
	tmp, err := os.CreateTemp(g.CacheDir, ".thumb-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, writeErr := tmp.Write(data)
	if err := errors.Join(writeErr, tmp.Close()); err != nil {
		return err
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return err
	}
	return g.evictCache()
}

func (g *Generator) evictCache() error {
	entries, err := os.ReadDir(g.CacheDir)
	if err != nil {
		return err
	}
	var total int64
	var thumbnails []os.FileInfo
	for _, entry := range entries {
		name := entry.Name()
		if len(name) != 68 || !strings.HasSuffix(name, ".jpg") || strings.ContainsFunc(name[:64], func(r rune) bool {
			return !strings.ContainsRune("0123456789abcdef", r)
		}) {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return err
		}
		if info.Mode().IsRegular() {
			total += info.Size()
			thumbnails = append(thumbnails, info)
		}
	}
	sort.SliceStable(thumbnails, func(i, j int) bool {
		return thumbnails[i].ModTime().Before(thumbnails[j].ModTime())
	})
	for _, info := range thumbnails {
		if total <= g.MaxCacheBytes {
			break
		}
		if err := os.Remove(filepath.Join(g.CacheDir, info.Name())); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		total -= info.Size()
	}
	return nil
}
