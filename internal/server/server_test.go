package server

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"relay/internal/config"
	"relay/internal/library"
)

func newTestServer(t *testing.T, pin string, readOnly bool) (*Server, string) {
	t.Helper()
	dir := t.TempDir()
	cfg := &config.Config{NodeID: "node", NodeName: "Relay", Hostname: "relay.local", Port: 8080,
		PIN: pin, ReadOnly: readOnly, UploadRootID: "media", Roots: []config.RootConfig{{ID: "media", Name: "Media", Path: dir}}}
	roots, err := config.NewRootManager(cfg)
	if err != nil {
		t.Fatal(err)
	}
	indexer := library.NewIndexer(cfg, roots)
	s := New(cfg, roots, indexer, InfoProvider{URLs: []string{"http://127.0.0.1:8080"}}, nil, nil)
	t.Cleanup(func() {
		deadline := time.Now().Add(5 * time.Second)
		for {
			s.refreshMu.Lock()
			running := s.refreshCurrent != nil
			s.refreshMu.Unlock()
			if !running || time.Now().After(deadline) {
				break
			}
			time.Sleep(time.Millisecond)
		}
		_ = roots.Close()
	})
	return s, dir
}

func request(s *Server, method, target string, body io.Reader, cookie *http.Cookie) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "http://relay.local"+target, body)
	if cookie != nil {
		r.AddCookie(cookie)
	}
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	return w
}

func writeFile(t *testing.T, dir, rel, content string) {
	t.Helper()
	name := filepath.Join(dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(name), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestStreamAndTraversal(t *testing.T) {
	s, dir := newTestServer(t, "", false)
	for _, name := range []string{"movie.mp4", "sound.mp3", "photo.jpg", "text.txt", "page.html", "page.xht", "picture.svg", "picture.svgz", "document.pdf", "unknown", ".relay-part-hidden"} {
		writeFile(t, dir, name, "0123456789")
	}
	r := httptest.NewRequest(http.MethodGet, "http://relay.local/api/v1/stream/media/movie.mp4", nil)
	r.Header.Set("Range", "bytes=2-5")
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	if w.Code != 206 || w.Body.String() != "2345" || w.Header().Get("Content-Range") != "bytes 2-5/10" {
		t.Fatalf("range: %d %s %v", w.Code, w.Body.String(), w.Header())
	}
	for _, name := range []string{"movie.mp4?download=1", "page.html", "page.xht", "picture.svg", "picture.svgz", "document.pdf", "unknown"} {
		w := request(s, http.MethodGet, "/api/v1/stream/media/"+name, nil, nil)
		if w.Code != 200 || !strings.HasPrefix(w.Header().Get("Content-Disposition"), "attachment;") || w.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Fatalf("attachment %s: %d %v", name, w.Code, w.Header())
		}
	}
	for _, name := range []string{"movie.mp4", "sound.mp3", "photo.jpg", "text.txt"} {
		w := request(s, http.MethodGet, "/api/v1/stream/media/"+name, nil, nil)
		if w.Code != 200 || w.Header().Get("Content-Disposition") != "" || w.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Fatalf("inline %s: %d %v", name, w.Code, w.Header())
		}
	}
	w = request(s, http.MethodGet, "/api/v1/stream/media/unknown", nil, nil)
	if w.Header().Get("Content-Type") != "application/octet-stream" {
		t.Fatalf("unknown MIME: %v", w.Header())
	}
	outside := t.TempDir()
	writeFile(t, outside, "private.mp4", "private")
	if err := os.Symlink(filepath.Join(outside, "private.mp4"), filepath.Join(dir, "outside.mp4")); err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{"/api/v1/stream/media/../private.mp4", "/api/v1/stream/media/%2e%2e/private.mp4", "/api/v1/stream/media/outside.mp4", "/api/v1/stream/media/.relay-part-hidden", "/api/v1/browse?root=media&path=.."} {
		w := request(s, http.MethodGet, target, nil, nil)
		if w.Code < 400 {
			t.Fatalf("traversal %s: %d", target, w.Code)
		}
	}
	w = request(s, http.MethodGet, "/api/v1/browse?root=media", nil, nil)
	if w.Code != 200 || strings.Contains(w.Body.String(), ".relay-part-hidden") {
		t.Fatalf("browse: %d %s", w.Code, w.Body.String())
	}
}

func TestSymlinkAliases(t *testing.T) {
	s, dir := newTestServer(t, "", false)
	s.thumbs, s.zips = testThumb{}, testZip{}
	writeFile(t, dir, ".hidden/photo.jpg", "private")
	writeFile(t, dir, "folder/.relay-part-hidden", "staging")
	writeFile(t, dir, "folder/regular.jpg", "visible")
	for alias, target := range map[string]string{
		"photo.jpg":               ".hidden/photo.jpg",
		"staging.jpg":             "folder/.relay-part-hidden",
		"regular.jpg":             "folder/regular.jpg",
		"folder/nested":           ".hidden",
		"folder/nested-staging":   "folder/.relay-part-hidden",
		"visible-directory-alias": "folder",
	} {
		if err := os.Symlink(filepath.Join(dir, target), filepath.Join(dir, alias)); err != nil {
			t.Fatal(err)
		}
	}
	for _, rel := range []string{"photo.jpg", "staging.jpg", "regular.jpg", "folder/nested/photo.jpg", "folder/nested-staging", "visible-directory-alias/regular.jpg"} {
		for _, route := range []string{"stream", "thumb"} {
			w := request(s, "GET", "/api/v1/"+route+"/media/"+rel, nil, nil)
			if w.Code != 404 {
				t.Fatalf("%s symlink %s: %d", route, rel, w.Code)
			}
		}
	}
	for _, rel := range []string{"folder/nested", "visible-directory-alias"} {
		for _, route := range []string{"browse", "zip"} {
			w := request(s, "GET", "/api/v1/"+route+"?root=media&path="+url.QueryEscape(rel), nil, nil)
			if w.Code != 404 {
				t.Fatalf("%s symlink %s: %d", route, rel, w.Code)
			}
		}
	}
}

func TestAuthAndSigning(t *testing.T) {
	s, dir := newTestServer(t, "1234", false)
	writeFile(t, dir, "movie.mp4", "movie")
	writeFile(t, dir, "Show/Season 1/S01E01.mp4", "episode")
	if _, err := s.indexer.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	if w := request(s, "GET", "/api/v1/info", nil, nil); w.Code != 200 || !strings.Contains(w.Body.String(), `"authenticated":false`) {
		t.Fatalf("public info: %d %s", w.Code, w.Body.String())
	}
	if w := request(s, "GET", "/api/v1/library", nil, nil); w.Code != 401 {
		t.Fatalf("library auth: %d", w.Code)
	}
	var cookie *http.Cookie
	for i := 0; i < 6; i++ {
		w := request(s, "POST", "/api/v1/auth", strings.NewReader(`{"pin":"1234"}`), nil)
		if w.Code != 200 || len(w.Result().Cookies()) != 1 {
			t.Fatalf("login %d: %d %s", i, w.Code, w.Body.String())
		}
		cookie = w.Result().Cookies()[0]
	}
	decoded, err := base64.RawURLEncoding.DecodeString(cookie.Value)
	if err != nil || len(decoded) != 32 || cookie.Name != sessionCookie || !cookie.HttpOnly || cookie.SameSite != http.SameSiteLaxMode || cookie.Path != "/" || cookie.Secure {
		t.Fatalf("session cookie: %v", cookie)
	}
	w := request(s, "GET", "/api/v1/library", nil, cookie)
	var snapshot library.Snapshot
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &snapshot) != nil || len(snapshot.Movies) != 1 || len(snapshot.Shows) != 1 {
		t.Fatalf("library: %d %s", w.Code, w.Body.String())
	}
	for _, item := range []library.MediaItem{snapshot.Movies[0], snapshot.Shows[0].Seasons[0].Episodes[0]} {
		u, err := url.Parse(item.ExternalStreamURL)
		if err != nil {
			t.Fatal(err)
		}
		expiry, _ := strconv.ParseInt(u.Query().Get("exp"), 10, 64)
		// Expiry is rounded down to keep links stable between refetches.
		shortest := int64((streamLifetime - linkRounding) / time.Second)
		if remaining := expiry - time.Now().Unix(); remaining < shortest-2 || remaining > 21600 {
			t.Fatalf("expiry: %d", remaining)
		}
		if w := request(s, "GET", item.ExternalStreamURL, nil, nil); w.Code != 200 {
			t.Fatalf("token stream: %d %s", w.Code, w.Body.String())
		}
		if strings.Contains(RedactURL(u), u.Query().Get("t")) || !strings.Contains(RedactURL(u), "REDACTED") {
			t.Fatalf("redaction: %s", RedactURL(u))
		}
	}
	original := s.indexer.Snapshot()
	if original.Movies[0].ExternalStreamURL != "" || original.Shows[0].Seasons[0].Episodes[0].ExternalStreamURL != "" {
		t.Fatal("snapshot mutated")
	}
	item := snapshot.Movies[0]
	expired := s.signedURL(item.StreamURL, item.RootID, item.RelPath, time.Now().Add(-time.Second).Unix())
	wrongNode := New(&config.Config{NodeID: "other"}, s.roots, s.indexer, InfoProvider{}, nil, nil)
	wrongNode.secret = s.secret
	wrongIdentity := wrongNode.signedURL(item.StreamURL, item.RootID, item.RelPath, time.Now().Add(time.Minute).Unix())
	for _, target := range []string{expired, wrongIdentity, strings.Replace(item.ExternalStreamURL, "movie.mp4", "Show/Season%201/S01E01.mp4", 1),
		s.signedURL(item.StreamURL, "other", item.RelPath, time.Now().Add(time.Minute).Unix()), strings.Replace(item.ExternalStreamURL, "/stream/", "/thumb/", 1)} {
		if w := request(s, "GET", target, nil, nil); w.Code != 401 {
			t.Fatalf("invalid token status %d for %s", w.Code, target)
		}
	}
	if redacted := RedactURL(&url.URL{Path: "/path", RawQuery: "t=secret;invalid"}); strings.Contains(redacted, "secret") {
		t.Fatalf("malformed query leak: %s", redacted)
	}
	for i := 0; i < 6; i++ {
		w := request(s, "POST", "/api/v1/auth", strings.NewReader(`{"pin":"wrong"}`), nil)
		want := 401
		if i == 5 {
			want = 429
		}
		if w.Code != want {
			t.Fatalf("attempt %d: %d (%s)", i, w.Code, w.Body.String())
		}
	}
	w = request(s, "POST", "/api/v1/auth/logout", nil, cookie)
	if w.Code != 200 || w.Result().Cookies()[0].MaxAge != -1 || request(s, "GET", "/api/v1/library", nil, cookie).Code != 401 {
		t.Fatal("logout did not invalidate session")
	}
}

