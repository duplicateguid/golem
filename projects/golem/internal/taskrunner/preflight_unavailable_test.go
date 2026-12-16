package taskrunner

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// This file covers the sentinel introduced for optional callers. Before it, every preflight
// failure was an opaque formatted string, so a caller invoking an *optional*
// task could only choose between returning every error (which made
// `gol build images` refuse repositories the pipeline builds) and swallowing
// every error (which hid genuine staging failures). Both were in the tree.

// TestPreflightErrorsAreTaggedUnavailable pins which preflight conditions mean
// "this task cannot be run here" and which do not, and pins that tagging them
// left their rendered messages alone.
func TestPreflightErrorsAreTaggedUnavailable(t *testing.T) {
	tests := []struct {
		name string
		// probe returns the error under test, or nil when the condition cannot
		// be produced in this environment.
		probe func(t *testing.T) error
		// wantMessage is a substring the rendered error must still contain, so
		// wrapping cannot silently change what the user reads.
		wantMessage string
	}{
		{
			name: "no taskfile in the directory",
			probe: func(t *testing.T) error {
				return CheckTaskfileExists(t.TempDir())
			},
			wantMessage: "No taskfile found in the current directory",
		},
		{
			name: "taskfile exists but does not define the task",
			probe: func(t *testing.T) error {
				dir := t.TempDir()
				writeTaskfile(t, dir, "version: '3'\ntasks:\n  build:\n    cmds:\n      - echo build\n")
				return CheckTaskExists(dir, "stage-artifacts")
			},
			wantMessage: "not found in taskfile",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.probe(t)
			if err == nil {
				t.Skipf("condition not reproducible here (is the `task` binary present?)")
			}
			if !errors.Is(err, ErrTaskUnavailable) {
				t.Errorf("errors.Is(err, ErrTaskUnavailable) = false for %v", err)
			}
			if !strings.Contains(err.Error(), tt.wantMessage) {
				t.Errorf("rendered message changed: got %q, want it to contain %q", err.Error(), tt.wantMessage)
			}
		})
	}
}

// TestUnrelatedErrorIsNotUnavailable is the negative control. Without it, an
// ErrTaskUnavailable that matched everything would satisfy the tests above and
// re-introduce the swallow-everything behaviour under a new name.
func TestUnrelatedErrorIsNotUnavailable(t *testing.T) {
	if errors.Is(errors.New("cp: cannot stat 'dist/app'"), ErrTaskUnavailable) {
		t.Error("an ordinary task failure matched ErrTaskUnavailable")
	}
}

// TestCheckTaskfileExists_AcceptsEveryCasing is a preservation guard: the
// wrapping must not have disturbed the success path across the four accepted
// filenames.
func TestCheckTaskfileExists_AcceptsEveryCasing(t *testing.T) {
	for _, name := range []string{"taskfile.yml", "Taskfile.yml", "taskfile.yaml", "Taskfile.yaml"} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, name), []byte("version: '3'\n"), 0o644); err != nil {
				t.Fatalf("write %s: %v", name, err)
			}
			if err := CheckTaskfileExists(dir); err != nil {
				t.Errorf("unexpected error for %s: %v", name, err)
			}
		})
	}
}

// writeTaskfile writes a root taskfile into dir.
func writeTaskfile(t *testing.T, dir, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "taskfile.yml"), []byte(body), 0o644); err != nil {
		t.Fatalf("write taskfile: %v", err)
	}
}
