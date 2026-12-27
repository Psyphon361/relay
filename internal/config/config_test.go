package config

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"testing"
)

func TestConfigPersistence(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "relay.json")
	cfg, err := LoadOrInit(path)
	if err != nil {
		t.Fatal(err)
	}
	uuid := regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)
	if !uuid.MatchString(cfg.NodeID) || cfg.NodeName == "" || cfg.NodeName != cfg.Hostname {
		t.Fatalf("unexpected initial identity: %+v", cfg)
	}
	cacheDir, err := os.UserCacheDir()
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(cacheDir, "relay", "cache"); cfg.CacheDir != want {
		t.Fatalf("cache directory = %q, want %q", cfg.CacheDir, want)
	}
	root := t.TempDir()
	cfg.Roots = []RootConfig{{Name: "My Photos", Path: root}, {Name: "My Photos", Path: t.TempDir()}}
	cfg.PIN = "123456"
	cfg.NodeName = "Test node"
	if err := Save(path, cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.Roots[0].ID != "my-photos" || cfg.Roots[1].ID != "my-photos-2" {
		t.Fatalf("unexpected root IDs: %+v", cfg.Roots)
	}
	cfg.UploadRootID = cfg.Roots[0].ID
	if err := Save(path, cfg); err != nil {
		t.Fatal(err)
	}
	reloaded, err := LoadOrInit(path)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(cfg, reloaded) {
		t.Fatalf("saved and reloaded config differ: %+v vs %+v", cfg, reloaded)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0600 {
			t.Fatalf("config permissions = %o, want 0600", info.Mode().Perm())
		}
	}
}

func TestLoadOrInitPreservesInvalidConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "relay.json")
	const invalid = `{"nodeId":`
	if err := os.WriteFile(path, []byte(invalid), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadOrInit(path); err == nil {
		t.Fatal("expected invalid JSON error")
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != invalid {
		t.Fatalf("invalid file was changed: %q, %v", data, err)
	}
}

func TestConfigDefaultsAndExistingIDs(t *testing.T) {
	userConfigDir, err := os.UserConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	if got, err := DefaultConfigPath(); err != nil || got != filepath.Join(userConfigDir, "relay", "relay.json") {
		t.Fatalf("default config path = %q, %v", got, err)
	}
	hostname, err := os.Hostname()
	if err != nil {
		t.Fatal(err)
	}
	cfg := &Config{
		Hostname: "custom-hostname",
		Roots: []RootConfig{
			{Name: "Shared Files", Path: t.TempDir()},
			{ID: "shared-files", Path: t.TempDir()},
		},
	}
	if err := Save(filepath.Join(t.TempDir(), "relay.json"), cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.NodeName != hostname || cfg.Hostname != "custom-hostname" {
		t.Fatalf("unexpected names: %+v", cfg)
	}
	if cfg.Roots[0].ID != "shared-files-2" || cfg.Roots[1].ID != "shared-files" {
		t.Fatalf("existing root ID was not preserved: %+v", cfg.Roots)
	}
}

func TestPrivateStorageOutsideRoots(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(t.TempDir(), "relay.json")
	cfg := &Config{Roots: []RootConfig{{Path: root}}, CacheDir: filepath.Join(root, "cache")}
	if err := Save(path, cfg); err == nil {
		t.Fatal("cache inside shared root was accepted")
	}
	cfg.CacheDir = t.TempDir()
	if err := Save(filepath.Join(root, "relay.json"), cfg); err == nil {
		t.Fatal("config inside shared root was accepted")
	}
	if err := Save(path, cfg); err != nil {
		t.Fatal(err)
	}
}

func TestPrivateStorageCaseAlias(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "Shared")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(parent, "SHARED")
	rootInfo, err := os.Stat(root)
	if err != nil {
		t.Fatal(err)
	}
	aliasInfo, err := os.Stat(alias)
	if errors.Is(err, os.ErrNotExist) {
		t.Skip("filesystem is case-sensitive")
	}
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(rootInfo, aliasInfo) {
		t.Skip("filesystem treats the case variants as distinct paths")
	}
	cfg := &Config{Roots: []RootConfig{{Path: root}}, CacheDir: filepath.Join(alias, "nested", "cache")}
	if err := Save(filepath.Join(t.TempDir(), "relay.json"), cfg); err == nil {
		t.Fatal("cache inside a case alias of shared root was accepted")
	}
	cfg.CacheDir = t.TempDir()
	if err := Save(filepath.Join(alias, "nested", "relay.json"), cfg); err == nil {
		t.Fatal("configuration inside a case alias of shared root was accepted")
	}
}

func TestPrivateStorageSymlinkAlias(t *testing.T) {
	root := t.TempDir()
	parent := t.TempDir()
	alias := filepath.Join(parent, "alias")
	if err := os.Symlink(root, alias); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	cfg := &Config{Roots: []RootConfig{{Path: root}}, CacheDir: filepath.Join(alias, "nested", "cache")}
	if err := Save(filepath.Join(parent, "relay.json"), cfg); err == nil {
		t.Fatal("cache inside symlink alias of shared root was accepted")
	}
	cfg.CacheDir = t.TempDir()
	if err := Save(filepath.Join(alias, "nested", "relay.json"), cfg); err == nil {
		t.Fatal("configuration inside symlink alias of shared root was accepted")
	}
	outside := filepath.Join(parent, "outside.json")
	if err := os.WriteFile(outside, nil, 0600); err != nil {
		t.Fatal(err)
	}
	configLink := filepath.Join(root, "relay.json")
	if err := os.Symlink(outside, configLink); err != nil {
		t.Fatal(err)
	}
	if err := Save(configLink, cfg); err == nil {
		t.Fatal("configuration symlink inside shared root was accepted")
	}
}

func TestRootManager(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "secret.txt"), []byte("secret"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "escape")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	cfg := &Config{Roots: []RootConfig{{ID: "shared", Name: "Shared", Path: root}}}
	manager, err := NewRootManager(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { manager.Close() })
	opened, rootCfg, err := manager.OpenRoot("shared")
	if err != nil || rootCfg != cfg.Roots[0] {
		t.Fatalf("OpenRoot: %+v, %v", rootCfg, err)
	}
	if _, err := opened.ReadFile(filepath.Join("escape", "secret.txt")); err == nil {
		t.Fatal("root followed symlink outside its directory")
	}
	if _, err := opened.ReadFile(filepath.Join("..", filepath.Base(outside), "secret.txt")); err == nil {
		t.Fatal("root allowed traversal")
	}
	if _, _, err := manager.OpenRoot("missing"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unknown root error = %v", err)
	}
	if err := manager.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := opened.Stat("."); err == nil {
		t.Fatal("root remains open after manager.Close")
	}
}

