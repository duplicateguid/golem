package preflight

import (
	"os"
	"strings"

	"github.com/mattn/go-isatty"
)

// ── environment / TTY seams for testing ──────────────────────────────────

// getenvFn resolves an environment variable. Seam for deterministic tests.
var getenvFn = os.Getenv

// isTerminalFn reports whether the given fd is a terminal.
var isTerminalFn = isatty.IsTerminal

// isCygwinTerminalFn reports whether the given fd is a Cygwin/MSYS terminal.
var isCygwinTerminalFn = isatty.IsCygwinTerminal

// stdinFdFn returns the file descriptor to test for interactivity.
var stdinFdFn = func() uintptr { return os.Stdin.Fd() }

// ── CI detection ──────────────────────────────────────────────────────────

// IsCI reports whether Golem is running in a CI environment.
//
// This is the single canonical CI definition for all of Golem: it is true iff
// the CI environment variable is set to a truthy value (e.g. CI=true, CI=1, CI=yes). There is deliberately
// no GOLEM_CI override, no config flag and no --ci flag.
func IsCI() bool {
	return isTruthy(getenvFn("CI"))
}

// ── TTY detection ─────────────────────────────────────────────────────────

// IsInteractive reports whether stdin is attached to a terminal. It returns
// false for non-interactive local runs (cron, git hooks, IDE tasks, agents)
// so those never prompt.
func IsInteractive() bool {
	fd := stdinFdFn()
	return isTerminalFn(fd) || isCygwinTerminalFn(fd)
}

// ── shared helpers ────────────────────────────────────────────────────────

// isTruthy reports whether an environment-variable value should be treated as
// "on". Empty and the common negative spellings are false; anything else is
// true, so both CI=true and CI=1 are honored.
func isTruthy(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "", "0", "false", "no", "off":
		return false
	default:
		return true
	}
}
