package server

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"relay/internal/config"
	"relay/internal/federation"
	"relay/internal/library"
)

const (
	peerProbeTimeout = 5 * time.Second
	// helloLimit is per address and minute. A recovering viewer needs only a few.
	helloLimit = 30
)

// Peer problems that waiting will not fix. The web interface explains them.
const (
	problemOutdated  = "outdated"
	problemPairAgain = "pair_again"
)

func (s *Server) tokenPath() string {
	path := filepath.Join(filepath.Dir(s.ConfigPath), "relay.peers.json")
	if strings.EqualFold(filepath.Base(s.ConfigPath), "relay.peers.json") {
		return filepath.Join(filepath.Dir(s.ConfigPath), "relay.peers.tokens.json")
	}
	return path
}

// namesPath is a sidecar so that relay.peers.json stays readable by older binaries.
func (s *Server) namesPath() string {
	path := filepath.Join(filepath.Dir(s.ConfigPath), "relay.peers.names.json")
	if strings.EqualFold(filepath.Base(s.ConfigPath), "relay.peers.names.json") {
		return filepath.Join(filepath.Dir(s.ConfigPath), "relay.peers.labels.json")
	}
	return path
}

// certsPath is a sidecar for the same reason. An older binary ignores it.
func (s *Server) certsPath() string {
	path := filepath.Join(filepath.Dir(s.ConfigPath), "relay.peers.certs.json")
	if strings.EqualFold(filepath.Base(s.ConfigPath), "relay.peers.certs.json") {
		return filepath.Join(filepath.Dir(s.ConfigPath), "relay.peers.certificates.json")
	}
	return path
}

func (s *Server) identityPath() string {
	path := filepath.Join(filepath.Dir(s.ConfigPath), "relay.identity.pem")
	if strings.EqualFold(filepath.Base(s.ConfigPath), "relay.identity.pem") {
		return filepath.Join(filepath.Dir(s.ConfigPath), "relay.identity.key.pem")
	}
	return path
}

// LoadIdentity reads or creates the host certificate beside the configuration
// and returns the TLS settings for the listener. Call it before serving.
func (s *Server) LoadIdentity() (*tls.Config, error) {
	if s.ConfigPath == "" {
		return nil, errors.New("host identity needs a configuration path")
	}
	cfg := s.configSnapshot()
	if err := s.validateStorage(&cfg); err != nil {
		return nil, err
	}
	identity, err := federation.LoadOrCreateIdentity(s.identityPath())
	if err != nil {
		return nil, err
	}
	s.identity = identity
	return identity.ServerTLSConfig(), nil
}

// Token storage and pairing mutations are serialized by mutationMu.
func (s *Server) loadPeerTokens() error {
	if s.ConfigPath == "" {
		return nil
	}
	path := s.tokenPath()
	if s.peerTokensPath == path {
		return nil
	}
	cfg := s.configSnapshot()
	if err := s.validateStorage(&cfg); err != nil {
		return err
	}
	tokens, err := readPeerFile(path)
	if err != nil {
		return err
	}
	// Ignoring a damaged file would let a copied token work without its certificate.
	certs, err := readPeerFile(s.certsPath())
	if err != nil {
		return err
	}
	// Names are only labels, so a missing or damaged file never blocks access control.
	names, err := readPeerFile(s.namesPath())
	if err != nil {
		names = make(map[string]string)
	}
	s.peerTokens, s.peerCerts, s.peerNames, s.peerTokensPath = tokens, certs, names, path
	return nil
}

// readPeerFile returns an empty map for a missing file.
func readPeerFile(path string) (map[string]string, error) {
	entries := make(map[string]string)
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return entries, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, &entries); err != nil {
		return nil, err
	}
	if entries == nil {
		entries = make(map[string]string)
	}
	return entries, nil
}

func (s *Server) savePeerTokens(tokens map[string]string) error {
	return s.savePeerFile(s.tokenPath(), tokens)
}

