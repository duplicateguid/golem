package cmd

import (
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/generators"
	"github.com/duplicateguid/golem/projects/golem/internal/preflight"
	"github.com/spf13/cobra"
)

// The nag has two halves and they are guarded separately here.
//
// WORDING: a managed file that has never been generated is not "out of date".
// A repository that adopted version.yaml without ever running `gol generate`
// was told 24 files were stale and pointed at `gol update workspace`, which
// has nothing to reconcile there. Missing and modified have different remedies.
//
// SCOPE: the nag interrupts commands that cannot act on it. That must be fixed
// WITHOUT re-breaking drift detection. The earlier bug came from gating drift
// detection on a command list, which left --fail-on-drift structurally unable to fire on four
// commands. TestFailOnDriftStillFiresOnNagSuppressedCommands is the guard on
// that boundary and is the load-bearing test in this file.
//
// Asserted failing without the production change:
// TestDriftCountsSeparateMissingFromModified did not compile (driftCounts is
// new); TestNagSuppressedCommandsStayQuiet and the wording assertions failed
// against the old single-count message. Instrument check for that guard is
// recorded on TestFailOnDriftStillFiresOnNagSuppressedCommands.

// missingModifiedReport builds a report with the requested number of
// never-generated and diverged artifacts.
func missingModifiedReport(missing, modified int) *generators.DriftReport {
	r := &generators.DriftReport{}
	for i := 0; i < missing; i++ {
		r.Files = append(r.Files, generators.FileDrift{Path: "m", State: generators.DriftMissing})
	}
	for i := 0; i < modified; i++ {
		r.Files = append(r.Files, generators.FileDrift{Path: "d", State: generators.DriftModified})
	}
	return r
}

// TestDriftCountsSeparateMissingFromModified asserts the reduction that carries
// the distinction from the drift report into the policy layer.
//
// The owned/seeded rows are the interesting cases: a `golem:keep` file and a
// scaffold seed the user has written into are intended end states, not drift,
// and must not inflate either count.
func TestDriftCountsSeparateMissingFromModified(t *testing.T) {
	tests := []struct {
		name         string
		files        []generators.DriftState
		wantMissing  int
		wantModified int
	}{
		{name: "empty report", files: nil},
		{
			name:        "only never-generated files",
			files:       []generators.DriftState{generators.DriftMissing, generators.DriftMissing},
			wantMissing: 2,
		},
		{
			name:         "only diverged files",
			files:        []generators.DriftState{generators.DriftModified},
			wantModified: 1,
		},
		{
			name: "both states present",
			files: []generators.DriftState{
				generators.DriftMissing, generators.DriftModified, generators.DriftMissing,
			},
			wantMissing: 2, wantModified: 1,
		},
		{
			name: "owned and seeded files count as neither",
			files: []generators.DriftState{
				generators.DriftOwned, generators.DriftSeeded, generators.DriftUpToDate,
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := &generators.DriftReport{}
			for _, st := range tc.files {
				r.Files = append(r.Files, generators.FileDrift{Path: "f", State: st})
			}
			got := driftCounts(r)
			if got.Missing != tc.wantMissing || got.Modified != tc.wantModified {
				t.Errorf("driftCounts = %+v, want {Missing:%d Modified:%d}",
					got, tc.wantMissing, tc.wantModified)
			}
		})
	}
}

// TestDriftMessageNamesTheRightRemedy asserts the wording half of the nag fix: the
// message names the command that can actually resolve the states present, and
// never calls a never-generated file "out of date".
func TestDriftMessageNamesTheRightRemedy(t *testing.T) {
	tests := []struct {
		name       string
		counts     preflight.DriftCounts
		wantHas    []string
		wantAbsent []string
	}{
		{
			name:   "never generated points at generate, not update workspace",
			counts: preflight.DriftCounts{Missing: 24},
			wantHas: []string{
				"24 golem-managed files have", "not been generated", preflight.GenerateRemediationCmd,
			},
			wantAbsent: []string{"out of date", preflight.DriftRemediationCmd},
		},
		{
			name:       "diverged points at update workspace and names the refresh alternative",
			counts:     preflight.DriftCounts{Modified: 3},
			wantHas:    []string{"drifted", preflight.DriftRemediationCmd, preflight.RefreshRemediationCmd},
			wantAbsent: []string{"not been generated"},
		},
		{
			name:    "mixed names both remedies and both counts",
			counts:  preflight.DriftCounts{Missing: 2, Modified: 5},
			wantHas: []string{"7 golem-managed files have", "2 not generated", "5 drifted", preflight.GenerateRemediationCmd, preflight.DriftRemediationCmd},
		},
		{
			name:    "singular agrees with its verb",
			counts:  preflight.DriftCounts{Missing: 1},
			wantHas: []string{"1 golem-managed file has"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := preflight.DriftMessage(preflight.DriftActionNag, tc.counts)
			for _, want := range tc.wantHas {
				if !strings.Contains(got, want) {
					t.Errorf("message %q does not contain %q", got, want)
				}
			}
			for _, absent := range tc.wantAbsent {
				if strings.Contains(got, absent) {
					t.Errorf("message %q must not contain %q", got, absent)
				}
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
				return missingModifiedReport(0, 2), nil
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
				return missingModifiedReport(0, 2), nil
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
		return missingModifiedReport(24, 0), nil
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

// TestNeverGeneratedWorkspaceIsNotCalledOutOfDate is the end-to-end wording
// assertion on a command that does nag, reproducing this fixture shape: a
// workspace where every managed file is missing.
func TestNeverGeneratedWorkspaceIsNotCalledOutOfDate(t *testing.T) {
	root := workspaceDir(t)
	swapFunc(t, &getwdForDriftFn, func() (string, error) { return root, nil })
	swapFunc(t, &detectDriftFn, func(string, string) (*generators.DriftReport, error) {
		return missingModifiedReport(24, 0), nil
	})
	swapFunc(t, &driftIsCIFn, func() bool { return false })
	swapFunc(t, &failOnDrift, false)
	swapFunc(t, &failOnDriftConfigFn, func() bool { return false })

	stderr := captureStderr(t, func() {
		runDriftPreflight(commandChain("build", "go"))
	})

	if strings.Contains(stderr, "out of date") {
		t.Errorf("never-generated files described as out of date: %q", stderr)
	}
	if !strings.Contains(stderr, preflight.GenerateRemediationCmd) {
		t.Errorf("want the message to point at %q, got %q", preflight.GenerateRemediationCmd, stderr)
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
