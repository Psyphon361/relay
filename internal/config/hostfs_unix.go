//go:build !windows

package config

import (
	"os"
	"path/filepath"
)

func defaultHostListing(listing *HostFSListing) (*HostFSListing, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	return listHostPath(home, listing)
}

func hostShortcuts() []HostDirEntry {
	shortcuts := []HostDirEntry{}
	if home, err := os.UserHomeDir(); err == nil {
		shortcuts = appendHostShortcut(shortcuts, "Home", home)
		for _, name := range []string{"Movies", "Pictures", "Downloads", "Desktop"} {
			shortcuts = appendHostShortcut(shortcuts, name, filepath.Join(home, name))
		}
	}
	return appendHostShortcut(shortcuts, "Volumes", "/Volumes")
}

func hostDirHidden(info os.FileInfo) bool {
	return false
}