// savePeerCert runs under mutationMu. An empty hash removes the entry.
func (s *Server) savePeerCert(id, hash string) error {
	next := maps.Clone(s.peerCerts)
	if hash == "" {
		delete(next, id)
	} else {
		next[id] = hash
	}
	if err := s.savePeerFile(s.certsPath(), next); err != nil {
		return err
	}
	s.peerCerts = next
	return nil
}

// savePeerName runs under mutationMu. An empty name removes the entry.
// Failures are ignored: the grant itself is already saved or revoked.
func (s *Server) savePeerName(id, name string) {
	next := maps.Clone(s.peerNames)
	if next == nil {
		next = make(map[string]string)
	}
	if name == "" {
		delete(next, id)
	} else {
		next[id] = name
	}
	if s.ConfigPath == "" || s.savePeerFile(s.namesPath(), next) == nil {
		s.peerNames = next
	}
}

func (s *Server) savePeerFile(path string, entries map[string]string) error {
	if s.ConfigPath == "" {
		return nil
	}
	cfg := s.configSnapshot()
	if err := s.validateStorage(&cfg); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".relay-peers-*.json")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	if err := json.NewEncoder(tmp).Encode(entries); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// revokePeerToken runs under mutationMu after loading the token store.
func (s *Server) revokePeerToken(id string) error {
	next := maps.Clone(s.peerTokens)
	delete(next, id)
	if err := s.savePeerTokens(next); err != nil {
		return err
	}
	s.peerTokens = next
	s.savePeerName(id, "")
	// Without its token a leftover certificate grants nothing, and pairing
	// again replaces it.
	_ = s.savePeerCert(id, "")
	return nil
}

// Reject IDs that DELETE /api/v1/admin/peers/{id} could not address.
func removablePeerID(id string) bool {
	switch id {
	case ".", "..", "pair", "pair-code":
		return false
	}
	return strings.TrimSpace(id) != ""
}

// clientCertHash identifies the device at the other end of a TLS connection.
// It is empty for plain HTTP and for clients without a certificate.
func clientCertHash(r *http.Request) string {
	if r.TLS == nil || len(r.TLS.PeerCertificates) == 0 {
		return ""
	}
	return federation.CertHash(r.TLS.PeerCertificates[0].Raw)
}

// handlePeerHello proves to a paired viewer that this host knows its token.
// The answer never reveals whether the ID is paired.
func (s *Server) handlePeerHello(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	viewerCert := clientCertHash(r)
	if viewerCert == "" || s.identity == nil {
		apiError(w, http.StatusUpgradeRequired, "tls_required")
		return
	}
	if !s.allowAttempts("hello "+remoteIP(r.RemoteAddr), helloLimit, time.Now()) {
		apiError(w, http.StatusTooManyRequests, "rate_limited")
		return
	}
	var body federation.HelloRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&body); err != nil {
		apiError(w, http.StatusBadRequest, "invalid_request")
		return
	}
	address, ok := r.Context().Value(http.LocalAddrContextKey).(net.Addr)
	if nonce, err := hex.DecodeString(body.Nonce); err != nil || len(nonce) != 32 || body.PeerID == "" || !ok {
		apiError(w, http.StatusBadRequest, "invalid_request")
		return
	}
	s.mutationMu.Lock()
	err := s.loadPeerTokens()
	token := s.peerTokens[body.PeerID]
	s.mutationMu.Unlock()
	if err != nil {
		apiError(w, http.StatusInternalServerError, "unavailable")
		return
	}
	key, ok := federation.DecodeToken(token)
	if !ok {
		key = s.unknownPeerKey[:]
	}
	writeJSON(w, http.StatusOK, federation.HelloResponse{Address: address.String(), Proof: federation.Proof(key, federation.ProofInput{
		ViewerID: body.PeerID, SharerID: s.configSnapshot().NodeID, Nonce: body.Nonce,
		SharerCert: s.identity.Hash, ViewerCert: viewerCert, Address: address.String(),
	})})
}

