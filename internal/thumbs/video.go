package thumbs

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"time"
)

const (
	videoWorkerLimit    = 2
	videoAttemptTimeout = 15 * time.Second
	maxRememberedFails  = 1024
)

// ffmpegCandidates lists the places searched after an explicit FFmpegPath. A
// server started from Finder or Explorer often has a PATH without the directory
// ffmpeg was installed into.
func ffmpegCandidates() []string {
	candidates := []string{"ffmpeg"}
	if executable, err := os.Executable(); err == nil {
		candidates = append(candidates, filepath.Join(filepath.Dir(executable), "ffmpeg"))
	}
	if runtime.GOOS != "windows" {
		return append(candidates, "/opt/homebrew/bin/ffmpeg", "/usr/local/bin/ffmpeg", "/opt/local/bin/ffmpeg")
	}
	add := func(env string, elements ...string) {
		if base := os.Getenv(env); base != "" {
			candidates = append(candidates, filepath.Join(append([]string{base}, elements...)...))
		}
	}
	add("ProgramFiles", "ffmpeg", "bin", "ffmpeg.exe")
	add("LOCALAPPDATA", "Microsoft", "WinGet", "Links", "ffmpeg.exe")
	candidates = append(candidates, `C:\ffmpeg\bin\ffmpeg.exe`)
	add("ChocolateyInstall", "bin", "ffmpeg.exe")
	add("ProgramData", "chocolatey", "bin", "ffmpeg.exe")
	add("SCOOP", "shims", "ffmpeg.exe")
	add("USERPROFILE", "scoop", "shims", "ffmpeg.exe")
	return candidates
}

// ffmpeg returns the executable to run, or "" if none is installed. Only
// successful lookups are kept, so installing ffmpeg needs no restart.
func (g *Generator) ffmpeg() string {
	g.videoMu.Lock()
	defer g.videoMu.Unlock()
	if g.foundFFmpeg != "" {
		return g.foundFFmpeg
	}
	candidates := g.candidates
	if candidates == nil {
		candidates = ffmpegCandidates
	}
	for _, candidate := range append([]string{g.FFmpegPath}, candidates()...) {
		if candidate == "" {
			continue
		}
		if path, err := exec.LookPath(candidate); err == nil {
			g.foundFFmpeg = path
			break
		}
	}
	return g.foundFFmpeg
}

func (g *Generator) forgetFFmpeg() {
	g.videoMu.Lock()
	defer g.videoMu.Unlock()
	g.foundFFmpeg = ""
}

func (g *Generator) hasFailed(key [32]byte) bool {
	g.videoMu.Lock()
	defer g.videoMu.Unlock()
	_, ok := g.failed[key]
	return ok
}

func (g *Generator) rememberFailure(key [32]byte) {
	g.videoMu.Lock()
	defer g.videoMu.Unlock()
	if _, ok := g.failed[key]; ok {
		return
	}
	if g.failed == nil {
		g.failed = make(map[[32]byte]struct{})
	}
	if len(g.failedOrder) >= maxRememberedFails {
		delete(g.failed, g.failedOrder[0])
		g.failedOrder = g.failedOrder[1:]
	}
	g.failed[key] = struct{}{}
	g.failedOrder = append(g.failedOrder, key)
}

// confinedPath returns the absolute path of relPath below rootDir, provided it
// still names the regular file that was opened through the os.Root.
func confinedPath(rootDir, relPath string, opened os.FileInfo) (string, error) {
	path, err := filepath.Abs(filepath.Join(rootDir, filepath.FromSlash(relPath)))
	if err != nil {
		return "", err
	}
	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() || !os.SameFile(info, opened) {
		return "", ErrUnsupported
	}
	return path, nil
}

// videoFrame extracts one frame from the file at path. remember reports that
// ffmpeg ran to completion on every attempt and could not produce a frame.
func (g *Generator) videoFrame(ctx context.Context, path string) (img image.Image, remember bool, err error) {
	ffmpeg := g.ffmpeg()
	if ffmpeg == "" {
		return nil, false, ErrUnsupported
	}
	timeout := g.attemptTimeout
	if timeout <= 0 {
		timeout = videoAttemptTimeout
	}
	filter := fmt.Sprintf("scale=w='min(iw,%d)':h='min(ih,%d)':force_original_aspect_ratio=decrease", g.MaxDimension, g.MaxDimension)
	remember = true
	// Later positions avoid black intros; short videos fall through to earlier ones.
	for _, seek := range []string{"300", "60", "10", "0"} {
		attempt, cancel := context.WithTimeout(ctx, timeout)
		cmd := exec.CommandContext(attempt, ffmpeg,
			"-nostdin", "-v", "error", "-protocol_whitelist", "file,pipe",
			"-format_whitelist", "mov,mp4,m4a,3gp,3g2,mj2,matroska,webm,avi,mpegts",
			"-noaccurate_seek", "-ss", seek, "-i", "file:"+path,
			"-map", "0:v:0", "-an", "-sn", "-frames:v", "1",
			"-vf", filter, "-pix_fmt", "rgb24", "-threads", "1",
			"-f", "image2pipe", "-c:v", "png", "pipe:1")
		cmd.WaitDelay = time.Second
		hideWindow(cmd)
		data, runErr := cmd.Output()
		timedOut := attempt.Err() != nil
		cancel()
		if err := ctx.Err(); err != nil {
			return nil, false, err
		}
		if runErr == nil {
			if img, _, err := image.Decode(bytes.NewReader(data)); err == nil {
				return img, false, nil
			}
		}
		if cmd.ProcessState == nil {
			// ffmpeg could not be started, for example because it was removed.
			g.forgetFFmpeg()
			return nil, false, ErrUnsupported
		}
		// A timeout or a kill by signal says nothing about the video itself.
		if timedOut || !cmd.ProcessState.Exited() {
			remember = false
		}
	}
	return nil, remember, ErrUnsupported
}
