// Package cmd — update_workspace.go wires the `gol update workspace` core
// subcommand: the drift-remediation counterpart to the bare `gol update`
// self-update.
//
// NAMING COLLISION (the reason this file is careful): binary self-update already
// owns `gol update` (see update.go). That bare behaviour is PRESERVED — this
// file only ADDS a `workspace` child to the existing updateCmd, so
// `gol update` still self-updates the CLI and `gol update workspace`
// reconciles the repo's golem-managed files. The preflight drift nag points
// users here (preflight.DriftRemediationCmd == "gol update workspace").
//
// The command is a thin shell over the generators.UpdateWorkspace orchestrator:
// resolve the workspace root and the environment probes (CI, TTY), run
// the orchestration, and render a concise summary. All the drift/apply/review
// policy lives in internal/generators; this layer performs no filesystem writes
// itself.
package cmd

import (
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/mattn/go-isatty"
	"github.com/spf13/cobra"
	"udit.ca/golem/internal/generators"
	"udit.ca/golem/internal/preflight"
)

// bulletLine is the one-per-line list format every summary in this file uses:
// the report-only drift list, the applied-paths disclosure, the unreconcilable
// sections and the still-differing files. Naming a path is the whole point of
// each of them, so the shape is fixed in one place.
const bulletLine = "  • %s\n"

// updateWorkspaceAssumeYes is bound to `--yes`: accept and apply every suggested
// change without prompting (the scriptable fallback). Ignored in CI, which is
// always report-only.
var updateWorkspaceAssumeYes bool

// updateWorkspaceForceManaged is bound to `--force-managed-sections`: replace a
// managed section body the user has modified inside its markers with the current
// template body.
//
// It is opt-in because the managed block promises the opposite by default —
// lines added inside the markers survive, and a body golem cannot reconcile
// additively is reported rather than replaced. This flag is the documented way
// for a user to elect that replacement for one run.
var updateWorkspaceForceManaged bool

// Seams for deterministic tests.
var (
	// updateWorkspaceFn runs the full orchestration. Overridable in tests.
	updateWorkspaceFn = generators.UpdateWorkspace
	// updateWorkspaceGetwdFn resolves the workspace root.
	updateWorkspaceGetwdFn = os.Getwd
	// updateWorkspaceIsCIFn reports whether the run is in CI (report-only).
	updateWorkspaceIsCIFn = preflight.IsCI
	// updateWorkspaceIsTTYFn reports whether an interactive terminal is
	// available for the suggested-change TUI.
	updateWorkspaceIsTTYFn = func() bool { return isatty.IsTerminal(os.Stdout.Fd()) }
)

// generatedMarkerLiteral is the section-marker keyword as it appears, code-quoted,
// in the command's help text.
const generatedMarkerLiteral = "`golem:generated`"

