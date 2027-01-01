package federation

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hashicorp/mdns"
)

func TestPairingManager(t *testing.T) {
	var manager PairingManager
	code, expires, err := manager.GenerateCode()
	if err != nil || len(code) != 6 || strings.Trim(code, "0123456789") != "" ||
		time.Until(expires) > 5*time.Minute || time.Until(expires) < 4*time.Minute {
		t.Fatalf("unexpected pairing code or expiration: %v", err)
	}
	var successes atomic.Int32
	var group sync.WaitGroup
	for range 32 {
		group.Go(func() {
			ok, err := manager.VerifyAndConsume(code)
			if err != nil {
				t.Error(err)
			}
			if ok {
				successes.Add(1)
			}
		})
	}
	group.Wait()
	if got := successes.Load(); got != 1 {
		t.Fatalf("successful consumers: %d", got)
	}
	if manager.codeHash != ([sha256.Size]byte{}) || !manager.expiresAt.IsZero() {
		t.Fatal("consumed code retained")
	}
}

func TestPairingExpiryAndFailures(t *testing.T) {
	var manager PairingManager
	code, _, err := manager.GenerateCode()
	if err != nil {
		t.Fatal(err)
	}
	manager.expiresAt = time.Now().Add(-time.Second)
	if ok, _ := manager.VerifyAndConsume(code); ok {
		t.Fatal("expired code accepted")
	}
	if manager.codeHash != ([sha256.Size]byte{}) || !manager.expiresAt.IsZero() {
		t.Fatal("expired code retained")
	}
	code, _, err = manager.GenerateCode()
	if err != nil {
		t.Fatal(err)
	}
	for range 5 {
		if ok, _ := manager.VerifyAndConsume("bad"); ok {
			t.Fatal("invalid code accepted")
		}
	}
	if manager.codeHash != ([sha256.Size]byte{}) || !manager.expiresAt.IsZero() {
		t.Fatal("exhausted code retained")
	}
	if ok, _ := manager.VerifyAndConsume(code); ok {
		t.Fatal("code accepted after five failures")
	}
	code, _, err = manager.GenerateCode()
	if err != nil {
		t.Fatal(err)
	}
	for range 4 {
		manager.VerifyAndConsume("bad")
	}
	code, _, err = manager.GenerateCode()
	if err != nil {
		t.Fatal(err)
	}
	manager.VerifyAndConsume("bad")
	if ok, err := manager.VerifyAndConsume(code); !ok || err != nil {
		t.Fatalf("replacement code rejected: %v", err)
	}
}

func TestPeerBaseURL(t *testing.T) {
	for _, value := range []string{"http://192.168.1.2:8080/", "https://peer.local", "http://[fd00::1]:8080///"} {
		u, err := ValidatePeerBaseURL(value)
		if err != nil || u.String() != strings.TrimRight(value, "/") {
			t.Errorf("valid URL rejected: %s: %v", value, err)
		}
	}
	for _, value := range []string{"ftp://peer.local", "http://", "http://user@peer.local", "http://peer.local/?", "http://peer.local/#", "http://peer.local/path", "http://peer.local:70000", "http://peer.local:", "http://fd00::1", "http://[peer.local]"} {
		if _, err := ValidatePeerBaseURL(value); err == nil {
			t.Errorf("invalid URL accepted: %s", value)
		}
	}
}

func TestPeerAddressRestrictions(t *testing.T) {
	for _, value := range []string{"10.0.0.1", "172.16.0.1", "192.168.0.1", "fd00::1", "::ffff:10.0.0.1"} {
		if !allowedPeerIP(netip.MustParseAddr(value), false) {
			t.Errorf("private IP rejected: %s", value)
		}
	}
	client := NewPeerHTTPClient(time.Second, false)
	defer client.CloseIdleConnections()
	for _, value := range []string{"169.254.169.254", "100.100.100.200", "8.8.8.8", "127.0.0.1", "[::1]", "[fe80::1]", "[::ffff:169.254.169.254]", "[fd00:ec2::254]"} {
		if _, err := client.Get("http://" + value); err == nil || !strings.Contains(err.Error(), "no accessible private peer address") {
			t.Errorf("address %s was not blocked: %v", value, err)
		}
	}
}

func TestPeerHTTPClientBlocksRedirects(t *testing.T) {
	var followed atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/redirect" {
			followed.Store(true)
			w.WriteHeader(http.StatusOK)
			return
		}
		http.Redirect(w, r, "/redirect", http.StatusFound)
	}))
	defer server.Close()
	client := NewPeerHTTPClient(time.Second, true)
	defer client.CloseIdleConnections()
	resp, err := client.Get(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusFound || followed.Load() {
		t.Fatal("client followed redirect")
	}
}

