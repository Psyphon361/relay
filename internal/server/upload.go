package server

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"relay/internal/config"
)

type stagedUpload struct {
	root  *os.Root
	stage string
	name  string
	size  int64
}

const (
	maxUploadFiles = 64
	maxUploadParts = 128

	maxUploadSubdirDepth = 16
	maxUploadSubdirBytes = 1024
	maxUploadNameBytes   = 255
)

type uploadedFile struct {
	Name    string `json:"name"`
	RelPath string `json:"relPath"`
	Size    int64  `json:"size"`
}

func (s *Server) uploadEnabled() bool {
	s.cfgMu.RLock()
	defer s.cfgMu.RUnlock()
	cfg := s.cfg
	if cfg.ReadOnly || cfg.UploadRootID == "" {
		return false
	}
	lease, err := s.roots.AcquireRoot(cfg.UploadRootID)
	if err != nil {
		return false
	}
	defer lease.Release()
	return true
}

type contextReader struct {
	ctx context.Context
	r   io.Reader
}

// multipartBody distinguishes a real final boundary from unexpected EOF while
// parsing headers for the next part. The multipart package can return plain EOF
// for both cases. A final boundary without a trailing newline is also valid.
type multipartBody struct {
	io.ReadCloser
	marker []byte
	tail   []byte
}

func (b *multipartBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if n > 0 {
		// The marker is at most the boundary length plus its delimiters.
		// Preserve only the tail of the most recently read bytes.
		keep := len(b.marker) + 1024
		if n >= keep {
			b.tail = append(b.tail[:0], p[n-keep:n]...)
		} else {
			b.tail = append(b.tail, p[:n]...)
			if len(b.tail) > keep {
				b.tail = append(b.tail[:0], b.tail[len(b.tail)-keep:]...)
			}
		}
	}
	if err == io.EOF && !bytes.HasSuffix(bytes.TrimRight(b.tail, " \t\r\n"), b.marker) {
		err = io.ErrUnexpectedEOF
	}
	return n, err
}

func (r contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(p)
}

// uploadCopyError reports a failed copy from the network to disk. Only the disk
// side returns a PathError.
func uploadCopyError(w http.ResponseWriter, err error) {
	var tooLarge *http.MaxBytesError
	var disk *fs.PathError
	switch {
	case errors.As(err, &tooLarge):
		apiError(w, http.StatusRequestEntityTooLarge, "upload_too_large")
	case errors.As(err, &disk):
		uploadDiskError(w, err)
	case errors.Is(err, os.ErrDeadlineExceeded):
		apiError(w, http.StatusRequestTimeout, "upload_stalled")
	default:
		apiError(w, http.StatusBadRequest, "invalid_upload")
	}
}

func uploadDiskError(w http.ResponseWriter, err error) {
	if diskFull(err) {
		apiError(w, http.StatusInsufficientStorage, "disk_full")
		return
	}
	apiError(w, http.StatusInternalServerError, "upload_failed")
}

func diskFull(err error) bool {
	return errors.Is(err, syscall.ENOSPC) || errors.Is(err, syscall.EDQUOT) ||
		// ERROR_HANDLE_DISK_FULL, ERROR_DISK_FULL and ERROR_DISK_QUOTA_EXCEEDED.
		(runtime.GOOS == "windows" && (errors.Is(err, syscall.Errno(39)) ||
			errors.Is(err, syscall.Errno(112)) || errors.Is(err, syscall.Errno(1295))))
}

// idleBody ends an upload whose sender has gone silent. Any progress postpones
// the deadline, so a slow upload can take as long as it needs.
type idleBody struct {
	io.ReadCloser
	control *http.ResponseController
	limit   time.Duration
	set     time.Time
}

func (b *idleBody) Read(p []byte) (int, error) {
	// Reads are small, so moving the deadline each time would be wasteful.
	if now := time.Now(); now.Sub(b.set) > b.limit/10 {
		b.set = now
		_ = b.control.SetReadDeadline(now.Add(b.limit))
	}
	return b.ReadCloser.Read(p)
}

type createdDir struct {
	path string
	info fs.FileInfo
}

