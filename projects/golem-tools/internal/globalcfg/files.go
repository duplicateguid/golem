package globalcfg

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

const (
	// defaultFileMode is the mode of a newly created file.
	defaultFileMode fs.FileMode = 0o644
	dirMode         fs.FileMode = 0o755
	backupSuffix                = ".bak"
	// maxSymlinkHops bounds following a dangling symlink chain.
	maxSymlinkHops = 40

	writeErrFormat = "write %s: %w"
)

// Session tracks which files one run has already backed up, so each
// pre-existing file is backed up at most once per run.
type Session struct {
	backedUp map[string]bool
}

// NewSession starts a run.
func NewSession() *Session {
	return &Session{backedUp: map[string]bool{}}
}

// FileResult describes what happened to one file.
type FileResult struct {
	// Path is the path as requested.
	Path string
	// Target is the file actually written: Path with symlinks resolved.
	Target string
	// Existed reports that the file existed before the run.
	Existed bool
	// Changed reports that the rendered content differs from the file (in a
	// dry run: would be written).
	Changed bool
	// Wrote reports that the file was written.
	Wrote bool
	// Backup is the backup taken before writing, "" when none.
	Backup string
}

// WriteFile writes data to path unless the file already holds exactly data.
// It replaces a symlink's target rather than the link, keeps an existing
// file's mode (0644 for a new file), creates parent directories and backs an
// existing file up to path.bak (or the first free path.bak.N) before its first
// write in this session. A dry run reports what would happen without writing.
func (s *Session) WriteFile(path string, data []byte, dryRun bool) (FileResult, error) {
	res := FileResult{Path: path}
	target, err := resolveTarget(path)
	if err != nil {
		return res, err
	}
	res.Target = target
	old, mode, existed, err := readExisting(target)
	if err != nil {
		return res, err
	}
	res.Existed = existed
	if existed && bytes.Equal(old, data) {
		return res, nil
	}
	res.Changed = true
	if dryRun {
		return res, nil
	}
	if existed && !s.backedUp[target] {
		res.Backup = backupPath(target)
		if err := writeFileAtomic(res.Backup, old, mode); err != nil {
			return res, fmt.Errorf("back up %s: %w", target, err)
		}
		s.backedUp[target] = true
	}
	if err := writeFileAtomic(target, data, mode); err != nil {
		return res, err
	}
	res.Wrote = true
	return res, nil
}

// resolveTarget follows symlinks, including a dangling chain whose final
// target does not exist yet.
func resolveTarget(path string) (string, error) {
	fi, err := os.Lstat(path)
	if err != nil || fi.Mode()&fs.ModeSymlink == 0 {
		return path, nil
	}
	target, err := filepath.EvalSymlinks(path)
	if err == nil {
		return target, nil
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return "", fmt.Errorf("resolve %s: %w", path, err)
	}
	return followDangling(path)
}

func followDangling(path string) (string, error) {
	p := path
	for range maxSymlinkHops {
		link, err := os.Readlink(p)
		if err != nil {
			return p, nil
		}
		if !filepath.IsAbs(link) {
			link = filepath.Join(filepath.Dir(p), link)
		}
		p = link
	}
	return "", fmt.Errorf("resolve %s: too many symlinks", path)
}

// readExisting returns the file's content and mode; a missing file is not an
// error.
func readExisting(path string) ([]byte, fs.FileMode, bool, error) {
	fi, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, defaultFileMode, false, nil
	}
	if err != nil {
		return nil, 0, false, fmt.Errorf("stat %s: %w", path, err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, 0, false, fmt.Errorf("read %s: %w", path, err)
	}
	return data, fi.Mode().Perm(), true, nil
}

// backupPath is src.bak, or the first free src.bak.N when an earlier backup
// exists: a backup is the user's way back and is never clobbered.
func backupPath(src string) string {
	dst := src + backupSuffix
	for n := 1; pathExists(dst); n++ {
		dst = fmt.Sprintf("%s%s.%d", src, backupSuffix, n)
	}
	return dst
}

func pathExists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

// writeFileAtomic writes through a temp file in the same directory and a
// rename, so a crash never leaves a half-written file behind.
func writeFileAtomic(path string, data []byte, perm fs.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, dirMode); err != nil {
		return fmt.Errorf("create %s: %w", dir, err)
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".*")
	if err != nil {
		return fmt.Errorf(writeErrFormat, path, err)
	}
	name := tmp.Name()
	_, werr := tmp.Write(data)
	serr := tmp.Sync()
	cerr := tmp.Close()
	if err := errors.Join(werr, serr, cerr, os.Chmod(name, perm)); err != nil {
		_ = os.Remove(name)
		return fmt.Errorf(writeErrFormat, path, err)
	}
	if err := os.Rename(name, path); err != nil {
		_ = os.Remove(name)
		return fmt.Errorf(writeErrFormat, path, err)
	}
	syncDir(dir)
	return nil
}

// syncDir flushes a directory entry so the rename survives a crash. It is
// best-effort: some platforms (Windows) cannot open or sync a directory.
func syncDir(dir string) {
	d, err := os.Open(dir)
	if err != nil {
		return
	}
	_ = d.Sync()
	_ = d.Close()
}
