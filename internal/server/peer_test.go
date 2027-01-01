package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"relay/internal/config"
	"relay/internal/library"
)

func addConfigPeer(t *testing.T, s *Server, peer config.PeerConfig) {
	t.Helper()
	s.mutationMu.Lock()
	defer s.mutationMu.Unlock()
	next := cloneConfig(s.configSnapshot())
	next.Peers = append(next.Peers, peer)
	if err := s.commitConfig(next, false, false); err != nil {
		t.Fatal(err)
	}
}

// grantPeer pairs a device whose certificate is "cert " followed by its ID.
func grantPeer(t *testing.T, s *Server, id, name string) (int, string) {
	t.Helper()
	code := decodeResponse[struct{ Code string }](t, loopbackRequest(s, "POST", "/api/v1/admin/peers/pair-code", nil), 200)
	body, err := json.Marshal(map[string]string{"code": code.Code[:6], "peerId": id, "peerName": name})
	if err != nil {
		t.Fatal(err)
	}
	w := tlsRequest(s, "POST", "/api/v1/peer/pair", "", "cert "+id, bytes.NewReader(body))
	var grant struct{ Token string }
	_ = json.Unmarshal(w.Body.Bytes(), &grant)
	return w.Code, grant.Token
}

func TestAdminListsBothPeerDirections(t *testing.T) {
	s, _ := newConfiguredTestServer(t, "node", "1234")
	outbound := strings.Repeat("a", 64)
	for _, id := range []string{"mine", "both"} {
		addConfigPeer(t, s, config.PeerConfig{ID: id, Name: "Config " + id, BaseURL: "http://192.168.1.50:8080", Token: outbound})
	}
	tokens := []string{outbound}
	for _, id := range []string{"both", "phone"} {
		status, token := grantPeer(t, s, id, "  Paired "+id+"  ")
		if status != 200 {
			t.Fatalf("grant %s: %d", id, status)
		}
		tokens = append(tokens, token)
	}
	for _, id := range []string{".", "..", "pair", "pair-code"} {
		if status, _ := grantPeer(t, s, id, "Bad"); status != 400 {
			t.Fatalf("unremovable peer ID %q: %d", id, status)
		}
	}

	// Older binaries can still read the token file.
	data, err := os.ReadFile(s.tokenPath())
	if err != nil {
		t.Fatal(err)
	}
	var stored map[string]string
	if err := json.Unmarshal(data, &stored); err != nil || len(stored) != 2 {
		t.Fatalf("token file format: %v", err)
	}

	restart := func() *Server {
		cfg := s.configSnapshot()
		next := New(&cfg, s.roots, s.indexer, s.info, testThumb{}, testZip{})
		next.ConfigPath = s.ConfigPath
		return next
	}
	list := func(server *Server, path, field string, secrets []string) map[string]publicPeer {
		t.Helper()
		w := loopbackRequest(server, "GET", path, nil)
		for _, token := range secrets {
			if strings.Contains(w.Body.String(), token) {
				t.Fatalf("token exposed by %s", path)
			}
		}
		response := decodeResponse[map[string]json.RawMessage](t, w, 200)
		var peers []publicPeer
		if err := json.Unmarshal(response[field], &peers); err != nil {
			t.Fatal(err)
		}
		result := make(map[string]publicPeer)
		for _, peer := range peers {
			result[peer.ID] = peer
		}
		return result
	}
	check := func(peers map[string]publicPeer, id, name string, seesTheirs, seesOurs bool) {
		t.Helper()
		peer := peers[id]
		if peer.Name != name || peer.SeesTheirs != seesTheirs || peer.CanSeeOurs != seesOurs {
			t.Fatalf("peer %s: %+v", id, peer)
		}
	}
	restarted := restart()
	for _, peers := range []map[string]publicPeer{
		list(restarted, "/api/v1/admin/config", "peers", tokens),
		list(restarted, "/api/v1/admin/peers", "paired", tokens),
	} {
		if len(peers) != 3 {
			t.Fatalf("listed peers: %+v", peers)
		}
		check(peers, "mine", "Config mine", true, false)
		check(peers, "both", "Config both", true, true)
		check(peers, "phone", "Paired phone", false, true)
	}
	// Admin writes that hold mutationMu must list peers without deadlocking.
	if w := loopbackRequest(restarted, "POST", "/api/v1/admin/settings", strings.NewReader(`{"readOnly":true}`)); w.Code != 200 {
		t.Fatalf("settings: %d", w.Code)
	}

	// Grants made before names were stored, or with a damaged sidecar.
	if err := os.WriteFile(s.namesPath(), []byte("not json"), 0600); err != nil {
		t.Fatal(err)
	}
	peers := list(restart(), "/api/v1/admin/config", "peers", tokens)
	check(peers, "both", "Config both", true, true)
	check(peers, "phone", "Unknown device", false, true)
}

func TestDeleteGrantOnlyPeer(t *testing.T) {
	s, _ := newConfiguredTestServer(t, "node", "1234")
	const id = "windows pc/1"
	status, token := grantPeer(t, s, id, "Windows PC")
	if status != 200 {
		t.Fatalf("grant: %d", status)
	}
	access := func() int {
		return tlsRequest(s, "GET", "/api/v1/peer/library", token, "cert "+id, nil).Code
	}
	if code := access(); code != 200 {
		t.Fatalf("granted access: %d", code)
	}
	w := loopbackRequest(s, "DELETE", "/api/v1/admin/peers/windows%20pc%2F1", nil)
	result := decodeResponse[struct{ Paired []publicPeer }](t, w, 200)
	if len(result.Paired) != 0 || access() != 401 {
		t.Fatalf("grant survived removal: %+v", result.Paired)
	}
	data, err := os.ReadFile(s.namesPath())
	if err != nil || strings.Contains(string(data), "Windows PC") {
		t.Fatalf("name survived removal: %s %v", data, err)
	}
}

