package config

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

const (
	lockSuffix = ".lock"
	lockMode   = 0o600
	// lockWait bounds how long one edit waits for another; lockPoll is how
	// often it looks.
	lockWait = 30 * time.Second
	lockPoll = 20 * time.Millisecond

	errLockingFmt = "locking %s: %w"
)

var errLockBusy = errors.New("another command is still editing the config; retry when it has finished")

// Lock takes the exclusive lock that serialises edits of dir's config.yaml, so
// hold it from Load until Save. It lives in a sidecar file beside the file the
// config resolves to, which is left in place: removing it would let two
// processes lock different files.
func Lock(ctx context.Context, dir string) (func(), error) {
	path, err := configPath(dir)
	if err != nil {
		return nil, err
	}
	target, err := resolveTarget(path)
	if err != nil {
		return nil, fmt.Errorf(errLockingFmt, path, err)
	}
	lockPath := target + lockSuffix
	if err := os.MkdirAll(filepath.Dir(lockPath), dirMode); err != nil {
		return nil, fmt.Errorf(errLockingFmt, lockPath, err)
	}
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, lockMode)
	if err != nil {
		return nil, fmt.Errorf(errLockingFmt, lockPath, err)
	}
	if err := waitForLock(ctx, f); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf(errLockingFmt, lockPath, err)
	}
	return func() { _ = f.Close() }, nil // closing releases the lock
}

// waitForLock polls rather than blocks, so an interrupt still gets through.
func waitForLock(ctx context.Context, f *os.File) error {
	ctx, cancel := context.WithTimeout(ctx, lockWait)
	defer cancel()
	tick := time.NewTicker(lockPoll)
	defer tick.Stop()
	for {
		locked, err := tryLock(f)
		if locked || err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return errors.Join(errLockBusy, ctx.Err())
		case <-tick.C:
		}
	}
}
