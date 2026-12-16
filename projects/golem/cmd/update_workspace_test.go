package cmd

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/generators"
	"github.com/spf13/cobra"
)

// ---------- naming-collision guardrail ----------

// TestUpdateCmd_BareStillSelfUpdates proves the collision fix preserves the bare
// `gol update` self-update: the parent command keeps its RunE (dispatching to
// the binary updater) and gains `workspace` as a distinct child that does NOT
// hijack it.
func TestUpdateCmd_BareStillSelfUpdates(t *testing.T) {
	if updateCmd.RunE == nil {
		t.Fatal("bare `gol update` must keep its self-update RunE")
	}

	// Bare update dispatches to the binary self-updater, not the workspace flow.
	called := false
	swapFunc(t, &forceUpdateFn, func(string, bool) (string, error) {
		called = true
		return "", nil
	})
	swapFunc(t, &updateLatestPrerelease, false)
	swapFunc(t, &updateVersion, "")
	_ = captureStdout(t, func() { _ = updateCmd.RunE(updateCmd, nil) })
	if !called {
		t.Error("bare update should invoke the binary self-updater")
	}

	// `workspace` is a registered subcommand distinct from the bare command.
	sub, _, err := updateCmd.Find([]string{"workspace"})
	if err != nil {
		t.Fatalf("update workspace subcommand not found: %v", err)
	}
	if sub == nil || sub.Name() != "workspace" {
		t.Fatalf("expected a `workspace` subcommand, got %v", sub)
	}
	if sub == updateCmd {
		t.Fatal("workspace subcommand must be distinct from the bare update command")
	}
}

func TestUpdateWorkspaceCmd_Metadata(t *testing.T) {
	if updateWorkspaceCmd.Use != "workspace" {
		t.Errorf("Use = %q, want workspace", updateWorkspaceCmd.Use)
	}
	if updateWorkspaceCmd.Short == "" || updateWorkspaceCmd.Long == "" {
		t.Error("workspace command must document itself")
	}
	if updateWorkspaceCmd.RunE == nil {
		t.Error("workspace command must have a RunE")
	}
	if f := updateWorkspaceCmd.Flags().Lookup("yes"); f == nil {
		t.Fatal("expected --yes flag")
	}
}

// TestIsUpdateSubcommand verifies the guard that suppresses auto-update / drift
// nag for the update subtree.
func TestIsUpdateSubcommand(t *testing.T) {
	if !isUpdateSubcommand(updateWorkspaceCmd) {
		t.Error("update workspace should be recognised as an update subcommand")
	}
	if isUpdateSubcommand(updateCmd) {
		t.Error("bare update has no update parent")
	}
	if isUpdateSubcommand(rootCmd) {
		t.Error("root is not an update subcommand")
	}
}

// ---------- orchestration wiring ----------

