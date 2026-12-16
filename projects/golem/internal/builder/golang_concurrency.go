package builder

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/charmbracelet/log"
)

// This file holds the two guards that make a Go executable build tell the truth
// about its own output.
//
// Every Go executable build stages into <projectDir>/artifacts, a path derived
// from the project directory alone — so --artifact-dir, which looks like it
// isolates two builds, does not: they share one staging directory and each
// wipes it on startup. Two concurrent builds of the same project therefore
// destroy each other's binaries, and because relocation moves whatever happens
// to be in the directory rather than what was asked for, both processes print
// success and exit 0 with an artifact directory missing a platform.
//
// The staging path cannot simply be made per-invocation: the CI path builds
// inside a container that is handed "-o artifacts/<name>" against a bind mount,
// and the build image writes coverage to artifacts/test-results. So the two
// guards are instead:
//
//   - buildDirLock serialises builds that share a staging directory. The lock is
//     keyed by that directory, so two builds of *different* projects never
//     contend — the build pipeline's deliberate cross-project concurrency is
//     untouched.
//   - assertPlatformArtifacts refuses to call a build successful when it did not
//     produce one binary per requested platform. That is the post-condition
//     whose absence turned a destroyed artifact into a green build rather than a
//     loud one, and it holds whatever the cause.

// goBuildLockPoll is how often a waiting build retries the lock.
var goBuildLockPoll = 50 * time.Millisecond

// goBuildLockTimeout bounds the wait for a peer build to finish. It is generous
// because the thing being waited on is a full compile-and-test cycle; it exists
// so a lock that is somehow neither released nor detectably stale still fails
// with an explanation instead of hanging forever.
var goBuildLockTimeout = 30 * time.Minute

// errLockHeld reports that the lock file exists and its holder is alive. It is
// internal to the acquire loop and never reaches a caller.
var errLockHeld = errors.New("build directory lock held")

// processAlive reports whether a process with the given PID currently exists.
// It is a package var so tests can drive stale-lock handling deterministically
// rather than by allocating real PIDs.
var processAlive = defaultProcessAlive

// buildDirLock is a held lock on a Go build's staging directory.
type buildDirLock struct{ path string }

// lockBuildDir acquires an exclusive, cross-process lock covering buildDir,
// blocking while another build holds it.
//
// The lock file lives beside the OS temp directory rather than inside the
// project, because prepareBuildDir removes buildDir wholesale and a lock stored
// under it would delete itself; a lock left in the project tree would also show
// up as an untracked file after a crash. Its name is derived from the absolute
// staging path, which is what makes the lock per-project.
func lockBuildDir(buildDir string) (*buildDirLock, error) {
	path := buildDirLockPath(buildDir)
	deadline := time.Now().Add(goBuildLockTimeout)
	for {
		err := tryCreateLock(path)
		if err == nil {
			return &buildDirLock{path: path}, nil
		}
		if !errors.Is(err, errLockHeld) {
			return nil, fmt.Errorf("locking build directory %s: %w", buildDir, err)
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf(
				"timed out after %s waiting for another gol build to release %s; "+
					"concurrent builds of the same project share this staging directory and are run one at a time",
				goBuildLockTimeout, buildDir)
		}
		time.Sleep(goBuildLockPoll)
	}
}

// release removes the lock file. A nil lock releases nothing, so callers can
// defer unconditionally.
func (l *buildDirLock) release() {
	if l == nil {
		return
	}
	if err := os.Remove(l.path); err != nil && !os.IsNotExist(err) {
		log.Warnf("could not remove build lock %s: %v", l.path, err)
	}
}

// tryCreateLock makes one attempt to create the lock file exclusively. It
// returns errLockHeld when a live peer holds it, and reclaims the lock when the
// recorded holder is gone — a build killed mid-flight must not leave a project
// permanently unbuildable.
func tryCreateLock(path string) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err == nil {
		_, writeErr := fmt.Fprintln(f, os.Getpid())
		closeErr := f.Close()
		if writeErr != nil {
			return writeErr
		}
		return closeErr
	}
	if !os.IsExist(err) {
		return err
	}
	if holderAlive(path) {
		return errLockHeld
	}
	log.Warnf("reclaiming stale build lock %s (holder is gone)", path)
	if rmErr := os.Remove(path); rmErr != nil && !os.IsNotExist(rmErr) {
		return rmErr
	}
	return errLockHeld
}

// holderAlive reports whether the PID recorded in the lock file still exists.
// An unreadable or unparseable lock file is treated as held: refusing to steal a
// lock we cannot account for is the safer failure, since the cost is a wait and
// the cost of the alternative is the corruption this lock exists to prevent.
func holderAlive(path string) bool {
	data, err := os.ReadFile(path) //nolint:gosec // path is derived from a hash, not user input
	if err != nil {
		return true
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil || pid <= 0 {
		return true
	}
	return processAlive(pid)
}

// buildDirLockPath returns the lock file path for a staging directory. The name
// hashes the absolute path so two different projects can never collide and the
// same project always maps to one lock, whatever relative path was typed.
func buildDirLockPath(buildDir string) string {
	abs, err := filepath.Abs(buildDir)
	if err != nil {
		abs = buildDir
	}
	sum := sha256.Sum256([]byte(abs))
	return filepath.Join(os.TempDir(), "golem-build-"+hex.EncodeToString(sum[:8])+".lock")
}

// assertPlatformArtifacts verifies that the finished build produced one binary
// per requested platform in dir.
//
// A Go build that is asked for linux/amd64 and windows/amd64 and delivers only
// the .exe has failed, whatever its exit status; relocation moves whatever it
// finds and never compares that against what was asked for, so without this
// check an incomplete artifact directory is indistinguishable from a correct
// one. Naming the missing platforms is the point: "err != nil" would not tell
// an operator which half of the release is absent.
func assertPlatformArtifacts(dir, binaryName string, platforms []GoPlatform) error {
	var missing []string
	for _, p := range platforms {
		name := platformBinaryName(binaryName, p)
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			missing = append(missing, fmt.Sprintf("%s (%s)", p.String(), name))
		}
	}
	if len(missing) == 0 {
		return nil
	}
	return fmt.Errorf("build produced no binary for %d of %d requested platforms in %s: %s",
		len(missing), len(platforms), dir, strings.Join(missing, ", "))
}

// defaultProcessAlive reports whether a process with the given PID exists.
//
// The two platforms answer differently: on Windows os.FindProcess opens a
// handle and fails when the process is gone, while on Unix it never fails and
// the liveness question is asked with signal 0. EPERM there means the process
// exists and belongs to somebody else, which is still alive.
func defaultProcessAlive(pid int) bool {
	p, err := os.FindProcess(pid)
	if err != nil {
		return false
	}
	if runtime.GOOS == goosWindows {
		_ = p.Release()
		return true
	}
	err = p.Signal(syscall.Signal(0))
	switch {
	case err == nil, errors.Is(err, os.ErrPermission):
		return true
	default:
		return false
	}
}
