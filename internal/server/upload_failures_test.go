package server

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// startUpload opens a raw connection and sends the start of a 1 MB file.
func startUpload(t *testing.T, server *httptest.Server) net.Conn {
	t.Helper()
	conn, err := net.Dial("tcp", server.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	conn.SetDeadline(time.Now().Add(20 * time.Second))
	fmt.Fprintf(conn, "POST /api/v1/upload?attempt=x HTTP/1.1\r\nHost: relay.local\r\nTransfer-Encoding: chunked\r\nContent-Type: multipart/form-data; boundary=B\r\n\r\n")
	sendChunk(t, conn, "--B\r\nContent-Disposition: form-data; name=\"file\"; filename=\"clip.mp4\"\r\n\r\n")
	return conn
}

func sendChunk(t *testing.T, conn net.Conn, data string) {
	t.Helper()
	if _, err := fmt.Fprintf(conn, "%x\r\n%s\r\n", len(data), data); err != nil {
		t.Fatal(err)
	}
}

func TestStalledUploadIsEnded(t *testing.T) {
	s, dir := newTestServer(t, "", false)
	s.uploadIdle = 300 * time.Millisecond
	server := httptest.NewServer(s)
	defer server.Close()
	conn := startUpload(t, server)
	sendChunk(t, conn, strings.Repeat("x", 5000))
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var body struct{ Error string }
	if json.NewDecoder(resp.Body).Decode(&body) != nil || resp.StatusCode != 408 || body.Error != "upload_stalled" {
		t.Fatalf("stalled upload: %d %+v", resp.StatusCode, body)
	}
	for deadline := time.Now().Add(5 * time.Second); len(s.uploads) != 0; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("stalled upload kept its slot")
		}
	}
	assertEmptyDir(t, dir)
}

func TestSlowUploadIsNotEnded(t *testing.T) {
	s, dir := newTestServer(t, "", false)
	s.uploadIdle = 500 * time.Millisecond
	server := httptest.NewServer(s)
	defer server.Close()
	conn := startUpload(t, server)
	started := time.Now()
	for range 12 {
		time.Sleep(100 * time.Millisecond)
		sendChunk(t, conn, strings.Repeat("x", 5000))
	}
	sendChunk(t, conn, "\r\n--B--\r\n")
	fmt.Fprint(conn, "0\r\n\r\n")
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	info, err := os.Stat(filepath.Join(dir, "clip.mp4"))
	if resp.StatusCode != 201 || err != nil || info.Size() != 60000 || time.Since(started) < 2*s.uploadIdle {
		t.Fatalf("slow upload: %d %v", resp.StatusCode, err)
	}
}

func TestUploadErrorCodes(t *testing.T) {
	disk := func(err error) error { return &fs.PathError{Op: "write", Path: "stage", Err: err} }
	cases := []struct {
		err    error
		status int
		code   string
	}{
		{disk(syscall.ENOSPC), 507, "disk_full"},
		{errors.Join(nil, disk(syscall.EDQUOT)), 507, "disk_full"},
		{disk(syscall.EIO), 500, "upload_failed"},
		{&http.MaxBytesError{Limit: 1}, 413, "upload_too_large"},
		{&net.OpError{Op: "read", Err: os.ErrDeadlineExceeded}, 408, "upload_stalled"},
		{errors.New("broken multipart"), 400, "invalid_upload"},
	}
	if runtime.GOOS == "windows" {
		for _, code := range []syscall.Errno{39, 112, 1295} {
			cases = append(cases, cases[0])
			cases[len(cases)-1].err = disk(code)
		}
	}
	for _, tc := range cases {
		w := httptest.NewRecorder()
		uploadCopyError(w, tc.err)
		if w.Code != tc.status || !strings.Contains(w.Body.String(), tc.code) {
			t.Errorf("%v: %d %s", tc.err, w.Code, w.Body.String())
		}
	}
}

