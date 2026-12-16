package cmd

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/generators"
	"github.com/duplicateguid/golem/projects/golem/internal/preflight"
	"github.com/spf13/cobra"
)

// errBoom is a sentinel detection error used to assert error-swallowing paths.
var errBoom = errors.New("boom")

// workspaceDir returns a temp dir stamped as a golem workspace (version.yaml
// present), honoring the CI read-only-filesystem guardrail via t.TempDir().
func workspaceDir(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "version.yaml"), []byte("version: 5.0.0\n"), 0o644); err != nil {
		t.Fatalf("write version.yaml: %v", err)
	}
	return root
}

// driftReport builds a DriftReport whose Drifted() slice has the requested
// number of missing files, so tests can drive the drift verdict deterministically.
func driftReport(drifted int) *generators.DriftReport {
	r := &generators.DriftReport{}
	for i := 0; i < drifted; i++ {
		r.Files = append(r.Files, generators.FileDrift{Path: "f", State: generators.DriftMissing})
	}
	return r
}

// TestRunPreflight_SkippedCommandStillChecksDrift asserts the corrected
// contract for the skip list.
//
// This test previously asserted the opposite — that the drift check must NOT
// run for a skip-list command — and passed throughout, which is why
// --fail-on-drift could be advertised on `version`, `preflight`, `completion`
// and `ci detect` while being structurally unable to fire on any of them.
// The skip list answers "must this command survive a broken
// environment?", a question about subprocesses and the network. Drift detection
// is pure file I/O and is not covered by that answer.
func TestRunPreflight_SkippedCommandStillChecksDrift(t *testing.T) {
	for name := range skipPreflightCommands {
		t.Run(name, func(t *testing.T) {
			checked := false
			swapFunc(t, &getwdForDriftFn, func() (string, error) {
				checked = true
				return t.TempDir(), nil
			})
			// The composed environment check must remain skipped: that part of
			// the skip list is correct and this fix must not disturb it.
			composed := false
			swapFunc(t, &preflightRunFn, func(preflight.Options) error {
				composed = true
				return nil
			})

			if err := runPreflight(cmdAtPath(name)); err != nil {
				t.Fatalf("runPreflight(%q) = %v, want nil", name, err)
			}

			if !checked {
				t.Errorf("the drift check did not run for skip-list command %q, so --fail-on-drift is inert on it", name)
			}
			if composed {
				t.Errorf("the composed environment preflight ran for skip-list command %q; it must stay skipped", name)
			}
		})
	}
}

// TestRunPreflight_ExplicitBypassSkipsDriftToo keeps --skip-preflight's
// documented "short-circuits everything" promise true for the skip list as
// well, so debugging with it still leaves the environment untouched.
func TestRunPreflight_ExplicitBypassSkipsDriftToo(t *testing.T) {
	t.Setenv(preflight.SkipEnvVar, "1")

	checked := false
	swapFunc(t, &getwdForDriftFn, func() (string, error) {
		checked = true
		return t.TempDir(), nil
	})

	if err := runPreflight(cmdAtPath("version")); err != nil {
		t.Fatalf("runPreflight = %v, want nil", err)
	}
	if checked {
		t.Error("the drift check ran despite an explicit --skip-preflight bypass")
	}
}

func TestRunDriftPreflight_NonWorkspaceSkips(t *testing.T) {
	swapFunc(t, &getwdForDriftFn, func() (string, error) { return t.TempDir(), nil })
	detected := false
	swapFunc(t, &detectDriftFn, func(string, string) (*generators.DriftReport, error) {
		detected = true
		return &generators.DriftReport{}, nil
	})
	runDriftPreflight(&cobra.Command{Use: "build"})
	if detected {
		t.Error("detectDriftFn must not run outside a golem workspace (no version.yaml)")
	}
}

func TestRunDriftPreflight_DetectionErrorSwallowed(t *testing.T) {
	root := workspaceDir(t)
	swapFunc(t, &getwdForDriftFn, func() (string, error) { return root, nil })
	swapFunc(t, &detectDriftFn, func(string, string) (*generators.DriftReport, error) {
		return nil, errBoom
	})
	exited := false
	swapFunc(t, &driftExitFn, func(int) { exited = true })
	// Must not panic (nil report) and must not exit.
	runDriftPreflight(&cobra.Command{Use: "build"})
	if exited {
		t.Error("a detection error must never trigger the fail-on-drift exit")
	}
}

