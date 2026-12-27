package archive

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"
)

func archiveFixture(t *testing.T) (*os.Root, string) {
	t.Helper()
	dir := t.TempDir()
	for _, name := range []string{"album/nested", "album/empty", "album/.hidden-dir"} {
		if err := os.MkdirAll(filepath.Join(dir, filepath.FromSlash(name)), 0700); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"outside.txt", "album/photo.jpg", "album/nested/video.mp4",
		"album/.hidden", "album/.hidden-dir/secret", "album/.relay-part-upload"} {
		if err := os.WriteFile(filepath.Join(dir, filepath.FromSlash(name)), []byte(name), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if runtime.GOOS != "windows" {
		if err := os.WriteFile(filepath.Join(dir, "album", `unsafe\name`), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Close() })
	return root, dir
}

func readArchive(t *testing.T, data *bytes.Buffer) map[string]string {
	t.Helper()
	reader, err := zip.NewReader(bytes.NewReader(data.Bytes()), int64(data.Len()))
	if err != nil {
		t.Fatal(err)
	}
	files := make(map[string]string)
	for _, file := range reader.File {
		if file.Method != zip.Store {
			t.Errorf("%q uses ZIP method %d", file.Name, file.Method)
		}
		r, err := file.Open()
		if err != nil {
			t.Fatal(err)
		}
		content, err := io.ReadAll(r)
		if err := errors.Join(err, r.Close()); err != nil {
			t.Fatal(err)
		}
		files[file.Name] = string(content)
	}
	return files
}

func TestStreamDir(t *testing.T) {
	root, _ := archiveFixture(t)
	var data bytes.Buffer
	if err := (Streamer{}).StreamDir(context.Background(), &data, root, "album"); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"photo.jpg": "album/photo.jpg", "nested/": "",
		"nested/video.mp4": "album/nested/video.mp4", "empty/": "",
	}
	if got := readArchive(t, &data); !reflect.DeepEqual(got, want) {
		t.Errorf("archive contents = %#v, want %#v", got, want)
	}
	data.Reset()
	if err := StreamDir(context.Background(), &data, root, "album/empty"); err != nil {
		t.Fatal(err)
	}
	if got := readArchive(t, &data); len(got) != 0 {
		t.Errorf("empty directory archive = %#v", got)
	}
	data.Reset()
	if err := StreamDir(context.Background(), &data, root, ""); err != nil {
		t.Fatal(err)
	}
	wantRoot := map[string]string{"album/": "", "outside.txt": "outside.txt"}
	for name, contents := range want {
		wantRoot["album/"+name] = contents
	}
	if got := readArchive(t, &data); !reflect.DeepEqual(got, wantRoot) {
		t.Errorf("root archive contents = %#v, want %#v", got, wantRoot)
	}
}

func TestStreamDirSkipsSymlinks(t *testing.T) {
	root, dir := archiveFixture(t)
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "secret"), []byte("secret"), 0600); err != nil {
		t.Fatal(err)
	}
	for name, target := range map[string]string{
		"file-link": filepath.Join(outside, "secret"), "dir-link": outside,
		"local-link": filepath.Join(dir, "album", "nested"),
	} {
		if err := os.Symlink(target, filepath.Join(dir, "album", name)); err != nil {
			t.Skipf("symlinks unavailable: %v", err)
		}
	}
	var data bytes.Buffer
	if err := StreamDir(context.Background(), &data, root, "album"); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"photo.jpg": "album/photo.jpg", "nested/": "",
		"nested/video.mp4": "album/nested/video.mp4", "empty/": "",
	}
	if got := readArchive(t, &data); !reflect.DeepEqual(got, want) {
		t.Errorf("archive contents = %#v, want %#v", got, want)
	}
	for _, rel := range []string{"album/dir-link", "album/local-link", "album/local-link/missing"} {
		if err := StreamDir(context.Background(), io.Discard, root, rel); err == nil {
			t.Errorf("accepted symlink directory %q", rel)
		}
	}
}

func TestStreamDirInvalidPath(t *testing.T) {
	root, _ := archiveFixture(t)
	for _, rel := range []string{"../outside.txt", "album/../album", "/album", ".", "album/.hidden-dir", "album/photo.jpg", "missing"} {
		var data bytes.Buffer
		if err := StreamDir(context.Background(), &data, root, rel); err == nil || data.Len() != 0 {
			t.Errorf("invalid path %q produced %d bytes, error %v", rel, data.Len(), err)
		}
	}
}

type writerFunc func([]byte) (int, error)

func (w writerFunc) Write(p []byte) (int, error) { return w(p) }

func TestStreamDirCancellation(t *testing.T) {
	root, dir := archiveFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var data bytes.Buffer
	if err := StreamDir(ctx, &data, root, "album"); !errors.Is(err, context.Canceled) || data.Len() != 0 {
		t.Fatalf("canceled archive produced %d bytes, error %v", data.Len(), err)
	}
	if err := os.WriteFile(filepath.Join(dir, "album", "large"), make([]byte, 1024*1024), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel = context.WithCancel(context.Background())
	defer cancel()
	writer := writerFunc(func(p []byte) (int, error) {
		cancel()
		return data.Write(p)
	})
	if err := StreamDir(ctx, writer, root, "album"); !errors.Is(err, context.Canceled) || data.Len() >= 1024*1024 {
		t.Fatalf("interrupted archive produced %d bytes, error %v", data.Len(), err)
	}
}

func TestStreamDirWriterError(t *testing.T) {
	root, _ := archiveFixture(t)
	want := errors.New("failed to write archive")
	writer := writerFunc(func([]byte) (int, error) { return 0, want })
	if err := StreamDir(context.Background(), writer, root, "album/empty"); !errors.Is(err, want) {
		t.Fatalf("writer error = %v, want %v", err, want)
	}
}