func TestStaleStagesAreRemoved(t *testing.T) {
	s, dir := newTestServer(t, "", false)
	outside := t.TempDir()
	old := time.Now().Add(-48 * time.Hour)
	stale, young := newStageName(), newStageName()
	write := func(base, rel string, modified time.Time) string {
		writeFile(t, base, rel, "partial")
		name := filepath.Join(base, filepath.FromSlash(rel))
		if err := os.Chtimes(name, modified, modified); err != nil {
			t.Fatal(err)
		}
		return name
	}
	gone := []string{write(dir, stale, old), write(dir, "a/b/"+newStageName(), old)}
	kept := []string{
		write(dir, "a/"+young, time.Now()),
		write(dir, "movie.mp4", old),
		write(dir, ".relay-part-notes.txt", old),
		write(dir, stale+".mp4", old),
		write(dir, ".hidden/"+newStageName(), old),
		write(outside, newStageName(), old),
	}
	folder := filepath.Join(dir, newStageName())
	if err := os.Mkdir(folder, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, newStageName())
	if err := os.Symlink(kept[len(kept)-1], link); err != nil {
		t.Fatal(err)
	}
	kept = append(kept, folder, link)

	cutoff := time.Now().Add(-staleStageAge)
	s.cfg.ReadOnly = true
	s.removeStaleStages(t.Context(), cutoff)
	if _, err := os.Lstat(gone[0]); err != nil {
		t.Fatalf("read-only host was changed: %v", err)
	}
	s.cfg.ReadOnly = false
	s.removeStaleStages(t.Context(), cutoff)
	for _, name := range gone {
		if _, err := os.Lstat(name); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("stale file kept: %s", name)
		}
	}
	for _, name := range kept {
		if _, err := os.Lstat(name); err != nil {
			t.Errorf("removed: %s", name)
		}
	}
}

func TestCleanupEndsWithServer(t *testing.T) {
	s, dir := newTestServer(t, "", false)
	stale := newStageName()
	writeFile(t, dir, stale, "partial")
	old := time.Now().Add(-48 * time.Hour)
	if err := os.Chtimes(filepath.Join(dir, stale), old, old); err != nil {
		t.Fatal(err)
	}
	s.CleanUploads()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		if _, err := os.Lstat(filepath.Join(dir, stale)); errors.Is(err, os.ErrNotExist) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("stale file kept")
		}
	}
	closed := make(chan struct{})
	go func() { s.Close(); close(closed) }()
	select {
	case <-closed:
	case <-time.After(10 * time.Second):
		t.Fatal("cleanup did not end with the server")
	}
}

// sendFile uploads one file the way the web page does.
func sendFile(t *testing.T, s *Server, subdir, name, data string, modified int64) string {
	t.Helper()
	body, contentType := multipartUpload(t, name, data, subdir)
	r := httptest.NewRequest("POST", fmt.Sprintf("http://relay.local/api/v1/upload?modified=%d", modified), body)
	r.Header.Set("Content-Type", contentType)
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	return decodeResponse[struct{ Uploaded []uploadedFile }](t, w, 201).Uploaded[0].RelPath
}

func checkFile(t *testing.T, s *Server, subdir, name string, size, modified int64) string {
	t.Helper()
	body, err := json.Marshal(map[string]any{"subdir": subdir, "files": []map[string]any{{"name": name, "size": size, "modified": modified}}})
	if err != nil {
		t.Fatal(err)
	}
	saved := decodeResponse[struct{ Saved []string }](t, request(s, "POST", "/api/v1/upload/check", bytes.NewReader(body), nil), 200).Saved
	if len(saved) != 1 {
		t.Fatalf("answers: %v", saved)
	}
	return saved[0]
}