func TestDeletePeerCalledAddress(t *testing.T) {
	s, _ := newConfiguredTestServer(t, "node", "1234")
	addConfigPeer(t, s, config.PeerConfig{ID: "address", Name: "Outbound", BaseURL: "http://192.168.1.50:8080", Token: oldToken})
	status, token := grantPeer(t, s, "address", "Inbound")
	if status != 200 {
		t.Fatalf("grant: %d", status)
	}
	w := loopbackRequest(s, "DELETE", "/api/v1/admin/peers/address", nil)
	if result := decodeResponse[struct{ Paired []publicPeer }](t, w, 200); len(result.Paired) != 0 {
		t.Fatalf("still paired: %+v", result.Paired)
	}
	if code := tlsRequest(s, "GET", "/api/v1/peer/library", token, "cert address", nil).Code; code != 401 {
		t.Fatalf("access after removal: %d", code)
	}
}

// switchablePeer is a peer whose reachability tests can change while probes run.
type switchablePeer struct {
	mu     sync.Mutex
	online bool
	hang   chan struct{} // when set, requests wait for it to close
	calls  int
	lan    *fakeLAN
}

func (p *switchablePeer) set(online bool, hang chan struct{}) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.online, p.hang = online, hang
}

func (p *switchablePeer) count() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.calls
}

func (p *switchablePeer) dial(ctx context.Context, network, address string) (net.Conn, error) {
	p.mu.Lock()
	p.calls++
	hang := p.hang
	p.mu.Unlock()
	if hang != nil {
		select {
		case <-hang:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.online {
		return nil, errors.New("peer unavailable")
	}
	return p.lan.dial(ctx, network, address)
}

func (p *switchablePeer) ServeHTTP(w http.ResponseWriter, _ *http.Request) {
	io.WriteString(w, `{"nodeId":"remote","nodeName":"Remote"}`)
}

func TestOfflinePeerIsProbedInBackground(t *testing.T) {
	s, _ := newConfiguredTestServer(t, "node", "")
	peer := &switchablePeer{lan: newFakeLAN()}
	identity := newTestIdentity(t)
	peer.lan.serve(t, "192.168.1.50:8080", identity, peer)
	s.PeerClient = &http.Client{Transport: &http.Transport{DialContext: peer.dial}}
	addConfigPeer(t, s, config.PeerConfig{ID: "remote", Name: "Remote", BaseURL: "http://192.168.1.50:8080", Token: strings.Repeat("a", 64), CertHash: identity.Hash})

	// load returns whether the merged library reports the peer online.
	load := func(ctx context.Context) <-chan bool {
		done := make(chan bool, 1)
		go func() {
			r := httptest.NewRequest("GET", "http://relay.local/api/v1/library", nil).WithContext(ctx)
			w := httptest.NewRecorder()
			s.ServeHTTP(w, r)
			var snapshot library.Snapshot
			_ = json.Unmarshal(w.Body.Bytes(), &snapshot)
			done <- len(snapshot.Nodes) == 2 && snapshot.Nodes[1].Online
		}()
		return done
	}
	// The limit is well under the fetch timeout, which a hung peer would take.
	result := func(done <-chan bool) bool {
		t.Helper()
		select {
		case online := <-done:
			return online
		case <-time.After(time.Second):
			t.Fatal("library request waited for the peer")
			return false
		}
	}
	background := context.Background()

	// An abandoned request says nothing about the peer.
	canceled, cancel := context.WithCancel(background)
	cancel()
	result(load(canceled))
	before := peer.count()
	peer.set(true, nil)
	if !result(load(background)) || peer.count() <= before {
		t.Fatal("peer was not fetched after an abandoned request")
	}

	peer.set(false, nil)
	if result(load(background)) {
		t.Fatal("unreachable peer reported online")
	}

	// Known offline: not waited for, and only one probe at a time.
	hang := make(chan struct{})
	peer.set(false, hang)
	before = peer.count()
	for range 3 {
		if result(load(background)) {
			t.Fatal("offline peer reported online")
		}
	}
	close(hang)
	s.probes.Wait()
	if got := peer.count() - before; got != 1 {
		t.Fatalf("probes for one offline peer: %d", got)
	}

	// It comes back: the probe notices and the next request includes it.
	peer.set(true, nil)
	if result(load(background)) {
		t.Fatal("offline peer included before being probed")
	}
	s.probes.Wait()
	if !result(load(background)) {
		t.Fatal("recovered peer not included")
	}

	// An explicit refresh waits for an offline peer again.
	peer.set(false, nil)
	result(load(background))
	if w := request(s, "POST", "/api/v1/library/refresh", nil, nil); w.Code != 200 {
		t.Fatalf("refresh: %d", w.Code)
	}
	hang = make(chan struct{})
	peer.set(true, hang)
	done := load(background)
	select {
	case <-done:
		t.Fatal("request after refresh did not wait for the peer")
	case <-time.After(100 * time.Millisecond):
	}
	close(hang)
	if !result(done) {
		t.Fatal("peer missing after refresh")
	}
}
