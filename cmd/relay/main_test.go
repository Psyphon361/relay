package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"relay/internal/config"
	"relay/internal/library"
)

func TestParseFlags(t *testing.T) {
	opts, err := parseFlags([]string{"--dir", "one", "--dir", "two", "--upload-dir", "uploads", "--pin", "0123", "--read-only", "--port", "0", "--name", "Media", "--hostname", "home", "--no-mdns", "--no-open"}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(opts.dirs, ",") != "one,two" || opts.uploadDir != "uploads" || opts.pin != "0123" || !opts.readOnly || opts.port != 0 || opts.name != "Media" || opts.hostname != "home" || !opts.noMDNS || !opts.noOpen {
		t.Fatalf("unexpected options: %+v", opts)
	}
	defaults, err := parseFlags(nil, io.Discard)
	if err != nil || defaults.port != 8080 || defaults.hostname != "relay" || defaults.noOpen || len(defaults.explicit) != 0 {
		t.Fatalf("unexpected defaults: %+v, %v", defaults, err)
	}
	for _, args := range [][]string{{"--pin", "123"}, {"--pin", "12a4"}, {"--pin", "１２３４"}, {"--port", "65536"}, {"--port", "-1"}} {
		if _, err := parseFlags(args, io.Discard); err == nil {
			t.Errorf("expected error for %v", args)
		}
	}
}

func TestLoadConfigEmptyRoots(t *testing.T) {
	settings := filepath.Join(t.TempDir(), "relay.json")
	opts, err := parseFlags([]string{"--config", settings, "--cache-dir", t.TempDir()}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		cfg, err := loadConfig(opts)
		if err != nil {
			t.Fatal(err)
		}
		if len(cfg.Roots) != 0 || cfg.UploadRootID != "" {
			t.Fatalf("unexpected share on startup: %+v", cfg)
		}
	}
}

func TestConfigOverrides(t *testing.T) {
	media, uploads, replacement := t.TempDir(), t.TempDir(), t.TempDir()
	settings := filepath.Join(t.TempDir(), "relay.json")
	cache := t.TempDir()
	load := func(args ...string) *config.Config {
		t.Helper()
		opts, err := parseFlags(append([]string{"--config", settings}, args...), io.Discard)
		if err != nil {
			t.Fatal(err)
		}
		cfg, err := loadConfig(opts)
		if err != nil {
			t.Fatal(err)
		}
		return cfg
	}
	first := load("--dir", media, "--upload-dir", uploads, "--cache-dir", cache, "--port", "8090", "--pin", "4321", "--name", "Test")
	if first.Hostname != "relay" || len(first.Roots) != 2 || first.UploadRootID != first.Roots[1].ID {
		t.Fatalf("initial config did not select upload root: %+v", first)
	}
	second := load("--port", "0")
	if second.NodeID != first.NodeID || second.Port != 0 || second.CacheDir != cache || second.PIN != "4321" || second.NodeName != "Test" || second.UploadRootID != first.UploadRootID {
		t.Fatalf("persisted settings were lost: %+v", second)
	}
	third := load("--dir", replacement, "--dir", media, "--read-only", "--pin", "")
	if third.Port != 8090 || third.PIN != "" || !third.ReadOnly || len(third.Roots) != 2 || third.Roots[1].ID != first.Roots[0].ID || third.UploadRootID != "" {
		t.Fatalf("unexpected overrides: %+v", third)
	}
	fourth := load("--read-only=false")
	if fourth.ReadOnly || fourth.UploadRootID != fourth.Roots[0].ID {
		t.Fatalf("default upload root was not selected: %+v", fourth)
	}
}

func TestRunHTTP(t *testing.T) {
	t.Run("with root", func(t *testing.T) { testRunHTTP(t, true) })
	t.Run("without roots", func(t *testing.T) { testRunHTTP(t, false) })
}

func TestRunRejectsDamagedIdentity(t *testing.T) {
	dir := t.TempDir()
	identity := filepath.Join(dir, "relay.identity.pem")
	if err := os.WriteFile(identity, []byte("damaged"), 0600); err != nil {
		t.Fatal(err)
	}
	opts, err := parseFlags([]string{"--config", filepath.Join(dir, "relay.json"), "--cache-dir", t.TempDir(), "--port", "0", "--no-mdns", "--no-open"}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	err = run(t.Context(), opts, io.Discard, func(string) { t.Error("server started with a damaged identity") })
	if err == nil || !strings.Contains(err.Error(), "damaged") {
		t.Fatalf("damaged identity: %v", err)
	}
	if data, err := os.ReadFile(identity); err != nil || string(data) != "damaged" {
		t.Fatalf("damaged identity was replaced: %q %v", data, err)
	}
}

func TestListenSettings(t *testing.T) {
	first, err := listenSettings(60000)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	taken := first.Addr().(*net.TCPAddr)
	if !taken.IP.IsLoopback() {
		t.Fatalf("settings listen on %s", taken)
	}
	second, err := listenSettings(taken.Port - settingsPortOffset)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	if addr := second.Addr().(*net.TCPAddr); !addr.IP.IsLoopback() || addr.Port == taken.Port {
		t.Fatalf("settings listen on %s", addr)
	}
}

func testRunHTTP(t *testing.T, withRoot bool) {
	settings := filepath.Join(t.TempDir(), "relay.json")
	args := []string{"--config", settings, "--cache-dir", t.TempDir(), "--port", "0", "--name", "Test Relay", "--no-mdns", "--no-open"}
	if withRoot {
		media := t.TempDir()
		if err := os.WriteFile(filepath.Join(media, "Movie.mp4"), []byte("video"), 0600); err != nil {
			t.Fatal(err)
		}
		args = append(args, "--dir", media)
	}
	opts, err := parseFlags(args, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	ready := make(chan string, 1)
	done := make(chan error, 1)
	var banner bytes.Buffer
	go func() {
		defer close(done)
		done <- run(ctx, opts, &banner, func(localURL string) { ready <- localURL })
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(12 * time.Second):
			t.Error("server did not exit during cleanup")
		}
	})
	var localURL string
	select {
	case localURL = <-ready:
	case err := <-done:
		var listenErr *net.OpError
		if errors.As(err, &listenErr) && listenErr.Op == "listen" && errors.Is(err, os.ErrPermission) {
			t.Skipf("environment prohibits opening a TCP listener: %v", err)
		}
		t.Fatalf("server exited before readiness: %v", err)
	case <-time.After(10 * time.Second):
		t.Fatal("server did not become ready")
	}
	client := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{}}
	defer client.CloseIdleConnections()
	get := func(endpoint string, dest any) {
		t.Helper()
		resp, err := client.Get(localURL + endpoint)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s returned %d", endpoint, resp.StatusCode)
		}
		if err := json.NewDecoder(resp.Body).Decode(dest); err != nil {
			t.Fatal(err)
		}
	}
	var info struct {
		NodeName      string `json:"nodeName"`
		Port          int    `json:"port"`
		UploadEnabled bool   `json:"uploadEnabled"`
		MDNSURL       string `json:"mdnsUrl"`
	}
	get("/api/v1/info", &info)
	address, err := url.Parse(localURL)
	if err != nil {
		t.Fatal(err)
	}
	if info.NodeName != "Test Relay" || strconv.Itoa(info.Port) != address.Port() || info.UploadEnabled != withRoot || info.MDNSURL != "" {
		t.Fatalf("unexpected server info: %+v", info)
	}
	var snapshot library.Snapshot
	get("/api/v1/library", &snapshot)
	if withRoot && (len(snapshot.Movies) != 1 || snapshot.Movies[0].RelPath != "Movie.mp4") {
		t.Fatalf("unexpected movies: %+v", snapshot.Movies)
	}
	if !withRoot && len(snapshot.Movies) != 0 {
		t.Fatalf("unexpected movies: %+v", snapshot.Movies)
	}
	// Settings has its own port, bound to this computer.
	var local struct {
		SettingsPort int `json:"settingsPort"`
	}
	get("/api/v1/info", &local)
	settingsURL := "http://127.0.0.1:" + strconv.Itoa(local.SettingsPort)
	for endpoint, want := range map[string]int{localURL: 403, settingsURL: 200} {
		resp, err := client.Get(endpoint + "/api/v1/admin/config")
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != want {
			t.Fatalf("settings at %s returned %d", endpoint, resp.StatusCode)
		}
	}
	// The same port answers TLS, for paired devices only.
	secure := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}}
	defer secure.CloseIdleConnections()
	for endpoint, want := range map[string]int{"/api/v1/peer/library": 401, "/api/v1/info": 404, "/api/v1/admin/config": 404, "/": 404} {
		resp, err := secure.Get("https://" + address.Host + endpoint)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != want || resp.TLS.Version != tls.VersionTLS13 {
			t.Fatalf("TLS %s returned %d", endpoint, resp.StatusCode)
		}
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(12 * time.Second):
		t.Fatal("server did not shut down")
	}
	if conn, err := net.DialTimeout("tcp", address.Host, time.Second); err == nil {
		conn.Close()
		t.Fatal("listener remained open after shutdown")
	}
	if conn, err := net.DialTimeout("tcp", strings.TrimPrefix(settingsURL, "http://"), time.Second); err == nil {
		conn.Close()
		t.Fatal("settings listener remained open after shutdown")
	}
	if !strings.Contains(banner.String(), "http://localhost:"+address.Port()) || !strings.Contains(banner.String(), "Settings: http://localhost:"+strconv.Itoa(local.SettingsPort)) || !strings.Contains(banner.String(), "PIN required: false") {
		t.Fatalf("unexpected banner: %s", banner.String())
	}
	persisted, err := config.LoadOrInit(settings)
	if err != nil || persisted.Port != 8080 {
		t.Fatalf("ephemeral port was persisted: %+v, %v", persisted, err)
	}
}