func TestSessionLifetimeAndCapacity(t *testing.T) {
	s, _ := newTestServer(t, "1234", false)
	login := func() *http.Cookie {
		t.Helper()
		r := httptest.NewRequest("POST", "https://relay.local/api/v1/auth", strings.NewReader(`{"pin":"1234"}`))
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		cookies := w.Result().Cookies()
		if w.Code != 200 || len(cookies) != 1 || !cookies[0].Secure {
			t.Fatalf("TLS login: %d %v", w.Code, cookies)
		}
		return cookies[0]
	}
	expired := login()
	s.sessions[expired.Value] = time.Now().Add(-24 * time.Hour)
	if w := request(s, "GET", "/api/v1/library", nil, expired); w.Code != 401 {
		t.Fatalf("expired session: %d", w.Code)
	}
	oldest := login()
	s.sessions[oldest.Value] = time.Now().Add(-23 * time.Hour)
	for i := 0; i < 126; i++ {
		login()
	}
	// An expired entry is removed before applying the capacity limit.
	expired = login()
	s.sessions[expired.Value] = time.Now().Add(-24 * time.Hour)
	login()
	if len(s.sessions) != 128 || request(s, "GET", "/api/v1/library", nil, oldest).Code != 200 {
		t.Fatal("expired entry should be pruned before evicting oldest session")
	}
	newest := login()
	if len(s.sessions) != 128 || request(s, "GET", "/api/v1/library", nil, oldest).Code != 401 || request(s, "GET", "/api/v1/library", nil, newest).Code != 200 {
		t.Fatal("session capacity or eviction failed")
	}
	r := httptest.NewRequest("POST", "https://relay.local/api/v1/auth/logout", nil)
	r.AddCookie(newest)
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	cookies := w.Result().Cookies()
	if w.Code != 200 || len(cookies) != 1 || !cookies[0].Secure || cookies[0].MaxAge != -1 {
		t.Fatalf("TLS logout: %d %v", w.Code, cookies)
	}
}

func TestHostAndOrigin(t *testing.T) {
	s, _ := newTestServer(t, "", false)
	for _, tc := range []struct{ host, origin, referer string }{
		{"evil.test", "", ""}, {"relay.local", "http://evil.test", ""},
		{"relay.local", "", "http://evil.test/page"}, {"relay.local", "null", ""},
		{"relay.local:8080", "http://relay.local:8081", ""},
	} {
		r := httptest.NewRequest("POST", "http://"+tc.host+"/api/v1/library/refresh", nil)
		if tc.origin != "" {
			r.Header.Set("Origin", tc.origin)
		}
		if tc.referer != "" {
			r.Header.Set("Referer", tc.referer)
		}
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != 403 {
			t.Fatalf("host/origin %+v: %d", tc, w.Code)
		}
	}
	r := httptest.NewRequest("POST", "http://relay.local/api/v1/library/refresh", nil)
	r.Header.Set("Sec-Fetch-Site", "cross-site")
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatalf("cross-site POST: %d", w.Code)
	}
	for _, host := range []string{"localhost:8080", "127.0.0.1:8080", "[::1]:8080", "relay.local"} {
		r := httptest.NewRequest("POST", "http://"+host+"/api/v1/library/refresh", nil)
		r.Header.Set("Origin", "http://"+host)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != 200 {
			t.Fatalf("valid origin %s: %d", host, w.Code)
		}
	}
	if w := request(s, "GET", "/shows/anything", nil, nil); w.Code != 200 || !strings.Contains(w.Body.String(), "<html") {
		t.Fatalf("SPA: %d %s", w.Code, w.Body.String())
	}
}

func multipartUpload(t *testing.T, filename, data, subdir string) (*bytes.Buffer, string) {
	t.Helper()
	var b bytes.Buffer
	w := multipart.NewWriter(&b)
	part, err := w.CreateFormFile("file", filename)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.WriteString(part, data)
	if err := w.WriteField("subdir", subdir); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return &b, w.FormDataContentType()
}

func performUpload(s *Server, data io.Reader, contentType string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("POST", "http://relay.local/api/v1/upload", data)
	r.Header.Set("Content-Type", contentType)
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	return w
}

