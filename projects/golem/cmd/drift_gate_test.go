package cmd

import (
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/generators"
	"github.com/duplicateguid/golem/projects/golem/internal/preflight"
	"github.com/spf13/cobra"
)

// driftGateHarness wires every seam runPreflight touches so a case can drive the
// drift verdict without any real tool, docker, network or workspace scan, and
// returns a pointer to the recorded exit code (-1 when the gate never fired).
func driftGateHarness(t *testing.T, drifted int) *int {
	t.Helper()

	root := workspaceDir(t)
	swapFunc(t, &getwdForDriftFn, func() (string, error) { return root, nil })
	swapFunc(t, &detectDriftFn, func(string, string) (*generators.DriftReport, error) {
		return driftReport(drifted), nil
	})
	swapFunc(t, &detectCIMigrationFn, func(string) (generators.SuggestedChange, bool, error) {
		return generators.SuggestedChange{}, false, nil
	})
	swapFunc(t, &driftIsCIFn, func() bool { return true })
	swapFunc(t, &failOnDriftConfigFn, func() bool { return false })
	// Neutralise the environment gate so this test measures the DRIFT gate's
	// exit path and nothing else. Conflating the two is the confusion this test
	// warns about: a non-zero exit from a stale toolchain looks identical to a
	// drift failure.
	swapFunc(t, &preflightRunFn, func(preflight.Options) error { return nil })

	code := -1
	swapFunc(t, &driftExitFn, func(c int) { code = c })

	prev := failOnDrift
	failOnDrift = true
	t.Cleanup(func() { failOnDrift = prev })

	return &code
}

// TestFailOnDrift_GatesEveryCommand guards drift gating on every command.
//
// The last row is the positive control: `plugin list` honoured the flag all
// along. Without it, a test in which the gate never fires anywhere would look
// identical to one in which it fires everywhere, and this table could pass while
// asserting nothing.
func TestFailOnDrift_GatesEveryCommand(t *testing.T) {
	tests := []struct {
		name        string
		commandPath string
	}{
		{name: "version", commandPath: "version"},
		{name: "preflight", commandPath: "preflight"},
		{name: "completion", commandPath: "completion"},
		{name: "completion subcommand", commandPath: "completion bash"},
		{name: "ci detect", commandPath: "ci detect"},
		{name: "positive control — a command where the gate already worked", commandPath: "plugin list"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code := driftGateHarness(t, 23)

			if err := runPreflight(cmdAtPath(tt.commandPath)); err != nil {
				t.Fatalf("runPreflight(%q) = %v, want nil", tt.commandPath, err)
			}

			if *code != 1 {
				t.Errorf("--fail-on-drift did not gate %q: exit code recorded = %d, want 1. "+
					"The flag is advertised in this command's --help and was accepted silently.",
					tt.commandPath, *code)
			}
		})
	}
}

// TestFailOnDrift_CleanWorkspaceDoesNotGate is the negative control for the
// table above: the same harness with no drift must NOT exit. Without this, a
// gate that fired unconditionally would satisfy every row of that table.
func TestFailOnDrift_CleanWorkspaceDoesNotGate(t *testing.T) {
	tests := []string{"version", "preflight", "completion", "ci detect", "plugin list"}

	for _, path := range tests {
		t.Run(path, func(t *testing.T) {
			code := driftGateHarness(t, 0)

			if err := runPreflight(cmdAtPath(path)); err != nil {
				t.Fatalf("runPreflight(%q) = %v, want nil", path, err)
			}
			if *code != -1 {
				t.Errorf("a clean workspace gated %q with exit %d; the gate fires regardless of drift", path, *code)
			}
		})
	}
}

// TestFailOnDrift_UnsetDoesNotGate confirms the flag itself is what gates: the
// same drifted workspace without --fail-on-drift must warn and continue.
func TestFailOnDrift_UnsetDoesNotGate(t *testing.T) {
	code := driftGateHarness(t, 23)
	failOnDrift = false

	if err := runPreflight(cmdAtPath("version")); err != nil {
		t.Fatalf("runPreflight = %v, want nil", err)
	}
	if *code != -1 {
		t.Errorf("drift gated with exit %d without --fail-on-drift being set", *code)
	}
}

// TestRunPreflight_DriftRunsAfterEnvironmentGate pins the ordering for
// non-skip-list commands.
//
// Making --fail-on-drift work on the skip list must not reorder the drift nag
// relative to the toolchain gate for everything else: a broken toolchain
// must still be the first thing reported, because it is the more fundamental
// failure. Asserted explicitly so a later refactor cannot silently swap them.
func TestRunPreflight_DriftRunsAfterEnvironmentGate(t *testing.T) {
	var order []string

	root := workspaceDir(t)
	swapFunc(t, &preflightRunFn, func(preflight.Options) error {
		order = append(order, "environment")
		return nil
	})
	swapFunc(t, &getwdForDriftFn, func() (string, error) {
		order = append(order, "drift")
		return root, nil
	})
	swapFunc(t, &detectDriftFn, func(string, string) (*generators.DriftReport, error) {
		return driftReport(0), nil
	})
	swapFunc(t, &detectCIMigrationFn, func(string) (generators.SuggestedChange, bool, error) {
		return generators.SuggestedChange{}, false, nil
	})

	if err := runPreflight(&cobra.Command{Use: "build"}); err != nil {
		t.Fatalf("runPreflight = %v, want nil", err)
	}

	want := []string{"environment", "drift"}
	if len(order) != len(want) || order[0] != want[0] || order[1] != want[1] {
		t.Errorf("preflight order = %v, want %v — the environment gate must be reported first", order, want)
	}
}
