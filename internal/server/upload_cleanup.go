package server

import (
	"context"
	"encoding/base64"
	"io/fs"
	"strings"
	"time"
)

const (
	stagePrefix = ".relay-part-"
	// staleStageAge is far beyond uploadIdle, so a file this old belongs to no
	// upload, not even one of another Relay sharing the folder.
	staleStageAge        = 24 * time.Hour
	stageCleanupInterval = 24 * time.Hour
)

func newStageName() string { return stagePrefix + randomToken() }

func isStageName(name string) bool {
	token, ok := strings.CutPrefix(name, stagePrefix)
	if !ok {
		return false
	}
	raw, err := base64.RawURLEncoding.DecodeString(token)
	return err == nil && len(raw) == 32
}

// CleanUploads removes partial uploads left behind by a crash, now and then once
// a day. It works in the background until the server is closed.
func (s *Server) CleanUploads() {
	s.goBackground(func(ctx context.Context) {
		ticker := time.NewTicker(stageCleanupInterval)
		defer ticker.Stop()
		for {
			s.removeStaleStages(ctx, time.Now().Add(-staleStageAge))
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	})
}

// removeStaleStages looks only where uploads can go: the upload root and its
// visible folders. WalkDir does not follow symlinks.
func (s *Server) removeStaleStages(ctx context.Context, before time.Time) {
	cfg := s.configSnapshot()
	if cfg.ReadOnly || cfg.UploadRootID == "" {
		return
	}
	lease, err := s.roots.AcquireRoot(cfg.UploadRootID)
	if err != nil {
		return
	}
	defer lease.Release()
	_ = fs.WalkDir(lease.Root.FS(), ".", func(rel string, entry fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			// An unreadable folder must not end the cleanup elsewhere.
			if entry != nil && entry.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if entry.IsDir() {
			if rel != "." && strings.HasPrefix(entry.Name(), ".") {
				return fs.SkipDir
			}
			return nil
		}
		if !entry.Type().IsRegular() || !isStageName(entry.Name()) {
			return nil
		}
		if info, err := entry.Info(); err == nil && info.ModTime().Before(before) {
			_ = lease.Root.Remove(localPath(rel))
		}
		return nil
	})
}
