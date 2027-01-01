package server

import (
	"bytes"
	"crypto/tls"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"relay/internal/config"
	"relay/internal/federation"
	"relay/internal/library"
)

const (
	sharerAddress = "192.168.1.50:8080"
	sharerURL     = "http://" + sharerAddress
)

var oldToken = strings.Repeat("ab", 32)

// newExistingPairing returns a viewer and a sharer that were paired before
// certificates existed: both hold the token and neither knows a certificate.
func newExistingPairing(t *testing.T) (viewer, sharer *Server, lan *fakeLAN) {
	t.Helper()
	viewer, _ = newConfiguredTestServer(t, "viewer", "")
	sharer, dir := newConfiguredTestServer(t, "sharer", "1234")
	writeFile(t, dir, "movie.mp4", "movie")
	lan = newFakeLAN()
	viewer.PeerClient = lan.client()
	addConfigPeer(t, viewer, config.PeerConfig{ID: "sharer", Name: "Sharer", BaseURL: sharerURL, Token: oldToken})
	sharer.mutationMu.Lock()
	defer sharer.mutationMu.Unlock()
	if err := sharer.loadPeerTokens(); err != nil {
		t.Fatal(err)
	}
	if err := sharer.savePeerGrants(map[string]string{"viewer": oldToken}, map[string]string{}); err != nil {
		t.Fatal(err)
	}
	return viewer, sharer, lan
}

// peerState loads the viewer's library, waiting for the peer, and reports it.
func peerState(t *testing.T, viewer *Server) publicPeer {
	t.Helper()
	viewer.forgetOfflinePeers()
	decodeResponse[library.Snapshot](t, request(viewer, "GET", "/api/v1/library", nil, nil), 200)
	peers := decodeResponse[struct{ Peers []publicPeer }](t, loopbackRequest(viewer, "GET", "/api/v1/admin/config", nil), 200).Peers
	if len(peers) != 1 {
		t.Fatalf("peers: %+v", peers)
	}
	return peers[0]
}

func plainPeerLibrary(s *Server, token string) int {
	r := httptest.NewRequest("GET", sharerURL+"/api/v1/peer/library", nil)
	r.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, r)
	return w.Code
}

func TestExistingPairingLearnsCertificates(t *testing.T) {
	viewer, sharer, lan := newExistingPairing(t)
	lan.serve(t, sharerAddress, sharer.identity, sharer.Handler())
	if code := plainPeerLibrary(sharer, oldToken); code != 200 {
		t.Fatalf("older viewer before its certificate is recorded: %d", code)
	}
	if peer := peerState(t, viewer); !peer.Online || peer.Problem != "" {
		t.Fatalf("after the upgrade: %+v", peer)
	}
	stored, err := config.LoadOrInit(viewer.ConfigPath)
	if err != nil || stored.Peers[0].CertHash != sharer.identity.Hash {
		t.Fatalf("sharer certificate not saved: %v", err)
	}

	// From now on a captured token is useless, also after a restart.
	cfg := sharer.configSnapshot()
	restarted := New(&cfg, sharer.roots, sharer.indexer, sharer.info, testThumb{}, testZip{})
	restarted.ConfigPath = sharer.ConfigPath
	viewerCert := string(viewer.identity.Certificate.Certificate[0])
	for _, s := range []*Server{sharer, restarted} {
		if code := plainPeerLibrary(s, oldToken); code != 401 {
			t.Fatalf("captured token over HTTP: %d", code)
		}
		for cert, want := range map[string]int{"": 401, "thief": 401, viewerCert: 200} {
			if w := tlsRequest(s, "GET", "/api/v1/peer/library", oldToken, cert, nil); w.Code != want {
				t.Fatalf("token with certificate %.5q: %d, want %d", cert, w.Code, want)
			}
		}
	}

	// Losing or damaging files must never turn the check off.
	intact, err := os.ReadFile(sharer.tokenPath())
	if err != nil {
		t.Fatal(err)
	}
	entry := oldToken + " " + viewer.identity.Hash
	if !bytes.Contains(intact, []byte(entry)) {
		t.Fatal("token is stored without its certificate")
	}
	for name, test := range map[string]struct {
		content string
		paired  bool
	}{
		"only the grants restored":   {string(intact), true},
		"grants missing":             {"", false},
		"grants empty":               {"{}", false},
		"another device's grant":     {`{"other":"` + strings.Repeat("cd", 32) + `"}`, false},
		"grants cut off":             {string(intact[:len(intact)/2]), false},
		"certificate removed":        {`{"viewer":"` + oldToken + ` "}`, false},
		"certificate partly removed": {`{"viewer":"` + entry[:len(entry)-1] + `"}`, false},
	} {
		entries, err := os.ReadDir(filepath.Dir(sharer.ConfigPath))
		if err != nil {
			t.Fatal(err)
		}
		for _, file := range entries {
			if strings.HasPrefix(file.Name(), "relay.peers.") {
				if err := os.Remove(filepath.Join(filepath.Dir(sharer.ConfigPath), file.Name())); err != nil {
					t.Fatal(err)
				}
			}
		}
		if test.content != "" {
			if err := os.WriteFile(sharer.tokenPath(), []byte(test.content), 0600); err != nil {
				t.Fatal(err)
			}
		}
		restarted = New(&cfg, sharer.roots, sharer.indexer, sharer.info, testThumb{}, testZip{})
		restarted.ConfigPath = sharer.ConfigPath
		if code := plainPeerLibrary(restarted, oldToken); code != 401 {
			t.Errorf("%s: token over HTTP: %d", name, code)
		}
		want := 401
		if test.paired {
			want = 200
		}
		if w := tlsRequest(restarted, "GET", "/api/v1/peer/library", oldToken, viewerCert, nil); w.Code != want {
			t.Errorf("%s: token with its certificate: %d, want %d", name, w.Code, want)
		}
	}
}