func TestEmitDriftReport(t *testing.T) {
	tests := []struct {
		name     string
		counts   preflight.DriftCounts
		isCI     bool
		flag     bool
		config   bool
		wantExit bool
	}{
		{name: "no drift does nothing"},
		{name: "drift local nags", counts: preflight.DriftCounts{Modified: 2}, isCI: false},
		{name: "drift CI warns", counts: preflight.DriftCounts{Modified: 1}, isCI: true},
		{name: "drift flag gate fails", counts: preflight.DriftCounts{Modified: 1}, isCI: false, flag: true, wantExit: true},
		{name: "drift config gate fails", counts: preflight.DriftCounts{Modified: 1}, isCI: true, config: true, wantExit: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			swapFunc(t, &driftIsCIFn, func() bool { return tt.isCI })
			swapFunc(t, &failOnDrift, tt.flag)
			swapFunc(t, &failOnDriftConfigFn, func() bool { return tt.config })
			exited := false
			swapFunc(t, &driftExitFn, func(code int) {
				exited = true
				if code != 1 {
					t.Errorf("exit code = %d, want 1", code)
				}
			})
			emitDriftReport(&cobra.Command{Use: "build"}, tt.counts)
			if exited != tt.wantExit {
				t.Errorf("exited = %v, want %v", exited, tt.wantExit)
			}
		})
	}
}

func TestRunDriftPreflight_FailOnDriftExits(t *testing.T) {
	root := workspaceDir(t)
	swapFunc(t, &getwdForDriftFn, func() (string, error) { return root, nil })
	swapFunc(t, &detectDriftFn, func(string, string) (*generators.DriftReport, error) {
		return driftReport(2), nil
	})
	swapFunc(t, &driftIsCIFn, func() bool { return false })
	swapFunc(t, &failOnDrift, true)
	swapFunc(t, &failOnDriftConfigFn, func() bool { return false })
	exited := false
	swapFunc(t, &driftExitFn, func(int) { exited = true })
	runDriftPreflight(&cobra.Command{Use: "build"})
	if !exited {
		t.Error("expected --fail-on-drift to trigger the exit seam on a drifted workspace")
	}
}

// TestEmitCIMigrationNag covers the report-only migration mention: it prints
// when a migration is available, stays silent otherwise, and swallows detection
// errors without ever mutating or exiting.
func TestEmitCIMigrationNag(t *testing.T) {
	migration := func(available bool, err error) func(string) (generators.SuggestedChange, bool, error) {
		return func(string) (generators.SuggestedChange, bool, error) {
			if err != nil {
				return generators.SuggestedChange{}, false, err
			}
			return generators.SuggestedChange{Path: generators.CIWorkflowPath}, available, nil
		}
	}
	tests := []struct {
		name    string
		fn      func(string) (generators.SuggestedChange, bool, error)
		wantMsg bool
	}{
		{name: "available prints mention", fn: migration(true, nil), wantMsg: true},
		{name: "unavailable is silent", fn: migration(false, nil), wantMsg: false},
		{name: "error swallowed", fn: migration(false, errBoom), wantMsg: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			swapFunc(t, &detectCIMigrationFn, tt.fn)
			out := captureStderr(t, func() { emitCIMigrationNag(&cobra.Command{Use: "build"}, t.TempDir()) })
			if got := strings.Contains(out, "single-entry CI migration"); got != tt.wantMsg {
				t.Errorf("mention printed = %v, want %v (out=%q)", got, tt.wantMsg, out)
			}
		})
	}
}

// TestEmitCIMigrationNag_SuppressedCommands asserts the nag honours
// nagSuppressedCommands while detection still runs.
func TestEmitCIMigrationNag_SuppressedCommands(t *testing.T) {
	tests := []struct {
		path    string
		wantMsg bool
	}{
		{path: "completion bash", wantMsg: false},
		{path: "version", wantMsg: false},
		{path: "plugin list", wantMsg: false},
		{path: "build", wantMsg: true},
	}
	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			detected := false
			swapFunc(t, &detectCIMigrationFn, func(string) (generators.SuggestedChange, bool, error) {
				detected = true
				return generators.SuggestedChange{Path: generators.CIWorkflowPath}, true, nil
			})
			out := captureStderr(t, func() { emitCIMigrationNag(cmdAtPath(tt.path), t.TempDir()) })
			if !detected {
				t.Error("detection must run unconditionally")
			}
			if got := strings.Contains(out, "single-entry CI migration"); got != tt.wantMsg {
				t.Errorf("mention printed = %v, want %v (out=%q)", got, tt.wantMsg, out)
			}
		})
	}
}
