// Package generators — suggested_review.go implements the stateless
// accept/decline review engine for SUGGESTED workspace drift. It is the
// seam consumed by `gol update workspace`: given the drift report
// classified by the severity manifest, it surfaces every
// change marked SeveritySuggested for whole-change accept/decline, writes the
// accepted ones verbatim (preserving user-owned content via section
// replacement), and — crucially — persists NOTHING about declines. A
// declined change leaves the file untouched, so the next drift scan re-detects
// and re-offers it (the "nagged every time" behaviour).
//
// Three surfaces make up the contract handed to the update command:
//
//   - CollectSuggested turns a DriftReport into the []SuggestedChange to review,
//     keeping only the files a caller-supplied classifier marks as suggested
//     (so the apply layer can own mandatory-vs-suggested policy without this file depending
//     on it).
//   - ReviewAndApplySuggested drives the whole flow: --yes accepts all silently,
//     a non-TTY session prints a nag and writes nothing (stateless re-nag), and
//     an interactive TTY opens the side-by-side diff TUI (suggested_tui.go).
//   - ApplyDecisions is the pure writer used by all three paths. It resolves the
//     whole plan before writing any of it and is exhaustive over Decision, so
//     accept/decline semantics live in exactly one place and an unresolvable
//     change set leaves the tree untouched.
package generators

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// Decision is the per-change verdict produced by the review (interactive or
// otherwise). It is a typed enum; every switch over a Decision MUST be
// exhaustive (handle all three constants plus a default).
type Decision int

const (
	// DecisionPending is the initial, undecided state. An undecided change is
	// treated as declined at apply time: nothing is written, so it re-appears
	// on the next run.
	DecisionPending Decision = iota
	// DecisionAccept means the suggested change should be written to disk.
	DecisionAccept
	// DecisionDecline means the change is left untouched. No state is recorded,
	// so the same change is surfaced again next run (stateless re-nag).
	DecisionDecline
)

// String returns a short, stable identifier for the decision.
func (d Decision) String() string {
	switch d {
	case DecisionPending:
		return "pending"
	case DecisionAccept:
		return "accept"
	case DecisionDecline:
		return "decline"
	default:
		return "unknown"
	}
}

// SuggestedChange is one whole-change accept/decline unit surfaced by the
// review. Granularity is per managed artifact (not per hunk): accepting writes
// the file, declining leaves it. Expected and Actual carry the compared bytes so
// the TUI can render a side-by-side diff without re-reading the working tree.
type SuggestedChange struct {
	// Path is the repo-relative path of the drifted artifact.
	Path string
	// State is the whole-file drift classification (DriftMissing or
	// DriftModified for a real suggested change).
	State DriftState
	// Expected is the byte-exact content golem would generate.
	Expected []byte
	// Actual is the on-disk content, or nil when the file is missing.
	Actual []byte
	// Reason is an optional human-readable justification from the severity
	// manifest, shown in the nag and the TUI.
	Reason string
	// Reference holds the pristine managed sections the artifact was compared
	// against, carried through from the drift report so reconciliation restores
	// what the template requires rather than what the merge result happens to
	// contain. It is nil for artifacts whose Expected content is already a
	// genuine template render.
	Reference []ManagedSection
}

// UnreconciledSection names one managed section that accepting a change could
// not bring up to date without destroying content golem did not write.
//
// It exists so the command can say so. The whole symptom of the defect was
// `Applied 1 suggested change(s).` printed over a file whose only altered byte
// was the version stamp — work announced but not done, and the restamp then
// erased the only evidence the body was stale. A change golem cannot make must
// be reported as one, never counted as applied.
type UnreconciledSection struct {
	// Path is the repo-relative artifact.
	Path string
	// Name is the managed section that could not be reconciled.
	Name string
	// Reason states, in the file's own terms, what the reconciliation would
	// have broken.
	Reason string
}