// serveTest runs two servers, each with one active request. Its handler gets
// the index of the server.
func serveTest(t *testing.T, timeout time.Duration, handler func(int, *http.Request)) (servers []*http.Server, listeners []net.Listener, cancel func(), requests, done chan error) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	requests, done = make(chan error, 2), make(chan error, 1)
	active := make(chan struct{}, 2)
	both := make(map[*http.Server]net.Listener)
	for i := range 2 {
		listener, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			active <- struct{}{}
			handler(i, r)
		})}
		servers, listeners = append(servers, server), append(listeners, listener)
		both[server] = listener
	}
	go func() { done <- serveAll(ctx, timeout, both) }()
	for _, listener := range listeners {
		go func() {
			client := &http.Client{Transport: &http.Transport{}}
			defer client.CloseIdleConnections()
			resp, err := client.Get("http://" + listener.Addr().String())
			if err == nil {
				resp.Body.Close()
			}
			requests <- err
		}()
	}
	for range 2 {
		<-active
	}
	return servers, listeners, cancel, requests, done
}

func TestServeAllFinishesActiveRequests(t *testing.T) {
	for _, failing := range []int{-1, 0, 1} {
		// Each request ends only once the other server is shutting down too.
		stopping := []chan struct{}{make(chan struct{}), make(chan struct{})}
		servers, listeners, cancel, requests, done := serveTest(t, 30*time.Second, func(i int, _ *http.Request) { <-stopping[1-i] })
		for i, server := range servers {
			server.RegisterOnShutdown(func() { close(stopping[i]) })
		}
		if failing < 0 {
			cancel()
		} else {
			listeners[failing].Close()
		}
		for range 2 {
			if err := <-requests; err != nil {
				t.Errorf("server %d failed, active request: %v", failing, err)
			}
		}
		if err := <-done; (err != nil) != (failing >= 0) {
			t.Errorf("server %d failed: %v", failing, err)
		}
		cancel()
	}
}

func TestServeAllCutsOffStuckRequests(t *testing.T) {
	_, _, cancel, requests, done := serveTest(t, 100*time.Millisecond, func(_ int, r *http.Request) { <-r.Context().Done() })
	cancel()
	for range 2 {
		if err := <-requests; err == nil {
			t.Error("stuck request finished")
		}
	}
	err := <-done
	joined, ok := err.(interface{ Unwrap() []error })
	if !ok || strings.Count(err.Error(), context.DeadlineExceeded.Error()) != 2 || len(joined.Unwrap()) != 2 {
		t.Fatalf("both timeouts should be reported: %v", err)
	}
}
