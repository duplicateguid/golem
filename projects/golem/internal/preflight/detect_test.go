package preflight

import (
	"strings"
	"testing"
)

// swapVar temporarily replaces the value at target for the duration of the
// test, restoring it on cleanup. Mirrors the internal/toolinventory helper.
func swapVar[T any](t *testing.T, target *T, val T) {
	t.Helper()
	orig := *target
	*target = val
	t.Cleanup(func() { *target = orig })
}

func TestIsCI(t *testing.T) {
	tests := []struct {
		name string
		ci   string
		want bool
	}{
		{"unset", "", false},
		{"true", "true", true},
		{"one", "1", true},
		{"TRUE", "TRUE", true},
		{"yes", "yes", true},
		{"on", "on", true},
		{"padded true", "  true  ", true},
		{"zero", "0", false},
		{"false", "false", false},
		{"no", "no", false},
		{"off", "off", false},
		{"mixed false", "False", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			swapVar(t, &getenvFn, func(key string) string {
				if key == "CI" {
					return tc.ci
				}
				return ""
			})
			if got := IsCI(); got != tc.want {
				t.Errorf("IsCI() with CI=%q = %v, want %v", tc.ci, got, tc.want)
			}
		})
	}
}

func TestIsInteractive(t *testing.T) {
	tests := []struct {
		name     string
		terminal bool
		cygwin   bool
		want     bool
	}{
		{"tty", true, false, true},
		{"cygwin only", false, true, true},
		{"not a tty", false, false, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			swapVar(t, &stdinFdFn, func() uintptr { return 0 })
			swapVar(t, &isTerminalFn, func(uintptr) bool { return tc.terminal })
			swapVar(t, &isCygwinTerminalFn, func(uintptr) bool { return tc.cygwin })
			if got := IsInteractive(); got != tc.want {
				t.Errorf("IsInteractive() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestIsTruthy(t *testing.T) {
	tests := []struct {
		in   string
		want bool
	}{
		{"", false},
		{" ", false},
		{"0", false},
		{"false", false},
		{"no", false},
		{"off", false},
		{"1", true},
		{"true", true},
		{"anything", true},
	}
	for _, tc := range tests {
		t.Run(strings.ReplaceAll(tc.in, " ", "_"), func(t *testing.T) {
			if got := isTruthy(tc.in); got != tc.want {
				t.Errorf("isTruthy(%q) = %v, want %v", tc.in, got, tc.want)
			}
		})
	}
}