// Remedy renders the user-facing line for an unreconciled section: what is
// wrong, and every way to resolve it.
func (u UnreconciledSection) Remedy() string {
	return fmt.Sprintf(
		"%s: the golem-managed section %q differs from the current template inside its markers and cannot be "+
			"reconciled automatically (%s). %s",
		u.Path, u.Name, singleLine(u.Reason), u.resolutions())
}

// resolutions lists the ways to resolve this section.
//
// It names `gol eject task` ONLY for taskfile.yml, because per-unit eject is
// registered for that kind alone (externalUnitOwners in ownership.go).
// Suggesting it for a sonar or gitignore block would print a remedy that fails
// with `Unknown task step` — a remedy that cannot work is worse than none,
// since it costs the user a round trip to discover the report is wrong about
// its own fix.
func (u UnreconciledSection) resolutions() string {
	if filepath.Base(u.Path) == taskfileFile {
		return fmt.Sprintf(
			"Restore the managed body, run `gol eject task %s` to own that task permanently, "+
				"or re-run with --force-managed-sections to replace it.", u.Name)
	}
	return fmt.Sprintf(
		"Restore the managed value, add `%s` to the file to take ownership of all of it, "+
			"or re-run with --force-managed-sections to replace it.", GolemKeepMarker)
}

// singleLine collapses a reason onto one line. A parser error is often
// multi-line, and a bulleted report that wraps mid-sentence is harder to read
// than one that does not.
func singleLine(reason string) string {
	return strings.Join(strings.Fields(reason), " ")
}

// SuggestedClassifier decides whether a drifted file is a SUGGESTED change and,
// if so, returns an optional human-readable reason. It is the seam by which
// `gol update workspace` plugs in the severity manifest
// without this file depending on that policy: mandatory changes are applied
// upstream and must be filtered out here by returning false.
type SuggestedClassifier func(fd FileDrift) (suggested bool, reason string)

// SuggestedAll is a SuggestedClassifier that treats every drifted file as
// suggested with no reason. It is the trivial default for callers that have
// already filtered mandatory changes, and keeps the review usable and testable
// without wiring the manifest.
func SuggestedAll(FileDrift) (bool, string) { return true, "" }

// CollectSuggested walks a drift report and returns the suggested changes to
// review, in the report's Path order. Only files that actually require action
// (missing or modified) and that classify as suggested are included; up-to-date
// and owned files are skipped. A nil report yields no changes.
func CollectSuggested(report *DriftReport, classify SuggestedClassifier) []SuggestedChange {
	if report == nil {
		return nil
	}
	var out []SuggestedChange
	for i := range report.Files {
		fd := report.Files[i]
		if !fd.Drifted() {
			continue
		}
		suggested, reason := classify(fd)
		if !suggested {
			continue
		}
		out = append(out, SuggestedChange{
			Path:      fd.Path,
			State:     fd.State,
			Expected:  fd.Expected,
			Actual:    fd.Actual,
			Reason:    reason,
			Reference: fd.Reference,
		})
	}
	return out
}

// ReviewOptions configures how ReviewAndApplySuggested presents changes. IsTTY
// is injected (rather than probed here) so the flow is deterministic and
// testable: a non-TTY session skips the TUI and prints a nag. Out defaults to
// os.Stdout when nil.
type ReviewOptions struct {
	// AssumeYes accepts and applies every suggested change without prompting
	// (the scriptable `--yes` fallback).
	AssumeYes bool
	// IsTTY reports whether an interactive terminal is available. When false,
	// the TUI is skipped and the changes are listed as a nag.
	IsTTY bool
	// ForceManagedSections replaces a modified managed section body with the
	// template body outright, instead of reporting that it cannot be reconciled
	// additively. It is opt-in because the managed block promises that lines the
	// user added inside the markers survive (see managed_block.go); forcing is
	// the user electing to give that up for a specific run.
	ForceManagedSections bool
	// Out receives nag output. Defaults to os.Stdout when nil.
	Out io.Writer
}

