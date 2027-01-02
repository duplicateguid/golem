package generators

import (
	"strings"
)

// This file holds the reconciliation half of the suggested review
// (suggested_review.go): the bytes that accepting a modified file writes, and
// the managed sections it cannot reconcile.

// reconcileAcceptedContent computes the bytes to write when accepting a modified
// file, and names every managed section it could not reconcile.
//
// TWO REGIMES, decided by whether the artifact declares a pristine Reference:
//
//   - NO REFERENCE — a wholly golem-generated file (create or overwrite-guarded:
//     workflows, docs). Its Content IS the template render and it carries no
//     promise that edits inside the markers survive; `golem:keep` is its escape
//     hatch. Each expected section is replaced verbatim, exactly as before.
//   - REFERENCE — a merge-mode file (taskfile.yml,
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