func TestUpload(t *testing.T) {
	s, dir := newTestServer(t, "", false)
	writeFile(t, dir, "folder/clip.mp4", "existing")
	data, contentType := multipartUpload(t, "clip.mp4", "new", "folder")
	w := performUpload(s, data, contentType)
	if w.Code != 201 || !strings.Contains(w.Body.String(), "folder/clip (1).mp4") {
		t.Fatalf("upload: %d %s", w.Code, w.Body.String())
	}
	for name, want := range map[string]string{"clip.mp4": "existing", "clip (1).mp4": "new"} {
		got, err := os.ReadFile(filepath.Join(dir, "folder", name))
		if err != nil || string(got) != want {
			t.Fatalf("published %s: %s %v", name, got, err)
		}
	}
	data, contentType = multipartUpload(t, "aborted.mp4", "partial", "")
	truncated := data.Bytes()[:data.Len()-80]
	w = performUpload(s, bytes.NewReader(truncated), contentType)
	if w.Code < 400 {
		t.Fatalf("truncated upload: %d", w.Code)
	}
	data, contentType = multipartUpload(t, "escape.mp4", "data", "../outside")
	if w := performUpload(s, data, contentType); w.Code != 400 {
		t.Fatalf("invalid subdir: %d", w.Code)
	}
	s.MaxUploadBytes = 100
	data, contentType = multipartUpload(t, "large.mp4", strings.Repeat("x", 200), "")
	if w := performUpload(s, data, contentType); w.Code != 413 {
		t.Fatalf("upload size: %d", w.Code)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 || entries[0].Name() != "folder" {
		t.Fatalf("staging cleanup: %v %v", entries, err)
	}
	readOnly, _ := newTestServer(t, "", true)
	data, contentType = multipartUpload(t, "clip.mp4", "new", "")
	if w := performUpload(readOnly, data, contentType); w.Code != 403 || !strings.Contains(w.Body.String(), "read_only") {
		t.Fatalf("read-only: %d %s", w.Code, w.Body.String())
	}
	readOnly.cfg.ReadOnly = false
	readOnly.cfg.UploadRootID = ""
	data, contentType = multipartUpload(t, "clip.mp4", "new", "")
	if w := performUpload(readOnly, data, contentType); w.Code != 403 || !strings.Contains(w.Body.String(), "read_only") {
		t.Fatalf("no upload root: %d %s", w.Code, w.Body.String())
	}
}

type uploadProbeReader struct {
	io.Reader
	probe func()
}

func (r *uploadProbeReader) Read(p []byte) (int, error) {
	if r.probe != nil {
		r.probe()
		r.probe = nil
	}
	return r.Reader.Read(p)
}

func TestUploadStagesInDestination(t *testing.T) {
	for _, useQuery := range []bool{false, true} {
		t.Run(strconv.FormatBool(useQuery), func(t *testing.T) {
			s, dir := newTestServer(t, "", false)
			folder := filepath.Join(dir, "folder")
			if err := os.Mkdir(folder, 0700); err != nil {
				t.Fatal(err)
			}
			var body bytes.Buffer
			writer := multipart.NewWriter(&body)
			target := "/api/v1/upload"
			if useQuery {
				target += "?subdir=folder"
			} else if err := writer.WriteField("subdir", "folder"); err != nil {
				t.Fatal(err)
			}
			part, err := writer.CreateFormFile("file", "clip.mp4")
			if err != nil {
				t.Fatal(err)
			}
			content := strings.Repeat("data", 4096)
			if _, err := io.WriteString(part, content); err != nil {
				t.Fatal(err)
			}
			split := body.Len()
			if err := writer.Close(); err != nil {
				t.Fatal(err)
			}
			probed := false
			probe := &uploadProbeReader{Reader: bytes.NewReader(body.Bytes()[split:]), probe: func() {
				probed = true
				entries, err := os.ReadDir(dir)
				if err != nil || len(entries) != 1 || entries[0].Name() != "folder" {
					t.Errorf("root during upload: %v %v", entries, err)
				}
				entries, err = os.ReadDir(folder)
				if err != nil || len(entries) != 1 || !strings.HasPrefix(entries[0].Name(), ".relay-part-") {
					t.Errorf("destination during upload: %v %v", entries, err)
				}
			}}
			r := httptest.NewRequest("POST", "http://relay.local"+target, io.MultiReader(bytes.NewReader(body.Bytes()[:split]), probe))
			r.Header.Set("Content-Type", writer.FormDataContentType())
			w := httptest.NewRecorder()
			s.ServeHTTP(w, r)
			if !probed || w.Code != 201 {
				t.Fatalf("upload: probed=%v status=%d body=%s", probed, w.Code, w.Body.String())
			}
			entries, err := os.ReadDir(folder)
			if err != nil || len(entries) != 1 || entries[0].Name() != "clip.mp4" {
				t.Fatalf("destination after upload: %v %v", entries, err)
			}
			got, err := os.ReadFile(filepath.Join(folder, "clip.mp4"))
			if err != nil || string(got) != content {
				t.Fatalf("published content: %d bytes, %v", len(got), err)
			}
		})
	}
}

func TestUploadMultipartLimits(t *testing.T) {
	for _, fieldCount := range []int{0, maxUploadParts} {
		t.Run(strconv.Itoa(fieldCount), func(t *testing.T) {
			s, dir := newTestServer(t, "", false)
			var body bytes.Buffer
			writer := multipart.NewWriter(&body)
			for i := 0; i < fieldCount; i++ {
				if err := writer.WriteField("subdir", ""); err != nil {
					t.Fatal(err)
				}
			}
			fileCount := 1
			if fieldCount == 0 {
				fileCount = maxUploadFiles + 1
			}
			for i := 0; i < fileCount; i++ {
				part, err := writer.CreateFormFile("file", "clip.mp4")
				if err != nil {
					t.Fatal(err)
				}
				if _, err := io.WriteString(part, "clip"); err != nil {
					t.Fatal(err)
				}
			}
			if err := writer.Close(); err != nil {
				t.Fatal(err)
			}
			w := performUpload(s, &body, writer.FormDataContentType())
			if w.Code != 400 {
				t.Fatalf("multipart limits: %d %s", w.Code, w.Body.String())
			}
			entries, err := os.ReadDir(dir)
			if err != nil || len(entries) != 0 {
				t.Fatalf("staging cleanup: %v %v", entries, err)
			}
		})
	}
}

func TestUploadRejectsSymlinkDirectory(t *testing.T) {
	s, dir := newTestServer(t, "", false)
	writeFile(t, dir, "folder/nested/existing.mp4", "existing")
	if err := os.Symlink("folder", filepath.Join(dir, "alias")); err != nil {
		t.Fatal(err)
	}
	for _, subdir := range []string{"alias", "alias/nested"} {
		body, contentType := multipartUpload(t, "clip.mp4", "new", subdir)
		w := performUpload(s, body, contentType)
		if w.Code != 400 {
			t.Fatalf("symlink directory %s: %d %s", subdir, w.Code, w.Body.String())
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 2 {
		t.Fatalf("staging cleanup: %v %v", entries, err)
	}
	entries, err = os.ReadDir(filepath.Join(dir, "folder", "nested"))
	if err != nil || len(entries) != 1 || entries[0].Name() != "existing.mp4" {
		t.Fatalf("symlink destination: %v %v", entries, err)
	}
}

func TestUploadCleanupAfterDirectorySubstitution(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows refuses to rename a directory that is held open")
	}
	s, dir := newTestServer(t, "", false)
	folder := filepath.Join(dir, "folder")
	original := filepath.Join(dir, "original")
	other := filepath.Join(dir, "other")
	for _, name := range []string{folder, other} {
		if err := os.Mkdir(name, 0700); err != nil {
			t.Fatal(err)
		}
	}
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile("file", "clip.mp4")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(part, strings.Repeat("data", 4096)); err != nil {
		t.Fatal(err)
	}
	split := body.Len()
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	var sentinel string
	probe := &uploadProbeReader{Reader: bytes.NewReader(body.Bytes()[split:]), probe: func() {
		entries, err := os.ReadDir(folder)
		if err != nil || len(entries) != 1 || !strings.HasPrefix(entries[0].Name(), ".relay-part-") {
			t.Fatalf("expected staging file: %v %v", entries, err)
		}
		sentinel = entries[0].Name()
		if err := os.Rename(folder, original); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("other", folder); err != nil {
			t.Fatal(err)
		}
		writeFile(t, other, sentinel, "sentinel")
	}}
	r := httptest.NewRequest("POST", "http://relay.local/api/v1/upload?subdir=folder", io.MultiReader(bytes.NewReader(body.Bytes()[:split]), probe))
	r.Header.Set("Content-Type", writer.FormDataContentType())
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	if w.Code != 400 {
		t.Fatalf("replaced directory: %d %s", w.Code, w.Body.String())
	}
	entries, err := os.ReadDir(original)
	if err != nil || len(entries) != 0 {
		t.Fatalf("original stage cleanup: %v %v", entries, err)
	}
	got, err := os.ReadFile(filepath.Join(other, sentinel))
	if err != nil || string(got) != "sentinel" {
		t.Fatalf("substituted directory sentinel: %s %v", got, err)
	}
}

func TestUploadCopyFallback(t *testing.T) {
	for _, err := range []error{errors.ErrUnsupported, syscall.ENOTSUP, syscall.EOPNOTSUPP, syscall.EPERM, syscall.EXDEV} {
		wrapped := &os.LinkError{Op: "link", Old: "stage", New: "clip.mp4", Err: err}
		if !linkUnsupported(wrapped) {
			t.Errorf("expected fallback for %v", wrapped)
		}
	}
	if linkUnsupported(os.ErrExist) {
		t.Fatal("collision must retry")
	}
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	writeFile(t, dir, ".relay-part-stage", "new")
	writeFile(t, dir, "clip.mp4", "existing")
	item := stagedUpload{root: root, stage: ".relay-part-stage"}
	if err := copyUpload(context.Background(), item, root, "clip.mp4"); !errors.Is(err, os.ErrExist) {
		t.Fatalf("copy collision: %v", err)
	}
	got, err := root.ReadFile("clip.mp4")
	if err != nil || string(got) != "existing" {
		t.Fatalf("existing file: %s %v", got, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := copyUpload(ctx, item, root, "canceled.mp4"); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled copy: %v", err)
	}
	if _, err := root.Lstat("canceled.mp4"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("canceled copy cleanup: %v", err)
	}
	if err := copyUpload(context.Background(), item, root, "clip (1).mp4"); err != nil {
		t.Fatal(err)
	}
	got, err = root.ReadFile("clip (1).mp4")
	if err != nil || string(got) != "new" {
		t.Fatalf("copied file: %s %v", got, err)
	}
}

func TestConcurrentUploads(t *testing.T) {
	s, dir := newTestServer(t, "", false)
	const count = 8
	var group sync.WaitGroup
	for i := 0; i < count; i++ {
		data, contentType := multipartUpload(t, "clip.mp4", strconv.Itoa(i), "")
		group.Add(1)
		go func() {
			defer group.Done()
			w := performUpload(s, data, contentType)
			if w.Code != 201 {
				t.Errorf("concurrent upload: %d %s", w.Code, w.Body.String())
			}
		}()
	}
	group.Wait()
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != count {
		t.Fatalf("published files: %v %v", entries, err)
	}
	contents := map[string]bool{}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".") {
			t.Fatalf("staging file remains: %s", entry.Name())
		}
		content, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		if err != nil {
			t.Fatal(err)
		}
		contents[string(content)] = true
	}
	if len(contents) != count {
		t.Fatalf("upload overwritten: %v", contents)
	}
	deadline := time.Now().Add(5 * time.Second)
	for len(s.indexer.Snapshot().Movies) != count && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if got := len(s.indexer.Snapshot().Movies); got != count {
		t.Fatalf("async refresh indexed %d of %d files", got, count)
	}
}

type cancelReader struct {
	r      io.Reader
	cancel context.CancelFunc
	read   int
}

func (r *cancelReader) Read(p []byte) (int, error) {
	n, err := r.r.Read(p)
	r.read += n
	if r.read > 4096 {
		r.cancel()
	}
	return n, err
}

func TestCanceledUpload(t *testing.T) {
	s, dir := newTestServer(t, "", false)
	data, contentType := multipartUpload(t, "cancel.mp4", strings.Repeat("x", 10000), "")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r := httptest.NewRequest("POST", "http://relay.local/api/v1/upload", &cancelReader{r: data, cancel: cancel}).WithContext(ctx)
	r.Header.Set("Content-Type", contentType)
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 0 || w.Code == 201 {
		t.Fatalf("canceled upload: %d %v %v", w.Code, entries, err)
	}
}

type testThumb struct{}

func (testThumb) GetThumbnail(_ context.Context, _ *os.Root, rootID, rel string) ([]byte, error) {
	if rootID == "media" {
		return []byte{0xff, 0xd8, 0xff, 0xd9}, nil
	}
	return nil, os.ErrNotExist
}

type testZip struct{}

func (testZip) StreamDir(_ context.Context, w io.Writer, _ *os.Root, rel string) error {
	_, err := io.WriteString(w, rel)
	return err
}

func TestProviderRoutes(t *testing.T) {
	s, dir := newTestServer(t, "", false)
	s.thumbs, s.zips = testThumb{}, testZip{}
	writeFile(t, dir, "folder/file", "contents")
	writeFile(t, dir, "photo.jpg", "photo")
	w := request(s, "GET", "/api/v1/thumb/media/photo.jpg", nil, nil)
	if w.Code != 200 || w.Header().Get("Content-Type") != "image/jpeg" || w.Header().Get("Cache-Control") != "public, max-age=86400" {
		t.Fatalf("thumbnail: %d %v", w.Code, w.Header())
	}
	if w := request(s, "GET", "/api/v1/thumb/media/missing.jpg", nil, nil); w.Code != 404 {
		t.Fatalf("missing thumb: %d", w.Code)
	}
	w = request(s, "GET", "/api/v1/zip?root=media&path=folder", nil, nil)
	if w.Code != 200 || w.Header().Get("Content-Type") != "application/zip" || !strings.Contains(w.Header().Get("Content-Disposition"), "folder.zip") || w.Body.String() != "folder" {
		t.Fatalf("zip: %d %v %s", w.Code, w.Header(), w.Body.String())
	}
}

func TestProtectedThumbnailCache(t *testing.T) {
	s, dir := newTestServer(t, "1234", false)
	s.thumbs = testThumb{}
	writeFile(t, dir, "photo.jpg", "photo")
	w := request(s, "GET", "/api/v1/thumb/media/photo.jpg", nil, nil)
	if w.Code != 401 || w.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("unauthenticated protected thumbnail: %d %v", w.Code, w.Header())
	}
	w = request(s, "POST", "/api/v1/auth", strings.NewReader(`{"pin":"1234"}`), nil)
	cookie := w.Result().Cookies()[0]
	w = request(s, "GET", "/api/v1/thumb/media/photo.jpg", nil, cookie)
	if w.Code != 200 || w.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("protected thumbnail: %d %v", w.Code, w.Header())
	}
	w = request(s, "GET", "/api/v1/thumb/media/missing.jpg", nil, cookie)
	if w.Code != 404 || w.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("missing protected thumbnail: %d %v", w.Code, w.Header())
	}
}