// ReviewResult reports the outcome of a review. Accepted/Declined list the
// repo-relative paths by verdict; Applied lists the paths actually WRITTEN.
//
// Accepted and Applied are not the same set and must never be conflated. A
// change can be accepted and still leave the file untouched, because a managed
// section was modified inside its markers and reconciling it additively would
// have destroyed content golem did not write. Counting such a change as applied
// is precisely the defect: `Applied 1 suggested change(s).` over a file
// that gained nothing but a fresh version stamp. Unreconciled names those
// sections so the command reports them instead.
type ReviewResult struct {
	Applied      []string
	Accepted     []string
	Declined     []string
	Unreconciled []UnreconciledSection
	Interactive  bool
	Aborted      bool
}

// reviewRunner runs the interactive TUI and returns per-change decisions plus
// whether the user aborted. It is a package variable so tests can drive the
// orchestration without a real terminal.
var reviewRunner = runSuggestedReview

// ReviewAndApplySuggested is the top-level entry point handed to the update command. It
// presents the suggested changes according to opts and applies the accepted
// ones under root, writing nothing for declined or undecided changes. With no
// changes it is a no-op. The stateless contract holds on every path: declines
// and aborts persist nothing, so the same changes re-appear on the next scan.
func ReviewAndApplySuggested(root string, changes []SuggestedChange, opts ReviewOptions) (ReviewResult, error) {
	if len(changes) == 0 {
		return ReviewResult{}, nil
	}
	if opts.AssumeYes {
		return applyDecisions(root, changes, acceptAll(len(changes)), opts.ForceManagedSections)
	}
	if !opts.IsTTY {
		NagSuggested(resolveOut(opts.Out), changes)
		return ReviewResult{Declined: changePaths(changes)}, nil
	}
	decisions, aborted, err := reviewRunner(changes)
	if err != nil {
		return ReviewResult{}, err
	}
	if aborted {
		return ReviewResult{Interactive: true, Aborted: true, Declined: changePaths(changes)}, nil
	}
	res, err := applyDecisions(root, changes, decisions, opts.ForceManagedSections)
	res.Interactive = true
	return res, err
}

// ApplyDecisions writes the accepted changes under root and records declined and
// undecided ones without touching disk. decisions is index-aligned with changes;
// a short or over-long slice is an internal contract violation and returns an
// error rather than writing a partial, misaligned result.
//
// It follows a plan/validate/write split: EVERY change is resolved to its
// bytes first, and only once the whole set resolves does anything reach disk. An
// unresolvable change therefore leaves the tree exactly as it was found, rather
// than committing the changes that happened to precede it. Beyond that point
// only real I/O can fail, and a partial result is then reported honestly.
func ApplyDecisions(root string, changes []SuggestedChange, decisions []Decision) (ReviewResult, error) {
	return applyDecisions(root, changes, decisions, false)
}

// applyDecisions is the planner/writer shared by every review path. force elects
// the opt-in replacement of a managed section body the user modified inside its
// markers.
func applyDecisions(root string, changes []SuggestedChange, decisions []Decision, force bool) (ReviewResult, error) {
	var res ReviewResult
	if len(decisions) != len(changes) {
		return res, fmt.Errorf("decision count %d does not match change count %d", len(decisions), len(changes))
	}
	planned, declined, err := planDecisions(root, changes, decisions, force)
	if err != nil {
		return ReviewResult{}, err
	}
	res.Declined = declined
	for _, pw := range planned {
		if err := pw.apply(); err != nil {
			return res, fmt.Errorf("applying %s: %w", pw.rel, err)
		}
		res.Accepted = append(res.Accepted, pw.rel)
		res.Unreconciled = append(res.Unreconciled, pw.unreconciled...)
		if pw.write {
			res.Applied = append(res.Applied, pw.rel)
		}
	}
	return res, nil
}

