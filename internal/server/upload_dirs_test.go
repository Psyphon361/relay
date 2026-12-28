package server

import (
	"bytes"
	"mime/multipart"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// subdirUpload sends one file with the subdir in the query, or in a form field
// before or after the file.
func subdirUpload(t *testing.T, s *Server, mode, subdir, filename, data string) *httptest.ResponseRecorder {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	writeSubdir := func() {
		if err := writer.WriteField("subdir", subdir); err != nil {
			t.Fatal(err)
		}
	}
	if mode == "before" {
		writeSubdir()
	}
	part, err := writer.CreateFormFile("file", filename)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write([]byte(data)); err != nil {
		t.Fatal(err)
	}
	if mode == "after" {
		writeSubdir()
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	target := "http://relay.local/api/v1/upload"
	if mode == "query" {
		target += "?subdir=" + url.QueryEscape(subdir)
	}
	r := httptest.NewRequest("POST", target, &body)
	r.Header.Set("Content-Type", writer.FormDataContentType())
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	return w
}

func assertEmptyDir(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 0 {
		t.Fatalf("expected empty directory: %v %v", entries, err)
	}
}

var subdirModes = []string{"query", "before", "after"}

func TestUploadCreatesSubfolders(t *testing.T) {
	for _, mode := range subdirModes {
		t.Run(mode, func(t *testing.T) {
			s, dir := newTestServer(t, "", false)
			writeFile(t, dir, "shows/existing.mp4", "existing")
			w := subdirUpload(t, s, mode, "shows/new/season 1", "clip.mp4", "new")
			if w.Code != 201 || !strings.Contains(w.Body.String(), "shows/new/season 1/clip.mp4") {
				t.Fatalf("upload: %d %s", w.Code, w.Body.String())
			}
			folder := filepath.Join(dir, "shows", "new", "season 1")
			entries, err := os.ReadDir(folder)
			if err != nil || len(entries) != 1 || entries[0].Name() != "clip.mp4" {
				t.Fatalf("destination: %v %v", entries, err)
			}
		})
	}
}

func TestUploadRefusesUnsafeSubfolders(t *testing.T) {
	s, dir := newTestServer(t, "", false)
	outside := t.TempDir()
	writeFile(t, dir, "folder/file", "contents")
	for link, target := range map[string]string{"escape": outside, "alias": "folder"} {
		if err := os.Symlink(target, filepath.Join(dir, link)); err != nil {
			t.Fatal(err)
		}
	}
	for _, subdir := range []string{
		"../x", "new/../../x", `..\x`, "/abs", "new/.hidden", "new//x",
		"escape", "escape/new", "alias/new", "folder/file", "folder/file/new",
		strings.Repeat("a/", maxUploadSubdirDepth) + "a",
		strings.Repeat(strings.Repeat("a", 200)+"/", 5) + strings.Repeat("a", 30),
		"new/" + strings.Repeat("a", 300),
	} {
		for _, mode := range subdirModes {
			w := subdirUpload(t, s, mode, subdir, "clip.mp4", "new")
			if w.Code != 400 {
				t.Fatalf("%s %q: %d %s", mode, subdir, w.Code, w.Body.String())
			}
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 3 {
		t.Fatalf("root changed: %v %v", entries, err)
	}
	entries, err = os.ReadDir(filepath.Join(dir, "folder"))
	if err != nil || len(entries) != 1 {
		t.Fatalf("folder changed: %v %v", entries, err)
	}
	assertEmptyDir(t, outside)
}

func TestRejectedUploadLeavesNoFolders(t *testing.T) {
	for _, mode := range subdirModes {
		t.Run(mode, func(t *testing.T) {
			s, dir := newTestServer(t, "", false)
			if w := subdirUpload(t, s, mode, "new/deep", ".hidden", "new"); w.Code != 400 {
				t.Fatalf("bad filename: %d %s", w.Code, w.Body.String())
			}
			assertEmptyDir(t, dir)
			// Only folders made by the rejected request are removed.
			keep := filepath.Join(dir, "keep")
			if err := os.Mkdir(keep, 0700); err != nil {
				t.Fatal(err)
			}
			if w := subdirUpload(t, s, mode, "keep/new/deep", ".hidden", "new"); w.Code != 400 {
				t.Fatalf("bad filename: %d %s", w.Code, w.Body.String())
			}
			s.MaxUploadBytes = 1000
			// Hide the length so the limit is hit while the file is streaming.
			data, contentType := multipartUpload(t, "large.mp4", strings.Repeat("x", 2000), "keep/new/deep")
			r := httptest.NewRequest("POST", "http://relay.local/api/v1/upload?subdir=keep%2Fnew%2Fdeep", data)
			r.ContentLength = -1
			r.Header.Set("Content-Type", contentType)
			w := httptest.NewRecorder()
			s.ServeHTTP(w, r)
			if w.Code != 413 {
				t.Fatalf("oversize: %d %s", w.Code, w.Body.String())
			}
			assertEmptyDir(t, keep)
		})
	}
}

func TestRefusedUploadCreatesNoFolders(t *testing.T) {
	for _, test := range []struct {
		name, pin string
		readOnly  bool
		status    int
	}{
		{"read only", "", true, 403},
		{"unauthorised", "1234", false, 401},
	} {
		t.Run(test.name, func(t *testing.T) {
			s, dir := newTestServer(t, test.pin, test.readOnly)
			for _, mode := range subdirModes {
				if w := subdirUpload(t, s, mode, "new/deep", "clip.mp4", "new"); w.Code != test.status {
					t.Fatalf("%s: %d %s", mode, w.Code, w.Body.String())
				}
			}
			assertEmptyDir(t, dir)
		})
	}
}

func TestInfoUploadRootID(t *testing.T) {
	for _, readOnly := range []bool{false, true} {
		s, _ := newTestServer(t, "", readOnly)
		info := decodeResponse[map[string]any](t, request(s, "GET", "/api/v1/info", nil, nil), 200)
		id, present := info["uploadRootId"]
		if present == readOnly || (present && id != "media") {
			t.Fatalf("read only %v: uploadRootId %v (present %v)", readOnly, id, present)
		}
	}
}
