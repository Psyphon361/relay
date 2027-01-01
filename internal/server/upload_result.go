package server

import (
	"encoding/json"
	"net/http"
	"sync"
)

const maxUploadFailures = 256

// uploadFailures remembers why recent uploads were refused. The host answers
// before it has read the whole file, and a browser that is still sending often
// sees only a broken connection.
type uploadFailures struct {
	mu    sync.Mutex
	codes map[string]string
	ids   []string // oldest first
}

func (f *uploadFailures) add(id, code string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.codes == nil {
		f.codes = make(map[string]string)
	}
	if _, known := f.codes[id]; !known {
		f.ids = append(f.ids, id)
	}
	f.codes[id] = code
	if len(f.ids) > maxUploadFailures {
		delete(f.codes, f.ids[0])
		f.ids = f.ids[1:]
	}
}

func (f *uploadFailures) get(id string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.codes[id]
}

// failureRecorder notes the error code before it is sent, so that it is known
// by the time the browser notices the closed connection.
type failureRecorder struct {
	http.ResponseWriter
	failed bool
	record func(code string)
}

func (w *failureRecorder) WriteHeader(status int) {
	w.failed = status >= 400
	w.ResponseWriter.WriteHeader(status)
}

func (w *failureRecorder) Write(p []byte) (int, error) {
	var body struct {
		Error string `json:"error"`
	}
	if w.failed && json.Unmarshal(p, &body) == nil && body.Error != "" {
		w.record(body.Error)
	}
	return w.ResponseWriter.Write(p)
}

// Unwrap keeps read deadlines working through http.ResponseController.
func (w *failureRecorder) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (s *Server) recordUploadFailure(w http.ResponseWriter, r *http.Request) http.ResponseWriter {
	id := r.URL.Query().Get("attempt")
	if id == "" || len(id) > 64 {
		return w
	}
	return &failureRecorder{ResponseWriter: w, record: func(code string) { s.uploadFailures.add(id, code) }}
}

// handleUploadResult says why an upload was refused, if it was.
func (s *Server) handleUploadResult(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]string{"error": s.uploadFailures.get(r.URL.Query().Get("attempt"))})
}