func TestSavedUploadsAreRecognized(t *testing.T) {
	s, dir := newConfiguredTestServer(t, "node", "")
	writeFile(t, dir, "photo.jpg", "someone else's")
	if got := checkFile(t, s, "", "photo.jpg", 5, 1000); got != "" {
		t.Fatalf("unknown file recognized as %s", got)
	}
	// The saved name can differ from the original one.
	if rel := sendFile(t, s, "", "photo.jpg", "photo", 1000); rel != "photo (1).jpg" {
		t.Fatalf("saved as %s", rel)
	}
	sendFile(t, s, "trip/day 1", "photo.jpg", "photo", 1000)
	restarted := New(&s.cfg, s.roots, s.indexer, s.info, testThumb{}, testZip{})
	restarted.ConfigPath = s.ConfigPath
	for _, server := range []*Server{s, restarted} {
		for _, tc := range []struct {
			subdir, name   string
			size, modified int64
			want           string
		}{
			{"", "photo.jpg", 5, 1000, "photo (1).jpg"},
			{"trip/day 1", "photo.jpg", 5, 1000, "trip/day 1/photo.jpg"},
			{"trip", "photo.jpg", 5, 1000, ""},
			{"", "photo.jpg", 6, 1000, ""},
			{"", "photo.jpg", 5, 1001, ""},
			{"", "other.jpg", 5, 1000, ""},
			{"../x", "photo.jpg", 5, 1000, ""},
		} {
			if got := checkFile(t, server, tc.subdir, tc.name, tc.size, tc.modified); got != tc.want {
				t.Fatalf("%+v: %q", tc, got)
			}
		}
	}

	// A file that was changed, replaced, moved or deleted since can be sent again.
	saved := filepath.Join(dir, "photo (1).jpg")
	later := time.Now().Add(time.Hour)
	if err := os.Chtimes(saved, later, later); err != nil {
		t.Fatal(err)
	}
	if got := checkFile(t, s, "", "photo.jpg", 5, 1000); got != "" {
		t.Fatalf("changed file recognized as %s", got)
	}
	if err := os.RemoveAll(filepath.Join(dir, "trip")); err != nil {
		t.Fatal(err)
	}
	if got := checkFile(t, s, "trip/day 1", "photo.jpg", 5, 1000); got != "" {
		t.Fatalf("deleted file recognized as %s", got)
	}
	if rel := sendFile(t, s, "trip/day 1", "photo.jpg", "photo", 1000); checkFile(t, s, "trip/day 1", "photo.jpg", 5, 1000) != rel {
		t.Fatal("file sent again is not recognized")
	}
}

func TestUploadLogFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "relay.uploads.jsonl")
	record := func(i int) uploadRecord {
		return uploadRecord{uploadKey{Root: "media", Name: fmt.Sprintf("%d.jpg", i), Size: 1, Modified: 1}, "x.jpg", 1}
	}
	var log uploadLog
	log.add(path, record(1))
	// A crash cut a line short.
	file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	file.WriteString(`{"root":"media","name":"cut`)
	file.Close()
	log.add(path, record(2))
	var reloaded uploadLog
	for _, i := range []int{1, 2} {
		if _, ok := reloaded.find(path, record(i).uploadKey); !ok {
			t.Fatalf("record %d lost after a damaged line", i)
		}
	}
	if info, err := os.Stat(path); err != nil || (runtime.GOOS != "windows" && info.Mode().Perm() != 0600) {
		t.Fatalf("log file: %v %v", info, err)
	}

	// Old records are dropped, in memory and on disk.
	for i := len(log.records); i <= maxUploadLog+maxUploadLog/10-1; i++ {
		log.records = append(log.records, record(100+i))
	}
	log.add(path, record(3))
	log.add(path, record(4))
	reloaded = uploadLog{}
	if _, ok := reloaded.find(path, record(1).uploadKey); ok || len(log.records) > maxUploadLog+1 || len(reloaded.records) != len(log.records) {
		t.Fatalf("log not trimmed: %d in memory, %d on disk", len(log.records), len(reloaded.records))
	}
	for _, i := range []int{3, 4} {
		if _, ok := reloaded.find(path, record(i).uploadKey); !ok {
			t.Fatalf("newest record %d lost", i)
		}
	}
}

func TestUploadCheckAccess(t *testing.T) {
	s, _ := newTestServer(t, "1234", false)
	if w := request(s, "POST", "/api/v1/upload/check", strings.NewReader(`{"files":[]}`), nil); w.Code != 401 {
		t.Fatalf("check without a PIN: %d", w.Code)
	}
	readOnly, _ := newTestServer(t, "", true)
	if w := request(readOnly, "POST", "/api/v1/upload/check", strings.NewReader(`{"files":[]}`), nil); w.Code != 403 {
		t.Fatalf("check on a read-only host: %d", w.Code)
	}
	open, _ := newTestServer(t, "", false)
	for _, body := range []string{`{`, `{"files":[` + strings.Repeat(`{},`, maxUploadCheck) + `{}]}`} {
		if w := request(open, "POST", "/api/v1/upload/check", strings.NewReader(body), nil); w.Code != 400 {
			t.Fatalf("bad check: %d", w.Code)
		}
	}
}