// updateWorkspaceCmd is the `gol update workspace` subcommand. It orchestrates
// detect-drift → silent mandatory apply → suggested accept/decline review.
var updateWorkspaceCmd = &cobra.Command{
	Use:   "workspace",
	Short: "Reconcile golem-managed content in this repo's files (keeps your edits)",
	Long: `Reconcile this repository's golem-managed files with what the current CLI
version would generate.

This is distinct from ` + "`gol update`" + ` (with no subcommand), which updates the
CLI binary itself. ` + "`gol update workspace`" + ` never touches the binary; it
updates the files golem manages in your repo:

  0. Migrate a repository generated under the tool's previous name
     (` + generators.PreviousName + `): its markers, Dockerfile labels, override taskfile
     names and generated commands become golem's, and calls to the old shared
     workflows and actions move to duplicateguid/golem@v1, in the files the
     tool generated or marked, keep-marked ones included. A ci.yaml otherwise as
     an older generator wrote it, with no inputs block, also gains the current
     ` + "`with:`" + ` block. Each changed file is listed. Pinned references, older
     runner image series, hand-written commands, environment variables, include
     keys without ` + "`flatten: true`" + ` and override taskfiles it cannot rename
     are left as they are and listed for you to change.
  1. Detect drift between your workspace and the current reference output.
  2. Silently apply MANDATORY changes (security / correctness fixes) and warn
     about any local edits they overwrote — review them with git.
  3. Present the remaining SUGGESTED changes for accept/decline. Declined
     changes are never recorded, so they re-appear next time until adopted.
     Among them, a thin ci.yaml whose triggers are exactly as golem generated
     them, with a paths-ignore, is offered without it, so that the
     "ci / CI result" check reports on every pull request. Any other paths
     filter in a thin ci.yaml, and an ejected ci.yaml that lacks what that
     check needs, is listed for you to edit and not changed.

WHAT IT WILL NOT TOUCH:

  • Files golem has not generated. An absent file is never created (run
    ` + "`gol generate`" + ` for that), and a file with no golem marker is yours.
  • Files carrying the ` + "`# golem:keep`" + ` marker — steps 1 to 3 skip them,
    apart from the two ci.yaml changes step 3 may offer (the older full
    ci.yaml and the paths filter). The previous-name migration (step 0) changes
    one the tool marked under that name: its name, references and generated
    commands.
  • Scaffold files golem seeds once and never rewrites (create mode), such as
    the getting-started docs. Your content in them is the intended end state,
    not drift.
  • Lines you have ADDED inside a ` + generatedMarkerLiteral + ` block.
  • Tasks and .gitignore entries you defined OUTSIDE any
    ` + generatedMarkerLiteral + ` markers — including tasks an older golem seeded that
    you have since customised. They are yours and are not drift.

A golem-managed section you have edited inside its ` + generatedMarkerLiteral + ` markers is
never overwritten: lines you add inside a managed block are supported and are not
drift, and a body whose managed lines were CHANGED is reported rather than
replaced, because reconciling it automatically would either destroy your edit,
produce an invalid file, or change what a task runs. Restore the managed body,
eject the unit to own it permanently, or pass --force-managed-sections to take
the current template.

A managed task you have NEVER edited, written by an older golem, is upgraded to
the current template automatically: its begin marker carries a content hash of
the body golem wrote and the version that wrote it (sha256:…@<version>), and
while the body still matches it there is nothing of yours to keep.

COMPARED WITH ` + "`gol generate all --update`" + `: that command refreshes whole
overwrite-guarded templates (workflows) from the current CLI. This
one reconciles managed content in place, section by section, with review. They
differ in SCOPE, not in how much of your own content they are willing to
discard — apart from that migration and the two ci.yaml changes of step 3,
neither rewrites a keep-marked or user-owned file.

In CI the command is REPORT-ONLY: it reports drift but writes nothing and never
prompts. With no interactive terminal it lists the suggested changes and writes
nothing. Use --yes to accept every suggested change non-interactively.`,
	Args: cobra.NoArgs,
	RunE: runUpdateWorkspace,
}

// runUpdateWorkspace resolves the environment and drives the orchestration,
// rendering a concise summary of what changed.
func runUpdateWorkspace(cmd *cobra.Command, _ []string) error {
	root, err := updateWorkspaceGetwdFn()
	if err != nil {
		return fmt.Errorf("failed to resolve workspace root: %w", err)
	}
	res, err := updateWorkspaceFn(root, Version, generators.UpdateWorkspaceOptions{
		AssumeYes:            updateWorkspaceAssumeYes,
		ForceManagedSections: updateWorkspaceForceManaged,
		IsCI:                 updateWorkspaceIsCIFn(),
		IsTTY:                updateWorkspaceIsTTYFn(),
		Out:                  cmd.OutOrStdout(),
	})
	if err != nil {
		// The name migration runs first, so a later failure can leave files
		// changed; they are still named.
		printNameMigrationSummary(cmd.OutOrStdout(), res)
		return fmt.Errorf("update workspace failed: %w", err)
	}
	printUpdateWorkspaceSummary(cmd.OutOrStdout(), res)
	return nil
}

// printUpdateWorkspaceSummary renders the final one-shot report for the run.
func printUpdateWorkspaceSummary(out io.Writer, res generators.UpdateWorkspaceResult) {
	printNameMigrationSummary(out, res)
	printMigrationSummary(out, res)
	switch {
	case res.ReportOnly:
		printReportOnlySummary(out, res)
	// The ci.yaml changes are suggested without any drift.
	case !res.HasDrift && nothingHappened(res):
		printUpToDate(out, res)
	default:
		printAppliedSummary(out, res)
	}
}

// printNameMigrationSummary lists the files the previous-name migration changed,
// or in a report-only run would change, the override taskfiles it left under
// their names, and the lines to change by hand. It is a no-op for a repository
// that does not use the previous name.
func printNameMigrationSummary(out io.Writer, res generators.UpdateWorkspaceResult) {
	files := res.NameMigration.Files
	if len(files) > 0 {
		header := "Migrated %d file(s) from the previous name %q or the old shared CI (review with git):\n"
		if res.ReportOnly {
			header = "CI detected — report-only: %d file(s) would be migrated from the previous name %q " +
				"or the old shared CI; nothing was applied.\n"
		}
		_, _ = fmt.Fprintf(out, header, len(files), generators.PreviousName)
	}
	for _, f := range files {
		line := f.Path
		if f.RenamedTo != "" {
			line += " -> " + f.RenamedTo
		}
		_, _ = fmt.Fprintf(out, bulletLine, line)
	}
	for _, k := range res.NameMigration.Kept {
		_, _ = fmt.Fprintf(out, "%s keeps its previous name: %s.\n", k.Path, k.Reason)
	}
	printManualLines(out, res.NameMigration.Manual)
	printIncomplete(out, res.NameMigration.Incomplete, res.ReportOnly)
}

