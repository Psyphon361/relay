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
		if remaining := expiry - time.Now().Unix(); remaining < 21598 || remaining > 21600 {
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
