package generators

import (
	"fmt"
	"path/filepath"
	"strings"
)

// This file implements silent mandatory apply (F5): the write half of the
// update engine that forces golem-owned managed content back to the reference
// render without prompting. It is the mutation counterpart to the read-only
// drift engine (drift.go) and is consumed by `gol update workspace`.
//
// Policy, resolved entirely from the embedded severity manifest:
//
//   - Only changes classified SeverityMandatory are applied. SeveritySuggested
//     drift is left untouched for the accept/decline diff TUI; the
//     manifest default is suggested, so unclassified drift is never forced.
//   - A managed artifact is reconciled only when it exists on disk and has
//     drifted (DriftModified). Absent artifacts are left to the generate/write
//     path (write_plan.go); user-owned files (DriftOwned) are never touched.
//   - When a file carries `golem:generated` sections, only the drifting
//     mandatory sections are replaced in place via ReplaceSection, preserving
//     every byte of user-owned content between and around the markers. When a
//     file carries no sections it is a wholly golem-generated artifact and is
//     replaced verbatim, gated on its RenderedFile.Kind classification.
//   - Every replacement is byte-exact to the expected render (version-stamped
//     markers included), so a re-run detects no further drift: apply is
//     idempotent.
//
// Because mandatory apply overwrites content the user may have hand-edited
// inside the markers (there is no base-version 3-way merge — git is the
// safety net), it records every replaced file and section so the caller can warn
// the user. See ApplyResult.
//
// Contract handed to the update command: mandatory apply issues no prompts and MUST NOT run in
// CI. This package deliberately performs no CI detection itself so the write
// path stays pure and testable; the `gol update` command gates the call on a
// non-CI, mandatory-eligible run (preflight.IsCI). Apply writes only files it
// reconciles and never removes files.

// AppliedFile records the mandatory verbatim changes applied to one managed
// artifact. Exactly one of WholeFile / Sections describes the change: WholeFile
// is true when the entire file was replaced from the current template; Sections
// lists the managed-section names replaced in place when the file carries
// `golem:generated` sections.
type AppliedFile struct {
	// Path is the repo-relative path of the reconciled artifact.
	Path string
	// WholeFile is true when the whole file was replaced verbatim (a
	// section-less, wholly golem-generated artifact).
	WholeFile bool
	// Sections holds the names of the managed sections replaced in place, in
	// drift-report order. It is nil for a whole-file replacement.
	Sections []string
}

// warning renders the human-readable overwrite warning for one applied file,
// naming what was replaced and pointing the user at git as the safety net.
func (f AppliedFile) warning() string {
	if f.WholeFile {
		return fmt.Sprintf(
			"%s: replaced with the current golem template (mandatory update; any local edits were overwritten — review with git)",
			f.Path)
	}
	return fmt.Sprintf(
		"%s: replaced mandatory section(s) %s (any local edits inside the markers were overwritten — review with git)",
		f.Path, strings.Join(f.Sections, ", "))
}

// ApplyResult reports every mandatory change applied to disk by ApplyMandatory,
// in render-plan (Path) order. It is the value a caller uses to warn the user
// about overwritten content and to summarise the run.
type ApplyResult struct {
	// Applied holds one entry per reconciled artifact, in Path order.
	Applied []AppliedFile
}

// Changed reports whether any mandatory update was applied.
func (r *ApplyResult) Changed() bool {
	return len(r.Applied) > 0
}

// Warnings returns one overwrite warning per applied file, naming the replaced
// file or sections. It is empty when nothing changed.
func (r *ApplyResult) Warnings() []string {
	out := make([]string, 0, len(r.Applied))
	for i := range r.Applied {
		out = append(out, r.Applied[i].warning())
	}
	return out
}

// Summary returns a concise one-line description of what changed, suitable for a
// single log line. When nothing was applied it says so.
func (r *ApplyResult) Summary() string {
	if !r.Changed() {
		return "No mandatory updates were required."
	}
	var wholeFiles, sections int
	for i := range r.Applied {
		if r.Applied[i].WholeFile {
			wholeFiles++
		}
		sections += len(r.Applied[i].Sections)
	}
	return fmt.Sprintf(
		"Applied mandatory updates across %d file(s): %d whole-file replace(s), %d section(s).",
		len(r.Applied), wholeFiles, sections)
}

