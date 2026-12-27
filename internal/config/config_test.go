package config

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"sync"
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
	cfg.Peers = []PeerConfig{{ID: "peer-1", Name: "Other node", BaseURL: "http://peer:8080", Token: "token"}}
	nodeID := cfg.NodeID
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
	if reloaded.NodeID != nodeID {
		t.Fatalf("node ID changed: %q", reloaded.NodeID)
	}
	data, err := json.Marshal(reloaded.Peers[0])
	if err != nil || string(data) != `{"id":"peer-1","name":"Other node","baseUrl":"http://peer:8080","token":"token"}` {
		t.Fatalf("peer JSON = %s, %v", data, err)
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

func TestValidateStorage(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(t.TempDir(), "relay.json")
	cfg := &Config{Roots: []RootConfig{{Path: root}}, CacheDir: filepath.Join(root, "cache")}
	if err := ValidateStorage(path, cfg); err == nil {
		t.Fatal("cache inside shared root was accepted")
	}
	cfg.CacheDir = t.TempDir()
	if err := ValidateStorage(filepath.Join(root, "relay.json"), cfg); err == nil {
		t.Fatal("config inside shared root was accepted")
	}
	if err := ValidateStorage(path, cfg); err != nil {
		t.Fatal(err)
	}
	if err := ValidateStorage(path, nil); err == nil {
		t.Fatal("nil config was accepted")
	}
	defaultPath, err := DefaultConfigPath()
	if err != nil {
		t.Fatal(err)
	}
	defaultCache, err := DefaultCacheDir()
	if err != nil {
		t.Fatal(err)
	}
	cfg.Roots[0].Path = filepath.Dir(defaultPath)
	if err := ValidateStorage("", cfg); err == nil {
		t.Fatal("default config inside shared root was accepted")
	}
	cfg.Roots[0].Path = filepath.Dir(defaultCache)
	cfg.CacheDir = ""
	if err := ValidateStorage(path, cfg); err == nil {
		t.Fatal("default cache inside shared root was accepted")
	}
	cfg.Roots[0].Path = root
	if err := ValidateStorage("", cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.CacheDir != "" || cfg.Roots[0].ID != "" {
		t.Fatalf("validation modified config: %+v", cfg)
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

func TestRootManagerReload(t *testing.T) {
	first := RootConfig{ID: "shared", Name: "First", Path: t.TempDir()}
	second := RootConfig{ID: "shared", Name: "Second", Path: t.TempDir()}
	removed := RootConfig{ID: "removed", Path: t.TempDir()}
	stable := RootConfig{ID: "stable", Path: t.TempDir()}
	manager, err := NewRootManager(&Config{Roots: []RootConfig{first, removed, stable}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { manager.Close() })
	lease, err := manager.AcquireRoot(first.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Release()
	otherLease, err := manager.AcquireRoot(first.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer otherLease.Release()
	removedRoot, _, err := manager.OpenRoot(removed.ID)
	if err != nil {
		t.Fatal(err)
	}
	stableRoot, _, err := manager.OpenRoot(stable.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := manager.Reload(&Config{Roots: []RootConfig{second, stable}}); err != nil {
		t.Fatal(err)
	}
	if got := manager.Roots(); !reflect.DeepEqual(got, []RootConfig{second, stable}) {
		t.Fatalf("reloaded roots = %+v", got)
	}
	if _, err := manager.AcquireRoot(removed.ID); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("acquire removed root: %v", err)
	}
	if _, err := removedRoot.Stat("."); err == nil {
		t.Fatal("unleased removed root remained open")
	}
	if current, _, err := manager.OpenRoot(stable.ID); err != nil || current != stableRoot {
		t.Fatalf("unchanged root was replaced: %v", err)
	}
	current, err := manager.AcquireRoot(second.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer current.Release()
	if current.Config != second || current.Root == lease.Root || lease.Config != first {
		t.Fatal("changed root was not replaced with a new handle and config")
	}
	var wg sync.WaitGroup
	for range 10 {
		wg.Go(lease.Release)
	}
	wg.Wait()
	if _, err := otherLease.Root.Stat("."); err != nil {
		t.Fatalf("root closed before last lease was released: %v", err)
	}
	otherLease.Release()
	if _, err := otherLease.Root.Stat("."); err == nil {
		t.Fatal("retired root remained open after final release")
	}
	if err := manager.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := current.Root.Stat("."); err != nil {
		t.Fatalf("active lease closed by Close: %v", err)
	}
	if _, err := manager.AcquireRoot(second.ID); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("acquire after Close: %v", err)
	}
	if err := manager.Reload(&Config{Roots: []RootConfig{second}}); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("reload after Close: %v", err)
	}
	current.Release()
	if _, err := current.Root.Stat("."); err == nil {
		t.Fatal("root remained open after Close and Release")
	}
}

func TestRootManagerReloadRollback(t *testing.T) {
	first := RootConfig{ID: "shared", Path: t.TempDir()}
	manager, err := NewRootManager(&Config{Roots: []RootConfig{first}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { manager.Close() })
	root, _, err := manager.OpenRoot(first.ID)
	if err != nil {
		t.Fatal(err)
	}
	second := RootConfig{ID: first.ID, Path: t.TempDir()}
	missing := RootConfig{ID: "missing", Path: filepath.Join(t.TempDir(), "missing")}
	for _, cfg := range []*Config{nil, {Roots: []RootConfig{second, second}}, {Roots: []RootConfig{second, missing}}} {
		if err := manager.Reload(cfg); err == nil {
			t.Fatalf("invalid reload succeeded: %+v", cfg)
		}
		current, currentCfg, err := manager.OpenRoot(first.ID)
		if err != nil || current != root || currentCfg != first || !reflect.DeepEqual(manager.Roots(), []RootConfig{first}) {
			t.Fatalf("failed reload changed manager state: %+v, %v", currentCfg, err)
		}
		if _, err := root.Stat("."); err != nil {
			t.Fatalf("failed reload closed old root: %v", err)
		}
	}
}

func TestRootManagerConcurrentReloadAndAcquire(t *testing.T) {
	first := RootConfig{ID: "shared", Path: t.TempDir()}
	second := RootConfig{ID: "shared", Path: t.TempDir()}
	manager, err := NewRootManager(&Config{Roots: []RootConfig{first}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { manager.Close() })
	var wg sync.WaitGroup
	for range 5 {
		wg.Go(func() {
			for range 100 {
				lease, err := manager.AcquireRoot(first.ID)
				if err != nil {
					t.Error(err)
					return
				}
				if _, err := lease.Root.Stat("."); err != nil {
					t.Error(err)
				}
				if lease.Config != first && lease.Config != second {
					t.Errorf("unexpected lease config: %+v", lease.Config)
				}
				if roots := manager.Roots(); len(roots) != 1 || (roots[0] != first && roots[0] != second) {
					t.Errorf("unexpected snapshot: %+v", roots)
				}
				lease.Release()
			}
		})
	}
	for i := range 100 {
		root := first
		if i%2 == 0 {
			root = second
		}
		if err := manager.Reload(&Config{Roots: []RootConfig{root}}); err != nil {
			t.Error(err)
			break
		}
	}
	wg.Wait()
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
