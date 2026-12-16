package updater

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/charmbracelet/log"
	"github.com/duplicateguid/golem/projects/golem/internal/config"
)

// runCompletionCommand runs the completion generator and returns ONLY its
// stdout. It is separate from runCommand because combined output would let
// stderr diagnostics (styled nags, ANSI escapes, backticks) leak into the
// completion file that the user's shell sources.
var runCompletionCommand = defaultRunCompletionCommand

// defaultRunCompletionCommand runs name with args from a neutral working
// directory (os.TempDir) so workspace-scoped checks never fire, capturing
// stdout and stderr separately. Non-empty stderr is logged at debug level.
func defaultRunCompletionCommand(name string, args ...string) ([]byte, error) {
	var stdout, stderr bytes.Buffer
	cmd := exec.Command(name, args...)
	cmd.Dir = os.TempDir()
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	if stderr.Len() > 0 {
		log.Debug("completion command wrote to stderr", "stderr", stderr.String())
	}
	return stdout.Bytes(), err
}

// completionHeader is the first line cobra emits for a bash V2 completion script.
const completionHeader = "# bash completion V2 for"

// isValidCompletion reports whether out looks like a cobra bash completion script.
func isValidCompletion(out []byte) bool {
	return bytes.HasPrefix(out, []byte(completionHeader)) && bytes.IndexByte(out, 0x1b) < 0
}

// tempFile is the subset of *os.File used to finish writing a temp file.
type tempFile interface {
	Write([]byte) (int, error)
	Sync() error
	Chmod(os.FileMode) error
	Close() error
}

// finishTempFile writes data, syncs, sets perm and closes f. Close is always
// called so the descriptor never leaks; the first error is returned.
func finishTempFile(f tempFile, data []byte, perm os.FileMode) error {
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Chmod(perm); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

// finishTempFileFn is a seam so tests can force the finish step to fail.
var finishTempFileFn = finishTempFile

// maxSymlinkHops mirrors the OS limit on chained symlink resolution.
const maxSymlinkHops = 40

// resolveDest follows symlinks at dest so the atomic rename replaces the
// final target rather than any link in the chain (matching os.WriteFile). A
// dangling chain resolves to its last, missing target, which is then created;
// a missing non-symlink dest is returned unchanged.
func resolveDest(dest string) (string, error) {
	resolved, err := filepath.EvalSymlinks(dest)
	if err == nil {
		return resolved, nil
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	return followDanglingChain(dest)
}

// followDanglingChain walks symlink hops from path until it reaches a path
// that is not a symlink, failing after maxSymlinkHops. Each hop's directory is
// resolved with EvalSymlinks rather than cleaned lexically, so ".." in a
// relative target is applied to the real directory, as the kernel does.
func followDanglingChain(path string) (string, error) {
	for i := 0; i < maxSymlinkHops; i++ {
		dir, name := filepath.Split(path)
		if dir == "" {
			dir = "."
		}
		realDir, err := filepath.EvalSymlinks(dir)
		if err != nil {
			return "", err
		}
		path = filepath.Join(realDir, name)
		// Readlink fails for a missing or non-symlink path: the chain ends here.
		target, err := os.Readlink(path)
		if err != nil {
			return path, nil
		}
		if !filepath.IsAbs(target) {
			// Concatenate without cleaning; the next hop resolves the directory.
			target = realDir + string(filepath.Separator) + target
		}
		path = target
	}
	return "", fmt.Errorf("too many levels of symbolic links resolving %s", path)
}

// writeFileAtomic writes data to dest via a temp file in the same directory
// followed by a rename, so readers never observe a truncated file. A symlink
// at dest is preserved: the file it points to is replaced.
func writeFileAtomic(dest string, data []byte, perm os.FileMode) (err error) {
	if dest, err = resolveDest(dest); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(dest), ".gol.completion-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer func() {
		if err != nil {
			_ = os.Remove(tmpName)
		}
	}()
	if err = finishTempFileFn(tmp, data, perm); err != nil {
		return err
	}
	return os.Rename(tmpName, dest)
}

// regenerateCompletion writes bash completion to the configured completion
// file path. Failures are logged but never fatal.
func regenerateCompletion() {
	dest := config.CompletionFile()
	if dest == "" {
		log.Debug("skipping completion regeneration: no completion-file path")
		return
	}

	execPath, err := resolveExecutable()
	if err != nil {
		log.Debug("skipping completion regeneration", "err", err)
		return
	}

	out, err := runCompletionCommand(execPath, "completion", "bash")
	if err != nil {
		log.Debug("could not generate completion", "err", err)
		return
	}
	if !isValidCompletion(out) {
		log.Debug("not writing completion file: output is not a bash completion script", "path", dest)
		return
	}

	if err := os.MkdirAll(filepath.Dir(dest), 0755); err != nil {
		log.Debug("could not create completion directory", "err", err)
		return
	}

	if err := writeFileAtomic(dest, out, 0644); err != nil {
		log.Debug("could not write completion file", "path", dest, "err", err)
		return
	}

	log.Debug("regenerated bash completion", "path", dest)
}
