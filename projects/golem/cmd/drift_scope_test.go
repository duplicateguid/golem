package cmd

import (
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"udit.ca/golem/internal/generators"
)

// The nag has two halves and they are guarded separately here.
//
// CONTENT: only files golem generated count. A repository that adopted
// version.yaml without ever running `gol generate` has nothing to be told.
//
// SCOPE: the nag interrupts commands that cannot act on it. That must be fixed
// WITHOUT re-breaking drift detection. The earlier bug came from gating drift
// detection on a command list, which left --fail-on-drift structurally unable to fire on four
// commands. TestFailOnDriftStillFiresOnNagSuppressedCommands is the guard on
// that boundary and is the load-bearing test in this file.

// stateReport builds a report holding one artifact per state.
func stateReport(states ...generators.DriftState) *generators.DriftReport {
	r := &generators.DriftReport{}
	for _, st := range states {
		r.Files = append(r.Files, generators.FileDrift{Path: "f", State: st})
	}
	return r
}

// modifiedReport builds a report with count diverged artifacts.
func modifiedReport(count int) *generators.DriftReport {
	states := make([]generators.DriftState, count)
	for i := range states {
		states[i] = generators.DriftModified
	}
	return stateReport(states...)
}

// TestDriftNagCountsOnlyGeneratedFiles asserts that absent, owned and seeded
// files never reach the message or its count.
func TestDriftNagCountsOnlyGeneratedFiles(t *testing.T) {
	tests := []struct {
		name   string
		states []generators.DriftState
		want   string
	}{
		{name: "empty report"},
		{
			name:   "never generated files say nothing",
			states: []generators.DriftState{generators.DriftNotGenerated, generators.DriftNotGenerated},
		},
		{
			name:   "owned, seeded and current files say nothing",
			states: []generators.DriftState{generators.DriftOwned, generators.DriftSeeded, generators.DriftUpToDate},
		},
		{
			name: "only diverged files are counted",
			states: []generators.DriftState{
				generators.DriftNotGenerated, generators.DriftModified, generators.DriftNotGenerated,
			},
			want: "1 golem-managed file has drifted",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			root := workspaceDir(t)
			swapFunc(t, &getwdForDriftFn, func() (string, error) { return root, nil })
			swapFunc(t, &detectDriftFn, func(string, string) (*generators.DriftReport, error) {
				return stateReport(tc.states...), nil
			})
			swapFunc(t, &driftIsCIFn, func() bool { return false })
			swapFunc(t, &failOnDrift, false)
			swapFunc(t, &failOnDriftConfigFn, func() bool { return false })

			stderr := captureStderr(t, func() { runDriftPreflight(commandChain("build", "go")) })

			if tc.want == "" && strings.Contains(stderr, "golem-managed") {
				t.Errorf("want no drift message, got %q", stderr)
			}
			if !strings.Contains(stderr, tc.want) {
				t.Errorf("message %q does not contain %q", stderr, tc.want)
			}
		})
	}
}

// TestNagSuppressedCommandsStayQuiet asserts the scope half: the unsolicited
// local nag is withheld on commands that cannot act on managed-file drift, and
// printed everywhere else.
//
// The "everything else nags" rows are not padding. The suppression list is a
// deny-list precisely so an unlisted command keeps nagging; a test that only
// checked the listed commands would pass just as well against an allow-list,
// which is the inversion that would silently silence every future command.
func TestNagSuppressedCommandsStayQuiet(t *testing.T) {
	tests := []struct {
		name         string
		path         []string
		wantSuppress bool
	}{
		{name: "plugin list", path: []string{"plugin", "list"}, wantSuppress: true},
		{name: "plugin info", path: []string{"plugin", "info"}, wantSuppress: true},
		{name: "config remote list", path: []string{"config", "remote", "list"}, wantSuppress: true},
		{name: "repo-version", path: []string{"repo-version"}, wantSuppress: true},
		{name: "version", path: []string{"version"}, wantSuppress: true},
		{name: "preflight", path: []string{"preflight"}, wantSuppress: true},
		{name: "completion bash", path: []string{"completion", "bash"}, wantSuppress: true},
		{name: "ci detect", path: []string{"ci", "detect"}, wantSuppress: true},

		{name: "build still nags", path: []string{"build", "go"}},
		{name: "generate all still nags", path: []string{"generate", "all"}},
		{name: "eject task still nags", path: []string{"eject", "task"}},
		{name: "deploy still nags", path: []string{"deploy", "chart"}},
		{name: "the cluster plugin nags like any plugin", path: []string{"cluster", "show"}},
		{name: "an unlisted future command nags by default", path: []string{"brand-new-command"}},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cmd := commandChain(tc.path...)
			if got := suppressesDriftNag(cmd); got != tc.wantSuppress {
				t.Errorf("suppressesDriftNag(%s) = %v, want %v",
					strings.Join(tc.path, " "), got, tc.wantSuppress)
			}
		})
	}
}