// printIncomplete names the workflows the previous-name migration moved, or in a
// report-only run would move, that lack something the workflow they call needs.
func printIncomplete(out io.Writer, workflows []generators.NameMigrationIncomplete, reportOnly bool) {
	calls := "now calls"
	if reportOnly {
		calls = "would call"
	}
	for _, w := range workflows {
		_, _ = fmt.Fprintf(out, "%s %s the current workflow without %s; add it by hand: without it "+
			"the jobs get no GOLEM_TOKEN, which they need while the Golem repositories are private.\n",
			w.Path, calls, strings.Join(w.Missing, " and "))
	}
}

// printManualLines names the lines the previous-name migration left for the
// user to change.
func printManualLines(out io.Writer, lines []generators.NameMigrationManual) {
	if len(lines) == 0 {
		return
	}
	_, _ = fmt.Fprintf(out,
		"%d line(s) still use the previous name %q and were left as they are "+
			"(pinned, an older runner image series, hand-written or not recognised); update them by hand:\n",
		len(lines), generators.PreviousName)
	for _, l := range lines {
		_, _ = fmt.Fprintf(out, bulletLine, l.Path+": "+l.Text)
	}
}

// printUpToDate says the workspace needs no changes, unless the previous-name
// migration has just reported some or ci.yaml is left for the user to edit.
func printUpToDate(out io.Writer, res generators.UpdateWorkspaceResult) {
	if res.NameMigration.Empty() && !res.CIByHand {
		_, _ = fmt.Fprintln(out, "Workspace is up to date — no changes needed.")
	}
}

// printMigrationSummary reports the one-time pre-marker migration: the markers
// it inserted, and the units it left as the user's. Each part is a no-op when
// empty (and both always are in CI).
func printMigrationSummary(out io.Writer, res generators.UpdateWorkspaceResult) {
	if res.MarkersMigrated > 0 {
		_, _ = fmt.Fprintf(out,
			"Migrated %d golem:generated section marker(s) into pre-marker file(s) (one-time; review with git).\n",
			res.MarkersMigrated)
	}
	printKeptUnits(out, res.MarkersKept)
}

// printKeptUnits names the managed units the migration left unmarked because
// the user had already customised them. Without it the migration is
// silent about the one consequence a user must know: golem will no longer
// update those definitions, so a template improvement never reaches them.
func printKeptUnits(out io.Writer, kept []generators.KeptFile) {
	if len(kept) == 0 {
		return
	}
	n := 0
	for i := range kept {
		n += len(kept[i].Units)
	}
	_, _ = fmt.Fprintf(out,
		"Left %d existing section(s) unmarked because they differ from the current template; "+
			"they stay yours and golem will not update them:\n", n)
	for i := range kept {
		_, _ = fmt.Fprintf(out, bulletLine, kept[i].Path+": "+strings.Join(kept[i].Units, ", "))
	}
	_, _ = fmt.Fprintln(out,
		"To adopt the current template for one, delete it and re-run `gol update workspace`.")
}

// printReportOnlySummary renders the CI (report-only) outcome: drift is reported
// but nothing was applied.
func printReportOnlySummary(out io.Writer, res generators.UpdateWorkspaceResult) {
	if !res.HasDrift && len(res.NameMigration.Files) == 0 {
		printUpToDate(out, res)
		return
	}
	if res.HasDrift {
		_, _ = fmt.Fprintf(out,
			"CI detected — report-only: %d golem-managed file(s) out of date; nothing was applied.\n",
			res.DriftCount)
	}
	for _, p := range res.DriftedPaths {
		_, _ = fmt.Fprintf(out, bulletLine, p)
	}
	_, _ = fmt.Fprintln(out, "Run `gol update workspace` locally to reconcile.")
}

