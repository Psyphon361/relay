package archive

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"relay/internal/config"
)

type Streamer struct{}

func (Streamer) StreamDir(ctx context.Context, w io.Writer, root *os.Root, relPath string) error {
	return StreamDir(ctx, w, root, relPath)
}

// StreamDir writes an uncompressed ZIP of the selected directory's contents.
func StreamDir(ctx context.Context, w io.Writer, root *os.Root, relPath string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	relPath, err := config.SanitizeRelPath(relPath)
	if err != nil {
		return err
	}
	startPath := "."
	if relPath != "" {
		startPath = relPath
		// WalkDir follows a symlink at its starting path. Check every component
		// so a request cannot select a hidden directory or traverse a symlink.
		current := ""
		for _, component := range strings.Split(relPath, "/") {
			if strings.HasPrefix(component, ".") {
				return fmt.Errorf("hidden archive directory %q", relPath)
			}
			current = path.Join(current, component)
			info, err := root.Lstat(filepath.FromSlash(current))
			if err != nil {
				return err
			}
			if !info.IsDir() {
				return fmt.Errorf("%q is not a directory", current)
			}
		}
	}

	zw := zip.NewWriter(contextWriter{ctx: ctx, writer: w})
	err = fs.WalkDir(root.FS(), startPath, func(rel string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if rel == startPath {
			return nil
		}
		validated, err := config.SanitizeRelPath(rel)
		if strings.HasPrefix(entry.Name(), ".") || err != nil || validated != rel {
			if entry.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if entry.Type()&fs.ModeSymlink != 0 {
			return nil
		}
		name := rel
		if startPath != "." {
			name = strings.TrimPrefix(rel, startPath+"/")
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if info.IsDir() {
			header, err := zip.FileInfoHeader(info)
			if err != nil {
				return err
			}
			header.Name = name + "/"
			_, err = zw.CreateHeader(header)
			return err
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		return streamFile(zw, root, rel, name, info)
	})
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := zw.Close(); err != nil {
		return err
	}
	return ctx.Err()
}

func streamFile(zw *zip.Writer, root *os.Root, rel, name string, expected fs.FileInfo) (err error) {
	file, err := root.Open(filepath.FromSlash(rel))
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, file.Close()) }()
	info, err := file.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || !os.SameFile(expected, info) {
		return fmt.Errorf("file changed during archive: %q", rel)
	}
	header, err := zip.FileInfoHeader(info)
	if err != nil {
		return err
	}
	header.Name = name
	header.Method = zip.Store
	writer, err := zw.CreateHeader(header)
	if err != nil {
		return err
	}
	_, err = io.Copy(writer, file)
	return err
}

type contextWriter struct {
	ctx    context.Context
	writer io.Writer
}

func (w contextWriter) Write(p []byte) (int, error) {
	if err := w.ctx.Err(); err != nil {
		return 0, err
	}
	return w.writer.Write(p)
}
