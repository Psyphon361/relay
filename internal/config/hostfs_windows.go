//go:build windows

package config

import (
	"os"
	"path/filepath"
	"syscall"

	"golang.org/x/sys/windows"
)

func defaultHostListing(listing *HostFSListing) (*HostFSListing, error) {
	mask, err := windows.GetLogicalDrives()
	if err != nil {
		return nil, err
	}
	for i := 0; i < 26; i++ {
		if mask&(1<<i) == 0 {
			continue
		}
		name := string(rune('A'+i)) + ":"
		path := name + `\`
		entries, err := os.ReadDir(path)
		listing.Dirs = append(listing.Dirs, HostDirEntry{
			Name: name, Path: path, HasChildren: err == nil && hasBrowsableChild(path, entries),
		})
	}
	return listing, nil
}

func hostShortcuts() []HostDirEntry {
	shortcuts := []HostDirEntry{}
	if home, err := os.UserHomeDir(); err == nil {
		shortcuts = appendHostShortcut(shortcuts, "Home", home)
		for _, name := range []string{"Videos", "Pictures"} {
			shortcuts = appendHostShortcut(shortcuts, name, filepath.Join(home, name))
		}
	}
	return shortcuts
}

func hostDirHidden(info os.FileInfo) bool {
	attrs, ok := info.Sys().(*syscall.Win32FileAttributeData)
	return ok && attrs.FileAttributes&(windows.FILE_ATTRIBUTE_HIDDEN|windows.FILE_ATTRIBUTE_SYSTEM) != 0
}
