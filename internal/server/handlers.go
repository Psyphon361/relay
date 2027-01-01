package server

import (
	"context"
	"io/fs"
	"mime"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"relay/internal/config"
	"relay/internal/subtitles"
)

func (s *Server) handleInfo(w http.ResponseWriter, r *http.Request) {
	cfg := s.configSnapshot()
	type publicRoot struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	roots := []publicRoot{}
	for _, root := range cfg.Roots {
		roots = append(roots, publicRoot{root.ID, root.Name})
	}
	w.Header().Set("Cache-Control", "no-store")
	uploadEnabled := s.uploadEnabled()
	advertised := s.infoSnapshot()
	info := map[string]any{
		"apiVersion": "v1", "nodeId": cfg.NodeID, "nodeName": cfg.NodeName,
		"hostname": cfg.Hostname, "port": cfg.Port, "urls": advertised.URLs, "mdnsUrl": advertised.MDNSURL,
		"authRequired": cfg.PIN != "", "authenticated": s.authenticated(r), "readOnly": cfg.ReadOnly,
		"uploadEnabled": uploadEnabled, "roots": roots, "isLocalHost": isLoopbackRequest(r),
	}
	if uploadEnabled {
		info["uploadRootId"] = cfg.UploadRootID
		info["uploadParallel"] = cfg.UploadParallel
	}
	// Tells the host's own browser where to find Settings.
	if onSharedPort(r) && isLoopbackRequest(r) {
		info["settingsPort"] = s.SettingsPort
	}
	writeJSON(w, http.StatusOK, info)
}