func (s *Server) handlePeerPair(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	// Checked before the code is, so an outdated device cannot use it up.
	viewerCert := clientCertHash(r)
	if viewerCert == "" {
		apiError(w, http.StatusUpgradeRequired, "tls_required")
		return
	}
	var body struct {
		Code     string `json:"code"`
		PeerID   string `json:"peerId"`
		PeerName string `json:"peerName"`
	}
	if !decodeAdmin(w, r, &body) {
		return
	}
	s.mutationMu.Lock()
	defer s.mutationMu.Unlock()
	cfg := s.configSnapshot()
	ok, err := s.pairing.VerifyAndConsume(body.Code)
	if err != nil || !ok {
		apiError(w, http.StatusUnauthorized, "invalid_code")
		return
	}
	if !removablePeerID(body.PeerID) || body.PeerID == cfg.NodeID || strings.TrimSpace(body.PeerName) == "" {
		apiError(w, http.StatusBadRequest, "invalid_peer")
		return
	}
	if err := s.loadPeerTokens(); err != nil {
		apiError(w, http.StatusInternalServerError, "save_failed")
		return
	}
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		apiError(w, http.StatusInternalServerError, "pairing_failed")
		return
	}
	token := hex.EncodeToString(raw[:])
	next := make(map[string]string, len(s.peerTokens)+1)
	for id, grant := range s.peerTokens {
		next[id] = grant
	}
	next[body.PeerID] = token
	// The certificate goes first: if the token cannot be saved, the old token
	// stops working instead of the new one working without a certificate.
	if err := s.savePeerCert(body.PeerID, viewerCert); err != nil {
		apiError(w, http.StatusInternalServerError, "save_failed")
		return
	}
	if err := s.savePeerTokens(next); err != nil {
		apiError(w, http.StatusInternalServerError, "save_failed")
		return
	}
	s.peerTokens = next
	name := []rune(strings.TrimSpace(body.PeerName))
	s.savePeerName(body.PeerID, string(name[:min(len(name), 100)]))
	writeJSON(w, http.StatusOK, map[string]string{"nodeId": cfg.NodeID, "nodeName": cfg.NodeName, "token": token})
}

// peerGrant is what a device was recognized by.
type peerGrant struct {
	id, token, cert string
}

// authenticatePeer recognizes a paired device. Its certificate is recorded on
// first use, and from then on the token is worthless without it. Until then an
// older device may still send the token over plain HTTP.
func (s *Server) authenticatePeer(r *http.Request) (peerGrant, bool) {
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || len(token) != 64 {
		return peerGrant{}, false
	}
	s.mutationMu.Lock()
	defer s.mutationMu.Unlock()
	if err := s.loadPeerTokens(); err != nil {
		return peerGrant{}, false
	}
	got := sha256.Sum256([]byte(token))
	var grant peerGrant
	for id, stored := range s.peerTokens {
		want := sha256.Sum256([]byte(stored))
		if subtle.ConstantTimeCompare(got[:], want[:]) == 1 {
			grant = peerGrant{id: id, token: stored, cert: clientCertHash(r)}
		}
	}
	if grant.token == "" {
		return peerGrant{}, false
	}
	recorded := s.peerCerts[grant.id]
	if recorded == "" && r.TLS != nil {
		if grant.cert == "" || s.savePeerCert(grant.id, grant.cert) != nil {
			return peerGrant{}, false
		}
		recorded = grant.cert
	}
	return grant, recorded == grant.cert
}

// grantCurrent reports whether a recognized device is still paired the same way.
func (s *Server) grantCurrent(grant peerGrant) bool {
	s.mutationMu.Lock()
	defer s.mutationMu.Unlock()
	return s.peerTokens[grant.id] == grant.token && s.peerCerts[grant.id] == grant.cert
}

