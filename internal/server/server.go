package server

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"relay/internal/config"
	"relay/internal/library"
	"relay/web"
)

type ThumbProvider interface {
	GetThumbnail(ctx context.Context, root *os.Root, rootID, relPath string) ([]byte, error)
}

type ZipStreamer interface {
	StreamDir(ctx context.Context, w io.Writer, root *os.Root, relPath string) error
}

type InfoProvider struct {
	URLs    []string
	MDNSURL string
}

const DefaultMaxUploadBytes int64 = 20 * 1024 * 1024 * 1024

type Server struct {
	cfg            config.Config
	roots          *config.RootManager
	indexer        *library.Indexer
	info           InfoProvider
	thumbs         ThumbProvider
	zips           ZipStreamer
	assets         fs.FS
	secret         [32]byte
	authMu         sync.Mutex
	sessions       map[string]time.Time
	attempts       map[string][]time.Time
	uploads        chan struct{}
	refreshMu      sync.Mutex
	refreshCurrent *refreshRun
	refreshPending bool
	// MaxUploadBytes is the maximum multipart request size. Set before serving.
	MaxUploadBytes int64
}

type refreshRun struct {
	done     chan struct{}
	snapshot *library.Snapshot
	err      error
}

func New(cfg *config.Config, roots *config.RootManager, indexer *library.Indexer, info InfoProvider, thumbs ThumbProvider, zips ZipStreamer) *Server {
	assets, err := web.FS()
	if err != nil {
		panic(err)
	}
	info.URLs = append([]string{}, info.URLs...)
	s := &Server{cfg: *cfg, roots: roots, indexer: indexer, info: info, thumbs: thumbs, zips: zips,
		assets: assets, sessions: make(map[string]time.Time), attempts: make(map[string][]time.Time),
		uploads: make(chan struct{}, 4), MaxUploadBytes: DefaultMaxUploadBytes}
	rand.Read(s.secret[:])
	return s
}

func (s *Server) Handler() http.Handler { return s }

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func apiError(w http.ResponseWriter, status int, code string) {
	writeJSON(w, status, map[string]string{"error": code})
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if s.cfg.PIN != "" && strings.HasPrefix(r.URL.Path, "/api/v1/thumb/") {
		w.Header().Set("Cache-Control", "private, no-store")
	}
	if !s.allowedHost(r.Host) {
		apiError(w, http.StatusForbidden, "invalid_host")
		return
	}
	if r.Method == http.MethodPost && !sameOrigin(r) {
		apiError(w, http.StatusForbidden, "invalid_origin")
		return
	}
	var method string
	var handler http.HandlerFunc
	public := false
	switch r.URL.Path {
	case "/api/v1/info":
		method, handler, public = http.MethodGet, s.handleInfo, true
	case "/api/v1/auth":
		method, handler, public = http.MethodPost, s.handleAuth, true
	case "/api/v1/auth/logout":
		method, handler, public = http.MethodPost, s.handleLogout, true
	case "/api/v1/library":
		method, handler = http.MethodGet, s.handleLibrary
	case "/api/v1/library/refresh":
		method, handler = http.MethodPost, s.handleRefresh
	case "/api/v1/browse":
		method, handler = http.MethodGet, s.handleBrowse
	case "/api/v1/zip":
		method, handler = http.MethodGet, s.handleZip
	case "/api/v1/upload":
		method, handler = http.MethodPost, s.handleUpload
	default:
		switch {
		case strings.HasPrefix(r.URL.Path, "/api/v1/stream/"):
			method, handler, public = http.MethodGet, s.handleStream, true
		case strings.HasPrefix(r.URL.Path, "/api/v1/thumb/"):
			method, handler = http.MethodGet, s.handleThumb
		case r.URL.Path == "/api" || strings.HasPrefix(r.URL.Path, "/api/"):
			apiError(w, http.StatusNotFound, "not_found")
			return
		default:
			method, handler, public = http.MethodGet, s.handleSPA, true
		}
	}
	if r.Method != method && !(method == http.MethodGet && r.Method == http.MethodHead) {
		w.Header().Set("Allow", method)
		apiError(w, http.StatusMethodNotAllowed, "method_not_allowed")
		return
	}
	if !public && !s.authenticated(r) {
		apiError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	handler(w, r)
}

func (s *Server) allowedHost(host string) bool {
	parsed, err := url.Parse("http://" + host)
	if err != nil || parsed.User != nil || parsed.Host != host || parsed.Hostname() == "" || parsed.Path != "" || parsed.RawQuery != "" || parsed.Fragment != "" {
		return false
	}
	name := strings.TrimSuffix(strings.ToLower(parsed.Hostname()), ".")
	if net.ParseIP(name) != nil || name == "localhost" || name == strings.TrimSuffix(strings.ToLower(s.cfg.Hostname), ".") {
		return true
	}
	for _, advertised := range append(append([]string{}, s.info.URLs...), s.info.MDNSURL) {
		u, err := url.Parse(advertised)
		if err == nil && name == strings.TrimSuffix(strings.ToLower(u.Hostname()), ".") {
			return true
		}
	}
	return false
}

func sameOrigin(r *http.Request) bool {
	for _, value := range r.Header.Values("Sec-Fetch-Site") {
		if strings.EqualFold(strings.TrimSpace(value), "cross-site") {
			return false
		}
	}
	for _, header := range []string{"Origin", "Referer"} {
		for _, value := range r.Header.Values(header) {
			u, err := url.Parse(value)
			if err != nil || u.User != nil || (u.Scheme != "http" && u.Scheme != "https") || !strings.EqualFold(u.Host, r.Host) {
				return false
			}
		}
	}
	return true
}

func (s *Server) handleSPA(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(r.URL.Path, "/")
	if name != "" && fs.ValidPath(name) {
		if info, err := fs.Stat(s.assets, name); err == nil && !info.IsDir() {
			http.ServeFileFS(w, r, s.assets, name)
			return
		}
	}
	http.ServeFileFS(w, r, s.assets, "index.html")
}
