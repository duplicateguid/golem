// Package generators — update_workspace.go is the orchestration seam for the
// `gol update workspace` core command. It ties the four F5 building
// blocks together behind a single, deterministic entry point so the cmd layer
// stays a thin wiring shell:
//
//   - The name migration (name_migration.go) runs first, so a repository
//     generated under the tool's previous name is read with golem's strings.
//     In CI it only reports.
//   - MigrateMarkers runs next, locally only: a one-time pre-step that
//     inserts `golem:generated` section markers into a pre-marker repo so the
//     subsequent drift pass can reason at section granularity. It is idempotent
//     and skipped in CI (report-only writes nothing).
//   - DetectDrift computes the read-only drift report.
//   - In CI (opts.IsCI), the flow is REPORT-ONLY: nothing is written and no
//     prompt is shown, matching the mandatory-apply contract that forbids silent
//     writes in CI.
//   - Locally, ApplyMandatory silently reconciles every SeverityMandatory
//     change and its warnings are surfaced, then CollectSuggested + the severity
//     manifest classifier surface the remaining non-mandatory drift
//     for accept/decline via ReviewAndApplySuggested.
//
// The manifest is the single source of truth for the suggested-vs-mandatory
// split: the classifier here mirrors ApplyMandatory's policy exactly (mandatory
// wins per file/section/kind) so the suggested review never re-offers a change
// that mandatory apply already forced.
package generators

import (
	"fmt"
	"io"
	"path"
	"slices"
)

// Seams for deterministic orchestration tests. The heavy, render-backed steps
// are indirected so the flow (CI report-only vs. local apply+review) can be
// table-tested without a full workspace fixture; the suggested review itself is
// left un-seamed so its real writes land under the caller's root.
var (
	updateDetectNameMigrationFn = DetectNameMigration
	updateMigrateMarkersFn      = MigrateMarkers
	updateDetectDriftFn         = DetectDrift
	updateApplyMandatoryFn      = ApplyMandatory
	updateClassifierFn          = manifestClassifierFor
	// updateDetectCIMigrationFn recognizes a legacy fat ci.yaml and yields the
	// fat→thin migration suggested change. Seamed for deterministic tests.
	updateDetectCIMigrationFn = DetectCIMigration
)

// UpdateWorkspaceOptions configures the update-workspace orchestration. The
// environment probes (IsCI, IsTTY) are injected rather than detected here so the
// flow is deterministic and table-testable.
type UpdateWorkspaceOptions struct {
	// AssumeYes accepts and applies every suggested change without prompting
	// (the scriptable `--yes` fallback). Ignored in CI (report-only).
	AssumeYes bool
	// IsCI reports whether the run is in CI. When true the flow is report-only:
	// no mandatory apply, no suggested review, no writes.
	IsCI bool
	// IsTTY reports whether an interactive terminal is available for the
	// suggested-change TUI. When false, suggested changes are nagged and left.
	IsTTY bool
	// ForceManagedSections replaces a managed section body that was modified
	// inside its markers with the template body, instead of reporting that it
	// cannot be reconciled additively. It is the documented, opt-in resolution
	// for a section golem will not otherwise touch.
	ForceManagedSections bool
	// Out receives report-only and nag output. Defaults to os.Stdout when nil
	// (resolved downstream by the review engine).
	Out io.Writer
}

