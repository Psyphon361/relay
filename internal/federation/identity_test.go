package federation

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestIdentityPersistsAndIsNeverReplaced(t *testing.T) {
	path := filepath.Join(t.TempDir(), "private", "relay.identity.pem")
	created, err := LoadOrCreateIdentity(path)
	if err != nil {
		t.Fatal(err)
	}
	loaded, err := LoadOrCreateIdentity(path)
	if err != nil || loaded.Hash != created.Hash || len(created.Hash) != 64 {
		t.Fatalf("identity changed on reload: %v", err)
	}
	if info, err := os.Stat(path); err != nil || (runtime.GOOS != "windows" && info.Mode().Perm() != 0600) {
		t.Fatalf("identity file mode: %v %v", info, err)
	}
	good, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	other, err := newIdentityPEM()
	if err != nil {
		t.Fatal(err)
	}
	keyStart := []byte("-----BEGIN PRIVATE KEY-----")
	for name, damaged := range map[string][]byte{
		"empty":            {},
		"truncated":        good[:len(good)/2],
		"mismatched key":   append(bytes.Clone(good[:bytes.Index(good, keyStart)]), other[bytes.Index(other, keyStart):]...),
		"certificate only": good[:bytes.Index(good, keyStart)],
	} {
		if err := os.WriteFile(path, damaged, 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadOrCreateIdentity(path); err == nil {
			t.Errorf("%s identity accepted", name)
		}
		if after, err := os.ReadFile(path); err != nil || !bytes.Equal(after, damaged) {
			t.Errorf("%s identity was replaced: %v", name, err)
		}
	}
}
