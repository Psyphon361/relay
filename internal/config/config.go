package config

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

type Config struct {
	NodeID       string       `json:"nodeId"`
	NodeName     string       `json:"nodeName"`
	Hostname     string       `json:"hostname"`
	Port         int          `json:"port"`
	PIN          string       `json:"pin"`
	ReadOnly     bool         `json:"readOnly"`
	UploadRootID string       `json:"uploadRootId"`
	CacheDir     string       `json:"cacheDir"`
	Roots        []RootConfig `json:"roots"`
	Peers        []PeerConfig `json:"peers"`
	// UploadParallel is how many small files one device sends at the same time.
	UploadParallel int `json:"uploadParallel"`
}

// Browsers open at most six connections to a host, and the page needs one.
const (
	DefaultUploadParallel = 3
	MaxUploadParallel     = 5
)

type PeerConfig struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	BaseURL string `json:"baseUrl"`
	Token   string `json:"token"`
	// CertHash is the peer's certificate, remembered once it is verified.
	CertHash string `json:"certHash,omitempty"`
}

type RootConfig struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Path string `json:"path"`
}

func DefaultConfigPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "relay", "relay.json"), nil
}

func DefaultCacheDir() (string, error) {
	dir, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "relay", "cache"), nil
}

// LoadOrInit loads an existing configuration or persists a new one on first use.
// An empty path selects the platform's user configuration directory.
func LoadOrInit(path string) (*Config, error) {
	if path == "" {
		var err error
		path, err = DefaultConfigPath()
		if err != nil {
			return nil, err
		}
	}
	data, err := os.ReadFile(path)
	cfg := &Config{}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if err == nil {
		if err := json.Unmarshal(data, cfg); err != nil {
			return nil, fmt.Errorf("decode configuration: %w", err)
		}
	}
	changed, err := initialize(cfg)
	if err != nil {
		return nil, err
	}
	if err := validateStorage(path, cfg); err != nil {
		return nil, err
	}
	if changed {
		if err := Save(path, cfg); err != nil {
			return nil, err
		}
	}
	return cfg, nil
}

// Save fills in missing defaults and atomically replaces the configuration file.
func Save(path string, cfg *Config) error {
	if path == "" {
		var err error
		path, err = DefaultConfigPath()
		if err != nil {
			return err
		}
	}
	if _, err := initialize(cfg); err != nil {
		return err
	}
	if err := validateStorage(path, cfg); err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".relay-*.json")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	encoder := json.NewEncoder(tmp)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(cfg); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

func initialize(cfg *Config) (bool, error) {
	if cfg == nil {
		return false, errors.New("nil configuration")
	}
	changed := false
	if cfg.NodeID == "" {
		cfg.NodeID = newID()
		changed = true
	}
	if cfg.Hostname == "" || cfg.NodeName == "" {
		hostname, err := os.Hostname()
		if err != nil {
			return false, err
		}
		if cfg.Hostname == "" {
			cfg.Hostname = hostname
		}
		if cfg.NodeName == "" {
			cfg.NodeName = hostname
		}
		changed = true
	}
	if cfg.Port == 0 {
		cfg.Port = 8080
		changed = true
	}
	// Also repairs a value edited by hand.
	if cfg.UploadParallel < 1 || cfg.UploadParallel > MaxUploadParallel {
		cfg.UploadParallel = DefaultUploadParallel
		changed = true
	}
	if cfg.CacheDir == "" {
		dir, err := DefaultCacheDir()
		if err != nil {
			return false, err
		}
		cfg.CacheDir = dir
		changed = true
	}
	if cfg.Roots == nil {
		cfg.Roots = []RootConfig{}
		changed = true
	}
	usedIDs := make(map[string]bool, len(cfg.Roots))
	for _, root := range cfg.Roots {
		usedIDs[root.ID] = true
	}
	for i := range cfg.Roots {
		if cfg.Roots[i].ID == "" {
			name := cfg.Roots[i].Name
			if name == "" {
				name = filepath.Base(cfg.Roots[i].Path)
			}
			slug := rootSlug(name)
			id := slug
			for n := 2; usedIDs[id]; n++ {
				id = fmt.Sprintf("%s-%d", slug, n)
			}
			cfg.Roots[i].ID = id
			usedIDs[id] = true
			changed = true
		}
	}
	return changed, validateRoots(cfg.Roots)
}

func rootSlug(name string) string {
	words := strings.FieldsFunc(strings.ToLower(name), func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9')
	})
	if len(words) == 0 {
		return "root"
	}
	return strings.Join(words, "-")
}