// UpdateWorkspaceResult summarises what the orchestration did, for the command
// layer to render a final report.
type UpdateWorkspaceResult struct {
	// ReportOnly is true when the run was CI report-only: drift is reported but
	// nothing was applied.
	ReportOnly bool
	// NameMigration is what the previous-name migration changed, or, in a
	// report-only run, what it would change.
	NameMigration NameMigration
	// HasDrift reports whether any managed file had drifted from the reference
	// render.
	HasDrift bool
	// DriftCount is the number of drifted managed files (missing or modified).
	DriftCount int
	// DriftedPaths lists the repo-relative paths of the drifted files, in the
	// report's Path order.
	DriftedPaths []string
	// MandatoryApplied reports whether any mandatory change was silently applied
	// (always false in report-only mode).
	MandatoryApplied bool
	// MarkersMigrated is the number of `golem:generated` section markers
	// inserted by the one-time pre-marker migration (always zero in report-only
	// mode). It is non-zero only on the first local run against a pre-marker
	// repo.
	MarkersMigrated int
	// MarkersKept lists the pre-marker files that define managed units whose
	// body differs from the current template. Those units were left unmarked
	// and stay the user's; the command names them so the user knows golem will
	// not update them. Empty in report-only mode.
	MarkersKept []KeptFile
	// Review is the outcome of the suggested-change review (zero value in
	// report-only mode or when nothing was suggested).
	Review ReviewResult
	// CIByHand reports that ci.yaml has something left for the user to edit,
	// which the run has already written out. Always false in report-only mode.
	CIByHand bool
}

// UpdateWorkspace orchestrates the full local update flow for the repository
// rooted at root against the reference render stamped for version (e.g.
// "1.0.0"). It performs no writes in CI (report-only); locally it migrates a
// repository still using the previous name, applies mandatory drift silently and
// reviews the remaining suggested drift per opts.
func UpdateWorkspace(root, version string, opts UpdateWorkspaceOptions) (UpdateWorkspaceResult, error) {
	names, err := nameMigrationPhase(root, version, opts)
	if err != nil {
		return UpdateWorkspaceResult{NameMigration: names}, err
	}
	res, err := reconcileWorkspace(root, version, opts)
	res.NameMigration, res.ReportOnly = names, opts.IsCI
	return res, err
}

// nameMigrationPhase detects and, outside CI, applies the previous-name
// migration. What it says about the moved CI is printed once it is written. On
// error the result holds the files already changed, what those still lack, the
// override taskfiles that stay and the lines to change by hand.
func nameMigrationPhase(root, version string, opts UpdateWorkspaceOptions) (NameMigration, error) {
	plan, err := updateDetectNameMigrationFn(root, version)
	if err != nil {
		return plan, err
	}
	if !opts.IsCI {
		var applied []NameMigrationFile
		if applied, err = plan.Apply(root); err != nil {
			plan = plan.partlyApplied(applied)
		}
	}
	warnUnmovedCI(opts.Out, plan.Unmoved, opts.IsCI)
	return plan, err
}

// reconcileWorkspace brings golem's own managed files up to date.
func reconcileWorkspace(root, version string, opts UpdateWorkspaceOptions) (UpdateWorkspaceResult, error) {
	migration, err := migrateMarkersPhase(root, version, opts)
	if err != nil {
		return UpdateWorkspaceResult{}, err
	}
	report, err := updateDetectDriftFn(root, version)
	if err != nil {
		return UpdateWorkspaceResult{}, err
	}
	if report, err = withoutUnwritten(root, version, report); err != nil {
		return UpdateWorkspaceResult{}, err
	}
	res := UpdateWorkspaceResult{
		HasDrift:        report.HasDrift(),
		DriftCount:      len(report.Drifted()),
		DriftedPaths:    driftedPaths(report),
		MarkersMigrated: migration.SectionCount(),
		MarkersKept:     migration.Kept,
	}
	if opts.IsCI {
		return res, nil
	}
	if err := applyMandatoryPhase(root, version, &res); err != nil {
		return res, err
	}
	return suggestedPhase(root, version, report, opts, res)
}

