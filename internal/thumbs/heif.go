package thumbs

import (
	"bytes"
	"context"
	"encoding/binary"
	"image"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"time"
)

// HEIC, HEIF and AVIF have no pure Go decoder, so they are converted by sips
// (macOS) or ffmpeg.

const (
	heifWorkerLimit = 2
	heifToolTimeout = 30 * time.Second
	maxMetaBytes    = 4 * 1024 * 1024
	srgbProfile     = "/System/Library/ColorSync/Profiles/sRGB Profile.icc"
)

// sips returns the path of the macOS converter, or "" on other systems.
func (g *Generator) sips() string {
	if g.sipsPath != "" {
		return g.sipsPath
	}
	if runtime.GOOS == "darwin" {
		return "/usr/bin/sips"
	}
	return ""
}

// heifSize returns the dimensions of the largest image declared by a HEIF or
// AVIF file, which is the assembled picture rather than one of its tiles.
func heifSize(r io.ReaderAt) (width, height int, ok bool) {
	var offset int64
	for range 64 {
		var header [16]byte
		n, _ := r.ReadAt(header[:], offset)
		if n < 8 {
			break
		}
		size, start := int64(binary.BigEndian.Uint32(header[:4])), int64(8)
		if size == 1 && n == len(header) {
			size, start = int64(binary.BigEndian.Uint64(header[8:])), 16
		}
		kind := string(header[4:8])
		if (offset == 0 && kind != "ftyp") || size < start {
			break
		}
		if kind != "meta" {
			offset += size
			if offset < 0 {
				break
			}
			continue
		}
		if size > maxMetaBytes {
			break
		}
		meta := make([]byte, size-start)
		if _, err := r.ReadAt(meta, offset+start); err != nil {
			break
		}
		for {
			i := bytes.Index(meta, []byte("ispe"))
			// The type is followed by version, flags, width and height.
			if i < 0 || len(meta)-i < 16 {
				break
			}
			w, h := int(binary.BigEndian.Uint32(meta[i+8:])), int(binary.BigEndian.Uint32(meta[i+12:]))
			if uint64(w)*uint64(h) > uint64(width)*uint64(height) {
				width, height = w, h
			}
			meta = meta[i+4:]
		}
		break
	}
	return width, height, width > 0 && height > 0
}

// wholePicture rejects output that is a single tile or other part of the
// picture, as produced by ffmpeg releases without tile grid support.
func wholePicture(img image.Image, width, height, limit int) bool {
	long, short := img.Bounds().Dx(), img.Bounds().Dy()
	if long < short {
		long, short = short, long
	}
	if width < height {
		width, height = height, width
	}
	if long < min(limit, width)-1 {
		return false
	}
	want := float64(long) * float64(height) / float64(width)
	return max(float64(short)-want, want-float64(short)) <= max(2, want*0.05)
}

// runTool runs a converter with a timeout. completed reports that it started and
// exited by itself, so that its failure says something about the file.
func (g *Generator) runTool(ctx context.Context, name string, args ...string) (output []byte, started, completed bool, err error) {
	timeout := g.attemptTimeout
	if timeout <= 0 {
		timeout = heifToolTimeout
	}
	attempt, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(attempt, name, args...)
	cmd.WaitDelay = time.Second
	hideWindow(cmd)
	output, err = cmd.Output()
	started = cmd.ProcessState != nil
	completed = started && attempt.Err() == nil && cmd.ProcessState.Exited()
	return output, started, completed, err
}

// heifImage converts the file at path, whose full dimensions are width and
// height. The returned orientation still has to be applied to the image.
// remember reports that every converter ran to completion and failed.
func (g *Generator) heifImage(ctx context.Context, path string, width, height int) (img image.Image, orientation int, remember bool, err error) {
	remember = true
	if sips := g.sips(); sips != "" {
		// sips rewrites its input unless given --out.
		cache, err := filepath.Abs(g.CacheDir)
		if err != nil {
			return nil, 1, false, err
		}
		dir, err := os.MkdirTemp(cache, ".heif-*")
		if err != nil {
			return nil, 1, false, err
		}
		defer os.RemoveAll(dir)
		out := filepath.Join(dir, "out.jpg")
		args := []string{"-s", "format", "jpeg", "-Z", strconv.Itoa(min(g.MaxDimension, max(width, height)))}
		if _, err := os.Stat(srgbProfile); err == nil {
			// Phone photos are wide gamut and the profile is lost on re-encoding.
			args = append(args, "--matchTo", srgbProfile)
		}
		_, _, completed, runErr := g.runTool(ctx, sips, append(args, path, "--out", out)...)
		if err := ctx.Err(); err != nil {
			return nil, 1, false, err
		}
		if runErr == nil {
			if data, err := os.ReadFile(out); err == nil {
				img, _, err := image.Decode(bytes.NewReader(data))
				if err == nil && wholePicture(img, width, height, g.MaxDimension) {
					// sips keeps the pixels unrotated and copies the EXIF tag.
					return img, jpegOrientation(bytes.NewReader(data)), false, nil
				}
			}
		}
		remember = completed
	}

	ffmpeg := g.ffmpeg()
	if ffmpeg == "" {
		return nil, 1, false, ErrUnsupported
	}
	// No -map or -vf: ffmpeg only assembles tiled pictures with its default
	// stream selection, and rejects simple filters on the result. It also
	// applies the rotation itself.
	data, started, completed, runErr := g.runTool(ctx, ffmpeg,
		"-nostdin", "-v", "error", "-protocol_whitelist", "file,pipe",
		"-format_whitelist", "mov,mp4,m4a,3gp,3g2,mj2",
		"-i", "file:"+path, "-frames:v", "1", "-an", "-sn", "-threads", "1",
		"-f", "image2pipe", "-c:v", "mjpeg", "-q:v", "2", "pipe:1")
	if err := ctx.Err(); err != nil {
		return nil, 1, false, err
	}
	if !started {
		g.forgetFFmpeg()
		return nil, 1, false, ErrUnsupported
	}
	if runErr == nil {
		img, _, err := image.Decode(bytes.NewReader(data))
		if err == nil {
			if wholePicture(img, width, height, g.MaxDimension) {
				return img, 1, false, nil
			}
			// A newer ffmpeg may be installed later.
			return nil, 1, false, ErrUnsupported
		}
	}
	return nil, 1, remember && completed, ErrUnsupported
}