// printAppliedSummary renders the local outcome: mandatory applied plus the
// suggested-review verdict.
//
// `Applied N` counts only what was actually written. A managed section golem
// could not reconcile without destroying content it did not write is reported
// separately, never counted here — announcing a change that was not made, and
// restamping the file to match, is the defect this reporting exists to prevent.
func printAppliedSummary(out io.Writer, res generators.UpdateWorkspaceResult) {
	if res.MandatoryApplied {
		_, _ = fmt.Fprintln(out, "Applied mandatory updates (see warnings above; review with git).")
	}
	printAppliedPaths(out, res.Review.Applied)
	if n := len(res.Review.Declined); n > 0 {
		_, _ = fmt.Fprintf(out,
			"%d suggested change(s) left as-is — re-run `gol update workspace` to review again.\n", n)
	}
	printUnreconciledSummary(out, res)
	if nothingHappened(res) {
		printUnchangedDriftSummary(out, res)
	}
}

// printAppliedPaths names every file the suggested-apply wrote.
//
// This line used to be a bare count at every verbosity, and that is what made
// silent data loss invisible: `Applied 11 suggested change(s).` was the entire
// record of eleven user-authored files being reverted to their scaffold seed.
// The paths were never unavailable — the non-`--yes` path already
// prints this exact list — they were computed and then discarded. The bullet
// form matches that list and the `⚠ <path>: …` disclosure the mandatory path in
// this same command has always emitted.
func printAppliedPaths(out io.Writer, applied []string) {
	if len(applied) == 0 {
		return
	}
	_, _ = fmt.Fprintf(out, "Applied %d suggested change(s):\n", len(applied))
	for _, path := range applied {
		_, _ = fmt.Fprintf(out, bulletLine, path)
	}
}

// printUnchangedDriftSummary covers the last way this command could mislead: it
// found drift, accepted everything it was offered, changed nothing, and had no
// managed section to name for it. That happens when a file differs from the
// reference OUTSIDE its managed sections — a whole-file difference the
// section-wise reconciler cannot express.
//
// Saying only "No changes applied." there would leave the user with a drift nag
// on every subsequent command and nothing to act on. The run must say what is
// still out of date even when it cannot fix it; what it must never do is call
// that outcome success.
func printUnchangedDriftSummary(out io.Writer, res generators.UpdateWorkspaceResult) {
	if !res.HasDrift || len(res.DriftedPaths) == 0 {
		_, _ = fmt.Fprintln(out, "No changes applied.")
		return
	}
	_, _ = fmt.Fprintf(out,
		"No changes applied — %d golem-managed file(s) still differ from the reference outside "+
			"their managed sections, which this command cannot reconcile:\n", res.DriftCount)
	for _, p := range res.DriftedPaths {
		_, _ = fmt.Fprintf(out, bulletLine, p)
	}
	_, _ = fmt.Fprintln(out, "Compare them with `git diff` and reconcile by hand.")
}

// printUnreconciledSummary names every managed section that could not be brought
// up to date automatically, with the remedies available for it. It is a no-op
// when everything reconciled.
func printUnreconciledSummary(out io.Writer, res generators.UpdateWorkspaceResult) {
	sections := res.Review.Unreconciled
	if len(sections) == 0 {
		return
	}
	_, _ = fmt.Fprintf(out,
		"%d golem-managed section(s) could not be reconciled and were left untouched:\n", len(sections))
	for _, s := range sections {
		_, _ = fmt.Fprintf(out, bulletLine, s.Remedy())
	}
}

// nothingHappened reports whether the run changed nothing and had nothing to
// report, so the summary says so explicitly rather than printing nothing at all.
func nothingHappened(res generators.UpdateWorkspaceResult) bool {
	return !res.MandatoryApplied &&
		len(res.Review.Applied) == 0 &&
		len(res.Review.Declined) == 0 &&
		len(res.Review.Unreconciled) == 0
}

func init() {
	updateWorkspaceCmd.Flags().BoolVarP(&updateWorkspaceAssumeYes, "yes", "y", false,
		"Accept and apply all suggested changes without prompting (ignored in CI)")
	updateWorkspaceCmd.Flags().BoolVar(&updateWorkspaceForceManaged, "force-managed-sections", false,
		"Replace golem-managed section bodies you have edited inside the markers with the current template")
	updateCmd.AddCommand(updateWorkspaceCmd)
}

// isUpdateSubcommand reports whether cmd is a child of the `update` command
// (e.g. `update workspace`). The root PersistentPreRun uses it to skip the
// auto-update check and the drift nag for the update subtree: self-updating the
// binary mid-command would re-exec before `update workspace` runs, and nagging
// about drift is redundant when the command's whole job is to reconcile it.
func isUpdateSubcommand(cmd *cobra.Command) bool {
	parent := cmd.Parent()
	return parent != nil && parent.Name() == "update"
}