// withoutUnwritten returns report without the missing files this command never
// creates: mandatory drift is only applied to a file that exists, and only
// suggested changes are offered. Reporting one, say a workflow the repository
// does without, would announce a difference in a file that is not there.
//
// A missing workflow is left out because the severity manifest classes every
// change of kind workflow as mandatory. Were workflows suggested instead, one
// the repository does without would be offered, written and reported.
func withoutUnwritten(root, version string, report *DriftReport) (*DriftReport, error) {
	missing := func(fd FileDrift) bool { return fd.State == DriftMissing }
	if !slices.ContainsFunc(report.Files, missing) {
		return report, nil
	}
	classify, err := updateClassifierFn(root, version)
	if err != nil {
		return nil, err
	}
	return &DriftReport{Files: slices.DeleteFunc(slices.Clone(report.Files), func(fd FileDrift) bool {
		if !missing(fd) {
			return false
		}
		suggested, _ := classify(fd)
		return !suggested
	})}, nil
}

// migrateMarkersPhase runs the one-time `golem:generated` marker migration
// before drift detection, so a pre-marker repo becomes section-drift-detectable
// on its first local run. It is a no-op in CI (report-only writes nothing),
// yielding an empty result.
func migrateMarkersPhase(root, version string, opts UpdateWorkspaceOptions) (*MigrationResult, error) {
	if opts.IsCI {
		return &MigrationResult{}, nil
	}
	return updateMigrateMarkersFn(root, version)
}

// applyMandatoryPhase silently reconciles mandatory drift and surfaces the
// overwrite warnings, recording whether anything changed.
func applyMandatoryPhase(root, version string, res *UpdateWorkspaceResult) error {
	applied, err := updateApplyMandatoryFn(root, version)
	if err != nil {
		return err
	}
	applied.PrintWarnings()
	res.MandatoryApplied = applied.Changed()
	return nil
}

// suggestedPhase collects the non-mandatory drift from the report and drives the
// accept/decline review, recording its outcome on res.
func suggestedPhase(
	root, version string,
	report *DriftReport,
	opts UpdateWorkspaceOptions,
	res UpdateWorkspaceResult,
) (UpdateWorkspaceResult, error) {
	classify, err := updateClassifierFn(root, version)
	if err != nil {
		return res, err
	}
	changes := CollectSuggested(report, classify)
	changes, err = appendCIMigration(root, changes, opts.Out)
	if err != nil {
		return res, err
	}
	changes, res.CIByHand, err = appendCITriggerChange(root, changes, opts.Out)
	if err != nil {
		return res, err
	}
	HintOldSharedRefs(opts.Out, root, changedPaths(changes))
	// Asked before the review writes, while a new docs site does not yet exist.
	miseNote := NewDocsSiteMiseNote(root)
	review, err := ReviewAndApplySuggested(root, changes, ReviewOptions{
		AssumeYes:            opts.AssumeYes,
		IsTTY:                opts.IsTTY,
		ForceManagedSections: opts.ForceManagedSections,
		Out:                  opts.Out,
	})
	printDocsSiteNote(opts.Out, miseNote, review.Applied)
	if err != nil {
		return res, err
	}
	res.Review = review
	return res, nil
}

// printDocsSiteNote writes note to out when the review created the docs site.
func printDocsSiteNote(out io.Writer, note string, applied []string) {
	if note == "" || !slices.Contains(applied, path.Join(docsDirName, hugoTomlFile)) {
		return
	}
	// The note is advice; a failed write must not fail the update.
	_, _ = fmt.Fprintln(resolveOut(out), note)
}

// appendCIMigration appends the fat→thin CI migration to the collected suggested
// changes when the repo carries a legacy CI file whose path is not already
// surfaced by ordinary drift. The migration is the one sanctioned suggested
// change that rewrites a `golem:keep`-marked CI file; it is applied only on an
// explicit acceptance by the stateless review engine, so a decline re-nags next
// run.
//
// When the migration leaves repo-local workflows uncalled, a warning naming
// them is written to out before the review.
func appendCIMigration(root string, changes []SuggestedChange, out io.Writer) ([]SuggestedChange, error) {
	migration, ok, err := updateDetectCIMigrationFn(root)
	if err != nil {
		return nil, err
	}
	if !ok || containsChangePath(changes, migration.Path) {
		return changes, nil
	}
	WarnOrphanedCIWorkflows(out, root, migration.Actual)
	return append(changes, migration), nil
}

