// Package cmd — drift.go wires the report-only workspace drift check into the
// environment preflight. On every non-skipped command it asks the drift engine
// whether any golem-managed files have drifted from what the current CLI
// version would generate and, without ever mutating the workspace, nags locally,
// warns in CI, or (with --fail-on-drift / config) fails hard.
package cmd

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/duplicateguid/golem/projects/golem/internal/config"
	"github.com/duplicateguid/golem/projects/golem/internal/generators"
	"github.com/duplicateguid/golem/projects/golem/internal/preflight"
	"github.com/spf13/cobra"
)

// failOnDrift is bound to the persistent --fail-on-drift flag: when set, a
// drifted workspace becomes a hard preflight failure (non-zero exit) instead of
// the default local nag / CI warning. It ORs with config.PreflightFailOnDrift().
var failOnDrift bool

// Seams for deterministic tests.
var (
	// detectDriftFn computes the workspace drift report. Overridable in tests.
	detectDriftFn = generators.DetectDrift
	// getwdForDriftFn resolves the workspace root for the drift scan.
	getwdForDriftFn = os.Getwd
	// driftIsCIFn reports whether the run is in CI.
	driftIsCIFn = preflight.IsCI
	// driftExitFn aborts the process on the opt-in --fail-on-drift gate.
	driftExitFn = os.Exit
	// failOnDriftConfigFn reads the persisted drift-gate policy.
	failOnDriftConfigFn = config.PreflightFailOnDrift
	// detectCIMigrationFn recognizes a legacy fat ci.yaml for the report-only
	// migration mention. Overridable in tests.
	detectCIMigrationFn = generators.DetectCIMigration
)

// runDriftPreflight runs the report-only drift check. It is a no-op for
// `update` subcommands (which exist to reconcile the drift) and for directories
// that are not a golem workspace, so unrelated commands and non-golem trees
// pay near-zero cost and are never nagged. Detection performs zero writes; any
// detection error is swallowed (surfaced only under --verbose) so the check can
// never brick the CLI.
//
// It deliberately does NOT gate DETECTION on any command list. Gating detection
// on skipPreflightCommands is what made --fail-on-drift inert on the whole skip
// list: those commands skip the environment gate because it spawns
// subprocesses, and drift detection does not. runPreflight decides when this
// runs.
//
// A command list DOES now gate one thing — whether the unsolicited local nag is
// printed — and it is applied inside emitDriftReport, at the point of
// render, after detection has already happened. The distinction is the whole
// lesson of the drift-gating defect: withholding an answer nobody asked for is not the same as
// being unable to answer. --fail-on-drift and the CI warning still fire on every
// command. See drift_scope.go.
func runDriftPreflight(cmd *cobra.Command) {
	if isUpdateSubcommand(cmd) {
		return
	}
	root, err := getwdForDriftFn()
	if err != nil || !isGolemWorkspace(root) {
		return
	}
	report, err := detectDriftFn(root, Version)
	if err != nil {
		if verbose {
			_, _ = fmt.Fprintf(os.Stderr, "warning: drift check skipped: %v\n", err)
		}
		return
	}
	emitDriftReport(cmd, driftCounts(report))
	emitCIMigrationNag(cmd, root)
}

// driftCounts reduces a drift report to the per-state breakdown the preflight
// policy renders from.
//
// Splitting missing from modified here — in the composition root, which already
// depends on generators — is what lets internal/preflight distinguish "never
// generated" from "generated and diverged" while still depending on neither
// generators nor any wizard type.
//
// DriftOwned and DriftSeeded never reach this function: FileDrift.Drifted()
// excludes them, because a `golem:keep` file and a scaffold seed the user has
// written into are both intended end states, not drift.
func driftCounts(report *generators.DriftReport) preflight.DriftCounts {
	var counts preflight.DriftCounts
	for _, fd := range report.Drifted() {
		switch fd.State {
		case generators.DriftMissing:
			counts.Missing++
		case generators.DriftModified:
			counts.Modified++
		case generators.DriftUpToDate, generators.DriftOwned, generators.DriftSeeded:
			// Not drift; Drifted() already excluded these.
		}
	}
	return counts
}

// emitCIMigrationNag reports (report-only) that a fat→thin CI migration is
// available for the workspace at root, pointing the user at
// `gol update workspace`. Like the drift check it never mutates the workspace
// and swallows detection errors (surfaced only under --verbose), so it can never
// brick the CLI.
//
// Like the drift nag, it is withheld on the commands in nagSuppressedCommands
// (drift_scope.go) — notably `completion`, whose stdout is sourced by the shell.
// Detection still runs unconditionally; only the rendering is gated.
func emitCIMigrationNag(cmd *cobra.Command, root string) {
	_, ok, err := detectCIMigrationFn(root)
	if err != nil {
		if verbose {
			_, _ = fmt.Fprintf(os.Stderr, "warning: CI migration check skipped: %v\n", err)
		}
		return
	}
	if !ok || suppressesDriftNag(cmd) {
		return
	}
	_, _ = fmt.Fprintln(os.Stderr, generators.StyleWarn.Render(preflight.CIMigrationMessage()))
}

// emitDriftReport applies the drift policy to a verdict and renders the outcome:
// a styled nag/warning to stderr, or — on the opt-in gate — a hard failure.
//
// The nag, and ONLY the nag, is withheld on the commands listed in
// drift_scope.go. DriftActionWarn and DriftActionFail are rendered
// unconditionally, so a CI run still reports drift and --fail-on-drift still
// exits non-zero on every command in the CLI (that must not regress).
func emitDriftReport(cmd *cobra.Command, counts preflight.DriftCounts) {
	action := preflight.DecideDriftAction(counts.Any(), driftIsCIFn(), failOnDrift || failOnDriftConfigFn())
	msg := preflight.DriftMessage(action, counts)
	switch action {
	case preflight.DriftActionNone:
		return
	case preflight.DriftActionNag:
		if suppressesDriftNag(cmd) {
			return
		}
		_, _ = fmt.Fprintln(os.Stderr, generators.StyleWarn.Render(msg))
	case preflight.DriftActionWarn:
		_, _ = fmt.Fprintln(os.Stderr, generators.StyleWarn.Render(msg))
	case preflight.DriftActionFail:
		_, _ = fmt.Fprintln(os.Stderr, generators.StyleError.Render(msg))
		driftExitFn(1)
	}
}

// isGolemWorkspace reports whether root looks like a golem-managed repo,
// gating the drift scan to real workspaces. It keys off version.yaml, the
// project marker every golem build requires, so the drift render is never run
// (and the user never nagged) in an unrelated directory.
func isGolemWorkspace(root string) bool {
	_, err := os.Stat(filepath.Join(root, "version.yaml"))
	return err == nil
}