// PrintWarnings emits the per-file overwrite warnings and the one-line summary
// through the styled warning printer. It is a no-op when nothing changed, so the
// `gol update` command can call it unconditionally.
func (r *ApplyResult) PrintWarnings() {
	if !r.Changed() {
		return
	}
	for _, w := range r.Warnings() {
		PrintWarn(w)
	}
	PrintWarn(r.Summary())
}

// ApplyMandatory reconciles the mandatory drift of the repository rooted at root
// against the reference render stamped for the given CLI version (e.g. "1.0.0"),
// using the embedded severity manifest. It applies every SeverityMandatory
// change verbatim — whole-file or per managed-section — and returns a record of
// what changed. Suggested drift, user-owned files and absent files are left
// untouched.
//
// It issues no prompts. Callers that must not force changes in CI
// gate this call on a non-CI run; ApplyMandatory itself performs no CI
// detection.
func ApplyMandatory(root, version string) (*ApplyResult, error) {
	ctx := NewWizardContext(root)
	ctx.MajorVersion = ParseMajorVersion(version)
	ctx.CLIVersion = version
	manifest, err := DefaultSeverityManifest()
	if err != nil {
		return nil, err
	}
	return ApplyMandatoryForContext(ctx, manifest)
}

// ApplyMandatoryForContext is the lower-level entrypoint used when the caller
// has already built and tuned a WizardContext (e.g. to inject a detected
// structure or a specific MajorVersion) and resolved a manifest. It renders the
// plan once and applies the mandatory drift it finds.
func ApplyMandatoryForContext(ctx *WizardContext, manifest *Manifest) (*ApplyResult, error) {
	plan, err := RenderPlan(ctx)
	if err != nil {
		return nil, err
	}
	return applyMandatoryPlan(ctx.Root, plan, manifest)
}

// applyMandatoryPlan applies the mandatory drift of every artifact in plan to
// the tree rooted at root, in plan order. It is the pure core shared by the
// public entrypoints and driven directly by unit tests.
func applyMandatoryPlan(root string, plan []RenderedFile, manifest *Manifest) (*ApplyResult, error) {
	res := &ApplyResult{}
	for i := range plan {
		if err := applyMandatoryFile(root, plan[i], manifest, res); err != nil {
			return nil, err
		}
	}
	return res, nil
}

// applyMandatoryFile reconciles the mandatory drift of a single artifact. It
// acts only on a modified (drifted, present, unowned) file, routing to the
// section- or whole-file path. The switch over DriftState is exhaustive.
func applyMandatoryFile(root string, rf RenderedFile, manifest *Manifest, res *ApplyResult) error {
	fd, err := classifyFile(root, expectedFileFor(rf))
	if err != nil {
		return err
	}
	switch fd.State {
	case DriftModified:
		// The only actionable state: an existing golem-owned file has drifted.
	case DriftUpToDate, DriftNotGenerated, DriftOwned:
		return nil
	case DriftSeeded:
		// REACHED on every run: this switch sees each rendered artifact,
		// create-mode scaffold seeds included, and consults severity only
		// afterwards. A user-authored seed stops here, so no manifest entry can
		// license overwriting it — golem does not own its content.
		// TestApplyMandatoryPreservesAuthoredSeeds fails 11 of 11 without it.
		return nil
	default:
		return nil
	}
	if len(fd.Sections) > 0 {
		return applyMandatorySections(root, rf, fd, manifest, res)
	}
	return applyMandatoryWholeFile(root, rf, fd, manifest, res)
}

// applyMandatoryWholeFile replaces a section-less artifact verbatim when its
// RenderedFile.Kind classifies as mandatory. Such a file is wholly
// golem-generated, so a full replace never touches user-owned content. The
// switch over Severity is exhaustive.
func applyMandatoryWholeFile(root string, rf RenderedFile, fd FileDrift, manifest *Manifest, res *ApplyResult) error {
	switch manifest.ClassifyKind(rf.Kind, "") {
	case SeverityMandatory:
		// Force the whole file to the reference render below.
	case SeveritySuggested:
		return nil
	default:
		return nil
	}
	if err := writePlanFile(filepath.Join(root, rf.Path), fd.Expected); err != nil {
		return fmt.Errorf("applying mandatory update to %s: %w", rf.Path, err)
	}
	res.Applied = append(res.Applied, AppliedFile{Path: rf.Path, WholeFile: true})
	return nil
}