func TestPlainForwarderSeesNoToken(t *testing.T) {
	viewer, sharer, lan := newExistingPairing(t)
	lan.serve(t, "192.168.1.60:8080", sharer.identity, sharer.Handler())
	wire := lan.forward(t, sharerAddress, "192.168.1.60:8080")
	if peer := peerState(t, viewer); !peer.Online {
		t.Fatalf("saved address behind a forwarder: %+v", peer)
	}
	if sent := wire(); len(sent) == 0 || bytes.Contains(sent, []byte(oldToken)) {
		t.Fatalf("token visible to a forwarder in %d bytes", len(sent))
	}
}

// impostor answers at the sharer's address and records tokens sent to it.
type impostor struct {
	hello  func(federation.HelloRequest) any
	mu     sync.Mutex
	hellos int
	tokens int
}

func (i *impostor) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	i.mu.Lock()
	defer i.mu.Unlock()
	if r.Header.Get("Authorization") != "" {
		i.tokens++
	}
	var body federation.HelloRequest
	if r.URL.Path == "/api/v1/peer/hello" && json.NewDecoder(r.Body).Decode(&body) == nil {
		i.hellos++
		writeJSON(w, 200, i.hello(body))
		return
	}
	io.WriteString(w, `{"nodeId":"sharer","nodeName":"Sharer"}`)
}

func TestImpostorNeverGetsToken(t *testing.T) {
	forged := func(t *testing.T, lan *fakeLAN, sharer *Server) func(federation.HelloRequest) any {
		return func(federation.HelloRequest) any {
			return federation.HelloResponse{Address: sharerAddress, Proof: strings.Repeat("0", 64)}
		}
	}
	relayed := func(t *testing.T, lan *fakeLAN, sharer *Server) func(federation.HelloRequest) any {
		// Passes the question to the real sharer over its own TLS connection.
		lan.serve(t, "192.168.1.60:8080", sharer.identity, sharer.Handler())
		client := lan.client()
		client.Transport.(*http.Transport).TLSClientConfig = &tls.Config{InsecureSkipVerify: true, Certificates: []tls.Certificate{newTestIdentity(t).Certificate}}
		return func(hello federation.HelloRequest) any {
			body, _ := json.Marshal(hello)
			resp, err := client.Post("https://192.168.1.60:8080/api/v1/peer/hello", "application/json", bytes.NewReader(body))
			if err != nil {
				t.Error(err)
				return nil
			}
			defer resp.Body.Close()
			var answer federation.HelloResponse
			if json.NewDecoder(resp.Body).Decode(&answer) != nil || resp.StatusCode != 200 || len(answer.Proof) != 64 {
				t.Errorf("sharer did not answer the relay: %d", resp.StatusCode)
			}
			return answer
		}
	}
	for name, attack := range map[string]func(*testing.T, *fakeLAN, *Server) func(federation.HelloRequest) any{
		"right ID": forged, "relayed connection": relayed,
	} {
		t.Run(name, func(t *testing.T) {
			viewer, sharer, lan := newExistingPairing(t)
			fake := &impostor{hello: attack(t, lan, sharer)}
			lan.serve(t, sharerAddress, newTestIdentity(t), fake)
			peer := peerState(t, viewer)
			if fake.hellos != 1 || fake.tokens != 0 {
				t.Fatalf("impostor saw %d questions and %d tokens", fake.hellos, fake.tokens)
			}
			if peer.Online || peer.Problem != problemPairAgain || viewer.configSnapshot().Peers[0].CertHash != "" {
				t.Fatalf("impostor accepted: %+v", peer)
			}
		})
	}
}