// TestRunUpdateWorkspace drives the command body through the environment matrix,
// asserting the injected options and the rendered summary.
func TestRunUpdateWorkspace(t *testing.T) {
	cases := []struct {
		name       string
		isCI       bool
		isTTY      bool
		assumeYes  bool
		result     generators.UpdateWorkspaceResult
		wantOutput []string
		// notWantOutput asserts the summary does NOT claim something. The defect was a
		// command announcing work it had not done, so the absence of the claim is
		// as load-bearing as the presence of the report.
		notWantOutput []string
	}{
		{
			name:       "CI report-only lists drift and applies nothing",
			isCI:       true,
			result:     generators.UpdateWorkspaceResult{ReportOnly: true, HasDrift: true, DriftCount: 2, DriftedPaths: []string{"a.yaml", "b.yaml"}},
			wantOutput: []string{"report-only", "2 golem-managed file(s)", "a.yaml", "b.yaml"},
		},
		{
			name:       "up to date",
			result:     generators.UpdateWorkspaceResult{HasDrift: false},
			wantOutput: []string{"up to date"},
		},
		{
			name:  "local applies mandatory and accepts suggested",
			isTTY: true,
			result: generators.UpdateWorkspaceResult{
				HasDrift:         true,
				DriftCount:       2,
				MandatoryApplied: true,
				Review:           generators.ReviewResult{Applied: []string{"x"}, Accepted: []string{"x"}},
			},
			wantOutput: []string{"Applied mandatory updates", "Applied 1 suggested change"},
		},
		{
			name:  "non-TTY declines are reported as left as-is",
			isTTY: false,
			result: generators.UpdateWorkspaceResult{
				HasDrift: true, DriftCount: 1,
				Review: generators.ReviewResult{Declined: []string{"x"}},
			},
			wantOutput: []string{"1 suggested change(s) left as-is"},
		},
		{
			name: "migration summary is reported before the up-to-date line",
			result: generators.UpdateWorkspaceResult{
				HasDrift: false, MarkersMigrated: 3,
			},
			wantOutput:    []string{"Migrated 3 golem:generated section marker(s)", "up to date"},
			notWantOutput: []string{"unmarked"},
		},
		{
			// A migration that leaves customised sections unmarked must say so:
			// golem stops updating them, and the user has to know which.
			name: "migration names the sections it left as the user's",
			result: generators.UpdateWorkspaceResult{
				HasDrift: false, MarkersMigrated: 2,
				MarkersKept: []generators.KeptFile{{
					Path: "taskfile.yml", Units: []string{"build-api", "install-charts"},
				}},
			},
			wantOutput: []string{
				"Migrated 2 golem:generated section marker(s)",
				"Left 2 existing section(s) unmarked",
				"taskfile.yml: build-api, install-charts",
				"delete it and re-run `gol update workspace`",
				"up to date",
			},
		},
		{
			// Every task customised: nothing is wrapped, and the kept units must
			// still be named — that owner most needs to know.
			name: "kept units are named even when no marker was inserted",
			result: generators.UpdateWorkspaceResult{
				HasDrift: false,
				MarkersKept: []generators.KeptFile{{
					Path: "taskfile.yml", Units: []string{"build-api"},
				}},
			},
			wantOutput:    []string{"Left 1 existing section(s) unmarked", "taskfile.yml: build-api"},
			notWantOutput: []string{"Migrated"},
		},
		{
			// a section that could not be reconciled is NAMED and is never
			// counted in `Applied N`, so the command cannot announce work it did
			// not do.
			name:  "unreconciled sections are named and not counted as applied",
			isTTY: true,
			result: generators.UpdateWorkspaceResult{
				HasDrift: true, DriftCount: 1, DriftedPaths: []string{"taskfile.yml"},
				Review: generators.ReviewResult{
					Accepted: []string{"taskfile.yml"},
					Unreconciled: []generators.UnreconciledSection{{
						Path:   "taskfile.yml",
						Name:   "build-api",
						Reason: "mapping key \"cmds\" already defined",
					}},
				},
			},
			wantOutput: []string{
				"could not be reconciled",
				"taskfile.yml",
				"build-api",
				"gol eject task build-api",
				"--force-managed-sections",
			},
			notWantOutput: []string{"Applied 1 suggested change", "No changes applied."},
		},
		{
			// Out-of-section territory: drift outside the managed sections. The command
			// cannot fix it, so it must say what is still out of date rather than
			// report success or fall silent.
			name:  "drift it cannot reconcile at all is still reported",
			isTTY: true,
			result: generators.UpdateWorkspaceResult{
				HasDrift: true, DriftCount: 1, DriftedPaths: []string{"taskfile.yml"},
				Review: generators.ReviewResult{Accepted: []string{"taskfile.yml"}},
			},
			wantOutput: []string{
				"No changes applied",
				"still differ from the reference",
				"taskfile.yml",
			},
			notWantOutput: []string{"Applied 1 suggested change"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var gotOpts generators.UpdateWorkspaceOptions
			swapFunc(t, &updateWorkspaceGetwdFn, func() (string, error) { return t.TempDir(), nil })
			swapFunc(t, &updateWorkspaceIsCIFn, func() bool { return tc.isCI })
			swapFunc(t, &updateWorkspaceIsTTYFn, func() bool { return tc.isTTY })
			swapFunc(t, &updateWorkspaceAssumeYes, tc.assumeYes)
			swapFunc(t, &updateWorkspaceFn, func(_, _ string, opts generators.UpdateWorkspaceOptions) (generators.UpdateWorkspaceResult, error) {
				gotOpts = opts
				return tc.result, nil
			})

			var buf bytes.Buffer
			cmd := &cobra.Command{Use: "workspace"}
			cmd.SetOut(&buf)
			if err := runUpdateWorkspace(cmd, nil); err != nil {
				t.Fatalf("runUpdateWorkspace: %v", err)
			}

			if gotOpts.IsCI != tc.isCI || gotOpts.IsTTY != tc.isTTY || gotOpts.AssumeYes != tc.assumeYes {
				t.Errorf("opts = %+v, want CI=%v TTY=%v yes=%v", gotOpts, tc.isCI, tc.isTTY, tc.assumeYes)
			}
			out := buf.String()
			for _, want := range tc.wantOutput {
				if !strings.Contains(out, want) {
					t.Errorf("output %q missing %q", out, want)
				}
			}
			for _, unwanted := range tc.notWantOutput {
				if strings.Contains(out, unwanted) {
					t.Errorf("output %q must not claim %q", out, unwanted)
				}
			}
		})
	}
}

func TestRunUpdateWorkspace_GetwdError(t *testing.T) {
	swapFunc(t, &updateWorkspaceGetwdFn, func() (string, error) { return "", errors.New("no cwd") })
	cmd := &cobra.Command{Use: "workspace"}
	if err := runUpdateWorkspace(cmd, nil); err == nil {
		t.Fatal("expected error when cwd cannot be resolved")
	}
}

func TestRunUpdateWorkspace_OrchestratorError(t *testing.T) {
	swapFunc(t, &updateWorkspaceGetwdFn, func() (string, error) { return t.TempDir(), nil })
	swapFunc(t, &updateWorkspaceIsCIFn, func() bool { return false })
	swapFunc(t, &updateWorkspaceIsTTYFn, func() bool { return false })
	swapFunc(t, &updateWorkspaceFn, func(_, _ string, _ generators.UpdateWorkspaceOptions) (generators.UpdateWorkspaceResult, error) {
		return generators.UpdateWorkspaceResult{}, errors.New("boom")
	})
	cmd := &cobra.Command{Use: "workspace"}
	if err := runUpdateWorkspace(cmd, nil); err == nil {
		t.Fatal("expected error to propagate from the orchestrator")
	}
}
