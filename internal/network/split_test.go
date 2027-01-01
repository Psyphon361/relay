package network

import (
	"bytes"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func newTestSplit(t *testing.T) *SplitListener {
	t.Helper()
	base, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	// httptest supplies a ready-made certificate.
	source := httptest.NewUnstartedServer(nil)
	source.StartTLS()
	config := &tls.Config{Certificates: source.TLS.Certificates, MinVersion: tls.VersionTLS13}
	source.Close()
	listener := NewSplitListener(base.(*net.TCPListener), config)
	t.Cleanup(func() { listener.Close() })
	return listener
}

func TestSplitListenerServesBothProtocols(t *testing.T) {
	listener := newTestSplit(t)
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if r.TLS != nil {
			w.Write([]byte("tls "))
		}
		w.Write(body)
	})}
	go server.Serve(listener)
	defer server.Close()
	client := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}}
	defer client.CloseIdleConnections()
	for scheme, want := range map[string]string{"http": "hello", "https": "tls hello"} {
		// Twice, so that a kept-alive connection is reused.
		for range 2 {
			resp, err := client.Post(scheme+"://"+listener.Addr().String(), "text/plain", bytes.NewReader([]byte("hello")))
			if err != nil {
				t.Fatal(err)
			}
			body, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			if string(body) != want {
				t.Fatalf("%s: %q", scheme, body)
			}
		}
	}
}

func TestPeekedConnKeepsTCPFeatures(t *testing.T) {
	for name, receive := range map[string]func(net.Conn) ([]byte, error){
		"Read": func(c net.Conn) ([]byte, error) { return io.ReadAll(struct{ io.Reader }{c}) },
		"WriteTo": func(c net.Conn) ([]byte, error) {
			var out bytes.Buffer
			n, err := c.(io.WriterTo).WriteTo(&out)
			if n != int64(out.Len()) {
				t.Errorf("WriteTo reported %d of %d bytes", n, out.Len())
			}
			return out.Bytes(), err
		},
	} {
		t.Run(name, func(t *testing.T) {
			listener := newTestSplit(t)
			client, err := net.Dial("tcp4", listener.Addr().String())
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()
			client.SetDeadline(time.Now().Add(5 * time.Second))
			client.Write([]byte("GET request"))
			client.(*net.TCPConn).CloseWrite()
			conn, err := listener.Accept()
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			if got, err := receive(conn); err != nil || string(got) != "GET request" {
				t.Fatalf("received %q, %v", got, err)
			}
			if _, ok := conn.(io.ReaderFrom); !ok {
				t.Error("connection lost ReadFrom, so sendfile is off")
			}
			half, ok := conn.(interface{ CloseWrite() error })
			if !ok {
				t.Fatal("connection lost CloseWrite")
			}
			conn.Write([]byte("reply"))
			half.CloseWrite()
			if got, err := io.ReadAll(client); err != nil || string(got) != "reply" {
				t.Fatalf("reply %q, %v", got, err)
			}
		})
	}
}

func TestSplitListenerCloseReleasesWaitingConnections(t *testing.T) {
	listener := newTestSplit(t)
	silent, err := net.Dial("tcp4", listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer silent.Close()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
		listener.mu.Lock()
		waiting := len(listener.waiting)
		listener.mu.Unlock()
		if waiting == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("connection was not accepted")
		}
	}
	// A silent connection must not hold up others.
	talking, err := net.Dial("tcp4", listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer talking.Close()
	talking.Write([]byte("G"))
	conn, err := listener.Accept()
	if err != nil {
		t.Fatal(err)
	}
	conn.Close()

	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := listener.Accept(); !errors.Is(err, net.ErrClosed) {
		t.Fatalf("Accept after Close: %v", err)
	}
	silent.SetReadDeadline(time.Now().Add(2 * time.Second))
	var timeout net.Error
	if _, err := silent.Read(make([]byte, 1)); err == nil || errors.As(err, &timeout) && timeout.Timeout() {
		t.Fatalf("waiting connection left open: %v", err)
	}
	listener.Close()
}
