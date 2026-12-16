//go:build !windows

package updater

import (
	"os"
	"syscall"
)

// Reexec replaces the current process with a new instance of the given
// executable, preserving the original command-line arguments and environment.
// On Unix this uses execve(2) which replaces the process in-place.
func Reexec(executable string) error {
	return syscall.Exec(executable, os.Args, os.Environ())
}