func TestPinPeerURL(t *testing.T) {
	base := "http://peer.local:8080/"
	for _, path := range []string{
		"/api/v1/stream/movies/A%20B%2bC?t=abc%2F%2B&exp=123",
		"/api/v1/thumb/movies/A%20B",
		"/api/v1/subtitles/movies/A%20B.vtt",
		"/api/v1/zip?root=photos&path=A%20B",
	} {
		if got, err := PinPeerURL(base, path); got != strings.TrimRight(base, "/")+path || err != nil {
			t.Errorf("pinning lost escaped path or query: %q, %v", got, err)
		}
	}
	for _, path := range []string{
		"https://outside.test/api/v1/stream", "//outside.test/api/v1/stream",
		"/api/v1/../admin", "/api/v1/%2e%2e/admin", "/api/v1/%252e%252e/admin",
		"/api/v1/..%2fadmin", "/api/v1/%5c..%5cadmin", "/api/v1/foo#fragment", "/other",
		"/api/v1/admin", "/api/v1/peer/library", "/api/v1/upload/movie",
		"/api/v1/stream", "/api/v1/thumb", "/api/v1/subtitles", "/api/v1/zip/",
		"/api/v1/zipper", "/api/v1/%73tream/movies/file", "/api/v1/stream%2fmovies/file",
		"/api/v1/stream/movies/%2e%2e/file", "/api/v1/thumb/movies/%252e%252e/file",
		"/api/v1/subtitles/movies/%255cfile", "/api/v1/stream/movies/%zz",
		"/api/v1/stream/movies/%25zz", "/api/v1/stream/movies/%2525zz",
		"/api/v1/zip?path=%zz",
	} {
		if _, err := PinPeerURL(base, path); err == nil {
			t.Errorf("invalid path accepted: %q", path)
		}
	}
}

func testIdentity(t *testing.T) *Identity {
	t.Helper()
	identity, err := LoadOrCreateIdentity(filepath.Join(t.TempDir(), "identity.pem"))
	if err != nil {
		t.Fatal(err)
	}
	return identity
}

func TestPairAndFetchPeer(t *testing.T) {
	token := strings.Repeat("ab", 32)
	sharer, viewer := testIdentity(t), testIdentity(t)
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/peer/pair":
			var payload map[string]string
			if r.Method != http.MethodPost || r.Header.Get("Content-Type") != "application/json" ||
				json.NewDecoder(r.Body).Decode(&payload) != nil || payload["code"] != "123456" ||
				payload["peerId"] != "local" || payload["peerName"] != "Local" {
				t.Error("unexpected pair request")
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			fmt.Fprintf(w, `{"nodeId":"remote","nodeName":"Remote","token":%q}`, token)
		case "/api/v1/peer/library":
			if r.Method != http.MethodGet || r.Header.Get("Authorization") != "Bearer "+token {
				t.Error("unexpected library request")
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			fmt.Fprint(w, `{"items":["movie"]}`)
		default:
			t.Error("unexpected endpoint")
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	server.TLS = sharer.ServerTLSConfig()
	server.StartTLS()
	defer server.Close()
	// Peers are addressed by their plain HTTP URL and reached over TLS.
	baseURL := "http://" + server.Listener.Addr().String()
	client := NewPeerHTTPClient(time.Second, true)
	defer client.CloseIdleConnections()
	code := "123456" + PairingCheck("123456", sharer.Hash)
	peer, err := PairWithPeer(context.Background(), client, viewer, baseURL+"/", code, "local", "Local")
	if err != nil || peer.ID != "remote" || peer.Name != "Remote" || peer.BaseURL != baseURL || peer.Token != token || peer.CertHash != sharer.Hash {
		t.Fatalf("unexpected pairing result: %v", err)
	}
	var snapshot struct{ Items []string }
	if err := FetchPeerLibrary(context.Background(), client, viewer, peer, &snapshot); err != nil ||
		len(snapshot.Items) != 1 || snapshot.Items[0] != "movie" {
		t.Fatalf("unexpected library response: %v", err)
	}
}

func TestBoundedPeerResponse(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/bad-status" {
			w.WriteHeader(http.StatusUnauthorized)
			fmt.Fprint(w, "SECRET")
			return
		}
		fmt.Fprint(w, strings.Repeat("A", 65))
	}))
	defer server.Close()
	client := NewPeerHTTPClient(time.Second, true)
	defer client.CloseIdleConnections()
	for _, path := range []string{"/bad-status", "/large"} {
		req, err := http.NewRequest(http.MethodGet, server.URL+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		var dest any
		if err := requestJSON(client, req, 64, &dest); err == nil || strings.Contains(err.Error(), "SECRET") {
			t.Errorf("unexpected error: %v", err)
		}
	}
}

func TestParseDiscoveredPeers(t *testing.T) {
	entry := func(id, ip string) *mdns.ServiceEntry {
		return &mdns.ServiceEntry{InfoFields: []string{"id=" + id, "name=Relay"}, AddrV4: net.ParseIP(ip), Port: 8080}
	}
	peers := parseDiscoveredPeers([]*mdns.ServiceEntry{
		entry("local", "192.168.1.1"),
		entry("remote", "192.168.1.2"),
		entry("remote", "192.168.1.3"),
		entry("public", "8.8.8.8"),
	}, "local")
	if len(peers) != 1 || peers[0].ID != "remote" || peers[0].Name != "Relay" || peers[0].BaseURL != "http://192.168.1.2:8080" {
		t.Fatalf("unexpected discovery: %+v", peers)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if got := DiscoverPeers(ctx, "local", time.Hour); len(got) != 0 {
		t.Fatalf("unexpected peers after cancellation: %+v", got)
	}
}