func TestReplayedProofIsRejected(t *testing.T) {
	viewer, sharer, lan := newExistingPairing(t)
	// The strongest replay: a genuine answer from the sharer's own certificate.
	var recorded federation.HelloResponse
	fake := &impostor{hello: func(hello federation.HelloRequest) any {
		if recorded.Proof == "" {
			key, _ := federation.DecodeToken(oldToken)
			recorded = federation.HelloResponse{Address: sharerAddress, Proof: federation.Proof(key, federation.ProofInput{
				ViewerID: "viewer", SharerID: "sharer", Nonce: hello.Nonce, SharerCert: sharer.identity.Hash,
				ViewerCert: viewer.identity.Hash, Address: sharerAddress})}
		}
		return recorded
	}}
	lan.serve(t, sharerAddress, sharer.identity, fake)
	peer := viewer.configSnapshot().Peers[0]
	if _, err := federation.VerifyPeer(t.Context(), viewer.PeerClient, viewer.identity, peer, "viewer"); err != nil {
		t.Fatalf("fresh proof: %v", err)
	}
	if _, err := federation.VerifyPeer(t.Context(), viewer.PeerClient, viewer.identity, peer, "viewer"); err != federation.ErrPeerRefused {
		t.Fatalf("replayed proof: %v", err)
	}
}

func TestOutdatedSharerNeverGetsToken(t *testing.T) {
	viewer, sharer, lan := newExistingPairing(t)
	lan.serve(t, "192.168.1.60:8080", nil, sharer.Handler())
	wire := lan.forward(t, sharerAddress, "192.168.1.60:8080")
	peer := peerState(t, viewer)
	if peer.Online || peer.Problem != problemOutdated {
		t.Fatalf("outdated sharer: %+v", peer)
	}
	if sent := wire(); len(sent) == 0 || bytes.Contains(sent, []byte(oldToken)) {
		t.Fatalf("token sent to an outdated sharer in %d bytes", len(sent))
	}
	// Updating Relay there is all it takes.
	lan.serve(t, sharerAddress, sharer.identity, sharer.Handler())
	if peer := peerState(t, viewer); !peer.Online || peer.Problem != "" {
		t.Fatalf("updated sharer: %+v", peer)
	}
}

func TestChangedCertificateNeedsPairing(t *testing.T) {
	viewer, sharer, lan := newExistingPairing(t)
	lan.serve(t, sharerAddress, sharer.identity, sharer.Handler())
	if peer := peerState(t, viewer); !peer.Online {
		t.Fatalf("before the change: %+v", peer)
	}
	// The sharer still knows the token but has lost its certificate.
	sharer.identity = newTestIdentity(t)
	var requests int
	lan.serve(t, sharerAddress, sharer.identity, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		sharer.Handler().ServeHTTP(w, r)
	}))
	if peer := peerState(t, viewer); peer.Online || peer.Problem != problemPairAgain || requests != 0 {
		t.Fatalf("changed certificate: %+v after %d requests", peer, requests)
	}
	if w := pairDevices(t, viewer, sharer, func(code string) string { return code }); w.Code != 201 {
		t.Fatalf("pairing again: %d %s", w.Code, w.Body.String())
	}
	if peer := peerState(t, viewer); !peer.Online || peer.Problem != "" {
		t.Fatalf("after pairing again: %+v", peer)
	}
}

func pairDevices(t *testing.T, viewer, sharer *Server, enter func(code string) string) *httptest.ResponseRecorder {
	t.Helper()
	code := decodeResponse[struct{ Code string }](t, loopbackRequest(sharer, "POST", "/api/v1/admin/peers/pair-code", nil), 200).Code
	body, err := json.Marshal(map[string]string{"baseUrl": sharerURL, "code": enter(code)})
	if err != nil {
		t.Fatal(err)
	}
	return loopbackRequest(viewer, "POST", "/api/v1/admin/peers/pair", bytes.NewReader(body))
}