func (s *Server) handleLibrary(w http.ResponseWriter, r *http.Request) {
	s.rescanIfStale(r.Context())
	copySnapshot, cfg := s.localSnapshot(false)
	s.mergePeers(r.Context(), &copySnapshot, cfg.Peers)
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
	s.forgetOfflinePeers()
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

// rescanIfStale picks up file changes before the library is served. A scan that
// outlasts rescanWait finishes in the background and the current index is served.
func (s *Server) rescanIfStale(ctx context.Context) {
	scanned := s.indexer.Snapshot().ScannedAt
	s.refreshMu.Lock()
	run := s.refreshCurrent
	// A failed scan keeps the old ScannedAt, so the last attempt counts too.
	if s.lastScanAt.After(scanned) {
		scanned = s.lastScanAt
	}
	if run == nil && (s.refreshStale || time.Since(scanned) >= s.rescanAfter) {
		run = s.startRefresh()
	}
	s.refreshMu.Unlock()
	if run == nil {
		return
	}
	// Measured from the start of the scan, so a long one delays nobody.
	remaining := s.rescanWait - time.Since(run.started)
	if remaining <= 0 {
		return
	}
	timer := time.NewTimer(remaining)
	defer timer.Stop()
	select {
	case <-run.done:
	case <-timer.C:
	case <-ctx.Done():
	}
}

// markStale makes the next library request rescan whatever the index's age.
func (s *Server) markStale() {
	s.refreshMu.Lock()
	defer s.refreshMu.Unlock()
	s.refreshStale = true
}

// startRefresh is called with refreshMu held and starts the shared scan.
func (s *Server) startRefresh() *refreshRun {
	run := &refreshRun{started: time.Now(), done: make(chan struct{})}
	s.refreshCurrent = run
	s.refreshStale = false
	go func() {
		run.snapshot, run.err = s.indexer.Refresh(context.Background())
		s.refreshMu.Lock()
		defer s.refreshMu.Unlock()
		s.lastScanAt = time.Now()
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

func (s *Server) resolve(w http.ResponseWriter, rootID, rel string) (*config.RootLease, string, bool) {
	canonical, ok := visiblePath(rel)
	if !ok {
		apiError(w, http.StatusBadRequest, "invalid_path")
		return nil, "", false
	}
	s.cfgMu.RLock()
	lease, err := s.roots.AcquireRoot(rootID)
	s.cfgMu.RUnlock()
	if err != nil {
		apiError(w, http.StatusNotFound, "not_found")
		return nil, "", false
	}
	if _, err := lstatVisiblePath(lease.Root, canonical); err != nil {
		lease.Release()
		apiError(w, http.StatusNotFound, "not_found")
		return nil, "", false
	}
	return lease, canonical, true
}

func (s *Server) handleBrowse(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	rootID := query.Get("root")
	lease, rel, ok := s.resolve(w, rootID, query.Get("path"))
	if !ok {
		return
	}
	defer lease.Release()
	root := lease.Root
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
	op := "stream"
	if r.URL.Query().Get("download") == "1" {
		op = "download"
	}
	if !s.authorizeMedia(w, r, op, rootID, canonical) {
		return
	}
	lease, rel, ok := s.resolve(w, rootID, canonical)
	if !ok {
		// The index may still list a file that is gone.
		s.markStale()
		return
	}
	defer lease.Release()
	root := lease.Root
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
	if s.configSnapshot().PIN != "" {
		w.Header().Set("Cache-Control", "private, no-store")
	}
	http.ServeContent(w, r, name, info.ModTime(), file)
}

func (s *Server) handleThumb(w http.ResponseWriter, r *http.Request) {
	if s.configSnapshot().PIN != "" {
		w.Header().Set("Cache-Control", "private, no-store")
	}
	rootID, rel := routePath(r, "/api/v1/thumb/")
	canonical, ok := visiblePath(rel)
	if !ok {
		apiError(w, http.StatusBadRequest, "invalid_path")
		return
	}
	if !s.authorizeMedia(w, r, "thumb", rootID, canonical) {
		return
	}
	lease, rel, ok := s.resolve(w, rootID, canonical)
	if !ok {
		return
	}
	defer lease.Release()
	root := lease.Root
	if s.thumbs != nil {
		data, err := s.thumbs.GetThumbnail(r.Context(), root, rootID, rel)
		if err == nil && len(data) != 0 {
			w.Header().Set("Content-Type", "image/jpeg")
			if s.configSnapshot().PIN == "" && w.Header().Get("Cache-Control") == "" {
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
	rootID := query.Get("root")
	canonical, ok := visiblePath(query.Get("path"))
	if !ok {
		apiError(w, http.StatusBadRequest, "invalid_path")
		return
	}
	if !s.authorizeMedia(w, r, "zip", rootID, canonical) {
		return
	}
	lease, rel, ok := s.resolve(w, rootID, canonical)
	if !ok {
		return
	}
	defer lease.Release()
	root := lease.Root
	info, err := root.Stat(localPath(rel))
	if err != nil || !info.IsDir() || s.zips == nil {
		apiError(w, http.StatusNotFound, "not_found")
		return
	}
	name := path.Base(rel)
	if rel == "" {
		cfg := lease.Config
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

func (s *Server) handleSubtitles(w http.ResponseWriter, r *http.Request) {
	rootID, rel := routePath(r, "/api/v1/subtitles/")
	canonical, ok := visiblePath(rel)
	if !ok {
		apiError(w, http.StatusBadRequest, "invalid_path")
		return
	}
	if !s.authorizeMedia(w, r, "subtitles", rootID, canonical) {
		return
	}
	ext := strings.ToLower(path.Ext(canonical))
	if ext != ".srt" && ext != ".vtt" {
		apiError(w, http.StatusNotFound, "not_found")
		return
	}
	lease, rel, ok := s.resolve(w, rootID, canonical)
	if !ok {
		return
	}
	defer lease.Release()
	info, err := lstatVisiblePath(lease.Root, rel)
	if err != nil || !info.Mode().IsRegular() {
		apiError(w, http.StatusNotFound, "not_found")
		return
	}
	file, err := lease.Root.Open(localPath(rel))
	if err != nil {
		apiError(w, http.StatusNotFound, "not_found")
		return
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil || !os.SameFile(info, opened) {
		apiError(w, http.StatusNotFound, "not_found")
		return
	}
	data, err := subtitles.ConvertToWebVTT(file, ext)
	if err != nil {
		apiError(w, http.StatusBadRequest, "invalid_subtitle")
		return
	}
	w.Header().Set("Content-Type", "text/vtt; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, no-store")
	if r.Method != http.MethodHead {
		_, _ = w.Write(data)
	}
}
