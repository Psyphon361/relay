package server

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"sync"
	"testing"
	"time"

	"relay/internal/federation"
	"relay/internal/network"
)

const viewerAddress = "192.168.1.10:12345"

// fakeLAN gives servers private addresses. Each one is a real listener on
// loopback, so TLS, port sharing and forwarding work as they do in production.
type fakeLAN struct {
	mu     sync.Mutex
	routes map[string]string
	dials  map[string]int
}

func newFakeLAN() *fakeLAN {
	return &fakeLAN{routes: make(map[string]string), dials: make(map[string]int)}
}

func (l *fakeLAN) client() *http.Client {
	return &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{DialContext: l.dial}}
}

func (l *fakeLAN) dial(ctx context.Context, _, address string) (net.Conn, error) {
	l.mu.Lock()
	target := l.routes[address]
	l.dials[address]++
	l.mu.Unlock()
	if target == "" {
		return nil, errors.New("host unreachable")
	}
	var dialer net.Dialer
	return dialer.DialContext(ctx, "tcp4", target)
}

func (l *fakeLAN) route(address, target string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.routes[address] = target
}

func (l *fakeLAN) remove(address string) { l.route(address, "") }

func (l *fakeLAN) dialCount(address string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.dials[address]
}

// serve puts handler on the LAN. A nil identity is a Relay from before TLS.
func (l *fakeLAN) serve(t *testing.T, address string, identity *federation.Identity, handler http.Handler) {
	t.Helper()
	base, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	listener := base
	if identity != nil {
		listener = network.NewSplitListener(base.(*net.TCPListener), identity.ServerTLSConfig())
	}
	server := &http.Server{ErrorLog: log.New(io.Discard, "", 0), Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r = r.WithContext(withLocalAddr(r.Context(), address))
		r.RemoteAddr = viewerAddress
		handler.ServeHTTP(w, r)
	})}
	go server.Serve(listener)
	t.Cleanup(func() { server.Close() })
	l.route(address, base.Addr().String())
}

// forward is a blind TCP forwarder, as NAT, Docker or WSL would be. It returns
// everything the viewer sent through it.
func (l *fakeLAN) forward(t *testing.T, from, to string) func() []byte {
	t.Helper()
	base, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { base.Close() })
	var mu sync.Mutex
	var wire []byte
	go func() {
		for {
			client, err := base.Accept()
			if err != nil {
				return
			}
			go func() {
				defer client.Close()
				upstream, err := l.dial(context.Background(), "tcp4", to)
				if err != nil {
					return
				}
				defer upstream.Close()
				go io.Copy(upstream, io.TeeReader(client, writerFunc(func(p []byte) (int, error) {
					mu.Lock()
					defer mu.Unlock()
					wire = append(wire, p...)
					return len(p), nil
				})))
				io.Copy(client, upstream)
			}()
		}
	}()
	l.route(from, base.Addr().String())
	return func() []byte {
		mu.Lock()
		defer mu.Unlock()
		return append([]byte(nil), wire...)
	}
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }

func newTestIdentity(t *testing.T) *federation.Identity {
	t.Helper()
	identity, err := federation.LoadOrCreateIdentity(t.TempDir() + "/identity.pem")
	if err != nil {
		t.Fatal(err)
	}
	return identity
}

// withLocalAddr sets the address at which the server received a request.
func withLocalAddr(ctx context.Context, address string) context.Context {
	return context.WithValue(ctx, http.LocalAddrContextKey, net.Addr(net.TCPAddrFromAddrPort(netip.MustParseAddrPort(address))))
}

func tlsState(cert string) *tls.ConnectionState {
	state := &tls.ConnectionState{}
	if cert != "" {
		state.PeerCertificates = []*x509.Certificate{{Raw: []byte(cert)}}
	}
	return state
}

// tlsRequest calls the server as a device that presented cert over TLS.
func tlsRequest(s *Server, method, target, token, cert string, body io.Reader) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "https://relay.local"+target, body)
	r.TLS = tlsState(cert)
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, r)
	return w
}