// TestFailOnDriftStillFiresOnNagSuppressedCommands guards drift gating on nag-suppressed commands.
//
// Suppressing the nag must withhold ONLY the nag. A user who passed
// --fail-on-drift, and a CI run that is entitled to a warning, both asked about
// drift explicitly and must get an answer on every command — including the ones
// that never nag. Implementing the suppression at the detection site instead
// would quiet the nag and silently break --fail-on-drift.
//
// INSTRUMENT CHECK (this test's null output equals its success output, so it was
// verified to be capable of failing): with the suppression moved into
// runDriftPreflight as an early return before detectDriftFn — the broken shape —
// this test failed with "want exit on `plugin list` under --fail-on-drift, got
// none" for every suppressed command. It passes only with the suppression at
// the render site.
func TestFailOnDriftStillFiresOnNagSuppressedCommands(t *testing.T) {
	suppressed := [][]string{
		{"plugin", "list"},
		{"version"},
		{"config", "edit"},
		{"ci", "detect"},
	}

	for _, path := range suppressed {
		name := strings.Join(path, " ")

		t.Run(name+" fails under --fail-on-drift", func(t *testing.T) {
			root := workspaceDir(t)
			swapFunc(t, &getwdForDriftFn, func() (string, error) { return root, nil })
			detected := false
			swapFunc(t, &detectDriftFn, func(string, string) (*generators.DriftReport, error) {
				detected = true
				return modifiedReport(2), nil
			})
			swapFunc(t, &driftIsCIFn, func() bool { return false })
			swapFunc(t, &failOnDrift, true)
			swapFunc(t, &failOnDriftConfigFn, func() bool { return false })
			exited := false
			swapFunc(t, &driftExitFn, func(int) { exited = true })

			runDriftPreflight(commandChain(path...))

			if !detected {
				t.Fatalf("drift detection did not run on %q; the gate cannot fire without it", name)
			}
			if !exited {
				t.Errorf("want exit on %q under --fail-on-drift, got none", name)
			}
		})

		t.Run(name+" warns in CI", func(t *testing.T) {
			root := workspaceDir(t)
			swapFunc(t, &getwdForDriftFn, func() (string, error) { return root, nil })
			swapFunc(t, &detectDriftFn, func(string, string) (*generators.DriftReport, error) {
				return modifiedReport(2), nil
			})
			swapFunc(t, &driftIsCIFn, func() bool { return true })
			swapFunc(t, &failOnDrift, false)
			swapFunc(t, &failOnDriftConfigFn, func() bool { return false })

			stderr := captureStderr(t, func() {
				runDriftPreflight(commandChain(path...))
			})
			if !strings.Contains(stderr, "drifted") {
				t.Errorf("want a CI drift warning on %q, got %q", name, stderr)
			}
		})
	}
}

// TestSuppressedCommandStillDetectsButStaysQuietLocally asserts the positive and
// negative sides of the local nag on one suppressed command: detection runs,
// nothing is printed.
func TestSuppressedCommandStillDetectsButStaysQuietLocally(t *testing.T) {
	root := workspaceDir(t)
	swapFunc(t, &getwdForDriftFn, func() (string, error) { return root, nil })
	detected := false
	swapFunc(t, &detectDriftFn, func(string, string) (*generators.DriftReport, error) {
		detected = true
		return modifiedReport(24), nil
	})
	swapFunc(t, &driftIsCIFn, func() bool { return false })
	swapFunc(t, &failOnDrift, false)
	swapFunc(t, &failOnDriftConfigFn, func() bool { return false })

	stderr := captureStderr(t, func() {
		runDriftPreflight(commandChain("plugin", "list"))
	})

	if !detected {
		t.Error("detection must still run on a nag-suppressed command, so --fail-on-drift stays honourable")
	}
	if strings.TrimSpace(stderr) != "" {
		t.Errorf("`plugin list` printed an unsolicited nag: %q", stderr)
	}
}

// commandChain builds a cobra command tree rooted at "gol" and returns the
// leaf, so command-path matching is exercised against a real parent chain
// rather than a bare command with no ancestry.
func commandChain(path ...string) *cobra.Command {
	root := &cobra.Command{Use: "gol"}
	parent := root
	var leaf *cobra.Command
	for _, name := range path {
		child := &cobra.Command{Use: name}
		parent.AddCommand(child)
		parent = child
		leaf = child
	}
	return leaf
}
