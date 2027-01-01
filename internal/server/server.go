package server

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"relay/internal/config"
	"relay/internal/federation"
	"relay/internal/library"
	"relay/internal/network"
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

// maxUploads leaves room for others while one device uses the most it may.
const maxUploads = config.MaxUploadParallel + 3

const DefaultMaxUploadBytes int64 = 20 * 1024 * 1024 * 1024

type Server struct {
	cfg        config.Config
	cfgMu      sync.RWMutex
	mutationMu sync.Mutex
	// ConfigPath, PeerClient, OnShutdown, SettingsPort and Discover may be set before serving requests.
	ConfigPath   string
	PeerClient   *http.Client
	OnShutdown   func()
	SettingsPort int // where SettingsHandler is served
	// Discover finds Relays on the network. Peers are not recovered without it.
	Discover       func(ctx context.Context) []network.Announcement
	identity       *federation.Identity // set by LoadIdentity before serving
	pairing        federation.PairingManager
	peerTokens     map[string]string
	peerTokensPath string
	peerNames      map[string]string
	peerCerts      map[string]string // certificate hash each granted device must use
	peerOnline     map[string]bool
	peerProbing    map[string]bool
	peerProblem    map[string]string
	peerRecovering map[string]bool
	recovery       map[string]recoveryBackoff
	unknownPeerKey [32]byte // keys fake proofs, so callers cannot test for paired IDs
	background     context.Context
	stopBackground context.CancelFunc
	backgroundMu   sync.Mutex // guards closed and probes.Add; held on its own
	closed         bool
	probes         sync.WaitGroup
	roots          *config.RootManager
	indexer        *library.Indexer
	infoMu         sync.RWMutex // guards info; held on its own
	info           InfoProvider
	thumbs         ThumbProvider
	zips           ZipStreamer
	assets         fs.FS
	secret         [32]byte
	authMu         sync.Mutex
	sessions       map[string]time.Time
	attempts       map[string][]time.Time
	uploads        chan struct{}
	uploadIdle     time.Duration // set before serving
	uploadDirs     sync.Mutex    // held while upload folders are made or removed
	uploadLog      uploadLog
	uploadFailures uploadFailures
	refreshMu      sync.Mutex
	refreshCurrent *refreshRun
	refreshPending bool
	// refreshStale and lastScanAt are guarded by refreshMu.
	refreshStale bool
	lastScanAt   time.Time
	// rescanAfter is the index age at which a library request rescans, and
	// rescanWait how long it waits for that scan. Set before serving.
	rescanAfter time.Duration
	rescanWait  time.Duration
	// MaxUploadBytes is the maximum multipart request size. Set before serving.
	MaxUploadBytes int64
}

type refreshRun struct {
	started  time.Time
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
	s := &Server{cfg: cloneConfig(*cfg), roots: roots, indexer: indexer, info: info, thumbs: thumbs, zips: zips,
		assets: assets, sessions: make(map[string]time.Time), attempts: make(map[string][]time.Time),
		uploads: make(chan struct{}, maxUploads), uploadIdle: time.Minute, MaxUploadBytes: DefaultMaxUploadBytes,
		rescanAfter: 10 * time.Second, rescanWait: time.Second,
		PeerClient: federation.NewPeerHTTPClient(2500*time.Millisecond, false),
		peerTokens: make(map[string]string), peerNames: make(map[string]string), peerCerts: make(map[string]string),
		peerOnline: make(map[string]bool), peerProbing: make(map[string]bool), peerProblem: make(map[string]string),
		peerRecovering: make(map[string]bool), recovery: make(map[string]recoveryBackoff)}
	s.background, s.stopBackground = context.WithCancel(context.Background())
	rand.Read(s.secret[:])
	rand.Read(s.unknownPeerKey[:])
	return s
}

// SetInfo replaces the advertised addresses after the network changes.
func (s *Server) SetInfo(info InfoProvider) {
	info.URLs = append([]string{}, info.URLs...)
	s.infoMu.Lock()
	defer s.infoMu.Unlock()
	s.info = info
}

func (s *Server) infoSnapshot() InfoProvider {
	s.infoMu.RLock()
	defer s.infoMu.RUnlock()
	return s.info
}

// goBackground runs work that outlives a request, unless the server is closed.
func (s *Server) goBackground(work func(ctx context.Context)) bool {
	s.backgroundMu.Lock()
	defer s.backgroundMu.Unlock()
	if s.closed {
		return false
	}
	s.probes.Go(func() { work(s.background) })
	return true
}

// Close cancels background peer work and waits for it to finish.
func (s *Server) Close() {
	s.backgroundMu.Lock()
	s.closed = true
	s.backgroundMu.Unlock()
	s.stopBackground()
	s.probes.Wait()
}

func cloneConfig(cfg config.Config) config.Config {
	cfg.Roots = append([]config.RootConfig{}, cfg.Roots...)
	cfg.Peers = append([]config.PeerConfig{}, cfg.Peers...)
	return cfg
}

