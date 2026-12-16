// Package profile knows the shells Golem supports, the rc file of each and the
// syntax of the lines to add to it. Golem prints those lines; it never writes
// a shell file.
package profile

import (
	"fmt"
	"path/filepath"
	"strings"
)

// Shell is a supported interactive shell.
type Shell int

// The supported shells.
const (
	Bash Shell = iota
	Zsh
	Fish
)

// Shells lists every supported shell.
var Shells = []Shell{Bash, Zsh, Fish}

// String returns the shell's name.
func (s Shell) String() string {
	switch s {
	case Bash:
		return "bash"
	case Zsh:
		return "zsh"
	case Fish:
		return "fish"
	default:
		return fmt.Sprintf("shell(%d)", int(s))
	}
}

// ProfilePath is the shell's primary rc file: the one to add lines to.
func (s Shell) ProfilePath(home string) string {
	switch s {
	case Bash:
		return filepath.Join(home, ".bashrc")
	case Zsh:
		return filepath.Join(home, ".zshrc")
	case Fish:
		return filepath.Join(home, ".config", "fish", "config.fish")
	default:
		return ""
	}
}

// ShellFromEnv maps $SHELL onto a supported shell.
func ShellFromEnv(shellEnv string) (Shell, bool) {
	base := filepath.Base(strings.TrimSpace(shellEnv))
	for _, s := range Shells {
		if s.String() == base {
			return s, true
		}
	}
	return 0, false
}