// checkUploadSubdir validates a destination without creating anything. Its
// existing components must be real directories; the rest may be missing.
func checkUploadSubdir(root *os.Root, subdir string) (string, error) {
	canonical, valid := visiblePath(subdir)
	if !valid || len(canonical) > maxUploadSubdirBytes {
		return "", os.ErrInvalid
	}
	if canonical == "" {
		return "", nil
	}
	components := strings.Split(canonical, "/")
	if len(components) > maxUploadSubdirDepth {
		return "", os.ErrInvalid
	}
	// Checked up front: a name below a missing folder would only fail at Mkdir.
	for _, component := range components {
		if len(component) > maxUploadNameBytes {
			return "", os.ErrInvalid
		}
	}
	current := ""
	for _, component := range components {
		current = filepath.Join(current, component)
		info, err := root.Lstat(current)
		if errors.Is(err, os.ErrNotExist) {
			break
		}
		if err != nil || !info.IsDir() {
			return "", os.ErrInvalid
		}
	}
	return canonical, nil
}

// makeUploadDirs creates the missing directories of a checked path one at a
// time, never through a symlink. It returns those it created, even on failure.
func makeUploadDirs(root *os.Root, canonical string) ([]createdDir, error) {
	var created []createdDir
	if canonical == "" {
		return nil, nil
	}
	current := ""
	for _, component := range strings.Split(canonical, "/") {
		current = filepath.Join(current, component)
		info, err := root.Lstat(current)
		made := false
		if errors.Is(err, os.ErrNotExist) {
			err = root.Mkdir(current, 0755)
			// A concurrent upload may create it first; it is then not ours to remove.
			if err != nil && !errors.Is(err, os.ErrExist) {
				return created, err
			}
			made = err == nil
			info, err = root.Lstat(current)
		}
		if err != nil {
			return created, err
		}
		if !info.IsDir() {
			return created, os.ErrInvalid
		}
		if made {
			created = append(created, createdDir{current, info})
		}
	}
	return created, nil
}

// removeUploadDirs removes, deepest first, the directories that are still the
// ones created and still empty.
func removeUploadDirs(root *os.Root, created []createdDir) {
	for i := len(created) - 1; i >= 0; i-- {
		info, err := root.Lstat(created[i].path)
		if err == nil && os.SameFile(info, created[i].info) {
			_ = root.Remove(created[i].path)
		}
	}
}

func openUploadTarget(root *os.Root, canonical string) (*os.Root, error) {
	info, err := lstatVisiblePath(root, canonical)
	if err != nil || !info.IsDir() {
		return nil, os.ErrInvalid
	}
	if canonical == "" {
		return root, nil
	}
	target, err := root.OpenRoot(localPath(canonical))
	if err != nil {
		return nil, err
	}
	opened, err := target.Stat(".")
	if err != nil || !os.SameFile(info, opened) {
		_ = target.Close()
		return nil, os.ErrInvalid
	}
	return target, nil
}

// copyUpload creates a fresh file without replacing an existing entry.
func copyUpload(ctx context.Context, item stagedUpload, target *os.Root, name string) error {
	info, err := item.root.Lstat(item.stage)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return os.ErrInvalid
	}
	source, err := item.root.Open(item.stage)
	if err != nil {
		return err
	}
	defer source.Close()
	opened, err := source.Stat()
	if err != nil {
		return err
	}
	if !os.SameFile(info, opened) {
		return os.ErrInvalid
	}
	dest, err := target.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
	if err != nil {
		return err
	}
	_, err = io.Copy(dest, contextReader{ctx, source})
	if err == nil {
		err = ctx.Err()
	}
	if err == nil {
		err = dest.Sync()
	}
	if err == nil {
		err = ctx.Err()
	}
	if closeErr := dest.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		_ = target.Remove(name)
	}
	return err
}

func linkUnsupported(err error) bool {
	return errors.Is(err, errors.ErrUnsupported) ||
		errors.Is(err, syscall.ENOTSUP) || errors.Is(err, syscall.EOPNOTSUPP) ||
		errors.Is(err, syscall.EPERM) || errors.Is(err, syscall.EXDEV) ||
		(runtime.GOOS == "windows" && (errors.Is(err, syscall.Errno(1)) ||
			errors.Is(err, syscall.Errno(17)) || errors.Is(err, syscall.Errno(50))))
}

