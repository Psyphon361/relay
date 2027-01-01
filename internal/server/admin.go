package server

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"relay/internal/config"
	"relay/internal/federation"
)

type publicPeer struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	BaseURL    string `json:"baseUrl"`
	Online     bool   `json:"online"`
	SeesTheirs bool   `json:"seesTheirFiles"`
	CanSeeOurs bool   `json:"canSeeYourFiles"`
	Problem    string `json:"problem,omitempty"`
}

// pairedPeers lists both directions: configured peers, then devices that only
// hold a grant. It runs under mutationMu and never exposes tokens.
func (s *Server) pairedPeers(cfg config.Config) []publicPeer {
	// If the grants cannot be read, authenticatePeer rejects them all too.
	var grants, names map[string]string
	if s.loadPeerTokens() == nil {
		grants, names = s.peerTokens, s.peerNames
	}
	s.cfgMu.RLock()
	defer s.cfgMu.RUnlock()
	peers := make([]publicPeer, 0, len(cfg.Peers))
	listed := make(map[string]bool, len(cfg.Peers))
	for _, peer := range cfg.Peers {
		_, inbound := grants[peer.ID]
		listed[peer.ID] = true
		peers = append(peers, publicPeer{peer.ID, peer.Name, peer.BaseURL, s.peerOnline[peer.ID], true, inbound, s.peerProblem[peer.ID]})
	}
	for _, id := range slices.Sorted(maps.Keys(grants)) {
		if listed[id] {
			continue
		}
		name := names[id]
		if name == "" {
			name = "Unknown device"
		}
		peers = append(peers, publicPeer{ID: id, Name: name, CanSeeOurs: true})
	}
	return peers
}

func (s *Server) writeAdminConfig(w http.ResponseWriter, status int) {
	s.mutationMu.Lock()
	defer s.mutationMu.Unlock()
	s.writeAdminConfigLocked(w, status)
}

// writeAdminConfigLocked is for handlers that already hold mutationMu.
func (s *Server) writeAdminConfigLocked(w http.ResponseWriter, status int) {
	cfg := s.configSnapshot()
	writeJSON(w, status, map[string]any{
		"nodeId": cfg.NodeID, "nodeName": cfg.NodeName, "hostname": cfg.Hostname,
		"port": cfg.Port, "readOnly": cfg.ReadOnly, "hasPin": cfg.PIN != "",
		"uploadRootId": cfg.UploadRootID, "uploadParallel": cfg.UploadParallel, "roots": cfg.Roots, "peers": s.pairedPeers(cfg),
	})
}

func decodeAdmin(w http.ResponseWriter, r *http.Request, dest any) bool {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(dest); err != nil {
		apiError(w, http.StatusBadRequest, "invalid_request")
		return false
	}
	return true
}

func (s *Server) handleAdmin(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	var method string
	var handler http.HandlerFunc
	switch r.URL.Path {
	case "/api/v1/admin/config":
		method = http.MethodGet
		handler = func(w http.ResponseWriter, r *http.Request) { s.writeAdminConfig(w, http.StatusOK) }
	case "/api/v1/admin/fs":
		method, handler = http.MethodGet, s.handleHostFS
	case "/api/v1/admin/roots":
		method, handler = http.MethodPost, s.handleAddRoot
	case "/api/v1/admin/settings":
		method, handler = http.MethodPost, s.handleSettings
	case "/api/v1/admin/shutdown":
		method, handler = http.MethodPost, s.handleShutdown
	case "/api/v1/admin/peers":
		method = http.MethodGet
		handler = func(w http.ResponseWriter, r *http.Request) { s.writePeers(w, r, http.StatusOK) }
	case "/api/v1/admin/peers/pair-code":
		method, handler = http.MethodPost, s.handlePairCode
	case "/api/v1/admin/peers/pair":
		method, handler = http.MethodPost, s.handlePairPeer
	case "/api/v1/admin/peers/address":
		method, handler = http.MethodPost, s.handlePeerAddress
		// Nothing stops a device from using "address" as its ID.
		if r.Method == http.MethodDelete {
			method, handler = http.MethodDelete, s.handleDeletePeer
		}
	default:
		switch {
		case strings.HasPrefix(r.URL.Path, "/api/v1/admin/roots/"):
			method, handler = http.MethodDelete, s.handleDeleteRoot
		case strings.HasPrefix(r.URL.Path, "/api/v1/admin/peers/"):
			method, handler = http.MethodDelete, s.handleDeletePeer
		default:
			apiError(w, http.StatusNotFound, "not_found")
			return
		}
	}
	if r.Method != method && !(method == http.MethodGet && r.Method == http.MethodHead) {
		w.Header().Set("Allow", method)
		apiError(w, http.StatusMethodNotAllowed, "method_not_allowed")
		return
	}
	handler(w, r)
}