func newID() string {
	var id [16]byte
	rand.Read(id[:])
	id[6] = (id[6] & 0x0f) | 0x40
	id[8] = (id[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", id[:4], id[4:6], id[6:8], id[8:10], id[10:])
}

func validateRoots(roots []RootConfig) error {
	seen := make(map[string]bool, len(roots))
	for _, root := range roots {
		if root.ID == "" || strings.ContainsFunc(root.ID, func(r rune) bool {
			return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_')
		}) {
			return fmt.Errorf("invalid root ID %q", root.ID)
		}
		if seen[root.ID] {
			return fmt.Errorf("duplicate root ID %q", root.ID)
		}
		seen[root.ID] = true
		if root.Path == "" {
			return fmt.Errorf("empty path for root %q", root.ID)
		}
	}
	return nil
}

// ValidateStorage checks that private storage is outside all shared roots.
// Empty paths select the platform defaults without modifying cfg.
func ValidateStorage(configPath string, cfg *Config) error {
	if cfg == nil {
		return errors.New("nil configuration")
	}
	copy := *cfg
	var err error
	if configPath == "" {
		configPath, err = DefaultConfigPath()
		if err != nil {
			return err
		}
	}
	if copy.CacheDir == "" {
		copy.CacheDir, err = DefaultCacheDir()
		if err != nil {
			return err
		}
	}
	return validateStorage(configPath, &copy)
}

func validateStorage(path string, cfg *Config) error {
	if len(cfg.Roots) == 0 {
		return nil
	}
	var privatePaths []string
	for _, privatePath := range []string{path, cfg.CacheDir} {
		abs, err := filepath.Abs(privatePath)
		if err != nil {
			return err
		}
		resolved, err := canonicalPath(abs)
		if err != nil {
			return err
		}
		privatePaths = append(privatePaths, abs, resolved)
	}
	for _, root := range cfg.Roots {
		abs, err := filepath.Abs(root.Path)
		if err != nil {
			return err
		}
		rootPath, err := canonicalPath(abs)
		if err != nil {
			return err
		}
		rootInfo, err := os.Stat(rootPath)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		for _, privatePath := range privatePaths {
			inside, err := pathWithinRoot(abs, rootPath, rootInfo, privatePath)
			if err != nil {
				return err
			}
			if inside {
				return fmt.Errorf("private path %q is inside shared root %q", privatePath, root.Path)
			}
		}
	}
	return nil
}

func pathWithinRoot(rootAbs, rootPath string, rootInfo os.FileInfo, privatePath string) (bool, error) {
	for _, path := range []string{rootAbs, rootPath} {
		rel, err := filepath.Rel(path, privatePath)
		if err == nil && filepath.IsLocal(rel) {
			return true, nil
		}
	}
	if rootInfo == nil {
		return false, nil
	}
	// Filesystem identity also handles case-insensitive and other spelling aliases.
	for current := privatePath; ; current = filepath.Dir(current) {
		info, err := os.Stat(current)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return false, err
		}
		if err == nil && os.SameFile(info, rootInfo) {
			return true, nil
		}
		if filepath.Dir(current) == current {
			return false, nil
		}
	}
}

// Resolve existing ancestors as the cache and configuration may not yet exist.
func canonicalPath(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	resolved, err := filepath.EvalSymlinks(abs)
	if err == nil || !errors.Is(err, os.ErrNotExist) {
		return resolved, err
	}
	parentPath := filepath.Dir(abs)
	if parentPath == abs {
		return "", err
	}
	parent, err := canonicalPath(parentPath)
	if err != nil {
		return "", err
	}
	return filepath.Join(parent, filepath.Base(abs)), nil
}

type RootManager struct {
	mu      sync.RWMutex
	configs []RootConfig
	roots   map[string]*rootEntry
	closed  bool
}

type rootEntry struct {
	root    *os.Root
	config  RootConfig
	refs    int
	retired bool
}

// RootLease holds a root open until Release is called.
type RootLease struct {
	Root    *os.Root
	Config  RootConfig
	release func()
}

// Release relinquishes the lease. Repeated or concurrent calls are safe.
func (l *RootLease) Release() {
	if l != nil && l.release != nil {
		l.release()
	}
}

func NewRootManager(cfg *Config) (*RootManager, error) {
	manager := &RootManager{}
	if err := manager.Reload(cfg); err != nil {
		return nil, err
	}
	return manager, nil
}

// Reload replaces the shared roots after every new or changed root has opened.
func (m *RootManager) Reload(cfg *Config) error {
	if cfg == nil {
		return errors.New("nil configuration")
	}
	if err := validateRoots(cfg.Roots); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return os.ErrClosed
	}
	configs := append([]RootConfig(nil), cfg.Roots...)
	roots := make(map[string]*rootEntry, len(configs))
	var created []*rootEntry
	for _, root := range configs {
		if current := m.roots[root.ID]; current != nil && current.config == root {
			roots[root.ID] = current
			continue
		}
		opened, err := os.OpenRoot(root.Path)
		if err != nil {
			for _, entry := range created {
				entry.root.Close()
			}
			return fmt.Errorf("open root %q: %w", root.ID, err)
		}
		entry := &rootEntry{root: opened, config: root}
		roots[root.ID] = entry
		created = append(created, entry)
	}
	for id, entry := range m.roots {
		if roots[id] != entry {
			entry.retire()
		}
	}
	m.configs = configs
	m.roots = roots
	return nil
}