func TestSanitizeRelPath(t *testing.T) {
	valid := map[string]string{
		"": "", `nested\photo.jpg`: "nested/photo.jpg", "foo/bar": "foo/bar", ".hidden": ".hidden", "LPT10.txt": "LPT10.txt",
	}
	for input, want := range valid {
		got, err := SanitizeRelPath(input)
		if err != nil || got != want {
			t.Errorf("SanitizeRelPath(%q) = %q, %v; want %q", input, got, err, want)
		}
	}
	invalid := []string{
		"/", "/etc/passwd", `\absolute`, `\\server\share`, "foo//bar", "foo/", ".", "..", "foo/./bar", "foo/../bar",
		"foo\x00bar", "photo.jpg:stream", `C:\Windows`, "CON", "con.txt", "PRN", "AUX.jpeg", "NUL", "COM1.mp3", "COM9.TXT",
		"LPT1", "lpt9.log", "file.", "file ", "nested/COM2.txt", "foo./bar", "foo /bar", "con .txt",
	}
	for _, input := range invalid {
		if _, err := SanitizeRelPath(input); err == nil {
			t.Errorf("SanitizeRelPath(%q) was accepted", input)
		}
	}
}

func TestSanitizeFilename(t *testing.T) {
	for _, input := range []string{"", ".", "..", "folder/file", `folder\file`, "file:stream", "CON.txt", "x.", "x ", "x\x00"} {
		if _, err := SanitizeFilename(input); err == nil {
			t.Errorf("SanitizeFilename(%q) was accepted", input)
		}
	}
	if got, err := SanitizeFilename("photo (1).jpg"); err != nil || got != "photo (1).jpg" {
		t.Fatalf("valid filename = %q, %v", got, err)
	}
}

func TestSanitizeForbiddenCharacters(t *testing.T) {
	forbidden := []rune("<>\"|?*")
	for r := rune(0); r < 0x20; r++ {
		forbidden = append(forbidden, r)
	}
	for _, r := range forbidden {
		filename := "file" + string(r) + ".txt"
		if _, err := SanitizeFilename(filename); err == nil {
			t.Errorf("SanitizeFilename(%q) was accepted", filename)
		}
		rel := "nested/" + filename
		if _, err := SanitizeRelPath(rel); err == nil {
			t.Errorf("SanitizeRelPath(%q) was accepted", rel)
		}
	}
}

func TestUniqueFilename(t *testing.T) {
	rootPath := t.TempDir()
	root, err := os.OpenRoot(rootPath)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err := root.Mkdir("photos", 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"photo.jpg", "photo (1).jpg"} {
		if err := root.WriteFile(filepath.Join("photos", name), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := UniqueFilename(root, "photos", "photo.jpg"); err != nil || got != "photo (2).jpg" {
		t.Fatalf("collision result = %q, %v", got, err)
	}
	if got, err := UniqueFilename(root, "", "photo.jpg"); err != nil || got != "photo.jpg" {
		t.Fatalf("root result = %q, %v", got, err)
	}
	if err := os.Symlink("missing-target", filepath.Join(rootPath, "dangling.jpg")); err == nil {
		if got, err := UniqueFilename(root, "", "dangling.jpg"); err != nil || got != "dangling (1).jpg" {
			t.Fatalf("dangling symlink collision = %q, %v", got, err)
		}
	}
	if _, err := UniqueFilename(root, "../photos", "photo.jpg"); err == nil {
		t.Fatal("traversal accepted")
	}
	if _, err := UniqueFilename(root, "photos", "../photo.jpg"); err == nil {
		t.Fatal("non-leaf filename accepted")
	}
	if err := root.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := UniqueFilename(root, "", "photo.jpg"); err == nil {
		t.Fatal("root error was ignored")
	}
}