func loopbackRequest(s *Server, method, target string, body io.Reader) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "http://localhost:8080"+target, body)
	r.RemoteAddr = "127.0.0.1:12345"
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	return w
}

func decodeResponse[T any](t *testing.T, w *httptest.ResponseRecorder, status int) T {
	t.Helper()
	var result T
	if w.Code != status {
		t.Fatalf("response: got %d, want %d: %s", w.Code, status, w.Body.String())
	}
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	return result
}

func TestLoopbackAdminAndInfo(t *testing.T) {
	s, _ := newTestServer(t, "1234", false)
	endpoints := []struct{ method, path string }{
		{"GET", "/config"}, {"POST", "/roots"}, {"DELETE", "/roots/media"},
		{"POST", "/settings"}, {"GET", "/fs"}, {"GET", "/peers"},
		{"POST", "/peers/pair-code"}, {"POST", "/peers/pair"}, {"DELETE", "/peers/other"},
		{"POST", "/shutdown"},
	}
	for _, client := range []struct {
		addr, host string
		local      bool
	}{
		{"192.168.1.10:1234", "localhost:8080", false},
		{"127.0.0.1:1234", "192.168.1.10:8080", false},
		{"127.0.0.1:1234", "relay.local", false},
		{"127.0.0.1:1234", "localhost:8080", true},
		{"127.0.0.1:1234", "127.0.0.1:8080", true},
		{"[::1]:1234", "[::1]:8080", true},
	} {
		send := func(method, target string) *httptest.ResponseRecorder {
			r := httptest.NewRequest(method, "http://"+client.host+target, nil)
			r.RemoteAddr = client.addr
			r.Header.Set("X-Forwarded-For", "127.0.0.1")
			r.Header.Set("X-Forwarded-Host", "localhost")
			w := httptest.NewRecorder()
			s.ServeHTTP(w, r)
			return w
		}
		info := decodeResponse[struct {
			IsLocalHost bool `json:"isLocalHost"`
		}](t, send("GET", "/api/v1/info"), 200)
		if info.IsLocalHost != client.local {
			t.Fatalf("local host for %+v: %v", client, info.IsLocalHost)
		}
		if client.local {
			if w := send("GET", "/api/v1/admin/config"); w.Code != 200 {
				t.Fatalf("local admin: %d", w.Code)
			}
			continue
		}
		for _, endpoint := range endpoints {
			if w := send(endpoint.method, "/api/v1/admin"+endpoint.path); w.Code != 403 {
				t.Fatalf("admin %+v from %+v: %d", endpoint, client, w.Code)
			}
		}
	}
	for _, header := range []struct{ name, value string }{{"Origin", "http://evil.test"}, {"Sec-Fetch-Site", "cross-site"}} {
		for _, path := range []string{"/roots/media", "/peers/other"} {
			r := httptest.NewRequest("DELETE", "http://localhost:8080/api/v1/admin"+path, nil)
			r.RemoteAddr = "127.0.0.1:1234"
			r.Header.Set(header.name, header.value)
			w := httptest.NewRecorder()
			s.ServeHTTP(w, r)
			if w.Code != 403 {
				t.Fatalf("cross-site DELETE %s with %+v: %d", path, header, w.Code)
			}
		}
	}
}

func TestSettingsRefusedOnSharedPort(t *testing.T) {
	s, _ := newConfiguredTestServer(t, "node", "")
	s.SettingsPort = 18080
	// Settings must be refused on the shared port even for local requests.
	send := func(handler http.Handler, method, target string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "http://localhost:8080"+target, nil)
		r.RemoteAddr = "127.0.0.1:12345"
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	for _, endpoint := range []struct{ method, path string }{
		{"GET", "/config"}, {"GET", "/fs"}, {"GET", "/peers"}, {"POST", "/peers/pair-code"}, {"POST", "/shutdown"}, {"GET", ""},
	} {
		if w := send(s.Handler(), endpoint.method, "/api/v1/admin"+endpoint.path); w.Code != 403 {
			t.Fatalf("%+v on the shared port: %d", endpoint, w.Code)
		}
	}
	if w := send(s.SettingsHandler(), "POST", "/api/v1/admin/peers/pair-code"); w.Code != 200 {
		t.Fatalf("pairing code on the settings port: %d", w.Code)
	}
	for _, tc := range []struct {
		handler http.Handler
		want    int
	}{{s.Handler(), 18080}, {s.SettingsHandler(), 0}} {
		info := decodeResponse[struct {
			IsLocalHost  bool `json:"isLocalHost"`
			SettingsPort int  `json:"settingsPort"`
		}](t, send(tc.handler, "GET", "/api/v1/info"), 200)
		if !info.IsLocalHost || info.SettingsPort != tc.want {
			t.Fatalf("info: %+v, want port %d", info, tc.want)
		}
	}
}

func TestSettingsPortServesOnlySettings(t *testing.T) {
	s, _ := newConfiguredTestServer(t, "node", "")
	for path, want := range map[string]int{
		"/": 200, "/api/v1/info": 200, "/api/v1/admin/config": 200,
		"/api": 404, "/api/v1/library": 404, "/api/v1/browse": 404, "/api/v1/zip": 404, "/api/v1/stream/x": 404,
		"/api/v1/thumb/x": 404, "/api/v1/subtitles/x": 404, "/api/v1/peer/library": 404, "/api/v1/upload": 404,
	} {
		r := httptest.NewRequest("GET", "http://localhost:18080"+path, nil)
		r.RemoteAddr = "127.0.0.1:12345"
		w := httptest.NewRecorder()
		s.SettingsHandler().ServeHTTP(w, r)
		if w.Code != want {
			t.Errorf("%s: %d, want %d", path, w.Code, want)
		}
		if w.Header().Get("X-Frame-Options") != "DENY" || w.Header().Get("Content-Security-Policy") != "frame-ancestors 'none'" {
			t.Errorf("%s can be framed: %v", path, w.Header())
		}
	}
}