func (s *Server) handleUpload(w http.ResponseWriter, r *http.Request) {
	w = s.recordUploadFailure(w, r)
	if !s.uploadEnabled() {
		apiError(w, http.StatusForbidden, "read_only")
		return
	}
	select {
	case s.uploads <- struct{}{}:
		defer func() { <-s.uploads }()
	case <-r.Context().Done():
		return
	}
	s.cfgMu.RLock()
	cfg := s.cfg
	if cfg.ReadOnly || cfg.UploadRootID == "" {
		s.cfgMu.RUnlock()
		apiError(w, http.StatusForbidden, "read_only")
		return
	}
	lease, err := s.roots.AcquireRoot(cfg.UploadRootID)
	s.cfgMu.RUnlock()
	if err != nil {
		apiError(w, http.StatusForbidden, "read_only")
		return
	}
	defer lease.Release()
	root := lease.Root
	limit := s.MaxUploadBytes
	if limit <= 0 {
		limit = DefaultMaxUploadBytes
	}
	if r.ContentLength > limit {
		apiError(w, http.StatusRequestEntityTooLarge, "upload_too_large")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	_, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || params["boundary"] == "" {
		apiError(w, http.StatusBadRequest, "invalid_upload")
		return
	}
	idle := &idleBody{ReadCloser: r.Body, control: http.NewResponseController(w), limit: s.uploadIdle}
	r.Body = &multipartBody{ReadCloser: idle, marker: []byte("\n--" + params["boundary"] + "--")}
	reader, err := r.MultipartReader()
	if err != nil {
		apiError(w, http.StatusBadRequest, "invalid_upload")
		return
	}
	query := r.URL.Query()
	subdir := query.Get("subdir")
	subdirSet := query.Has("subdir")
	// Sent with single files, so that the host can recognize them later.
	modified, modifiedErr := strconv.ParseInt(query.Get("modified"), 10, 64)
	hasModified := modifiedErr == nil
	var target *os.Root
	var canonical string
	var staged []stagedUpload
	var created []createdDir
	var marker string
	removeMarker := func() {
		if marker != "" {
			_ = target.Remove(marker)
			marker = ""
		}
	}
	uploaded := []uploadedFile{}
	defer func() {
		removeMarker()
		for _, item := range staged {
			if item.stage != "" {
				_ = item.root.Remove(item.stage)
			}
		}
		if target != nil && target != root {
			_ = target.Close()
		}
		if len(uploaded) == 0 && len(created) > 0 {
			s.uploadDirs.Lock()
			removeUploadDirs(root, created)
			s.uploadDirs.Unlock()
		}
	}()
	checkSubdir := func() bool {
		canonical, err = checkUploadSubdir(root, subdir)
		if err != nil {
			apiError(w, http.StatusBadRequest, "invalid_path")
			return false
		}
		return true
	}
	// Folders are made only once there is a valid file to put in them.
	openTarget := func() bool {
		// Another upload that made the same folder may fail and remove it if it is
		// empty. An empty stage file keeps it until there is a real one.
		s.uploadDirs.Lock()
		defer s.uploadDirs.Unlock()
		made, err := makeUploadDirs(root, canonical)
		created = append(created, made...)
		if err == nil {
			target, err = openUploadTarget(root, canonical)
		}
		if err == nil && canonical != "" {
			name := newStageName()
			var file *os.File
			if file, err = target.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644); err == nil {
				marker = name
				err = file.Close()
			}
		}
		if errors.Is(err, os.ErrInvalid) {
			apiError(w, http.StatusBadRequest, "invalid_path")
			return false
		}
		if err != nil {
			uploadDiskError(w, err)
			return false
		}
		return true
	}
	if subdirSet && !checkSubdir() {
		return
	}
	for partCount := 0; ; partCount++ {
		part, err := reader.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			uploadCopyError(w, err)
			return
		}
		if partCount >= maxUploadParts {
			apiError(w, http.StatusBadRequest, "invalid_upload")
			return
		}
		if part.FormName() == "subdir" && part.FileName() == "" {
			data, err := io.ReadAll(io.LimitReader(contextReader{r.Context(), part}, 4097))
			if err != nil {
				uploadCopyError(w, err)
				return
			}
			if len(data) > 4096 || (subdirSet && subdir != string(data)) {
				apiError(w, http.StatusBadRequest, "invalid_path")
				return
			}
			subdir, subdirSet = string(data), true
			if target == nil && !checkSubdir() {
				return
			}
			continue
		}
		if part.FormName() != "file" || len(staged) >= maxUploadFiles {
			apiError(w, http.StatusBadRequest, "invalid_upload")
			return
		}
		// Part.FileName strips path components, so validate the original name.
		_, params, err := mime.ParseMediaType(part.Header.Get("Content-Disposition"))
		name, nameErr := config.SanitizeFilename(params["filename"])
		if err != nil || nameErr != nil || strings.HasPrefix(name, ".") {
			apiError(w, http.StatusBadRequest, "invalid_filename")
			return
		}
		if subdirSet && target == nil && !openTarget() {
			return
		}
		stageRoot := target
		if stageRoot == nil {
			stageRoot = root
		}
		item := stagedUpload{root: stageRoot, stage: newStageName(), name: name}
		file, err := stageRoot.OpenFile(item.stage, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
		if err != nil {
			uploadDiskError(w, err)
			return
		}
		staged = append(staged, item)
		if stageRoot == target {
			removeMarker()
		}
		size, copyErr := io.Copy(file, contextReader{r.Context(), part})
		var syncErr error
		if copyErr == nil {
			syncErr = file.Sync()
		}
		closeErr := file.Close()
		if copyErr != nil {
			uploadCopyError(w, copyErr)
			return
		}
		if err := errors.Join(syncErr, closeErr); err != nil {
			uploadDiskError(w, err)
			return
		}
		staged[len(staged)-1].size = size
	}
	// Everything has arrived. A deadline left in place would cancel the request
	// while large files are still being saved.
	_ = idle.control.SetReadDeadline(time.Time{})
	if len(staged) == 0 || r.Context().Err() != nil {
		apiError(w, http.StatusBadRequest, "invalid_upload")
		return
	}
	// Only reached without a target when no subdir preceded the files.
	if target == nil && ((!subdirSet && !checkSubdir()) || !openTarget()) {
		return
	}
	info, err := lstatVisiblePath(root, canonical)
	opened, statErr := target.Stat(".")
	if err != nil || statErr != nil || !os.SameFile(info, opened) {
		apiError(w, http.StatusBadRequest, "invalid_path")
		return
	}
	for i, item := range staged {
		if item.root == target {
			continue
		}
		stage := newStageName()
		if err := copyUpload(r.Context(), item, target, stage); err != nil {
			uploadDiskError(w, err)
			return
		}
		if err := item.root.Remove(item.stage); err != nil {
			_ = target.Remove(stage)
			apiError(w, http.StatusInternalServerError, "upload_failed")
			return
		}
		staged[i].root, staged[i].stage = target, stage
	}
	defer func() {
		if len(uploaded) > 0 {
			s.refreshAsync()
		}
	}()
	for i, item := range staged {
		for {
			if r.Context().Err() != nil {
				return
			}
			name, err := config.UniqueFilename(target, "", item.name)
			if err != nil {
				apiError(w, http.StatusInternalServerError, "upload_failed")
				return
			}
			rel := path.Join(canonical, name)
			err = target.Link(item.stage, name)
			if linkUnsupported(err) {
				err = copyUpload(r.Context(), item, target, name)
			}
			if errors.Is(err, os.ErrExist) {
				continue
			}
			if err != nil {
				uploadDiskError(w, err)
				return
			}
			if item.root.Remove(item.stage) == nil {
				staged[i].stage = ""
			}
			uploaded = append(uploaded, uploadedFile{name, rel, item.size})
			if hasModified && len(staged) == 1 {
				s.rememberUpload(root, uploadKey{cfg.UploadRootID, canonical, item.name, item.size, modified}, rel)
			}
			break
		}
	}
	writeJSON(w, http.StatusCreated, map[string]any{"uploaded": uploaded})
}