// changedPaths returns the repo-relative path of every change.
func changedPaths(changes []SuggestedChange) []string {
	paths := make([]string, len(changes))
	for i := range changes {
		paths[i] = changes[i].Path
	}
	return paths
}

// containsChangePath reports whether any change already targets path.
func containsChangePath(changes []SuggestedChange, path string) bool {
	for i := range changes {
		if changes[i].Path == path {
			return true
		}
	}
	return false
}

// driftedPaths returns the repo-relative paths of the drifted files, in the
// report's Path order.
func driftedPaths(report *DriftReport) []string {
	drifted := report.Drifted()
	paths := make([]string, len(drifted))
	for i := range drifted {
		paths[i] = drifted[i].Path
	}
	return paths
}

// manifestClassifierFor builds the SuggestedClassifier used to filter mandatory
// drift out of the suggested review. It resolves the embedded severity manifest
// and a path→kind map (needed to classify whole-file artifacts) once, so the
// returned closure is a pure lookup.
func manifestClassifierFor(root, version string) (SuggestedClassifier, error) {
	manifest, err := DefaultSeverityManifest()
	if err != nil {
		return nil, err
	}
	pathKind, err := renderPathKinds(root, version)
	if err != nil {
		return nil, err
	}
	return manifestSuggestedClassifier(pathKind, manifest), nil
}

// renderPathKinds renders the plan once and maps each managed artifact's
// repo-relative Path to its RenderedFile.Kind, so the classifier can resolve the
// kind of a whole-file (section-less) drift.
func renderPathKinds(root, version string) (map[string]string, error) {
	ctx := NewWizardContext(root)
	ctx.MajorVersion = ParseMajorVersion(version)
	ctx.CLIVersion = version
	plan, err := RenderPlan(ctx)
	if err != nil {
		return nil, err
	}
	kinds := make(map[string]string, len(plan))
	for i := range plan {
		kinds[plan[i].Path] = plan[i].Kind
	}
	return kinds, nil
}

// manifestSuggestedClassifier returns a SuggestedClassifier that marks a drifted
// file as suggested unless its severity resolves to SeverityMandatory (in which
// case ApplyMandatory already forced it and it must not be re-offered).
func manifestSuggestedClassifier(pathKind map[string]string, manifest *Manifest) SuggestedClassifier {
	return func(fd FileDrift) (bool, string) {
		if fileSeverity(fd, pathKind, manifest) == SeverityMandatory {
			return false, ""
		}
		return true, ""
	}
}

// fileSeverity resolves the effective severity of a drifted file. A file that
// carries managed sections is mandatory when any drifting section is mandatory;
// a section-less file is classified by its RenderedFile kind. This mirrors the
// policy in apply_mandatory.go so the two never disagree.
func fileSeverity(fd FileDrift, pathKind map[string]string, manifest *Manifest) Severity {
	if len(fd.Sections) > 0 {
		return sectionsSeverity(fd, manifest)
	}
	return manifest.ClassifyKind(pathKind[fd.Path], "")
}

// sectionsSeverity returns SeverityMandatory when any drifting managed section
// of fd is classified mandatory (keyed by the on-disk begin-marker version), and
// SeveritySuggested otherwise.
func sectionsSeverity(fd FileDrift, manifest *Manifest) Severity {
	fromVersion := sectionVersionByName(ParseManagedSections(string(fd.Actual), MarkerStyleForFilename(fd.Path)))
	for i := range fd.Sections {
		sd := fd.Sections[i]
		if !sd.Drifted() {
			continue
		}
		if manifest.Classify(sd.Name, fromVersion[sd.Name]) == SeverityMandatory {
			return SeverityMandatory
		}
	}
	return SeveritySuggested
}