func TestAdminShutdown(t *testing.T) {
	s, _ := newTestServer(t, "1234", false)
	called := make(chan struct{}, 1)
	s.OnShutdown = func() { called <- struct{}{} }
	const path = "/api/v1/admin/shutdown"
	for _, header := range []struct{ name, value string }{
		{"Origin", "http://evil.test"}, {"Sec-Fetch-Site", "cross-site"},
	} {
		r := httptest.NewRequest(http.MethodPost, "http://localhost:8080"+path, nil)
		r.RemoteAddr = "127.0.0.1:12345"
		r.Header.Set(header.name, header.value)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != http.StatusForbidden {
			t.Fatalf("cross-origin shutdown with %+v: %d", header, w.Code)
		}
	}
	if w := loopbackRequest(s, http.MethodGet, path, nil); w.Code != http.StatusMethodNotAllowed || w.Header().Get("Allow") != http.MethodPost {
		t.Fatalf("GET shutdown: %d %v", w.Code, w.Header())
	}
	select {
	case <-called:
		t.Fatal("rejected request triggered shutdown")
	case <-time.After(200 * time.Millisecond):
	}
	w := loopbackRequest(s, http.MethodPost, path, nil)
	result := decodeResponse[struct {
		OK bool `json:"ok"`
	}](t, w, http.StatusOK)
	if !result.OK || !w.Flushed {
		t.Fatalf("shutdown response: %s, flushed: %v", w.Body.String(), w.Flushed)
	}
	select {
	case <-called:
	case <-time.After(time.Second):
		t.Fatal("shutdown callback was not invoked")
	}
}

func newConfiguredTestServer(t *testing.T, node, pin string) (*Server, string) {
	t.Helper()
	dir := t.TempDir()
	rootDir := filepath.Join(dir, "media")
	if err := os.Mkdir(rootDir, 0700); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{NodeID: node, NodeName: node, Hostname: "relay.local", Port: 8080,
		PIN: pin, UploadRootID: "media", CacheDir: filepath.Join(dir, "cache"),
		Roots: []config.RootConfig{{ID: "media", Name: "Media", Path: rootDir}}}
	path := filepath.Join(dir, "private", "relay.json")
	if err := config.Save(path, cfg); err != nil {
		t.Fatal(err)
	}
	roots, err := config.NewRootManager(cfg)
	if err != nil {
		t.Fatal(err)
	}
	s := New(cfg, roots, library.NewIndexer(cfg, roots), InfoProvider{}, testThumb{}, testZip{})
	s.ConfigPath = path
	if _, err := s.LoadIdentity(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		s.refreshMu.Lock()
		for s.refreshCurrent != nil {
			done := s.refreshCurrent.done
			s.refreshMu.Unlock()
			<-done
			s.refreshMu.Lock()
		}
		s.refreshMu.Unlock()
		s.probes.Wait()
		_ = roots.Close()
	})
	return s, rootDir
}

