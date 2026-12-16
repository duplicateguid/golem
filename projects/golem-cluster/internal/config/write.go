package config

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

const (
	// newFileMode and secretFileMode match what Golem core creates.
	newFileMode    fs.FileMode = 0o644
	secretFileMode fs.FileMode = 0o600
	ownerWrite     fs.FileMode = 0o200
	dirMode        fs.FileMode = 0o700

	maxSymlinkHops = 40

	errWritingFmt = "writing %s: %w"
)

var (
	errChanged       = errors.New("the file changed while it was being edited; nothing was written, run the command again")
	errReadOnly      = errors.New("the file is read-only")
	errSymlinkLoop   = errors.New("too many levels of symbolic links")
	createTempFn     = os.CreateTemp
	renameFn         = os.Rename
	tempFileWriteAll = (*os.File).Write
)

// Save writes the file atomically, unless it changed since it was loaded: a
// writer that does not take the lock, such as Golem core, must not be
// overwritten. A symlinked config.yaml keeps its link, the mode is preserved,
// and a file holding a secret is never left readable by other users.
func (f *File) Save() error {
	data, err := encodeDocument(f.doc)
	if err != nil {
		return fmt.Errorf(errWritingFmt, f.path, err)
	}
	target, err := resolveTarget(f.path)
	if err != nil {
		return fmt.Errorf(errWritingFmt, f.path, err)
	}
	mode, err := targetMode(target)
	if err != nil {
		return fmt.Errorf(errWritingFmt, f.path, err)
	}
	if hasSecretValue(f.data) {
		mode &= secretFileMode
	}
	if err := writeAtomic(target, data, mode, func() error { return f.unchanged(target) }); err != nil {
		return fmt.Errorf(errWritingFmt, f.path, err)
	}
	f.loaded = data
	return nil
}

// unchanged reports an error when path no longer holds what was loaded.
func (f *File) unchanged(path string) error {
	current, err := readContent(path)
	if err != nil {
		return err
	}
	if (current == nil) != (f.loaded == nil) || !bytes.Equal(current, f.loaded) {
		return errChanged
	}
	return nil
}

func targetMode(path string) (fs.FileMode, error) {
	info, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return newFileMode, nil
	}
	if err != nil {
		return 0, err
	}
	// A rename would replace a file the user made read-only on purpose.
	if info.Mode().Perm()&ownerWrite == 0 {
		return 0, errReadOnly
	}
	return info.Mode().Perm(), nil
}

func resolveTarget(path string) (string, error) {
	for range maxSymlinkHops {
		link, err := os.Readlink(path)
		if err != nil {
			return path, nil // not a link, or does not exist yet
		}
		if !filepath.IsAbs(link) {
			link = filepath.Join(filepath.Dir(path), link)
		}
		path = link
	}
	return "", errSymlinkLoop
}

// writeAtomic writes a temporary file beside path and, if check still passes,
// renames it over path. The temporary file is created 0600, so a secret is
// never exposed.
func writeAtomic(path string, data []byte, mode fs.FileMode, check func() error) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, dirMode); err != nil {
		return err
	}
	tmp, err := createTempFn(dir, ".config-*.yaml")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }() // no-op once renamed

	_, writeErr := tempFileWriteAll(tmp, data)
	if err := errors.Join(writeErr, tmp.Chmod(mode), tmp.Sync(), tmp.Close()); err != nil {
		return err
	}
	if err := check(); err != nil {
		return err
	}
	return renameFn(tmp.Name(), path)
}
