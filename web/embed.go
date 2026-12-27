package web

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var DistFS embed.FS

// FS returns the embedded frontend assets rooted at dist.
func FS() (fs.FS, error) {
	return fs.Sub(DistFS, "dist")
}