func TestAdminRootLifecycleAndSettings(t *testing.T) {
	s, dir := newConfiguredTestServer(t, "node", "1234")
	login := request(s, "POST", "/api/v1/auth", strings.NewReader(`{"pin":"1234"}`), nil)
	if login.Code != 200 || len(login.Result().Cookies()) != 1 {
		t.Fatalf("login: %d", login.Code)
	}
	cookie := login.Result().Cookies()[0]
	second := t.TempDir()
	writeFile(t, second, "added.mp4", "test")
	addRoot := func(path string) *httptest.ResponseRecorder {
		payload, err := json.Marshal(map[string]string{"path": path, "name": "Added"})
		if err != nil {
			t.Fatal(err)
		}
		return loopbackRequest(s, "POST", "/api/v1/admin/roots", bytes.NewReader(payload))
	}
	for _, forbidden := range []string{filepath.Dir(s.ConfigPath), filepath.Dir(dir), filepath.Join(second, "missing"), filepath.Join(second, "added.mp4")} {
		if w := addRoot(forbidden); w.Code < 400 || w.Code >= 500 {
			t.Fatalf("invalid root %s: %d %s", forbidden, w.Code, w.Body.String())
		}
	}
	if err := os.MkdirAll(s.configSnapshot().CacheDir, 0700); err != nil {
		t.Fatal(err)
	}
	if w := addRoot(s.configSnapshot().CacheDir); w.Code < 400 || w.Code >= 500 {
		t.Fatalf("private cache root: %d %s", w.Code, w.Body.String())
	}
	updated := decodeResponse[config.Config](t, addRoot(second), 201)
	if len(updated.Roots) != 2 || updated.Roots[1].ID == "" {
		t.Fatalf("added roots: %+v", updated.Roots)
	}
	rootID := updated.Roots[1].ID
	waitForMovie := func(want bool) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for {
			snapshot := decodeResponse[library.Snapshot](t, request(s, "GET", "/api/v1/library", nil, cookie), 200)
			found := false
			for _, movie := range snapshot.Movies {
				found = found || movie.RootID == rootID && movie.RelPath == "added.mp4"
			}
			if found == want {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("added movie present: %v, want %v", found, want)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	waitForMovie(true)
	stream := "/api/v1/stream/" + rootID + "/added.mp4"
	if w := request(s, "GET", stream, nil, cookie); w.Code != 200 || w.Body.String() != "test" {
		t.Fatalf("added root stream: %d %s", w.Code, w.Body.String())
	}
	stored, err := config.LoadOrInit(s.ConfigPath)
	if err != nil || len(stored.Roots) != 2 {
		t.Fatalf("persisted roots: %+v %v", stored, err)
	}
	updated = decodeResponse[config.Config](t, loopbackRequest(s, "DELETE", "/api/v1/admin/roots/"+rootID, nil), 200)
	if len(updated.Roots) != 1 || request(s, "GET", stream, nil, cookie).Code != 404 {
		t.Fatal("deleted root is still accessible")
	}
	waitForMovie(false)
	updated = decodeResponse[config.Config](t, loopbackRequest(s, "POST", "/api/v1/admin/settings", strings.NewReader(`{"nodeName":"Renamed","readOnly":true,"pin":"5678"}`)), 200)
	if updated.NodeName != "Renamed" || !updated.ReadOnly {
		t.Fatalf("updated settings: %+v", updated)
	}
	if w := request(s, "GET", "/api/v1/library", nil, cookie); w.Code != 401 {
		t.Fatalf("old session after PIN change: %d", w.Code)
	}
	if w := request(s, "POST", "/api/v1/auth", strings.NewReader(`{"pin":"5678"}`), nil); w.Code != 200 {
		t.Fatalf("new PIN login: %d", w.Code)
	}
	stored, err = config.LoadOrInit(s.ConfigPath)
	if err != nil || len(stored.Roots) != 1 || stored.NodeName != "Renamed" || !stored.ReadOnly || stored.PIN != "5678" {
		t.Fatalf("persisted settings: %+v %v", stored, err)
	}
}

func TestReadOnlyOffPicksUploadFolder(t *testing.T) {
	s, dir := newConfiguredTestServer(t, "node", "1234")
	login := request(s, "POST", "/api/v1/auth", strings.NewReader(`{"pin":"1234"}`), nil)
	if login.Code != 200 || len(login.Result().Cookies()) != 1 {
		t.Fatalf("login: %d", login.Code)
	}
	cookie := login.Result().Cookies()[0]
	mediaID := s.configSnapshot().Roots[0].ID
	settings := func(body string) config.Config {
		t.Helper()
		return decodeResponse[config.Config](t, loopbackRequest(s, "POST", "/api/v1/admin/settings", strings.NewReader(body)), 200)
	}
	uploadStatus := func(name, data string) int {
		t.Helper()
		body, contentType := multipartUpload(t, name, data, "")
		r := httptest.NewRequest("POST", "http://relay.local/api/v1/upload", body)
		r.Header.Set("Content-Type", contentType)
		r.AddCookie(cookie)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		return w.Code
	}

	// Read-only host with no upload folder; switching read-only off picks the first shared root.
	got := settings(`{"readOnly":true,"uploadRootId":""}`)
	if !got.ReadOnly || got.UploadRootID != "" {
		t.Fatalf("read-only start: %+v", got)
	}
	got = settings(`{"readOnly":false}`)
	if got.ReadOnly || got.UploadRootID != mediaID {
		t.Fatalf("read-only off: %+v", got)
	}
	stored, err := config.LoadOrInit(s.ConfigPath)
	if err != nil || stored.UploadRootID != mediaID {
		t.Fatalf("persisted upload root: %+v %v", stored, err)
	}
	if code := uploadStatus("from-readonly.mp4", "new"); code != 201 {
		t.Fatalf("upload after read-only off: %d", code)
	}
	if data, err := os.ReadFile(filepath.Join(dir, "from-readonly.mp4")); err != nil || string(data) != "new" {
		t.Fatalf("published upload: %s %v", data, err)
	}

	// A user who disabled uploads stays disabled: no folder is picked on later settings requests.
	settings(`{"uploadRootId":""}`)
	if got = settings(`{"readOnly":false}`); got.UploadRootID != "" {
		t.Fatalf("already writable, folder picked: %+v", got)
	}
	if got = settings(`{"nodeName":"Renamed"}`); got.UploadRootID != "" || got.NodeName != "Renamed" {
		t.Fatalf("rename picked folder: %+v", got)
	}
	if got = settings(`{"readOnly":true}`); got.UploadRootID != "" {
		t.Fatalf("read-only on: %+v", got)
	}
	if got = settings(`{"readOnly":false,"uploadRootId":""}`); got.UploadRootID != "" || got.ReadOnly {
		t.Fatalf("explicit empty upload root not honoured: %+v", got)
	}

	// An upload folder chosen earlier is kept, even when it is not the first root.
	added := t.TempDir()
	payload, err := json.Marshal(map[string]string{"path": added, "name": "Added"})
	if err != nil {
		t.Fatal(err)
	}
	withAdded := decodeResponse[config.Config](t, loopbackRequest(s, "POST", "/api/v1/admin/roots", bytes.NewReader(payload)), 201)
	if len(withAdded.Roots) != 2 {
		t.Fatalf("added root: %+v", withAdded.Roots)
	}
	addedID := withAdded.Roots[1].ID
	settings(`{"readOnly":true,"uploadRootId":"` + addedID + `"}`)
	if got = settings(`{"readOnly":false}`); got.UploadRootID != addedID {
		t.Fatalf("chosen upload folder replaced: %+v", got)
	}

	// No shared roots: switching read-only off changes nothing and does not fail.
	decodeResponse[config.Config](t, loopbackRequest(s, "DELETE", "/api/v1/admin/roots/"+mediaID, nil), 200)
	decodeResponse[config.Config](t, loopbackRequest(s, "DELETE", "/api/v1/admin/roots/"+addedID, nil), 200)
	settings(`{"readOnly":true}`)
	if got = settings(`{"readOnly":false}`); got.UploadRootID != "" || len(got.Roots) != 0 || got.ReadOnly {
		t.Fatalf("no roots: %+v", got)
	}
}

func TestPINChangesRevokeSignedMedia(t *testing.T) {
	s, dir := newConfiguredTestServer(t, "node", "1234")
	writeFile(t, dir, "movie.mp4", "movie")
	path := "/api/v1/stream/media/movie.mp4"
	sign := func() string {
		return s.signedURL(path, "media", "movie.mp4", time.Now().Add(time.Minute).Unix())
	}
	old := sign()
	if w := request(s, "GET", old, nil, nil); w.Code != 200 {
		t.Fatalf("initial signed media: %d", w.Code)
	}
	if w := loopbackRequest(s, "POST", "/api/v1/admin/settings", strings.NewReader(`{"pin":"5678"}`)); w.Code != 200 {
		t.Fatalf("change PIN: %d %s", w.Code, w.Body.String())
	}
	if w := request(s, "GET", old, nil, nil); w.Code != 401 {
		t.Fatalf("old signed media after PIN change: %d", w.Code)
	}
	current := sign()
	if w := request(s, "GET", current, nil, nil); w.Code != 200 {
		t.Fatalf("new signed media: %d", w.Code)
	}
	if w := loopbackRequest(s, "POST", "/api/v1/admin/settings", strings.NewReader(`{"clearPin":true}`)); w.Code != 200 {
		t.Fatalf("clear PIN: %d %s", w.Code, w.Body.String())
	}
	if w := request(s, "GET", current, nil, nil); w.Code != 200 || w.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Fatalf("public media with invalidated signature: %d %v", w.Code, w.Header())
	}
	publicSigned := sign()
	if w := loopbackRequest(s, "POST", "/api/v1/admin/settings", strings.NewReader(`{"pin":"1234"}`)); w.Code != 200 {
		t.Fatalf("set PIN: %d %s", w.Code, w.Body.String())
	}
	for _, endpoint := range []string{old, current, publicSigned} {
		if w := request(s, "GET", endpoint, nil, nil); w.Code != 401 {
			t.Fatalf("old signed media after setting PIN: %d", w.Code)
		}
	}
}

func TestDeletePeerRevokesInboundGrant(t *testing.T) {
	for _, tc := range []struct {
		name       string
		configured bool
	}{
		{"inbound-only", false},
		{"configured", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := newConfiguredTestServer(t, "node", "1234")
			const peerID = "other"
			if tc.configured {
				next := cloneConfig(s.configSnapshot())
				next.Peers = append(next.Peers, config.PeerConfig{ID: peerID, Name: "Other", BaseURL: "http://192.168.1.50:8080", Token: strings.Repeat("a", 64)})
				s.mutationMu.Lock()
				err := s.commitConfig(next, false, false)
				s.mutationMu.Unlock()
				if err != nil {
					t.Fatal(err)
				}
			}
			status, token := grantPeer(t, s, peerID, "Other")
			if status != 200 {
				t.Fatalf("grant: %d", status)
			}
			peerLibrary := func(s *Server, want int) {
				t.Helper()
				if w := tlsRequest(s, "GET", "/api/v1/peer/library", token, "cert "+peerID, nil); w.Code != want {
					t.Fatalf("peer library: %d, want %d", w.Code, want)
				}
			}
			peerLibrary(s, 200)
			endpoint := "/api/v1/admin/peers/" + peerID
			// Make atomic token replacement fail without touching the configured peer.
			tokenPath := s.tokenPath()
			backup := tokenPath + ".backup"
			if err := os.Rename(tokenPath, backup); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(tokenPath, 0700); err != nil {
				t.Fatal(err)
			}
			if w := loopbackRequest(s, "DELETE", endpoint, nil); w.Code != 500 || !strings.Contains(w.Body.String(), "save_failed") {
				t.Fatalf("delete peer with broken token storage: %d %s", w.Code, w.Body.String())
			}
			peerLibrary(s, 200)
			if tc.configured && len(s.configSnapshot().Peers) != 1 {
				t.Fatal("configured peer removed before its grant was revoked")
			}
			if err := os.Remove(tokenPath); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(backup, tokenPath); err != nil {
				t.Fatal(err)
			}
			if w := loopbackRequest(s, "DELETE", endpoint, nil); w.Code != 200 {
				t.Fatalf("delete peer: %d %s", w.Code, w.Body.String())
			}
			peerLibrary(s, 401)
			if w := loopbackRequest(s, "DELETE", endpoint, nil); w.Code != 404 {
				t.Fatalf("delete missing peer: %d", w.Code)
			}
			stored, err := config.LoadOrInit(s.ConfigPath)
			if err != nil || len(stored.Peers) != 0 {
				t.Fatalf("persisted peer config: %+v %v", stored, err)
			}
			restarted := New(stored, s.roots, s.indexer, s.info, testThumb{}, testZip{})
			restarted.ConfigPath = s.ConfigPath
			peerLibrary(restarted, 401)
		})
	}
}