// plannedWrite is one accepted change resolved to the bytes it will put on disk,
// computed before any write happens.
//
// write is false for an accepted change that needs no write, and such a change
// is NOT reported as applied. That is the contract: `Applied N` must count
// only what actually reached disk, because the whole defect was a command
// announcing a change it had not made and restamping the file to match.
// unreconciled carries what the change could not do, so the caller can say so.
type plannedWrite struct {
	// rel is the repo-relative path, used for reporting.
	rel string
	// path is the absolute on-disk path to write.
	path string
	// content is the fully resolved file content.
	content []byte
	// write reports whether content must actually be written.
	write bool
	// unreconciled names the managed sections this change could not bring up to
	// date without destroying content golem did not write.
	unreconciled []UnreconciledSection
}

// apply performs the resolved write, if there is one.
func (p plannedWrite) apply() error {
	if !p.write {
		return nil
	}
	return writePlanFile(p.path, p.content)
}

// planDecisions resolves every change/decision pair without touching disk,
// returning the writes to perform (in change order) and the declined paths. Any
// violation of the Decision or DriftState contract aborts the whole plan.
func planDecisions(
	root string,
	changes []SuggestedChange,
	decisions []Decision,
	force bool,
) ([]plannedWrite, []string, error) {
	planned := make([]plannedWrite, 0, len(changes))
	var declined []string
	for i := range changes {
		switch decisions[i] {
		case DecisionAccept:
			pw, err := planAccepted(root, changes[i], force)
			if err != nil {
				return nil, nil, err
			}
			planned = append(planned, pw)
		case DecisionDecline, DecisionPending:
			declined = append(declined, changes[i].Path)
		default:
			return nil, nil, fmt.Errorf("unknown decision %q for %s", decisions[i], changes[i].Path)
		}
	}
	return planned, declined, nil
}

// planAccepted resolves one accepted change to its write, reading nothing and
// writing nothing. A missing file is created from the expected content; a
// modified file is reconciled so user-owned regions around AND INSIDE managed
// sections survive. The switch is exhaustive over DriftState.
//
// A reconciliation that resolves to the bytes already on disk plans no write, so
// it is never counted as applied.
func planAccepted(root string, c SuggestedChange, force bool) (plannedWrite, error) {
	pw := plannedWrite{rel: c.Path, path: filepath.Join(root, filepath.FromSlash(c.Path))}
	switch c.State {
	case DriftMissing:
		pw.content, pw.write = c.Expected, true
	case DriftModified:
		content, unreconciled := reconcileAcceptedContent(c, force)
		pw.content = content
		pw.unreconciled = unreconciled
		pw.write = !bytes.Equal(content, c.Actual)
	case DriftUpToDate, DriftOwned:
		// Never offered as a change; accepting one is a no-op.
	case DriftSeeded:
		// UNREACHABLE by construction, and stated as such rather than left to
		// read like a guard: CollectSuggested only yields changes for files
		// where FileDrift.Drifted() is true, and DriftSeeded reports false. The
		// case exists so the switch is exhaustive over DriftState by hand — the
		// `default:` below would otherwise swallow it silently. The real
		// preservation happens upstream in classifyFile.
	default:
		return plannedWrite{}, fmt.Errorf("unknown drift state %q for %s", c.State, c.Path)
	}
	return pw, nil
}

