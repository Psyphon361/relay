package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

const (
	maxUploadLog   = 10000
	maxUploadCheck = 500
)

// uploadKey is all a browser reveals about a file it sends. Folder is the
// upload folder, because sending a file to another one is a separate wish.
type uploadKey struct {
	Root     string `json:"root"`
	Folder   string `json:"folder"`
	Name     string `json:"name"`
	Size     int64  `json:"size"`
	Modified int64  `json:"modified"` // milliseconds, as reported by the browser
}

type uploadRecord struct {
	uploadKey
	Path string `json:"path"`
	// SavedAt is the saved file's own modification time in nanoseconds. A
	// different one means the file has been changed or replaced since.
	SavedAt int64 `json:"savedAt"`
}

// uploadLog remembers which files have arrived, so that sending them again after
// an interruption does not create copies. It is a convenience: problems with its
// file never fail an upload.
type uploadLog struct {
	mu      sync.Mutex
	path    string
	loaded  bool
	records []uploadRecord // oldest first
	index   map[uploadKey]uploadRecord
}

func (s *Server) uploadLogPath() string {
	path := filepath.Join(filepath.Dir(s.ConfigPath), "relay.uploads.jsonl")
	if strings.EqualFold(filepath.Base(s.ConfigPath), "relay.uploads.jsonl") {
		return filepath.Join(filepath.Dir(s.ConfigPath), "relay.uploads.log.jsonl")
	}
	return path
}

// load runs with mu held.
func (l *uploadLog) load(path string) {
	if l.loaded && l.path == path {
		return
	}
	l.path, l.loaded, l.records, l.index = path, true, nil, make(map[uploadKey]uploadRecord)
	if path == "" {
		return
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	for line := range bytes.Lines(data) {
		var record uploadRecord
		// A crash can cut the last line short.
		if json.Unmarshal(line, &record) == nil && record.Name != "" {
			l.records = append(l.records, record)
			l.index[record.uploadKey] = record
		}
	}
}

func (l *uploadLog) add(path string, record uploadRecord) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.load(path)
	l.records = append(l.records, record)
	l.index[record.uploadKey] = record
	if len(l.records) > maxUploadLog+maxUploadLog/10 {
		l.trim()
		return
	}
	if path == "" {
		return
	}
	line, err := json.Marshal(record)
	if err != nil {
		return
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return
	}
	defer file.Close()
	// The leading newline keeps a line cut short by a crash from spoiling this one.
	_, _ = file.Write(append(append([]byte{'\n'}, line...), '\n'))
}

// trim runs with mu held. It keeps the newest records and rewrites the file.
func (l *uploadLog) trim() {
	l.records = append([]uploadRecord(nil), l.records[len(l.records)-maxUploadLog:]...)
	l.index = make(map[uploadKey]uploadRecord, len(l.records))
	var data bytes.Buffer
	encoder := json.NewEncoder(&data)
	for _, record := range l.records {
		l.index[record.uploadKey] = record
		_ = encoder.Encode(record)
	}
	if l.path == "" {
		return
	}
	tmp, err := os.CreateTemp(filepath.Dir(l.path), ".relay-uploads-*.jsonl")
	if err != nil {
		return
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(data.Bytes())
	if errors.Join(err, tmp.Close()) == nil {
		_ = os.Rename(tmp.Name(), l.path)
	}
}

func (l *uploadLog) find(path string, key uploadKey) (uploadRecord, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.load(path)
	record, ok := l.index[key]
	return record, ok
}

func (s *Server) currentUploadLogPath() string {
	if s.ConfigPath == "" {
		return ""
	}
	return s.uploadLogPath()
}

// rememberUpload records a file that has just been saved.
func (s *Server) rememberUpload(root *os.Root, key uploadKey, rel string) {
	if info, err := root.Lstat(localPath(rel)); err == nil {
		s.uploadLog.add(s.currentUploadLogPath(), uploadRecord{key, rel, info.ModTime().UnixNano()})
	}
}

// savedUpload returns where a file was saved, if it is still there unchanged.
func (s *Server) savedUpload(root *os.Root, key uploadKey) string {
	record, ok := s.uploadLog.find(s.currentUploadLogPath(), key)
	if !ok {
		return ""
	}
	if _, visible := visiblePath(record.Path); !visible {
		return ""
	}
	info, err := lstatVisiblePath(root, record.Path)
	if err != nil || !info.Mode().IsRegular() || info.Size() != key.Size || info.ModTime().UnixNano() != record.SavedAt {
		return ""
	}
	return record.Path
}

// handleUploadCheck tells a browser which files it does not need to send.
func (s *Server) handleUploadCheck(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	var body struct {
		Subdir string `json:"subdir"`
		Files  []struct {
			Name     string `json:"name"`
			Size     int64  `json:"size"`
			Modified int64  `json:"modified"`
		} `json:"files"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body); err != nil || len(body.Files) > maxUploadCheck {
		apiError(w, http.StatusBadRequest, "invalid_request")
		return
	}
	cfg := s.configSnapshot()
	if cfg.ReadOnly || cfg.UploadRootID == "" {
		apiError(w, http.StatusForbidden, "read_only")
		return
	}
	lease, err := s.roots.AcquireRoot(cfg.UploadRootID)
	if err != nil {
		apiError(w, http.StatusForbidden, "read_only")
		return
	}
	defer lease.Release()
	saved := make([]string, len(body.Files))
	// An invalid folder has no saved files. The upload itself reports it.
	if folder, ok := visiblePath(body.Subdir); ok {
		for i, file := range body.Files {
			saved[i] = s.savedUpload(lease.Root, uploadKey{cfg.UploadRootID, folder, file.Name, file.Size, file.Modified})
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"saved": saved})
}
