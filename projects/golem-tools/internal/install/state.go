package install

import (
	"fmt"
	"path/filepath"

	"github.com/duplicateguid/golem/projects/golem-tools/internal/sys"
)

// homeDirError explains a directory that needs a home directory to resolve.
const homeDirError = "resolve %s: no %s and no home directory: %w"

// StateDir is ${XDG_STATE_HOME:-~/.local/state}/golem: the install lock and
// the logs of TUI installs. It holds no tools and nothing on PATH.
func StateDir(env sys.Env) (string, error) {
	if v := env.Getenv("XDG_STATE_HOME"); v != "" && filepath.IsAbs(v) {
		return filepath.Join(v, "golem"), nil
	}
	home, err := env.HomeDir()
	if err != nil || home == "" {
		return "", fmt.Errorf(homeDirError, "the golem state dir", "XDG_STATE_HOME", err)
	}
	return filepath.Join(home, ".local", "state", "golem"), nil
}

// LockFile is the install lock inside the state dir.
func LockFile(stateDir string) string { return filepath.Join(stateDir, "tools.lock") }

// LogDir holds the aqua output of TUI installs inside the state dir.
func LogDir(stateDir string) string { return filepath.Join(stateDir, "tools-logs") }