// reconcileAcceptedContent computes the bytes to write when accepting a modified
// file, and names every managed section it could not reconcile.
//
// TWO REGIMES, decided by whether the artifact declares a pristine Reference:
//
//   - NO REFERENCE — a wholly golem-generated file (create or overwrite-guarded:
//     workflows, docs). Its Content IS the template render and it carries no
//     promise that edits inside the markers survive; `golem:keep` is its escape
//     hatch. Each expected section is replaced verbatim, exactly as before.
//   - REFERENCE — a merge-mode file (taskfile.yml, sonar-project.properties,
//     .gitignore). The managed block promises that lines the user adds inside the
//     markers survive, so reconciliation is ADDITIVE and a body that cannot be
//     brought up to date additively is reported rather than replaced.
//
// In both regimes the base document is the file on disk, so user-owned text
// around the markers survives; only when the template requires a section the
// file does not carry at all, or the merge changed the file outside its
// sections, is the merge result used instead, since nothing else can insert
// what it adds.
func reconcileAcceptedContent(c SuggestedChange, force bool) ([]byte, []UnreconciledSection) {
	style := MarkerStyleForFilename(c.Path)
	if len(c.Reference) == 0 {
		return replaceExpectedSections(c, style), nil
	}
	onDisk := sectionByName(ParseManagedSections(string(c.Actual), style))
	base := c.Actual
	if referenceSectionMissing(c.Reference, onDisk) || markerStructureBroken(c.Actual, style, len(onDisk)) ||
		mergeChangedOutsideSections(c.Actual, c.Expected, style) {
		base = c.Expected
	}
	in := reconcileInput{
		doc:  ParseSectionDocument(string(base), style),
		path: c.Path,
		// Bodies come from the BASE, not from disk. When the on-disk marker
		// structure is broken, a stray marker line parses as part of the
		// section body — writing that back reproduces the corruption exactly
		// and the file never converges. The base is the corrected document and
		// preserves every line of real content verbatim.
		current: sectionByName(ParseManagedSections(string(base), style)),
		// Stamps come from DISK, so a body that cannot be reconciled keeps the
		// version it was generated at even when the document was re-based to
		// repair its markers. The merge result restamps everything it re-wraps;
		// taking its stamps here would certify a stale body as current, which is
		// the defect being fixed reached by another route. They are read from
		// every begin marker line, so a section whose end marker was lost still
		// keeps its stamp.
		stamps: beginMarkerVersions(c.Actual, style),
		// Content-hash stamps the merge render gives each section; see
		// withRenderedStamp.
		rendered: beginMarkerHashes(c.Expected, style),
		force:    force,
	}
	var unreconciled []UnreconciledSection
	for _, s := range c.Reference {
		if u := reconcileSection(in, s); u != nil {
			unreconciled = append(unreconciled, *u)
		}
	}
	return []byte(in.doc.Render()), unreconciled
}

// reconcileInput carries the working state of one file's reconciliation.
type reconcileInput struct {
	// doc is the document being reconciled, parsed from the base.
	doc *SectionDocument
	// path is the repo-relative artifact, which decides what counts as a
	// conflicting definition.
	path string
	// current holds the body of each managed section in the base document.
	current map[string]ManagedSection
	// stamps holds the version each section carries ON DISK.
	stamps map[string]string
	// rendered holds the content-hash stamp the merge render gives each section.
	rendered map[string]string
	// force elects the opt-in replacement of a modified body.
	force bool
}

// replaceExpectedSections is the reconciliation for a wholly golem-generated
// file: every managed section of the expected content is written into the
// on-disk document verbatim, preserving user-owned text between the markers'
// blocks. When a section is absent from the file (so it cannot be replaced in
// place) the full expected content is written as the honoured acceptance.
//
// The expected sections are coalesced and written through setSection, so a file
// carrying a managed block duplicated by the older delta-append is collapsed
// back to the single canonical block instead of having one half overwrite the
// other.
func replaceExpectedSections(c SuggestedChange, style MarkerStyle) []byte {
	expSections := coalesceSections(ParseManagedSections(string(c.Expected), style))
	if len(expSections) == 0 {
		return c.Expected
	}
	doc := ParseSectionDocument(string(c.Actual), style)
	for _, s := range expSections {
		if !doc.setStampedSection(s) {
			return c.Expected
		}
	}
	return []byte(doc.Render())
}

// beginMarkerVersions returns the version stamp of every `golem:generated`
// begin marker line in content, keyed by section name, whether or not the line
// pairs with an end marker. The first stamp for a name wins, matching
// coalesceSections.
func beginMarkerVersions(content []byte, style MarkerStyle) map[string]string {
	versions := make(map[string]string)
	for _, line := range splitKeepNewlines(string(content)) {
		isBegin, _, name, version := classifyLine(line, style.delims())
		if _, seen := versions[name]; isBegin && !seen {
			versions[name] = version
		}
	}
	return versions
}