func (s *Server) handlePeerLibrary(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	grant, ok := s.authenticatePeer(r)
	if !ok {
		apiError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	s.rescanIfStale(r.Context())
	snapshot, _ := s.localSnapshot(true)
	// Check again after signing: a device removed meanwhile must not get links
	// made with the rotated secret.
	if !s.grantCurrent(grant) {
		apiError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	writeJSON(w, http.StatusOK, snapshot)
}

// signPath derives scope from the index's own URL, including album cover paths
// and the ZIP query. The scope exactly matches the receiving handler.
func (s *Server) signPath(raw string, expiry int64) string {
	u, err := url.Parse(raw)
	if err != nil || raw == "" {
		return ""
	}
	q := u.Query()
	var op, root, rel string
	if u.Path == "/api/v1/zip" {
		op, root, rel = "zip", q.Get("root"), q.Get("path")
	} else {
		op, rel, _ = strings.Cut(strings.TrimPrefix(u.Path, "/api/v1/"), "/")
		root, rel, _ = strings.Cut(rel, "/")
		if op == "stream" && q.Get("download") == "1" {
			op = "download"
		}
	}
	canonical, ok := visiblePath(rel)
	if !ok {
		return ""
	}
	q.Set("t", s.operationSignature(op, root, canonical, expiry))
	q.Set("exp", strconv.FormatInt(expiry, 10))
	u.RawQuery = q.Encode()
	return u.String()
}

func (s *Server) localSnapshot(peer bool) (library.Snapshot, config.Config) {
	s.cfgMu.RLock()
	cfg := s.cfg
	snapshot := *s.indexer.Snapshot()
	s.cfgMu.RUnlock()
	// Rounded down so links, and the pages showing them, stay the same between
	// refetches. It must never round up: validToken caps the lifetime.
	expiry := time.Now().Truncate(linkRounding).Add(streamLifetime).Unix()
	copyItems := func(items []library.MediaItem) []library.MediaItem {
		result := slices.Clone(items)
		for i := range result {
			item := &result[i]
			item.Subtitles = slices.Clone(item.Subtitles)
			item.ExternalStreamURL = item.StreamURL
			if peer || cfg.PIN != "" {
				item.ExternalStreamURL = s.signPath(item.StreamURL, expiry)
			}
			if peer {
				item.StreamURL = item.ExternalStreamURL
				item.DownloadURL = s.signPath(item.DownloadURL, expiry)
				item.ThumbURL = s.signPath(item.ThumbURL, expiry)
				for j := range item.Subtitles {
					item.Subtitles[j].URL = s.signPath(item.Subtitles[j].URL, expiry)
				}
			}
		}
		return result
	}
	snapshot.Movies = copyItems(snapshot.Movies)
	snapshot.Photos = copyItems(snapshot.Photos)
	snapshot.Other = copyItems(snapshot.Other)
	snapshot.PhotoAlbums = slices.Clone(snapshot.PhotoAlbums)
	snapshot.Shows = slices.Clone(snapshot.Shows)
	for i := range snapshot.Shows {
		show := &snapshot.Shows[i]
		show.Seasons = slices.Clone(show.Seasons)
		for j := range show.Seasons {
			show.Seasons[j].Episodes = copyItems(show.Seasons[j].Episodes)
		}
		if peer {
			show.ThumbURL = s.signPath(show.ThumbURL, expiry)
		}
	}
	if peer {
		for i := range snapshot.PhotoAlbums {
			album := &snapshot.PhotoAlbums[i]
			album.CoverThumbURL = s.signPath(album.CoverThumbURL, expiry)
			album.ZipURL = s.signPath(album.ZipURL, expiry)
		}
	}
	snapshot.Nodes = []library.Node{{ID: cfg.NodeID, Name: cfg.NodeName, Local: true, Online: true}}
	return snapshot, cfg
}

// Reject an entire peer snapshot if any URL escapes the paired origin.
func pinSnapshot(snapshot *library.Snapshot, peer config.PeerConfig) bool {
	pin := func(raw *string) bool {
		pinned, err := federation.PinPeerURL(peer.BaseURL, *raw)
		if err != nil {
			return false
		}
		*raw = pinned
		return true
	}
	pinItems := func(items []library.MediaItem) bool {
		for i := range items {
			item := &items[i]
			item.NodeID, item.NodeName = peer.ID, peer.Name
			if !pin(&item.StreamURL) || !pin(&item.DownloadURL) || !pin(&item.ThumbURL) || !pin(&item.ExternalStreamURL) {
				return false
			}
			for j := range item.Subtitles {
				if !pin(&item.Subtitles[j].URL) {
					return false
				}
			}
		}
		return true
	}
	if !pinItems(snapshot.Movies) || !pinItems(snapshot.Photos) || !pinItems(snapshot.Other) {
		return false
	}
	for i := range snapshot.Shows {
		show := &snapshot.Shows[i]
		show.NodeID, show.NodeName = peer.ID, peer.Name
		if !pin(&show.ThumbURL) {
			return false
		}
		for j := range show.Seasons {
			if !pinItems(show.Seasons[j].Episodes) {
				return false
			}
		}
	}
	for i := range snapshot.PhotoAlbums {
		album := &snapshot.PhotoAlbums[i]
		album.NodeID, album.NodeName = peer.ID, peer.Name
		if !pin(&album.CoverThumbURL) || !pin(&album.ZipURL) {
			return false
		}
	}
	return true
}

// samePeer ignores the remembered certificate, so that remembering it does not
// invalidate work in progress.
func samePeer(a, b config.PeerConfig) bool {
	return a.ID == b.ID && a.Token == b.Token && a.BaseURL == b.BaseURL
}

func containsPeer(peers []config.PeerConfig, peer config.PeerConfig) bool {
	return slices.ContainsFunc(peers, func(p config.PeerConfig) bool { return samePeer(p, peer) })
}

// rememberPeerCert verifies a peer paired before certificates existed and saves
// its certificate. The token is not sent until this has succeeded.
func (s *Server) rememberPeerCert(ctx context.Context, peer config.PeerConfig) (config.PeerConfig, error) {
	verified, err := federation.VerifyPeer(ctx, s.PeerClient, s.identity, peer, s.configSnapshot().NodeID)
	if err != nil {
		return peer, err
	}
	s.mutationMu.Lock()
	defer s.mutationMu.Unlock()
	next := cloneConfig(s.configSnapshot())
	i := slices.IndexFunc(next.Peers, func(p config.PeerConfig) bool { return samePeer(p, peer) })
	if i < 0 {
		return peer, errors.New("peer changed during verification")
	}
	// Another request may have finished first.
	if saved := next.Peers[i].CertHash; saved != "" && saved != verified.CertHash {
		return peer, federation.ErrCertificateChanged
	} else if saved == "" {
		next.Peers[i].CertHash = verified.CertHash
		if err := s.commitConfig(next, false, false); err != nil {
			return peer, err
		}
	}
	return next.Peers[i], nil
}

// fetchPeer returns a peer's snapshot only if it is safe to merge.
func (s *Server) fetchPeer(ctx context.Context, peer config.PeerConfig) (library.Snapshot, error) {
	if peer.CertHash == "" {
		var err error
		if peer, err = s.rememberPeerCert(ctx, peer); err != nil {
			return library.Snapshot{}, err
		}
	}
	var remote library.Snapshot
	if err := federation.FetchPeerLibrary(ctx, s.PeerClient, s.identity, peer, &remote); err != nil {
		return library.Snapshot{}, err
	}
	if remote.NodeID != peer.ID {
		return library.Snapshot{}, errors.New("unexpected peer identity")
	}
	if strings.TrimSpace(remote.NodeName) != "" {
		peer.Name = remote.NodeName
	}
	if !pinSnapshot(&remote, peer) {
		return library.Snapshot{}, errors.New("invalid peer snapshot")
	}
	return remote, nil
}

// setPeerProblem runs with cfgMu held. A nil err clears the problem.
func (s *Server) setPeerProblem(peer config.PeerConfig, err error) {
	problem := ""
	switch {
	case errors.Is(err, federation.ErrPeerOutdated) && peer.CertHash == "":
		// A peer that has been verified is not outdated; something else has
		// taken over its address.
		problem = problemOutdated
	case errors.Is(err, federation.ErrCertificateChanged), errors.Is(err, federation.ErrPeerRefused):
		problem = problemPairAgain
	}
	if problem == "" {
		delete(s.peerProblem, peer.ID)
	} else {
		s.peerProblem[peer.ID] = problem
	}
}

// probePeer runs with cfgMu held. It checks an offline peer without delaying
// any request. Only success changes the online state.
func (s *Server) probePeer(peer config.PeerConfig) {
	if s.peerProbing[peer.ID] {
		return
	}
	started := s.goBackground(func(ctx context.Context) {
		ctx, cancel := context.WithTimeout(ctx, peerProbeTimeout)
		defer cancel()
		_, err := s.fetchPeer(ctx, peer)
		s.cfgMu.Lock()
		defer s.cfgMu.Unlock()
		delete(s.peerProbing, peer.ID)
		if !containsPeer(s.cfg.Peers, peer) {
			return
		}
		if err == nil {
			s.peerOnline[peer.ID] = true
		}
		s.setPeerProblem(peer, err)
	})
	if started {
		s.peerProbing[peer.ID] = true
	}
}

// forgetOfflinePeers makes the next library request wait for every peer again.
func (s *Server) forgetOfflinePeers() {
	s.cfgMu.Lock()
	defer s.cfgMu.Unlock()
	maps.DeleteFunc(s.peerOnline, func(_ string, online bool) bool { return !online })
}

var errPeerSkipped = errors.New("peer is known to be offline")

func (s *Server) mergePeers(ctx context.Context, snapshot *library.Snapshot, peers []config.PeerConfig) {
	type result struct {
		snapshot library.Snapshot
		err      error
		skipped  bool
	}
	results := make([]result, len(peers))
	s.cfgMu.Lock()
	for i, peer := range peers {
		if online, known := s.peerOnline[peer.ID]; known && !online {
			results[i].skipped, results[i].err = true, errPeerSkipped
			s.probePeer(peer)
		}
	}
	s.cfgMu.Unlock()
	var wait sync.WaitGroup
	for i, peer := range peers {
		if results[i].skipped {
			continue
		}
		wait.Add(1)
		go func() {
			defer wait.Done()
			results[i].snapshot, results[i].err = s.fetchPeer(ctx, peer)
		}()
	}
	wait.Wait()
	s.cfgMu.Lock()
	defer s.cfgMu.Unlock()
	for i, peer := range peers {
		result := results[i]
		online := result.err == nil
		name := peer.Name
		if online && strings.TrimSpace(result.snapshot.NodeName) != "" {
			name = result.snapshot.NodeName
		}
		snapshot.Nodes = append(snapshot.Nodes, library.Node{ID: peer.ID, Name: name, Online: online, BaseURL: peer.BaseURL})
		// A skipped peer is the probe's to update, and an abandoned request
		// says nothing about whether the peer is reachable.
		if !result.skipped && (online || ctx.Err() == nil) && containsPeer(s.cfg.Peers, peer) {
			s.peerOnline[peer.ID] = online
			s.setPeerProblem(peer, result.err)
		}
		if !online {
			continue
		}
		snapshot.Movies = append(snapshot.Movies, result.snapshot.Movies...)
		snapshot.Photos = append(snapshot.Photos, result.snapshot.Photos...)
		snapshot.Other = append(snapshot.Other, result.snapshot.Other...)
		snapshot.Shows = append(snapshot.Shows, result.snapshot.Shows...)
		snapshot.PhotoAlbums = append(snapshot.PhotoAlbums, result.snapshot.PhotoAlbums...)
	}
}
