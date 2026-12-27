package config

import (
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"
)

func TestListHostDirs(t *testing.T) {
	root := t.TempDir()
	for _, path := range []string{"Zebra", "apple/child", "Beta/.hidden", ".hidden"} {
		if err := os.MkdirAll(filepath.Join(root, filepath.FromSlash(path)), 0700); err != nil {
			t.Fatal(err)
		}
	}
	for _, path := range []string{"file.txt", "Beta/file.txt"} {
		if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(path)), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	listing, err := ListHostDirs(root + string(filepath.Separator) + ".")
	if err != nil {
		t.Fatal(err)
	}
	if listing.Current != root || listing.Parent != filepath.Dir(root) {
		t.Fatalf("unexpected navigation paths: %+v", listing)
	}
	want := []HostDirEntry{
		{Name: "apple", Path: filepath.Join(root, "apple"), HasChildren: true},
		{Name: "Beta", Path: filepath.Join(root, "Beta")},
		{Name: "Zebra", Path: filepath.Join(root, "Zebra")},
	}
	if !reflect.DeepEqual(listing.Dirs, want) {
		t.Fatalf("directories = %+v, want %+v", listing.Dirs, want)
	}
	listing, err = ListHostDirs(filepath.Join(root, "Zebra"))
	if err != nil || listing.Parent != root || !reflect.DeepEqual(listing.Dirs, []HostDirEntry{}) {
		t.Fatalf("empty listing = %+v, %v", listing, err)
	}
}

func TestListHostDirsInvalidPath(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, "file.txt")
	if err := os.WriteFile(file, nil, 0600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{file, filepath.Join(root, "missing")} {
		if _, err := ListHostDirs(path); err == nil {
			t.Errorf("listing %q succeeded", path)
		}
	}
}

func TestListHostDirsSymlinks(t *testing.T) {
	root := t.TempDir()
	target := t.TempDir()
	if err := os.Mkdir(filepath.Join(target, "child"), 0700); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(root, "alias")
	if err := os.Symlink(target, alias); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if err := os.Symlink(filepath.Join(target, "missing"), filepath.Join(root, "dangling")); err != nil {
		t.Fatal(err)
	}
	listing, err := ListHostDirs(root)
	if err != nil {
		t.Fatal(err)
	}
	want := []HostDirEntry{{Name: "alias", Path: alias, HasChildren: true}}
	if !reflect.DeepEqual(listing.Dirs, want) {
		t.Fatalf("directories = %+v, want %+v", listing.Dirs, want)
	}
}

func TestListHostDirsUnreadableChild(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix permission modes unavailable")
	}
	root := t.TempDir()
	parent := filepath.Join(root, "parent")
	for _, path := range []string{filepath.Join(root, "blocked"), filepath.Join(parent, "blocked")} {
		if err := os.MkdirAll(path, 0700); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.Chmod(path, 0700) })
		if err := os.Chmod(path, 0000); err != nil {
			t.Fatal(err)
		}
		if _, err := os.ReadDir(path); err == nil {
			t.Skip("directory permissions do not restrict current user")
		}
	}
	listing, err := ListHostDirs(root)
	if err != nil {
		t.Fatal(err)
	}
	want := []HostDirEntry{{Name: "parent", Path: parent}}
	if !reflect.DeepEqual(listing.Dirs, want) {
		t.Fatalf("directories = %+v, want %+v", listing.Dirs, want)
	}
}

func TestDefaultHostListing(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("default listing enumerates mounted Windows drives")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	if err := os.Mkdir(filepath.Join(home, "Pictures"), 0700); err != nil {
		t.Fatal(err)
	}
	listing, err := ListHostDirs("")
	if err != nil {
		t.Fatal(err)
	}
	if listing.Current != home || listing.Parent != filepath.Dir(home) {
		t.Fatalf("unexpected navigation paths: %+v", listing)
	}
	want := []HostDirEntry{
		{Name: "Home", Path: home, HasChildren: true},
		{Name: "Pictures", Path: filepath.Join(home, "Pictures")},
	}
	if len(listing.Shortcuts) < 2 || !reflect.DeepEqual(listing.Shortcuts[:2], want) {
		t.Fatalf("shortcuts = %+v, want %+v", listing.Shortcuts, want)
	}
	for _, shortcut := range listing.Shortcuts[2:] {
		if shortcut.Name != "Volumes" || shortcut.Path != "/Volumes" {
			t.Fatalf("unexpected shortcut: %+v", shortcut)
		}
	}
}
