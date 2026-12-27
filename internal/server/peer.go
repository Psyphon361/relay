package server

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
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

func (s *Server) tokenPath() string {
	path := filepath.Join(filepath.Dir(s.ConfigPath), "relay.peers.json")
	if strings.EqualFold(filepath.Base(s.ConfigPath), "relay.peers.json") {
		return filepath.Join(filepath.Dir(s.ConfigPath), "relay.peers.tokens.json")
	}
	return path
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
	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	tokens := make(map[string]string)
	if err == nil {
		if err := json.Unmarshal(data, &tokens); err != nil {
			return err
		}
	}
	if tokens == nil {
		tokens = make(map[string]string)
	}
	s.peerTokens, s.peerTokensPath = tokens, path
	return nil
}

func (s *Server) savePeerTokens(tokens map[string]string) error {
	if s.ConfigPath == "" {
		return nil
	}
	cfg := s.configSnapshot()
	if err := s.validateStorage(&cfg); err != nil {
		return err
	}
	path := s.tokenPath()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".relay-peers-*.json")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	if err := json.NewEncoder(tmp).Encode(tokens); err != nil {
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
	return nil
}

func (s *Server) handlePeerPair(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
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
	if strings.TrimSpace(body.PeerID) == "" || body.PeerID == cfg.NodeID || strings.TrimSpace(body.PeerName) == "" {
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
	if err := s.savePeerTokens(next); err != nil {
		apiError(w, http.StatusInternalServerError, "save_failed")
		return
	}
	s.peerTokens = next
	writeJSON(w, http.StatusOK, map[string]string{"nodeId": cfg.NodeID, "nodeName": cfg.NodeName, "token": token})
}

func (s *Server) peerAuthenticated(r *http.Request) bool {
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || len(token) != 64 {
		return false
	}
	s.mutationMu.Lock()
	defer s.mutationMu.Unlock()
	if err := s.loadPeerTokens(); err != nil {
		return false
	}
	got := sha256.Sum256([]byte(token))
	match := 0
	for _, grant := range s.peerTokens {
		want := sha256.Sum256([]byte(grant))
		match |= subtle.ConstantTimeCompare(got[:], want[:])
	}
	return match == 1
}

func (s *Server) handlePeerLibrary(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !s.peerAuthenticated(r) {
		apiError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	snapshot, _ := s.localSnapshot(true)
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
	expiry := time.Now().Add(streamLifetime).Unix()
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

func (s *Server) mergePeers(ctx context.Context, snapshot *library.Snapshot, peers []config.PeerConfig) {
	type result struct {
		snapshot library.Snapshot
		online   bool
	}
	results := make([]result, len(peers))
	var wait sync.WaitGroup
	for i, peer := range peers {
		wait.Add(1)
		go func() {
			defer wait.Done()
			remote := &results[i].snapshot
			if err := federation.FetchPeerLibrary(ctx, s.PeerClient, peer, remote); err == nil && remote.NodeID == peer.ID {
				if strings.TrimSpace(remote.NodeName) != "" {
					peer.Name = remote.NodeName
				}
				results[i].online = pinSnapshot(remote, peer)
			}
		}()
	}
	wait.Wait()
	s.cfgMu.Lock()
	defer s.cfgMu.Unlock()
	for i, peer := range peers {
		result := results[i]
		name := peer.Name
		if result.online && strings.TrimSpace(result.snapshot.NodeName) != "" {
			name = result.snapshot.NodeName
		}
		snapshot.Nodes = append(snapshot.Nodes, library.Node{ID: peer.ID, Name: name, Online: result.online, BaseURL: peer.BaseURL})
		if slices.Contains(s.cfg.Peers, peer) {
			s.peerOnline[peer.ID] = result.online
		}
		if !result.online {
			continue
		}
		snapshot.Movies = append(snapshot.Movies, result.snapshot.Movies...)
		snapshot.Photos = append(snapshot.Photos, result.snapshot.Photos...)
		snapshot.Other = append(snapshot.Other, result.snapshot.Other...)
		snapshot.Shows = append(snapshot.Shows, result.snapshot.Shows...)
		snapshot.PhotoAlbums = append(snapshot.PhotoAlbums, result.snapshot.PhotoAlbums...)
	}
}