func (s *Server) handleShutdown(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	if flusher, ok := w.(http.Flusher); ok {
		flusher.Flush()
	}
	if s.OnShutdown != nil {
		time.AfterFunc(100*time.Millisecond, s.OnShutdown)
	}
}

func (s *Server) validateStorage(cfg *config.Config) error {
	if err := config.ValidateStorage(s.ConfigPath, cfg); err != nil {
		return err
	}
	if s.ConfigPath != "" {
		for _, path := range []string{s.tokenPath(), s.namesPath(), s.identityPath(), s.uploadLogPath()} {
			if err := config.ValidateStorage(path, cfg); err != nil {
				return err
			}
		}
	}
	return nil
}

// commitConfig runs under mutationMu. Publish after persistence succeeds.
func (s *Server) commitConfig(next config.Config, rootsChanged, resetPIN bool) error {
	old := s.configSnapshot()
	if err := s.validateStorage(&next); err != nil {
		return err
	}
	s.cfgMu.Lock()
	defer s.cfgMu.Unlock()
	if rootsChanged {
		if err := s.roots.Reload(&next); err != nil {
			return err
		}
	}
	if s.ConfigPath != "" {
		if err := config.Save(s.ConfigPath, &next); err != nil {
			if rootsChanged {
				return errors.Join(err, s.roots.Reload(&old))
			}
			return err
		}
	}
	if resetPIN || old.PIN != next.PIN {
		rand.Read(s.secret[:])
		s.authMu.Lock()
		clear(s.sessions)
		clear(s.attempts)
		s.authMu.Unlock()
	}
	s.cfg = cloneConfig(next)
	if rootsChanged || old.NodeName != next.NodeName || old.PIN != next.PIN {
		s.indexer.SetConfig(&next)
		s.refreshAsync()
	}
	return nil
}

func (s *Server) handleHostFS(w http.ResponseWriter, r *http.Request) {
	listing, err := config.ListHostDirs(r.URL.Query().Get("path"))
	if err != nil {
		apiError(w, http.StatusBadRequest, "invalid_path")
		return
	}
	writeJSON(w, http.StatusOK, listing)
}

func (s *Server) handleAddRoot(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Path string `json:"path"`
		Name string `json:"name"`
	}
	if !decodeAdmin(w, r, &body) {
		return
	}
	if strings.TrimSpace(body.Path) == "" {
		apiError(w, http.StatusBadRequest, "invalid_path")
		return
	}
	absolute, err := filepath.Abs(body.Path)
	if err == nil {
		absolute, err = filepath.EvalSymlinks(absolute)
	}
	if err != nil {
		apiError(w, http.StatusBadRequest, "invalid_path")
		return
	}
	info, err := os.Stat(absolute)
	if err != nil || !info.IsDir() {
		apiError(w, http.StatusBadRequest, "invalid_path")
		return
	}
	s.mutationMu.Lock()
	defer s.mutationMu.Unlock()
	next := cloneConfig(s.configSnapshot())
	for _, root := range next.Roots {
		if existing, err := os.Stat(root.Path); err == nil && os.SameFile(info, existing) {
			apiError(w, http.StatusBadRequest, "duplicate_root")
			return
		}
	}
	name := strings.TrimSpace(body.Name)
	if name == "" {
		name = filepath.Base(absolute)
	}
	next.Roots = append(next.Roots, config.RootConfig{ID: randomToken(), Name: name, Path: absolute})
	if err := s.validateStorage(&next); err != nil {
		apiError(w, http.StatusBadRequest, "invalid_root")
		return
	}
	if err := s.commitConfig(next, true, false); err != nil {
		apiError(w, http.StatusInternalServerError, "save_failed")
		return
	}
	s.writeAdminConfigLocked(w, http.StatusCreated)
}

