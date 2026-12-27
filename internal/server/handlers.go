package server

import (
	"context"
	"io/fs"
	"mime"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"relay/internal/config"
	"relay/internal/library"
)

func (s *Server) handleInfo(w http.ResponseWriter, r *http.Request) {
	type publicRoot struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	roots := []publicRoot{}
	for _, root := range s.roots.Roots() {
		roots = append(roots, publicRoot{root.ID, root.Name})
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{
		"apiVersion": "v1", "nodeId": s.cfg.NodeID, "nodeName": s.cfg.NodeName,
		"hostname": s.cfg.Hostname, "port": s.cfg.Port, "urls": s.info.URLs, "mdnsUrl": s.info.MDNSURL,
		"authRequired": s.cfg.PIN != "", "authenticated": s.authenticated(r), "readOnly": s.cfg.ReadOnly,
		"uploadEnabled": s.uploadEnabled(), "roots": roots,
	})
}

func (s *Server) handleLibrary(w http.ResponseWriter, r *http.Request) {
	copySnapshot := *s.indexer.Snapshot()
	expiry := time.Now().Add(streamLifetime).Unix()
	copyItems := func(items []library.MediaItem) []library.MediaItem {
		result := slices.Clone(items)
		for i := range result {
			item := &result[i]
			item.ExternalStreamURL = item.StreamURL
			if s.cfg.PIN != "" {
				item.ExternalStreamURL = s.signedURL(item.StreamURL, item.RootID, item.RelPath, expiry)
			}
		}
		return result
	}
	copySnapshot.Movies = copyItems(copySnapshot.Movies)
	copySnapshot.Photos = copyItems(copySnapshot.Photos)
	copySnapshot.Other = copyItems(copySnapshot.Other)
	copySnapshot.PhotoAlbums = slices.Clone(copySnapshot.PhotoAlbums)
	copySnapshot.Shows = slices.Clone(copySnapshot.Shows)
	for i := range copySnapshot.Shows {
		show := &copySnapshot.Shows[i]
		show.Seasons = slices.Clone(show.Seasons)
		for j := range show.Seasons {
			show.Seasons[j].Episodes = copyItems(show.Seasons[j].Episodes)
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, copySnapshot)
}

func (s *Server) handleRefresh(w http.ResponseWriter, r *http.Request) {
	s.refreshMu.Lock()
	run := s.refreshCurrent
	if run == nil {
		run = s.startRefresh()
	}
	s.refreshMu.Unlock()
	select {
	case <-run.done:
	case <-r.Context().Done():
		return
	}
	if run.err != nil {
		apiError(w, http.StatusInternalServerError, "refresh_failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "scannedAt": run.snapshot.ScannedAt})
}

// Keep a pending refresh if an upload publishes during a scan.
func (s *Server) refreshAsync() {
	s.refreshMu.Lock()
	defer s.refreshMu.Unlock()
	if s.refreshCurrent != nil {
		s.refreshPending = true
	} else {
		s.startRefresh()
	}
}

// startRefresh is called with refreshMu held and starts the shared scan.
func (s *Server) startRefresh() *refreshRun {
	run := &refreshRun{done: make(chan struct{})}
	s.refreshCurrent = run
	go func() {
		run.snapshot, run.err = s.indexer.Refresh(context.Background())
		s.refreshMu.Lock()
		defer s.refreshMu.Unlock()
		close(run.done)
		s.refreshCurrent = nil
		if s.refreshPending {
			s.refreshPending = false
			s.startRefresh()
		}
	}()
	return run
}

func visiblePath(rel string) (string, bool) {
	clean, err := config.SanitizeRelPath(rel)
	if err != nil {
		return "", false
	}
	for _, component := range strings.Split(clean, "/") {
		if strings.HasPrefix(component, ".") {
			return "", false
		}
	}
	return clean, true
}

func localPath(rel string) string {
	if rel == "" {
		return "."
	}
	return filepath.FromSlash(rel)
}

// lstatVisiblePath checks every component of a path validated by visiblePath.
func lstatVisiblePath(root *os.Root, rel string) (fs.FileInfo, error) {
	if rel == "" {
		return root.Lstat(".")
	}
	var info fs.FileInfo
	var current string
	for _, component := range strings.Split(rel, "/") {
		current = filepath.Join(current, component)
		var err error
		info, err = root.Lstat(current)
		if err != nil {
			return nil, err
		}
		if info.Mode()&fs.ModeSymlink != 0 {
			return nil, fs.ErrNotExist
		}
	}
	return info, nil
}

func (s *Server) resolve(w http.ResponseWriter, rootID, rel string) (*os.Root, string, bool) {
	canonical, ok := visiblePath(rel)
	if !ok {
		apiError(w, http.StatusBadRequest, "invalid_path")
		return nil, "", false
	}
	root, _, err := s.roots.OpenRoot(rootID)
	if err != nil {
		apiError(w, http.StatusNotFound, "not_found")
		return nil, "", false
	}
	if _, err := lstatVisiblePath(root, canonical); err != nil {
		apiError(w, http.StatusNotFound, "not_found")
		return nil, "", false
	}
	return root, canonical, true
}

func (s *Server) handleBrowse(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	rootID := query.Get("root")
	root, rel, ok := s.resolve(w, rootID, query.Get("path"))
	if !ok {
		return
	}
	dir := rel
	if dir == "" {
		dir = "."
	}
	entries, err := fs.ReadDir(root.FS(), dir)
	if err != nil {
		apiError(w, http.StatusNotFound, "not_found")
		return
	}
	type browseEntry struct {
		Name    string    `json:"name"`
		RelPath string    `json:"relPath"`
		IsDir   bool      `json:"isDir"`
		Size    int64     `json:"size"`
		ModTime time.Time `json:"modTime"`
	}
	result := []browseEntry{}
	for _, entry := range entries {
		if _, ok := visiblePath(entry.Name()); !ok || entry.Type()&fs.ModeSymlink != 0 {
			continue
		}
		info, err := entry.Info()
		if err != nil || (!info.IsDir() && !info.Mode().IsRegular()) {
			continue
		}
		size := info.Size()
		if info.IsDir() {
			size = 0
		}
		result = append(result, browseEntry{entry.Name(), path.Join(rel, entry.Name()), info.IsDir(), size, info.ModTime().UTC()})
	}
	writeJSON(w, http.StatusOK, map[string]any{"rootId": rootID, "relPath": rel, "entries": result})
}

func routePath(r *http.Request, prefix string) (string, string) {
	rootID, rel, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, prefix), "/")
	return rootID, rel
}

func inlineMediaType(contentType, ext string) bool {
	// Guard active file extensions regardless of platform-specific MIME mappings.
	switch ext {
	case ".html", ".htm", ".shtml", ".hta", ".xhtml", ".xht", ".svg", ".svgz", ".js", ".mjs", ".xml", ".xsl", ".xslt", ".mhtml", ".mht":
		return false
	}
	mediaType, _, err := mime.ParseMediaType(contentType)
	if err != nil || strings.HasSuffix(mediaType, "+xml") {
		return false
	}
	if strings.HasPrefix(mediaType, "video/") || strings.HasPrefix(mediaType, "audio/") {
		return true
	}
	switch mediaType {
	case "image/jpeg", "image/png", "image/gif", "image/webp", "image/avif", "image/bmp", "text/plain":
		return true
	}
	return false
}

func (s *Server) handleStream(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	rootID, rel := routePath(r, "/api/v1/stream/")
	canonical, ok := visiblePath(rel)
	if !ok {
		apiError(w, http.StatusBadRequest, "invalid_path")
		return
	}
	if !s.authenticated(r) && !s.validStreamToken(r, rootID, canonical) {
		apiError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	root, rel, ok := s.resolve(w, rootID, canonical)
	if !ok {
		return
	}
	info, err := root.Stat(localPath(rel))
	if err != nil || !info.Mode().IsRegular() {
		apiError(w, http.StatusNotFound, "not_found")
		return
	}
	file, err := root.Open(localPath(rel))
	if err != nil {
		apiError(w, http.StatusNotFound, "not_found")
		return
	}
	defer file.Close()
	info, err = file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		apiError(w, http.StatusNotFound, "not_found")
		return
	}
	name := path.Base(rel)
	ext := strings.ToLower(path.Ext(name))
	contentType := mime.TypeByExtension(ext)
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	w.Header().Set("Content-Type", contentType)
	if r.URL.Query().Get("download") == "1" || !inlineMediaType(contentType, ext) {
		w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	}
	if s.cfg.PIN != "" {
		w.Header().Set("Cache-Control", "private, no-store")
	}
	http.ServeContent(w, r, name, info.ModTime(), file)
}

func (s *Server) handleThumb(w http.ResponseWriter, r *http.Request) {
	if s.cfg.PIN != "" {
		w.Header().Set("Cache-Control", "private, no-store")
	}
	rootID, rel := routePath(r, "/api/v1/thumb/")
	root, rel, ok := s.resolve(w, rootID, rel)
	if !ok {
		return
	}
	if s.thumbs != nil {
		data, err := s.thumbs.GetThumbnail(r.Context(), root, rootID, rel)
		if err == nil && len(data) != 0 {
			w.Header().Set("Content-Type", "image/jpeg")
			if s.cfg.PIN == "" {
				w.Header().Set("Cache-Control", "public, max-age=86400")
			}
			w.Header().Set("X-Content-Type-Options", "nosniff")
			if r.Method != http.MethodHead {
				_, _ = w.Write(data)
			}
			return
		}
	}
	apiError(w, http.StatusNotFound, "not_found")
}

func (s *Server) handleZip(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	root, rel, ok := s.resolve(w, query.Get("root"), query.Get("path"))
	if !ok {
		return
	}
	info, err := root.Stat(localPath(rel))
	if err != nil || !info.IsDir() || s.zips == nil {
		apiError(w, http.StatusNotFound, "not_found")
		return
	}
	name := path.Base(rel)
	if rel == "" {
		_, cfg, _ := s.roots.OpenRoot(query.Get("root"))
		name = cfg.Name
		if name == "" {
			name = cfg.ID
		}
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name + ".zip"}))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if r.Method == http.MethodHead {
		return
	}
	if err := s.zips.StreamDir(r.Context(), w, root, rel); err != nil {
		// Abort the response if streaming failed, so clients reject an incomplete archive.
		panic(http.ErrAbortHandler)
	}
}
