package cmd

import (
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/generators"
	"github.com/spf13/cobra"
)

// TestRunDriftPreflight_VerboseErrorSurfaced asserts that under --verbose a
// detection error is announced on stderr (and still swallowed: no exit).
func TestRunDriftPreflight_VerboseErrorSurfaced(t *testing.T) {
	root := workspaceDir(t)
	swapFunc(t, &getwdForDriftFn, func() (string, error) { return root, nil })
	swapFunc(t, &detectDriftFn, func(string, string) (*generators.DriftReport, error) {
		return nil, errBoom
	})
	swapFunc(t, &verbose, true)
	exited := false
	swapFunc(t, &driftExitFn, func(int) { exited = true })

	out := captureStderr(t, func() { runDriftPreflight(&cobra.Command{Use: "build"}) })
	if !strings.Contains(out, "drift check skipped") {
		t.Errorf("stderr = %q, want the verbose skip notice", out)
	}
	if !strings.Contains(out, errBoom.Error()) {
		t.Errorf("stderr = %q, want the cause %q", out, errBoom.Error())
	}
	if exited {
		t.Error("a detection error must never trigger the exit seam")
	}
}

// TestEmitCIMigrationNag_VerboseErrorSurfaced asserts the migration nag's
// verbose error branch prints a skip notice and never mutates or exits.
func TestEmitCIMigrationNag_VerboseErrorSurfaced(t *testing.T) {
	swapFunc(t, &detectCIMigrationFn, func(string) (generators.SuggestedChange, bool, error) {
		return generators.SuggestedChange{}, false, errBoom
	})
	swapFunc(t, &verbose, true)

	out := captureStderr(t, func() { emitCIMigrationNag(&cobra.Command{Use: "build"}, t.TempDir()) })
	if !strings.Contains(out, "CI migration check skipped") {
		t.Errorf("stderr = %q, want the verbose skip notice", out)
	}
	if !strings.Contains(out, errBoom.Error()) {
		t.Errorf("stderr = %q, want the cause %q", out, errBoom.Error())
	}
}