func (s *Server) handleDeleteRoot(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimPrefix(r.URL.Path, "/api/v1/admin/roots/")
	s.mutationMu.Lock()
	defer s.mutationMu.Unlock()
	next := cloneConfig(s.configSnapshot())
	pos := slices.IndexFunc(next.Roots, func(root config.RootConfig) bool { return root.ID == id })
	if pos < 0 {
		apiError(w, http.StatusNotFound, "not_found")
		return
	}
	next.Roots = slices.Delete(next.Roots, pos, pos+1)
	if next.UploadRootID == id {
		next.UploadRootID = ""
	}
	if err := s.commitConfig(next, true, false); err != nil {
		apiError(w, http.StatusInternalServerError, "save_failed")
		return
	}
	s.writeAdminConfigLocked(w, http.StatusOK)
}

func (s *Server) handleSettings(w http.ResponseWriter, r *http.Request) {
	var body struct {
		NodeName       *string `json:"nodeName"`
		ReadOnly       *bool   `json:"readOnly"`
		UploadRootID   *string `json:"uploadRootId"`
		UploadParallel *int    `json:"uploadParallel"`
		PIN            *string `json:"pin"`
		ClearPIN       bool    `json:"clearPin"`
	}
	if !decodeAdmin(w, r, &body) {
		return
	}
	s.mutationMu.Lock()
	defer s.mutationMu.Unlock()
	next := cloneConfig(s.configSnapshot())
	if body.NodeName != nil {
		next.NodeName = strings.TrimSpace(*body.NodeName)
		if next.NodeName == "" {
			apiError(w, http.StatusBadRequest, "invalid_node_name")
			return
		}
	}
	if body.ReadOnly != nil {
		wasReadOnly := next.ReadOnly
		next.ReadOnly = *body.ReadOnly
		// Same rule as startup: a host that had no upload folder while read-only
		// uses the first shared root once uploads are switched on.
		if wasReadOnly && !next.ReadOnly && body.UploadRootID == nil && next.UploadRootID == "" && len(next.Roots) > 0 {
			next.UploadRootID = next.Roots[0].ID
		}
	}
	if body.UploadRootID != nil {
		next.UploadRootID = *body.UploadRootID
		if next.UploadRootID != "" && !slices.ContainsFunc(next.Roots, func(root config.RootConfig) bool { return root.ID == next.UploadRootID }) {
			apiError(w, http.StatusBadRequest, "invalid_upload_root")
			return
		}
	}
	if body.UploadParallel != nil {
		next.UploadParallel = *body.UploadParallel
		if next.UploadParallel < 1 || next.UploadParallel > config.MaxUploadParallel {
			apiError(w, http.StatusBadRequest, "invalid_upload_parallel")
			return
		}
	}
	if body.ClearPIN {
		next.PIN = ""
	} else if body.PIN != nil {
		next.PIN = *body.PIN
		if len(next.PIN) < 4 || strings.ContainsFunc(next.PIN, func(r rune) bool { return r < '0' || r > '9' }) {
			apiError(w, http.StatusBadRequest, "invalid_pin")
			return
		}
	}
	if err := s.commitConfig(next, false, body.PIN != nil || body.ClearPIN); err != nil {
		apiError(w, http.StatusInternalServerError, "save_failed")
		return
	}
	s.writeAdminConfigLocked(w, http.StatusOK)
}

func (s *Server) writePeers(w http.ResponseWriter, r *http.Request, status int) {
	cfg := s.configSnapshot()
	discovered := federation.DiscoverPeers(r.Context(), cfg.NodeID, 750*time.Millisecond)
	discovered = slices.DeleteFunc(discovered, func(peer federation.DiscoveredPeer) bool {
		return slices.ContainsFunc(cfg.Peers, func(p config.PeerConfig) bool { return p.ID == peer.ID })
	})
	s.mutationMu.Lock()
	paired := s.pairedPeers(s.configSnapshot())
	s.mutationMu.Unlock()
	writeJSON(w, status, map[string]any{"paired": paired, "discovered": discovered})
}

func (s *Server) handlePairCode(w http.ResponseWriter, r *http.Request) {
	if s.identity == nil {
		apiError(w, http.StatusInternalServerError, "pairing_failed")
		return
	}
	secret, expiry, err := s.pairing.GenerateCode()
	if err != nil {
		apiError(w, http.StatusInternalServerError, "pairing_failed")
		return
	}
	code := secret + federation.PairingCheck(secret, s.identity.Hash)
	writeJSON(w, http.StatusOK, map[string]any{"code": code, "expiresAt": expiry.UTC()})
}

