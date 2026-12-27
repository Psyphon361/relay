package config

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

type HostDirEntry struct {
	Name        string `json:"name"`
	Path        string `json:"path"`
	HasChildren bool   `json:"hasChildren"`
}

type HostFSListing struct {
	Current   string         `json:"current"`
	Parent    string         `json:"parent"`
	Shortcuts []HostDirEntry `json:"shortcuts"`
	Dirs      []HostDirEntry `json:"dirs"`
}

// ListHostDirs lists directories on the host without modifying the filesystem.
func ListHostDirs(reqPath string) (*HostFSListing, error) {
	listing := &HostFSListing{
		Shortcuts: hostShortcuts(),
		Dirs:      []HostDirEntry{},
	}
	if reqPath == "" {
		return defaultHostListing(listing)
	}
	return listHostPath(reqPath, listing)
}

func listHostPath(path string, listing *HostFSListing) (*HostFSListing, error) {
	current, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(current)
	if err != nil {
		return nil, err
	}
	listing.Current = current
	if parent := filepath.Dir(current); parent != current {
		listing.Parent = parent
	}
	for _, entry := range entries {
		child := filepath.Join(current, entry.Name())
		if !visibleHostDir(child) {
			continue
		}
		children, err := os.ReadDir(child)
		if err != nil {
			continue
		}
		listing.Dirs = append(listing.Dirs, HostDirEntry{
			Name: entry.Name(), Path: child, HasChildren: hasBrowsableChild(child, children),
		})
	}
	sort.SliceStable(listing.Dirs, func(i, j int) bool {
		return strings.ToLower(listing.Dirs[i].Name) < strings.ToLower(listing.Dirs[j].Name)
	})
	return listing, nil
}

func visibleHostDir(path string) bool {
	if strings.HasPrefix(filepath.Base(path), ".") {
		return false
	}
	info, err := os.Lstat(path)
	if err != nil || hostDirHidden(info) {
		return false
	}
	info, err = os.Stat(path)
	return err == nil && info.IsDir() && !hostDirHidden(info)
}

func hasBrowsableChild(path string, entries []os.DirEntry) bool {
	for _, entry := range entries {
		child := filepath.Join(path, entry.Name())
		if !visibleHostDir(child) {
			continue
		}
		dir, err := os.Open(child)
		if err != nil {
			continue
		}
		_, err = dir.Readdirnames(1)
		dir.Close()
		if err == nil || errors.Is(err, io.EOF) {
			return true
		}
	}
	return false
}

func appendHostShortcut(shortcuts []HostDirEntry, name, path string) []HostDirEntry {
	entries, err := os.ReadDir(path)
	if err != nil {
		return shortcuts
	}
	return append(shortcuts, HostDirEntry{
		Name: name, Path: path, HasChildren: hasBrowsableChild(path, entries),
	})
}