func (s *Server) configSnapshot() config.Config {
	s.cfgMu.RLock()
	defer s.cfgMu.RUnlock()
	return s.cfg
}

// sharedPort marks requests that arrived on the port open to the network.
type sharedPort struct{}

func onSharedPort(r *http.Request) bool { return r.Context().Value(sharedPort{}) != nil }

// Handler serves both protocols on the shared port. TLS exists only for paired
// devices; browsers and media links use plain HTTP. Settings is served only by
// SettingsHandler, on its own port.
func (s *Server) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.TLS != nil && !strings.HasPrefix(r.URL.Path, "/api/v1/peer/") {
			apiError(w, http.StatusNotFound, "not_found")
			return
		}
		s.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), sharedPort{}, true)))
	})
}

// SettingsHandler serves Settings and nothing else from the API. Its listener
// must accept connections from this computer only.
func (s *Server) SettingsHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Another website must not show Settings inside itself and steer clicks to it.
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Content-Security-Policy", "frame-ancestors 'none'")
		switch path := r.URL.Path; {
		case !strings.HasPrefix(path, "/api/"), strings.HasPrefix(path, "/api/v1/admin/"),
			path == "/api/v1/info", path == "/api/v1/auth", path == "/api/v1/auth/logout":
			s.ServeHTTP(w, r)
		default:
			apiError(w, http.StatusNotFound, "not_found")
		}
	})
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func apiError(w http.ResponseWriter, status int, code string) {
	writeJSON(w, status, map[string]string{"error": code})
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	admin := strings.HasPrefix(r.URL.Path, "/api/v1/admin/") || r.URL.Path == "/api/v1/admin"
	if admin && (onSharedPort(r) || !isLoopbackRequest(r)) {
		apiError(w, http.StatusForbidden, "forbidden")
		return
	}
	if s.configSnapshot().PIN != "" && strings.HasPrefix(r.URL.Path, "/api/v1/thumb/") {
		w.Header().Set("Cache-Control", "private, no-store")
	}
	if !s.allowedHost(r.Host) {
		apiError(w, http.StatusForbidden, "invalid_host")
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead && !sameOrigin(r) {
		apiError(w, http.StatusForbidden, "invalid_origin")
		return
	}
	if admin {
		s.handleAdmin(w, r)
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
		method, handler, public = http.MethodGet, s.handleZip, true
	case "/api/v1/peer/hello":
		method, handler, public = http.MethodPost, s.handlePeerHello, true
	case "/api/v1/peer/pair":
		method, handler, public = http.MethodPost, s.handlePeerPair, true
	case "/api/v1/peer/library":
		method, handler, public = http.MethodGet, s.handlePeerLibrary, true
	case "/api/v1/upload":
		method, handler = http.MethodPost, s.handleUpload
	case "/api/v1/upload/result":
		method, handler = http.MethodGet, s.handleUploadResult
	case "/api/v1/upload/check":
		method, handler = http.MethodPost, s.handleUploadCheck
	default:
		switch {
		case strings.HasPrefix(r.URL.Path, "/api/v1/stream/"):
			method, handler, public = http.MethodGet, s.handleStream, true
		case strings.HasPrefix(r.URL.Path, "/api/v1/thumb/"):
			method, handler, public = http.MethodGet, s.handleThumb, true
		case strings.HasPrefix(r.URL.Path, "/api/v1/subtitles/"):
			method, handler, public = http.MethodGet, s.handleSubtitles, true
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
	if net.ParseIP(name) != nil || name == "localhost" || name == strings.TrimSuffix(strings.ToLower(s.configSnapshot().Hostname), ".") {
		return true
	}
	info := s.infoSnapshot()
	for _, advertised := range append(append([]string{}, info.URLs...), info.MDNSURL) {
		u, err := url.Parse(advertised)
		if err == nil && name == strings.TrimSuffix(strings.ToLower(u.Hostname()), ".") {
			return true
		}
	}
	return false
}

func isLoopbackRequest(r *http.Request) bool {
	addr, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil || !addr.Addr().Unmap().IsLoopback() {
		return false
	}
	u, err := url.Parse("http://" + r.Host)
	if err != nil || u.Host != r.Host || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || strings.HasSuffix(r.Host, ":") {
		return false
	}
	switch strings.ToLower(u.Hostname()) {
	case "localhost", "127.0.0.1":
		return !strings.HasPrefix(r.Host, "[")
	case "::1":
		return strings.HasPrefix(r.Host, "[::1]")
	}
	return false
}

func sameOrigin(r *http.Request) bool {
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	for _, value := range r.Header.Values("Sec-Fetch-Site") {
		if site := strings.ToLower(strings.TrimSpace(value)); site != "same-origin" && site != "none" {
			return false
		}
	}
	for _, header := range []string{"Origin", "Referer"} {
		for _, value := range r.Header.Values(header) {
			u, err := url.Parse(value)
			if err != nil || u.User != nil || u.Scheme != scheme || !strings.EqualFold(u.Host, r.Host) {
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