func TestLibraryPicksUpDeletedFiles(t *testing.T) {
	s, dir := newConfiguredTestServer(t, "node", "1234")
	s.rescanAfter, s.rescanWait = time.Hour, 10*time.Second
	for _, name := range []string{"a.mp4", "b.mp4", "c.mp4", "d.mp4"} {
		writeFile(t, dir, name, "movie")
	}
	status, token := grantPeer(t, s, "phone", "Phone")
	if status != 200 {
		t.Fatalf("grant: %d", status)
	}
	login := request(s, "POST", "/api/v1/auth", strings.NewReader(`{"pin":"1234"}`), nil)
	cookie := login.Result().Cookies()[0]
	local := func() library.Snapshot {
		t.Helper()
		return decodeResponse[library.Snapshot](t, request(s, "GET", "/api/v1/library", nil, cookie), 200)
	}
	peer := func() library.Snapshot {
		t.Helper()
		return decodeResponse[library.Snapshot](t, tlsRequest(s, "GET", "/api/v1/peer/library", token, "cert phone", nil), 200)
	}
	remove := func(name string) {
		t.Helper()
		if err := os.Remove(filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	count := func(label string, snapshot library.Snapshot, want int) {
		t.Helper()
		if len(snapshot.Movies) != want {
			t.Fatalf("%s: %d movies, want %d", label, len(snapshot.Movies), want)
		}
	}
	first := local()
	count("never scanned", first, 4)
	remove("a.mp4")
	count("young index", local(), 4)
	count("young peer index", peer(), 4)
	s.rescanAfter = 0
	count("old index", local(), 3)
	remove("b.mp4")
	count("old peer index", peer(), 2)

	// A signed request for a vanished file says so and forces the next rescan.
	s.rescanAfter = time.Hour
	var link string
	for _, movie := range peer().Movies {
		if movie.Name == "c.mp4" {
			link = movie.StreamURL
		}
	}
	remove("c.mp4")
	for _, method := range []string{"HEAD", "GET"} {
		if w := request(s, method, link, nil, nil); w.Code != 404 || w.Header().Get("Access-Control-Allow-Origin") != "*" {
			t.Fatalf("%s vanished file: %d %v", method, w.Code, w.Header())
		}
	}
	count("after a missing file", peer(), 1)
}

func TestDeletePeerRevokesSignedLinks(t *testing.T) {
	s, dir := newConfiguredTestServer(t, "node", "1234")
	writeFile(t, dir, "movie.mp4", "movie")
	status, token := grantPeer(t, s, "phone", "Phone")
	if status != 200 {
		t.Fatalf("grant: %d", status)
	}
	w := tlsRequest(s, "GET", "/api/v1/peer/library", token, "cert phone", nil)
	movie := decodeResponse[library.Snapshot](t, w, 200).Movies[0]
	links := []string{movie.StreamURL, movie.DownloadURL, movie.ThumbURL}
	for _, link := range links {
		if w := request(s, "GET", link, nil, nil); w.Code != 200 {
			t.Fatalf("signed link before removal: %d", w.Code)
		}
	}
	if w := loopbackRequest(s, "DELETE", "/api/v1/admin/peers/phone", nil); w.Code != 200 {
		t.Fatalf("delete peer: %d %s", w.Code, w.Body.String())
	}
	for _, link := range links {
		if w := request(s, "GET", link, nil, nil); w.Code != 401 {
			t.Fatalf("signed link after removal: %d", w.Code)
		}
	}
}

const testSRT = "1\r\n00:00:01,000 --> 00:00:02,500\r\nHello, world!\r\n"

func TestSubtitleAndSignedMediaCORS(t *testing.T) {
	s, dir := newTestServer(t, "1234", false)
	s.thumbs, s.zips = testThumb{}, testZip{}
	writeFile(t, dir, "movie.mp4", "movie")
	writeFile(t, dir, "movie.en.srt", testSRT)
	writeFile(t, dir, "album/photo.jpg", "photo")
	if err := os.Symlink(filepath.Join(dir, "movie.en.srt"), filepath.Join(dir, "alias.srt")); err != nil {
		t.Fatal(err)
	}
	login := request(s, "POST", "/api/v1/auth", strings.NewReader(`{"pin":"1234"}`), nil)
	if login.Code != 200 || len(login.Result().Cookies()) != 1 {
		t.Fatalf("login: %d", login.Code)
	}
	cookie := login.Result().Cookies()[0]
	for _, tc := range []struct{ op, rel, path string }{
		{"stream", "movie.mp4", "/api/v1/stream/media/movie.mp4"},
		{"thumb", "album/photo.jpg", "/api/v1/thumb/media/album/photo.jpg"},
		{"subtitles", "movie.en.srt", "/api/v1/subtitles/media/movie.en.srt"},
		{"zip", "album", "/api/v1/zip?root=media&path=album"},
	} {
		u, err := url.Parse(tc.path)
		if err != nil {
			t.Fatal(err)
		}
		expiry := time.Now().Add(time.Minute).Unix()
		query := u.Query()
		query.Set("exp", strconv.FormatInt(expiry, 10))
		query.Set("t", s.operationSignature(tc.op, "media", tc.rel, expiry))
		u.RawQuery = query.Encode()
		signed := u.String()
		query.Set("t", "invalid")
		u.RawQuery = query.Encode()
		for _, variant := range []struct {
			path   string
			cookie *http.Cookie
			code   int
			cors   bool
		}{
			{tc.path, nil, 401, false}, {tc.path, cookie, 200, false},
			{u.String(), nil, 401, false}, {u.String(), cookie, 200, false},
			{signed, nil, 200, tc.op != "zip"},
		} {
			r := httptest.NewRequest("GET", "http://relay.local"+variant.path, nil)
			r.Header.Set("Origin", "http://192.168.1.20:8080")
			if variant.cookie != nil {
				r.AddCookie(variant.cookie)
			}
			w := httptest.NewRecorder()
			s.ServeHTTP(w, r)
			wantOrigin := ""
			if variant.cors {
				wantOrigin = "*"
			}
			if w.Code != variant.code || w.Header().Get("Access-Control-Allow-Origin") != wantOrigin || w.Header().Get("Access-Control-Allow-Credentials") != "" {
				t.Fatalf("%s auth variant: status %d, headers %+v", tc.op, w.Code, w.Header())
			}
			if tc.op == "subtitles" && w.Code == 200 && (w.Header().Get("Content-Type") != "text/vtt; charset=utf-8" || w.Header().Get("X-Content-Type-Options") != "nosniff" || w.Body.String() != "WEBVTT\n\n00:00:01.000 --> 00:00:02.500\nHello, world!\n") {
				t.Fatalf("subtitle: %v %q", w.Header(), w.Body.String())
			}
		}
		if tc.op == "subtitles" {
			if w := request(s, "HEAD", signed, nil, nil); w.Code != 200 || w.Body.Len() != 0 || w.Header().Get("Content-Type") != "text/vtt; charset=utf-8" || w.Header().Get("Access-Control-Allow-Origin") != "*" || w.Header().Get("Access-Control-Allow-Credentials") != "" {
				t.Fatalf("subtitle HEAD: %d %v %q", w.Code, w.Header(), w.Body.String())
			}
			if w := request(s, "GET", strings.Replace(signed, "/subtitles/", "/stream/", 1), nil, nil); w.Code != 401 {
				t.Fatalf("subtitle token replayed on stream: %d", w.Code)
			}
		}
		if tc.op == "stream" {
			if w := request(s, "GET", signed+"&download=1", nil, nil); w.Code != 401 {
				t.Fatalf("stream token replayed on download: %d", w.Code)
			}
		}
	}
	for _, rel := range []string{"../movie.en.srt", "%2e%2e/movie.en.srt", "alias.srt", "movie.mp4"} {
		if w := request(s, "GET", "/api/v1/subtitles/media/"+rel, nil, cookie); w.Code < 400 {
			t.Fatalf("invalid subtitle %s: %d", rel, w.Code)
		}
	}
	open, openDir := newTestServer(t, "", false)
	open.thumbs, open.zips = testThumb{}, testZip{}
	writeFile(t, openDir, "movie.mp4", "movie")
	writeFile(t, openDir, "movie.en.srt", testSRT)
	writeFile(t, openDir, "album/photo.jpg", "photo")
	for _, target := range []string{"/api/v1/stream/media/movie.mp4", "/api/v1/stream/media/movie.mp4?download=1", "/api/v1/thumb/media/album/photo.jpg", "/api/v1/subtitles/media/movie.en.srt", "/api/v1/zip?root=media&path=album"} {
		r := httptest.NewRequest("GET", "http://relay.local"+target, nil)
		r.Header.Set("Origin", "http://192.168.1.20:8080")
		w := httptest.NewRecorder()
		open.ServeHTTP(w, r)
		if w.Code != 200 || w.Header().Get("Access-Control-Allow-Origin") != "" || w.Header().Get("Access-Control-Allow-Credentials") != "" {
			t.Fatalf("unsigned open media: %s %d %v", target, w.Code, w.Header())
		}
	}
}

func TestFederatedLibraryAndMedia(t *testing.T) {
	local, localDir := newConfiguredTestServer(t, "local", "")
	remote, remoteDir := newConfiguredTestServer(t, "remote", "1234")
	writeFile(t, localDir, "movie.mp4", "local movie")
	writeFile(t, remoteDir, "movie.mp4", "remote movie")
	writeFile(t, remoteDir, "movie.en.srt", testSRT)
	writeFile(t, remoteDir, "album/photo.jpg", "photo")
	writeFile(t, remoteDir, "Series/Season 1/S01E01.mp4", "episode")
	for _, s := range []*Server{local, remote} {
		if _, err := s.indexer.Refresh(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	lan := newFakeLAN()
	lan.serve(t, "192.168.1.50:8080", remote.identity, remote.Handler())
	local.PeerClient = lan.client()
	code := decodeResponse[struct {
		Code      string    `json:"code"`
		ExpiresAt time.Time `json:"expiresAt"`
	}](t, loopbackRequest(remote, "POST", "/api/v1/admin/peers/pair-code", nil), 200)
	if len(code.Code) != 10 || time.Until(code.ExpiresAt) < 4*time.Minute || time.Until(code.ExpiresAt) > 5*time.Minute {
		t.Fatalf("pairing code expiry or format invalid")
	}
	const baseURL = "http://192.168.1.50:8080"
	pair := func() *httptest.ResponseRecorder {
		payload, err := json.Marshal(map[string]string{"baseUrl": baseURL, "code": code.Code})
		if err != nil {
			t.Fatal(err)
		}
		return loopbackRequest(local, "POST", "/api/v1/admin/peers/pair", bytes.NewReader(payload))
	}
	if w := pair(); w.Code != 201 {
		t.Fatalf("pairing: %d %s", w.Code, w.Body.String())
	}
	replay, err := json.Marshal(map[string]string{"code": code.Code[:6], "peerId": "another", "peerName": "Another"})
	if err != nil {
		t.Fatal(err)
	}
	if w := tlsRequest(remote, "POST", "/api/v1/peer/pair", "", "cert another", bytes.NewReader(replay)); w.Code != 401 {
		t.Fatalf("pairing code reused: %d", w.Code)
	}
	stored, err := config.LoadOrInit(local.ConfigPath)
	if err != nil || len(stored.Peers) != 1 || stored.Peers[0].ID != "remote" || stored.Peers[0].Token == "" {
		t.Fatalf("peer persistence invalid: %v", err)
	}
	peerLibrary := func(s *Server, token string) *httptest.ResponseRecorder {
		return tlsRequest(s, "GET", "/api/v1/peer/library", token, string(local.identity.Certificate.Certificate[0]), nil)
	}
	if w := peerLibrary(remote, "invalid"); w.Code != 401 {
		t.Fatalf("invalid bearer token: %d", w.Code)
	}
	if w := peerLibrary(remote, stored.Peers[0].Token); w.Code != 200 {
		t.Fatalf("valid bearer token: %d", w.Code)
	}
	snapshot := decodeResponse[library.Snapshot](t, request(local, "GET", "/api/v1/library", nil, nil), 200)
	if len(snapshot.Movies) != 2 || len(snapshot.Shows) != 1 || len(snapshot.PhotoAlbums) != 1 || len(snapshot.Nodes) != 2 {
		t.Fatalf("merged library: movies=%d shows=%d albums=%d nodes=%+v", len(snapshot.Movies), len(snapshot.Shows), len(snapshot.PhotoAlbums), snapshot.Nodes)
	}
	var movie library.MediaItem
	for _, item := range snapshot.Movies {
		if item.NodeID == "remote" {
			movie = item
		} else if item.NodeID != "local" || !strings.HasPrefix(item.StreamURL, "/api/v1/") {
			t.Fatalf("local movie identity or URL invalid")
		}
	}
	if movie.NodeName != "remote" || len(movie.Subtitles) != 1 || snapshot.Shows[0].NodeID != "remote" || snapshot.PhotoAlbums[0].NodeID != "remote" {
		t.Fatal("remote media identity or subtitle missing")
	}
	for _, node := range snapshot.Nodes {
		if !node.Online || node.Local != (node.ID == "local") || (node.ID == "remote" && node.BaseURL != baseURL) {
			t.Fatalf("online node state: %+v", node)
		}
	}
	checkAdminPeerStatus := func(online bool) {
		t.Helper()
		w := loopbackRequest(local, "GET", "/api/v1/admin/config", nil)
		if strings.Contains(w.Body.String(), stored.Peers[0].Token) {
			t.Fatal("peer credential exposed in admin config")
		}
		admin := decodeResponse[struct {
			Peers []library.Node `json:"peers"`
		}](t, w, 200)
		if len(admin.Peers) != 1 || admin.Peers[0].ID != "remote" || admin.Peers[0].Online != online {
			t.Fatalf("admin peer status: %+v", admin.Peers)
		}
	}
	checkAdminPeerStatus(true)
	for _, tc := range []struct {
		endpoint, body string
		cors           bool
	}{
		{movie.StreamURL, "remote movie", true}, {movie.ExternalStreamURL, "remote movie", true},
		{movie.DownloadURL, "remote movie", true}, {movie.ThumbURL, "\xff\xd8\xff\xd9", true},
		{movie.Subtitles[0].URL, "WEBVTT\n\n00:00:01.000 --> 00:00:02.500\nHello, world!\n", true},
		{snapshot.PhotoAlbums[0].ZipURL, "album", false},
		{snapshot.PhotoAlbums[0].CoverThumbURL, "\xff\xd8\xff\xd9", true},
		{snapshot.Shows[0].ThumbURL, "\xff\xd8\xff\xd9", true},
	} {
		u, err := url.Parse(tc.endpoint)
		if err != nil || !strings.HasPrefix(tc.endpoint, baseURL+"/api/v1/") || u.Query().Get("t") == "" || u.Query().Get("exp") == "" {
			t.Fatal("remote media URL is unsigned or has wrong origin")
		}
		r, err := http.NewRequest("GET", tc.endpoint, nil)
		if err != nil {
			t.Fatal(err)
		}
		r.Header.Set("Origin", "http://192.168.1.10:8080")
		resp, err := local.PeerClient.Do(r)
		if err != nil {
			t.Fatalf("remote %s: %v", u.Path, err)
		}
		body, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil || resp.StatusCode != 200 || string(body) != tc.body || (resp.Header.Get("Access-Control-Allow-Origin") == "*") != tc.cors || resp.Header.Get("Access-Control-Allow-Credentials") != "" {
			t.Fatalf("remote %s: %d %v %q (%v)", u.Path, resp.StatusCode, resp.Header, body, err)
		}
	}
	if w := loopbackRequest(remote, "POST", "/api/v1/admin/settings", strings.NewReader(`{"clearPin":true}`)); w.Code != 200 {
		t.Fatalf("clear remote PIN: %d %s", w.Code, w.Body.String())
	}
	if w := request(remote, "POST", "/api/v1/library/refresh", nil, nil); w.Code != 200 {
		t.Fatalf("refresh after clearing PIN: %d %s", w.Code, w.Body.String())
	}
	unsignedHost := decodeResponse[library.Snapshot](t, peerLibrary(remote, stored.Peers[0].Token), 200)
	if len(unsignedHost.Movies) != 1 || len(unsignedHost.Movies[0].Subtitles) != 1 || len(unsignedHost.PhotoAlbums) != 1 || len(unsignedHost.Shows) != 1 {
		t.Fatal("open peer snapshot missing media")
	}
	openMovie := unsignedHost.Movies[0]
	for _, endpoint := range []string{openMovie.StreamURL, openMovie.ExternalStreamURL, openMovie.DownloadURL, openMovie.ThumbURL, openMovie.Subtitles[0].URL, unsignedHost.PhotoAlbums[0].ZipURL, unsignedHost.PhotoAlbums[0].CoverThumbURL, unsignedHost.Shows[0].ThumbURL} {
		u, err := url.Parse(endpoint)
		if err != nil || u.Query().Get("t") == "" || u.Query().Get("exp") == "" {
			t.Fatal("open peer issued unsigned media URL")
		}
	}
	lan.remove("192.168.1.50:8080")
	snapshot = decodeResponse[library.Snapshot](t, request(local, "GET", "/api/v1/library", nil, nil), 200)
	if len(snapshot.Movies) != 1 || len(snapshot.Nodes) != 2 {
		t.Fatalf("offline library: %d movies, %+v nodes", len(snapshot.Movies), snapshot.Nodes)
	}
	for _, node := range snapshot.Nodes {
		if node.Online != node.Local {
			t.Fatalf("offline node state: %+v", node)
		}
	}
	checkAdminPeerStatus(false)
	// Reopening the server with the same configuration must retain the inbound peer grant.
	remoteConfig := remote.configSnapshot()
	restarted := New(&remoteConfig, remote.roots, remote.indexer, remote.info, testThumb{}, testZip{})
	restarted.ConfigPath = remote.ConfigPath
	if w := peerLibrary(restarted, stored.Peers[0].Token); w.Code != 200 {
		t.Fatalf("persisted inbound peer grant: %d", w.Code)
	}
	if w := loopbackRequest(local, "DELETE", "/api/v1/admin/peers/remote", nil); w.Code != 200 {
		t.Fatalf("unpair: %d %s", w.Code, w.Body.String())
	}
	stored, err = config.LoadOrInit(local.ConfigPath)
	if err != nil || len(stored.Peers) != 0 {
		t.Fatalf("unpair persistence: %v", err)
	}
}

func TestNetworkChangeUpdatesShareURLs(t *testing.T) {
	s, _ := newTestServer(t, "", false)
	info := func() (urls []string, mdnsURL string) {
		t.Helper()
		got := decodeResponse[struct {
			URLs    []string `json:"urls"`
			MDNSURL string   `json:"mdnsUrl"`
		}](t, request(s, "GET", "/api/v1/info", nil, nil), 200)
		return got.URLs, got.MDNSURL
	}
	// Requests keep arriving while the network changes.
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-stop:
				return
			default:
				request(s, "GET", "/api/v1/info", nil, nil)
			}
		}
	}()
	urls := []string{"http://192.168.1.77:8080"}
	s.SetInfo(InfoProvider{URLs: urls, MDNSURL: "http://living-room.local:8080"})
	urls[0] = "changed by the caller"
	if got, mdnsURL := info(); len(got) != 1 || got[0] != "http://192.168.1.77:8080" || mdnsURL != "http://living-room.local:8080" {
		t.Fatalf("after an address change: %v %q", got, mdnsURL)
	}
	if !s.allowedHost("living-room.local:8080") {
		t.Fatal("new mDNS host rejected")
	}
	s.SetInfo(InfoProvider{})
	if got, mdnsURL := info(); got == nil || len(got) != 0 || mdnsURL != "" {
		t.Fatalf("without a network: %v %q", got, mdnsURL)
	}
	close(stop)
	<-done
}

func TestCloseStopsBackgroundWork(t *testing.T) {
	s, _ := newTestServer(t, "", false)
	started := make(chan struct{})
	var finished bool
	s.goBackground(func(ctx context.Context) {
		close(started)
		<-ctx.Done()
		finished = true
	})
	<-started
	s.Close()
	if !finished {
		t.Fatal("Close returned before background work finished")
	}
	if s.goBackground(func(context.Context) { t.Error("work started after Close") }) {
		t.Fatal("background work accepted after Close")
	}
	s.Close()
}