// markerStructureBroken reports whether the file's `golem:generated` marker
// lines do not pair up into the sections that were parsed from it — a duplicated
// begin marker, an end marker without a begin, or a mangled marker line.
//
// Such a file cannot be repaired by reconciling section bodies, because the
// stray marker line belongs to no section. The merge result is the correct base
// for it and is non-destructive: every merge-mode renderer strips the on-disk
// marker lines and re-emits them around the bodies it found, so re-basing
// restores the marker structure without touching a single line of content. The
// per-section pass then still refuses to restamp a body that diverged, so
// repairing markers never launders a stale body into a current one.
func markerStructureBroken(actual []byte, style MarkerStyle, sections int) bool {
	markers := 0
	for _, line := range strings.Split(string(actual), "\n") {
		if IsSectionMarkerLine(line, style) {
			markers++
		}
	}
	return markers != 2*sections
}

// mergeChangedOutsideSections reports whether the merge result differs from the
// file on disk outside its managed sections, ignoring line endings. The
// taskfile merge adds a root var the template now declares there (the
// NAMESPACE_ARG), and reconciling section bodies on the on-disk document would
// drop it, so the file could never converge. The merge result keeps every line
// of the user's text, so re-basing onto it is as safe as for a missing section.
func mergeChangedOutsideSections(actual, expected []byte, style MarkerStyle) bool {
	outside := func(content []byte) string {
		return withLineEnding(ParseSectionDocument(string(content), style).outsideText(), lineEndingLF)
	}
	return outside(actual) != outside(expected)
}

// referenceSectionMissing reports whether the template requires a managed
// section the on-disk file does not carry, which only the merge result can
// insert.
func referenceSectionMissing(ref []ManagedSection, onDisk map[string]ManagedSection) bool {
	for _, s := range ref {
		if _, ok := onDisk[s.Name]; !ok {
			return true
		}
	}
	return false
}

// reconcileSection brings one managed section up to date in doc, returning the
// section it could not reconcile or nil when it succeeded.
//
// Five outcomes, in order of decreasing authority over the body:
//
//   - absent from the file, forced, or written by an OLDER golem and unedited
//     since (its content hash still matches): written from the template
//     outright. Such a body holds nothing but an older template, so replacing
//     it loses nothing, and it also drops template lines the additive repair
//     could never remove.
//   - written by a NEWER golem and unedited since: kept exactly, stamp
//     included. It is that template's body; repairing it toward this older
//     template would make the newer CLI mistake it for a user edit.
//   - nothing missing: restamped only. The body — including any line the user
//     added inside the markers — is kept byte-for-byte.
//   - lines missing and appending them creates no conflicting definition:
//     appended and restamped, matching upsertManagedBlock's shipped semantics.
//     For a task body this also requires the append to only restore what was
//     lost, never alter a key the user defined (taskUnionConflict).
//   - lines missing but appending them would conflict: NOTHING is written, and
//     the section keeps the version it was generated at. Restamping here would
//     certify a body golem did not write as current and destroy the only
//     evidence it is stale — the exact defect being guarded against.
func reconcileSection(in reconcileInput, s ManagedSection) *UnreconciledSection {
	cur, exists := in.current[s.Name]
	cur = withRenderedStamp(cur, in.rendered[s.Name])
	if !exists || in.force || cur.Upgradable(s) {
		return unreconcilableUnless(in.doc.setStampedSection(s), in.path, s.Name)
	}
	if cur.WrittenByNewer(s) {
		kept := ManagedSection{Name: s.Name, Version: in.stampFor(s.Name, cur), Content: cur.Content, Hash: cur.Hash}
		return unreconcilableUnless(in.doc.setStampedSection(kept), in.path, s.Name)
	}
	body := unionBody(s.Content, cur.Content)
	if body == cur.Content {
		kept := ManagedSection{Name: s.Name, Version: s.Version, Content: cur.Content, Hash: restampHash(s, cur)}
		return unreconcilableUnless(in.doc.setStampedSection(kept), in.path, s.Name)
	}
	repaired := ManagedSection{Name: s.Name, Version: s.Version, Content: body}
	repaired.Hash = restampHash(s, ManagedSection{Content: body, Hash: cur.Hash})
	if !in.doc.setStampedSection(repaired) {
		return &UnreconciledSection{Path: in.path, Name: s.Name, Reason: reasonSectionAbsent}
	}
	err := unionConflict(in.path, []byte(in.doc.Render()), sectionUnion{
		reference: s.Content,
		actual:    cur.Content,
		union:     body,
	})
	if err == nil {
		return nil
	}
	return in.keepDiverged(s.Name, cur, err.Error())
}