func (m *RootManager) Roots() []RootConfig {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return append([]RootConfig(nil), m.configs...)
}

// OpenRoot returns a borrowed handle. Use AcquireRoot when a handle must remain
// valid across Reload or Close.
func (m *RootManager) OpenRoot(rootID string) (*os.Root, RootConfig, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if entry := m.roots[rootID]; entry != nil {
		return entry.root, entry.config, nil
	}
	return nil, RootConfig{}, fmt.Errorf("root %q: %w", rootID, os.ErrNotExist)
}

// AcquireRoot holds the current handle and configuration for rootID.
func (m *RootManager) AcquireRoot(rootID string) (*RootLease, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	entry := m.roots[rootID]
	if entry == nil {
		return nil, fmt.Errorf("root %q: %w", rootID, os.ErrNotExist)
	}
	entry.refs++
	release := sync.OnceFunc(func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		entry.refs--
		if entry.retired && entry.refs == 0 {
			entry.root.Close()
		}
	})
	return &RootLease{Root: entry.root, Config: entry.config, release: release}, nil
}

// retire is called under the manager mutex. Active leases defer closing.
func (entry *rootEntry) retire() error {
	entry.retired = true
	if entry.refs == 0 {
		return entry.root.Close()
	}
	return nil
}

func (m *RootManager) Close() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.closed = true
	var errs []error
	for id, entry := range m.roots {
		errs = append(errs, entry.retire())
		delete(m.roots, id)
	}
	return errors.Join(errs...)
}

// SanitizeRelPath validates the wire representation of a path relative to a root.
// The empty string represents the root directory itself.
func SanitizeRelPath(rel string) (string, error) {
	if rel == "" {
		return "", nil
	}
	rel = strings.ReplaceAll(rel, "\\", "/")
	for _, component := range strings.Split(rel, "/") {
		if _, err := SanitizeFilename(component); err != nil {
			return "", fmt.Errorf("invalid relative path %q: %w", rel, err)
		}
	}
	return rel, nil
}

func SanitizeFilename(filename string) (string, error) {
	if filename == "" || filename == "." || filename == ".." ||
		strings.ContainsAny(filename, "/\\:<>\"|?*") ||
		strings.ContainsFunc(filename, func(r rune) bool { return r < 0x20 }) ||
		strings.HasSuffix(filename, ".") || strings.HasSuffix(filename, " ") {
		return "", fmt.Errorf("invalid filename %q", filename)
	}
	base, _, _ := strings.Cut(filename, ".")
	base = strings.ToUpper(strings.TrimRight(base, " "))
	switch base {
	case "CON", "PRN", "AUX", "NUL", "COM1", "COM2", "COM3", "COM4", "COM5",
		"COM6", "COM7", "COM8", "COM9", "LPT1", "LPT2", "LPT3", "LPT4", "LPT5",
		"LPT6", "LPT7", "LPT8", "LPT9":
		return "", fmt.Errorf("reserved filename %q", filename)
	}
	return filename, nil
}

func UniqueFilename(root *os.Root, subdir, filename string) (string, error) {
	subdir, err := SanitizeRelPath(subdir)
	if err != nil {
		return "", err
	}
	filename, err = SanitizeFilename(filename)
	if err != nil {
		return "", err
	}
	dir := filepath.FromSlash(subdir)
	if dir == "" {
		dir = "."
	}
	info, err := root.Stat(dir)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", fmt.Errorf("%q is not a directory", subdir)
	}
	ext := filepath.Ext(filename)
	stem := strings.TrimSuffix(filename, ext)
	candidate := filename
	for n := 1; ; n++ {
		_, err := root.Lstat(filepath.Join(dir, candidate))
		if errors.Is(err, os.ErrNotExist) {
			return candidate, nil
		}
		if err != nil {
			return "", err
		}
		candidate = fmt.Sprintf("%s (%d)%s", stem, n, ext)
	}
}