func TestUploadParallelSetting(t *testing.T) {
	s, _ := newConfiguredTestServer(t, "node", "")
	info := func() int {
		return decodeResponse[struct{ UploadParallel int }](t, request(s, "GET", "/api/v1/info", nil, nil), 200).UploadParallel
	}
	if got := info(); got != 3 {
		t.Fatalf("default: %d", got)
	}
	for _, value := range []string{"0", "6", "-1"} {
		if w := loopbackRequest(s, "POST", "/api/v1/admin/settings", strings.NewReader(`{"uploadParallel":`+value+`}`)); w.Code != 400 {
			t.Fatalf("%s accepted: %d", value, w.Code)
		}
	}
	if w := loopbackRequest(s, "POST", "/api/v1/admin/settings", strings.NewReader(`{"uploadParallel":5}`)); w.Code != 200 || info() != 5 {
		t.Fatalf("change: %d, now %d", w.Code, info())
	}
	// Other settings leave it alone.
	if w := loopbackRequest(s, "POST", "/api/v1/admin/settings", strings.NewReader(`{"nodeName":"Renamed"}`)); w.Code != 200 || info() != 5 {
		t.Fatalf("after another change: %d", info())
	}
}

func TestRefusedUploadIsExplained(t *testing.T) {
	s, _ := newTestServer(t, "", false)
	refusal := func(attempt string) string {
		return decodeResponse[struct{ Error string }](t, request(s, "GET", "/api/v1/upload/result?attempt="+attempt, nil, nil), 200).Error
	}
	upload := func(attempt, name string) int {
		body, contentType := multipartUpload(t, name, "photo", "")
		r := httptest.NewRequest("POST", "http://relay.local/api/v1/upload?attempt="+attempt, body)
		r.Header.Set("Content-Type", contentType)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		return w.Code
	}
	if code := upload("one", ".hidden.jpg"); code != 400 || refusal("one") != "invalid_filename" {
		t.Fatalf("refused upload: %d %q", code, refusal("one"))
	}
	if code := upload("two", "photo.jpg"); code != 201 || refusal("two") != "" || refusal("unknown") != "" {
		t.Fatalf("saved upload: %d %q", code, refusal("two"))
	}
	for i := range maxUploadFailures {
		s.uploadFailures.add(fmt.Sprint(i), "disk_full")
	}
	if refusal("one") != "" || refusal("0") != "disk_full" || len(s.uploadFailures.codes) != maxUploadFailures {
		t.Fatalf("%d refusals kept", len(s.uploadFailures.codes))
	}
}

func TestFailedUploadKeepsFolderOthersUse(t *testing.T) {
	s, dir := newTestServer(t, "", false)
	body := func(folder, name, end string) *strings.Reader {
		return strings.NewReader("--B\r\nContent-Disposition: form-data; name=\"subdir\"\r\n\r\n" + folder +
			"\r\n--B\r\nContent-Disposition: form-data; name=\"file\"; filename=\"" + name + "\"\r\n\r\nx" + end)
	}
	const contentType = "multipart/form-data; boundary=B"
	// Each broken upload may have made the folder when it breaks off, just as the
	// next one is about to use it.
	for round := range 100 {
		folder := fmt.Sprintf("Trip %d/a/b/c/d/e/f/g", round)
		start := make(chan struct{})
		var wait sync.WaitGroup
		for i := range 8 {
			wait.Go(func() {
				<-start
				if i%2 == 0 {
					performUpload(s, body(folder, "broken.jpg", ""), contentType)
				} else if w := performUpload(s, body(folder, fmt.Sprintf("%d.jpg", i), "\r\n--B--\r\n"), contentType); w.Code != 201 {
					t.Errorf("round %d: %d %s", round, w.Code, w.Body)
				}
			})
		}
		close(start)
		wait.Wait()
		entries, err := os.ReadDir(filepath.Join(dir, filepath.FromSlash(folder)))
		if err != nil || len(entries) != 4 {
			t.Fatalf("round %d: %v %v", round, entries, err)
		}
	}
	// A folder that nobody else uses still goes away.
	performUpload(s, body("Gone/Deeper", "broken.jpg", ""), contentType)
	if _, err := os.Stat(filepath.Join(dir, "Gone")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("empty folder left: %v", err)
	}
}
