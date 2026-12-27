package web

import (
	"io/fs"
	"testing"
)

func TestEmbedContainsIndexHTML(t *testing.T) {
	sub, err := FS()
	if err != nil {
		t.Fatalf("FS() returned error: %v", err)
	}

	data, err := fs.ReadFile(sub, "index.html")
	if err != nil {
		t.Fatalf("reading index.html from embedded FS failed: %v", err)
	}

	if len(data) == 0 {
		t.Fatal("embedded index.html is empty")
	}
}