func (s *Server) handlePairPeer(w http.ResponseWriter, r *http.Request) {
	var body struct {
		BaseURL string `json:"baseUrl"`
		Code    string `json:"code"`
	}
	if !decodeAdmin(w, r, &body) {
		return
	}
	cfg := s.configSnapshot()
	peer, err := federation.PairWithPeer(r.Context(), s.PeerClient, s.identity, body.BaseURL, body.Code, cfg.NodeID, cfg.NodeName)
	if err != nil {
		code := "pairing_failed"
		switch {
		case errors.Is(err, federation.ErrPeerOutdated):
			code = "peer_outdated"
		case errors.Is(err, federation.ErrCodeMismatch):
			code = "code_mismatch"
		case errors.Is(err, federation.ErrPeerRefused):
			code = "invalid_code"
		}
		apiError(w, http.StatusBadRequest, code)
		return
	}
	s.mutationMu.Lock()
	next := cloneConfig(s.configSnapshot())
	next.Peers = slices.DeleteFunc(next.Peers, func(p config.PeerConfig) bool { return p.ID == peer.ID })
	next.Peers = append(next.Peers, peer)
	err = s.commitConfig(next, false, false)
	if err == nil {
		s.cfgMu.Lock()
		s.peerOnline[peer.ID] = true
		s.setPeerProblem(peer, nil)
		delete(s.recovery, peer.ID)
		s.cfgMu.Unlock()
	}
	s.mutationMu.Unlock()
	if err != nil {
		apiError(w, http.StatusInternalServerError, "save_failed")
		return
	}
	s.writePeers(w, r, http.StatusCreated)
}

// handlePeerAddress moves a paired device to an address typed by the user. The
// device must prove itself there, so no pairing code is needed.
func (s *Server) handlePeerAddress(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ID      string `json:"id"`
		BaseURL string `json:"baseUrl"`
	}
	if !decodeAdmin(w, r, &body) {
		return
	}
	baseURL, err := federation.NormalizePeerAddress(body.BaseURL)
	if err != nil {
		apiError(w, http.StatusBadRequest, "invalid_address")
		return
	}
	peers := s.configSnapshot().Peers
	pos := slices.IndexFunc(peers, func(peer config.PeerConfig) bool { return peer.ID == body.ID })
	if pos < 0 {
		apiError(w, http.StatusNotFound, "not_found")
		return
	}
	moved, err := s.confirmPeer(r.Context(), peers[pos], baseURL, false)
	if err != nil {
		code := "address_failed"
		switch {
		case errors.Is(err, federation.ErrPeerOutdated):
			code = "peer_outdated"
		case errors.Is(err, federation.ErrCertificateChanged), errors.Is(err, federation.ErrPeerRefused):
			code = "wrong_device"
		}
		apiError(w, http.StatusBadRequest, code)
		return
	}
	s.peerFound(moved)
	s.writePeers(w, r, http.StatusOK)
}

func (s *Server) handleDeletePeer(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimPrefix(r.URL.Path, "/api/v1/admin/peers/")
	s.mutationMu.Lock()
	next := cloneConfig(s.configSnapshot())
	pos := slices.IndexFunc(next.Peers, func(peer config.PeerConfig) bool { return peer.ID == id })
	if err := s.loadPeerTokens(); err != nil {
		s.mutationMu.Unlock()
		apiError(w, http.StatusInternalServerError, "save_failed")
		return
	}
	_, inbound := s.peerTokens[id]
	if pos < 0 && !inbound {
		s.mutationMu.Unlock()
		apiError(w, http.StatusNotFound, "not_found")
		return
	}
	if inbound {
		if err := s.revokePeerToken(id); err != nil {
			s.mutationMu.Unlock()
			apiError(w, http.StatusInternalServerError, "save_failed")
			return
		}
		// Signed media links the removed device holds must stop working now.
		s.cfgMu.Lock()
		rand.Read(s.secret[:])
		s.cfgMu.Unlock()
	}
	if pos >= 0 {
		next.Peers = slices.Delete(next.Peers, pos, pos+1)
		if err := s.commitConfig(next, false, false); err != nil {
			s.mutationMu.Unlock()
			apiError(w, http.StatusInternalServerError, "save_failed")
			return
		}
		s.cfgMu.Lock()
		delete(s.peerOnline, id)
		delete(s.peerProblem, id)
		delete(s.recovery, id)
		s.cfgMu.Unlock()
	}
	s.mutationMu.Unlock()
	s.writePeers(w, r, http.StatusOK)
}
