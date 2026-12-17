//go:build unix

package config

import (
	"errors"
	"os"
	"syscall"
)

// chownFn is the seam through which keepOwner changes ownership. It does not
// follow a symlink: a root run must not hand over whatever a link points at.
var chownFn = os.Lchown

// tryLock takes an exclusive flock on f without blocking. The kernel releases it
// if the process dies.
func tryLock(f *os.File) (bool, error) {
	err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) //nolint:gosec // a file descriptor fits in an int
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return false, nil
	}
	return err == nil, err
}

// keepOwner gives path the owner of like, so that what root writes on a user's
// behalf (sudo) stays the user's: a replaced config.yaml keeps its owner and the
// lock file does not shut the user out. Only root can, so failure is ignored.
func keepOwner(path, like string) {
	info, err := os.Stat(like)
	if err != nil {
		return
	}
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		_ = chownFn(path, int(st.Uid), int(st.Gid))
	}
}