// applyMandatorySections replaces every drifting mandatory managed section of a
// file in place, preserving all user-owned content outside the markers. It
// writes the file back only when at least one section was replaced, keeping the
// tree untouched when nothing mandatory drifted.
//
// The replacement bodies come from the drift report's pristine Reference, not
// from rf.Content. For a merge-mode artifact rf.Content is the merge result and
// therefore computed from the file on disk, so replacing a section with it would
// write back the very body that drifted. Mandatory apply is the one
// sanctioned overwrite path — it already warns that local edits inside the
// markers were overwritten — so it forces the template body outright rather than
// reconciling additively.
func applyMandatorySections(root string, rf RenderedFile, fd FileDrift, manifest *Manifest, res *ApplyResult) error {
	style := MarkerStyleForFilename(rf.Path)
	doc := ParseSectionDocument(string(fd.Actual), style)
	expected := mandatoryReplacementSections(rf, fd, style)
	fromVersion := sectionVersionByName(ParseManagedSections(string(fd.Actual), style))

	var applied []string
	for i := range fd.Sections {
		if name := applyMandatorySection(doc, fd.Sections[i], expected, fromVersion, manifest); name != "" {
			applied = append(applied, name)
		}
	}
	if len(applied) == 0 {
		return nil
	}
	if err := writePlanFile(filepath.Join(root, rf.Path), []byte(doc.Render())); err != nil {
		return fmt.Errorf("applying mandatory update to %s: %w", rf.Path, err)
	}
	res.Applied = append(res.Applied, AppliedFile{Path: rf.Path, Sections: applied})
	return nil
}

// applyMandatorySection replaces one section in doc when it is drifting and
// classified mandatory, returning the replaced section name or "" when nothing
// was applied. Classification is keyed by the section name and the version
// stamped in the on-disk begin marker. The switch over SectionDriftKind is
// exhaustive.
func applyMandatorySection(
	doc *SectionDocument,
	sd SectionDrift,
	expected map[string]ManagedSection,
	fromVersion map[string]string,
	manifest *Manifest,
) string {
	if !sd.Drifted() {
		return ""
	}
	if manifest.Classify(sd.Name, fromVersion[sd.Name]) != SeverityMandatory {
		return ""
	}
	switch sd.Kind {
	case SectionModified, SectionAdded:
		exp := expected[sd.Name]
		// setSection (not ReplaceSection) so a file carrying a duplicated
		// managed block is collapsed back to the single canonical one.
		if doc.setStampedSection(exp) {
			return sd.Name
		}
		return ""
	case SectionRemoved, SectionUpToDate:
		// Removed sections are not force-deleted, and up-to-date
		// sections never reach here (guarded by Drifted above).
		return ""
	default:
		return ""
	}
}

// mandatoryReplacementSections resolves the bodies a mandatory replace writes:
// the pristine reference when the artifact declares one, and otherwise the
// sections of the rendered content — which for a wholly golem-generated file IS
// the template render.
func mandatoryReplacementSections(rf RenderedFile, fd FileDrift, style MarkerStyle) map[string]ManagedSection {
	if len(fd.Reference) > 0 {
		return sectionByName(fd.Reference)
	}
	return sectionByName(ParseManagedSections(string(rf.Content), style))
}

// sectionByName keys managed sections by Name, coalescing a name that repeats
// within a file so a mandatory replace writes the UNION of the blocks. Keeping
// the LAST occurrence — a former behaviour — made a repeated name overwrite
// the real managed block with whatever fragment came last, which is silent,
// unprompted data loss on the mandatory path. See managed_block.go.
func sectionByName(sections []ManagedSection) map[string]ManagedSection {
	coalesced := coalesceSections(sections)
	byName := make(map[string]ManagedSection, len(coalesced))
	for _, s := range coalesced {
		byName[s.Name] = s
	}
	return byName
}

// sectionVersionByName keys the on-disk section versions by Name, so the manifest
// can be queried with the version stamped in each begin marker. A repeated name
// resolves to the FIRST occurrence's stamp, which is the version the file was
// originally generated at.
func sectionVersionByName(sections []ManagedSection) map[string]string {
	coalesced := coalesceSections(sections)
	byName := make(map[string]string, len(coalesced))
	for _, s := range coalesced {
		byName[s.Name] = s.Version
	}
	return byName
}
