package config

// The config lock serialises the writes of config.yaml across processes. The
// cluster plugin, a separate module in duplicateguid/golem-plugins, implements
// the same protocol (internal/config/lock.go there): an exclusive flock(2) on
// "<config.yaml, symlinks resolved>.lock". Change both or neither.

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

const (
	lockSuffix = ".lock"
	lockMode   = 0o600

	maxSymlinkHops = 40

	errLockingFmt = "locking %s: %w"
)

var (
	// lockWait bounds how long one write waits for another; lockPoll is how
	// often it looks. Variables so tests need not wait that long.
	lockWait = 30 * time.Second
	lockPoll = 20 * time.Millisecond

	tryLockFn = tryLock

	errLockBusy    = errors.New("another command is still editing the config; retry when it has finished")
	errSymlinkLoop = errors.New("too many levels of symbolic links")
)

// lockTarget takes the lock for the config file at target, whose symlinks are
// already resolved, and returns the function releasing it. The lock file is
// left in place: removing it would let two processes lock different files.
func lockTarget(target string) (func(), error) {
	lockPath := target + lockSuffix
	f, err := openLockFile(lockPath)
	if err != nil {
		return nil, fmt.Errorf(errLockingFmt, lockPath, err)
	}
	if err := waitForLock(f); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf(errLockingFmt, lockPath, err)
	}
	return func() { _ = f.Close() }, nil // closing releases the lock
}

func openLockFile(lockPath string) (*os.File, error) {
	dir := filepath.Dir(lockPath)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, lockMode)
	if err != nil {
		return nil, err
	}
	keepOwner(lockPath, dir)
	return f, nil
}

// waitForLock polls rather than blocks, so the wait is bounded.
func waitForLock(f *os.File) error {
	deadline := time.Now().Add(lockWait)
	for {
		locked, err := tryLockFn(f)
		if locked || err != nil {
			return err
		}
		if !time.Now().Before(deadline) {
			return errLockBusy
		}
		time.Sleep(lockPoll)
	}
}

// resolveTarget follows path's symlinks to the file a write replaces, which
// need not exist yet.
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