func TestPairingCodeIsCheckedBeforeSending(t *testing.T) {
	viewer, _ := newConfiguredTestServer(t, "viewer", "")
	sharer, _ := newConfiguredTestServer(t, "sharer", "")
	lan := newFakeLAN()
	viewer.PeerClient = lan.client()
	var received []string
	record := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		received = append(received, r.URL.Path)
		sharer.Handler().ServeHTTP(w, r)
	})
	lan.serve(t, sharerAddress, sharer.identity, record)
	wrongCheck := func(code string) string {
		return code[:9] + string('0'+(code[9]-'0'+1)%10)
	}
	for name, enter := range map[string]func(string) string{
		"mistyped": wrongCheck,
		"6 digits": func(code string) string { return code[:6] },
		"empty":    func(string) string { return "" },
	} {
		if w := pairDevices(t, viewer, sharer, enter); w.Code != 400 || !strings.Contains(w.Body.String(), "code_mismatch") || len(received) != 0 {
			t.Fatalf("%s code: %d %s, %d requests", name, w.Code, w.Body.String(), len(received))
		}
	}

	// An impostor's certificate does not fit the code, so it learns nothing.
	// The check has four digits, so pick a certificate that is not the 1 in 10,000.
	code := decodeResponse[struct{ Code string }](t, loopbackRequest(sharer, "POST", "/api/v1/admin/peers/pair-code", nil), 200).Code
	fake := newTestIdentity(t)
	for federation.PairingCheck(code[:6], fake.Hash) == code[6:] {
		fake = newTestIdentity(t)
	}
	lan.serve(t, sharerAddress, fake, record)
	body, _ := json.Marshal(map[string]string{"baseUrl": sharerURL, "code": code})
	if w := loopbackRequest(viewer, "POST", "/api/v1/admin/peers/pair", bytes.NewReader(body)); w.Code != 400 || len(received) != 0 {
		t.Fatalf("impostor during pairing: %d, %d requests", w.Code, len(received))
	}

	// An outdated viewer is refused without using up the code.
	plain, _ := json.Marshal(map[string]string{"code": code[:6], "peerId": "old", "peerName": "Old"})
	for range 6 {
		if w := request(sharer, "POST", "/api/v1/peer/pair", bytes.NewReader(plain), nil); w.Code != 426 {
			t.Fatalf("pairing over HTTP: %d", w.Code)
		}
	}
	lan.serve(t, sharerAddress, sharer.identity, record)
	if w := loopbackRequest(viewer, "POST", "/api/v1/admin/peers/pair", bytes.NewReader(body)); w.Code != 201 {
		t.Fatalf("pairing with the same code: %d %s", w.Code, w.Body.String())
	}
	// Both sides know each other's certificate from the start.
	token := viewer.configSnapshot().Peers[0].Token
	if code := plainPeerLibrary(sharer, token); code != 401 || viewer.configSnapshot().Peers[0].CertHash != sharer.identity.Hash {
		t.Fatalf("new pairing without certificates: %d", code)
	}
}

func TestPairingWithOutdatedSharer(t *testing.T) {
	viewer, _ := newConfiguredTestServer(t, "viewer", "")
	sharer, _ := newConfiguredTestServer(t, "sharer", "")
	lan := newFakeLAN()
	viewer.PeerClient = lan.client()
	lan.serve(t, sharerAddress, nil, sharer.Handler())
	if w := pairDevices(t, viewer, sharer, func(code string) string { return code }); w.Code != 400 || !strings.Contains(w.Body.String(), "peer_outdated") {
		t.Fatalf("outdated sharer: %d %s", w.Code, w.Body.String())
	}
}

func TestPeerHelloRevealsNothing(t *testing.T) {
	_, sharer, _ := newExistingPairing(t)
	hello := func(body, cert string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "https://192.168.1.50:8080/api/v1/peer/hello", strings.NewReader(body))
		r = r.WithContext(withLocalAddr(r.Context(), sharerAddress))
		if cert == "" {
			r.TLS = nil
		} else {
			r.TLS = tlsState(cert)
		}
		w := httptest.NewRecorder()
		sharer.Handler().ServeHTTP(w, r)
		return w
	}
	nonce := strings.Repeat("0", 64)
	if w := hello(`{"peerId":"viewer","nonce":"`+nonce+`"}`, ""); w.Code != 426 {
		t.Fatalf("hello over HTTP: %d", w.Code)
	}
	proofs := make(map[string]string)
	for _, id := range []string{"viewer", "unknown", "stranger"} {
		answer := decodeResponse[federation.HelloResponse](t, hello(`{"peerId":"`+id+`","nonce":"`+nonce+`"}`, "cert"), 200)
		if len(answer.Proof) != 64 || answer.Address != sharerAddress {
			t.Fatalf("answer for %s: %+v", id, answer)
		}
		proofs[answer.Proof] = id
	}
	if len(proofs) != 3 {
		t.Fatalf("answers repeat: %v", proofs)
	}
	for _, body := range []string{`{"peerId":"viewer","nonce":"short"}`, `{"nonce":"` + nonce + `"}`, `{"peerId":"` + strings.Repeat("a", 2000) + `","nonce":"` + nonce + `"}`} {
		if w := hello(body, "cert"); w.Code != 400 {
			t.Fatalf("bad hello %.40s: %d", body, w.Code)
		}
	}
	limited := false
	for range helloLimit {
		limited = limited || hello(`{"peerId":"viewer","nonce":"`+nonce+`"}`, "cert").Code == 429
	}
	if !limited {
		t.Fatal("hello is not rate limited")
	}
	// It has its own limit, so it cannot lock anyone out of the PIN screen.
	if !sharer.allowAttempt("192.0.2.1", time.Now()) {
		t.Fatal("hello used up PIN attempts")
	}
}