// restampHash returns the stamp a section keeps when cur is the body being
// written: the stamp it already carries, unless the body is exactly the
// template and that stamp does not certify it, in which case the template's.
// A hash is only ever created for a body golem wrote. This is the same rule as
// provenanceStamper, so the reconciled file and the merge render agree.
func restampHash(ref, cur ManagedSection) string {
	if sameBody(cur.Content, ref.Content) && !cur.Unedited() {
		return ref.Hash
	}
	return cur.Hash
}

// keepDiverged puts back the section's on-disk body with the version it was
// generated at, and reports it as unreconciled for reason. Any content hash it
// carried is kept too: it no longer matches, which is the record that the body
// was edited.
func (in reconcileInput) keepDiverged(name string, cur ManagedSection, reason string) *UnreconciledSection {
	_ = in.doc.setStampedSection(ManagedSection{Name: name, Version: in.stampFor(name, cur), Content: cur.Content, Hash: cur.Hash})
	return &UnreconciledSection{Path: in.path, Name: name, Reason: reason}
}

// stampFor returns the version an unreconciled section must keep: the one it
// carries on disk, falling back to the base document's when the section is not
// on disk at all.
func (in reconcileInput) stampFor(name string, cur ManagedSection) string {
	if v, ok := in.stamps[name]; ok {
		return v
	}
	return cur.Version
}

// reasonSectionAbsent is the reason recorded when a managed section cannot be
// placed in the document at all.
const reasonSectionAbsent = "the section is not present in the document"

// unreconcilableUnless converts a setSection outcome into a reconciliation
// verdict, so every return value is handled at each call site.
func unreconcilableUnless(ok bool, path, name string) *UnreconciledSection {
	if ok {
		return nil
	}
	return &UnreconciledSection{Path: path, Name: name, Reason: reasonSectionAbsent}
}

// NagSuggested prints a compact, non-interactive list of the suggested changes
// to w. It records nothing: it is the non-TTY fallback whose entire purpose is
// to remind the user that changes are pending so they re-appear until adopted.
func NagSuggested(w io.Writer, changes []SuggestedChange) {
	_, _ = fmt.Fprintf(w, "%d suggested workspace update(s) available — run `gol update workspace` to review:\n", len(changes))
	for i := range changes {
		c := changes[i]
		_, _ = fmt.Fprintf(w, "  • %s (%s)%s\n", c.Path, c.State, reasonSuffix(c.Reason))
	}
}

// reasonSuffix renders a parenthetical reason for the nag, or the empty string
// when no reason is set.
func reasonSuffix(reason string) string {
	if reason == "" {
		return ""
	}
	return " — " + reason
}

// acceptAll returns a decision slice of length n with every entry accepted.
func acceptAll(n int) []Decision {
	decisions := make([]Decision, n)
	for i := range decisions {
		decisions[i] = DecisionAccept
	}
	return decisions
}

// changePaths returns the repo-relative paths of the changes in order.
func changePaths(changes []SuggestedChange) []string {
	paths := make([]string, len(changes))
	for i := range changes {
		paths[i] = changes[i].Path
	}
	return paths
}

// resolveOut returns w, or os.Stdout when w is nil.
func resolveOut(w io.Writer) io.Writer {
	if w == nil {
		return os.Stdout
	}
	return w
}
