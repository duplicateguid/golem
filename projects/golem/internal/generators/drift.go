package generators

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
)

// This file implements the workspace drift-detection engine (F5): the
// pure, side-effect-free core that answers "which generated artifacts on disk
// have drifted from what `gol generate` would produce at the current CLI
// version?". It is the seam consumed by the preflight drift report, the
// `gol update workspace` command, mandatory apply and the diff
// TUI.
//
// The engine builds on two already-merged read-only surfaces and re-implements
// neither:
//
//   - ExpectedOutput / ExpectedOutputByPath give the byte-exact
//     "what SHOULD be on disk" content per managed path, plus whole-file
//     ownership and the file's write mode. Owned (`golem:keep`) files are
//     skipped, never overwritten; so are WriteModeCreate scaffold seeds the
//     user has written into (seed_contract.go).
//   - ParseManagedSections parses `golem:generated` section markers so
//     drift can be reported at section granularity where a file carries them.
//
// Contract for downstream consumers:
//
//   - DetectDrift performs ZERO filesystem writes and issues no prompts. It only
//     reads the working tree and the in-memory expected output, then reports.
//     Mutation (apply) and interactive rendering live elsewhere.
//   - Every artifact in ExpectedOutput is classified into exactly one
//     DriftState (exhaustive enum). Owned files are reported as DriftOwned and
//     user-authored scaffold seeds as DriftSeeded; neither is treated as drift.
//   - When a file carries managed `golem:generated` sections (in either the
//     expected output or on disk), per-section drift is reported in
//     FileDrift.Sections. Templates do not yet emit section markers for most
//     files; such files have no parsed sections and fall back to
//     whole-file diffing, with FileDrift.Sections left nil. Both paths are
//     handled generically.
//   - Results are ordered by Path (inherited from ExpectedOutput) for
//     deterministic reports.

// DriftState classifies how a single managed artifact on disk compares to its
// expected output. It is a typed enum; every switch over a DriftState must
// handle all five cases.
//
// The `default:` arms on those switches do NOT provide that guarantee — they
// silently swallow a newly added state. Adding a constant here means visiting
// each switch by hand: String and Drifted below, applyAccepted
// (suggested_review.go) and applyMandatoryFile (apply_mandatory.go).
type DriftState int

const (
	// DriftUpToDate means the on-disk bytes are byte-identical to the expected
	// output — no action needed.
	DriftUpToDate DriftState = iota
	// DriftMissing means the artifact is expected but absent from disk — it
	// should be created.
	DriftMissing
	// DriftModified means the artifact exists on disk but its bytes differ from
	// the expected output — it has drifted.
	DriftModified
	// DriftOwned means the artifact is user-owned (`golem:keep`) and was
	// skipped: golem never overwrites it, so it can never be reported as drift.
	DriftOwned
	// DriftSeeded means the artifact is a WriteModeCreate scaffold seed that the
	// user has written into. Golem seeds such a file once and never touches it
	// again (write_plan.go), so its divergence from the template is the intended
	// end state, not drift.
	//
	// It is DISTINCT from DriftOwned: ownership is claimed explicitly with a
	// `golem:keep` marker, which a scaffold seed neither carries nor should
	// carry — marking one would freeze it against the very seeding it exists
	// for. DriftSeeded is the second, previously unrepresentable ownership
	// model.
	DriftSeeded
)

// String returns a short, stable identifier for the drift state.
func (s DriftState) String() string {
	switch s {
	case DriftUpToDate:
		return "up-to-date"
	case DriftMissing:
		return "missing"
	case DriftModified:
		return "modified"
	case DriftOwned:
		return "owned-skipped"
	case DriftSeeded:
		return "seeded-preserved"
	default:
		return "unknown"
	}
}

// SectionDriftKind classifies how a single managed `golem:generated` section
// compares between the expected output and disk. It is a typed enum; every
// switch over a SectionDriftKind must handle all four cases.
type SectionDriftKind int

const (
	// SectionUpToDate means the section exists in both and its content matches.
	SectionUpToDate SectionDriftKind = iota
	// SectionAdded means the section is present in the expected output but
	// missing on disk — it should be inserted.
	SectionAdded
	// SectionRemoved means the section is present on disk but absent from the
	// expected output — it is no longer managed and should be removed.
	SectionRemoved
	// SectionModified means the section exists in both but its content differs.
	SectionModified
)

// String returns a short, stable identifier for the section drift kind.
func (k SectionDriftKind) String() string {
	switch k {
	case SectionUpToDate:
		return "up-to-date"
	case SectionAdded:
		return "added"
	case SectionRemoved:
		return "removed"
	case SectionModified:
		return "modified"
	default:
		return "unknown"
	}
}

// SectionDrift is the drift verdict for one managed section, keyed by the
// section Name from its `golem:generated` marker. Expected holds the section
// body from the expected output (empty when SectionRemoved); Actual holds the
// on-disk body (empty when SectionAdded). Consumers render or apply per section.
type SectionDrift struct {
	// Name is the section identifier from its begin marker.
	Name string
	// Kind is the per-section classification.
	Kind SectionDriftKind
	// Expected is the expected section body (marker lines excluded).
	Expected string
	// Actual is the on-disk section body (marker lines excluded).
	Actual string
}

// Drifted reports whether the section requires action (anything but up-to-date).
func (s SectionDrift) Drifted() bool {
	return s.Kind != SectionUpToDate
}

// FileDrift is the drift verdict for one managed artifact. State is the
// whole-file classification; Expected and Actual carry the compared bytes so a
// consumer can render a diff or apply the update without re-reading. Sections is
// populated only when the file carries managed `golem:generated` sections,
// giving section-granular drift alongside the whole-file verdict.
type FileDrift struct {
	// Path is the repo-relative path of the artifact.
	Path string
	// State is the whole-file drift classification.
	State DriftState
	// Expected is the byte-exact expected content. It is populated for every
	// state (including DriftOwned) so consumers always have the reference bytes.
	Expected []byte
	// Actual is the on-disk content, or nil when the file is missing or was
	// skipped as owned without being read.
	Actual []byte
	// Sections holds per-section drift when the file carries managed sections;
	// it is nil for whole-file artifacts (the common case today).
	Sections []SectionDrift
	// Reference holds the pristine managed sections the on-disk file was
	// compared against, with their bodies adapted to the file's line endings.
	// Consumers reconcile from these rather than re-deriving them, so detection
	// and repair can never disagree about what the template requires.
	Reference []ManagedSection
}

// Drifted reports whether the file requires action: it is missing or modified.
// Up-to-date and owned-skipped files are not drift.
func (f FileDrift) Drifted() bool {
	switch f.State {
	case DriftMissing, DriftModified:
		return true
	case DriftUpToDate, DriftOwned, DriftSeeded:
		return false
	default:
		return false
	}
}

// DriftReport is the structured result of a drift scan: one FileDrift per
// managed artifact, ordered by Path. It is the value handed to the preflight
// report, `update workspace`, mandatory apply and the diff
// TUI.
type DriftReport struct {
	// Files holds the per-artifact drift verdicts, ordered by Path.
	Files []FileDrift
}

// HasDrift reports whether any file in the report requires action.
func (r *DriftReport) HasDrift() bool {
	for i := range r.Files {
		if r.Files[i].Drifted() {
			return true
		}
	}
	return false
}

// Drifted returns only the files that require action (missing or modified),
// preserving the report's Path ordering.
func (r *DriftReport) Drifted() []FileDrift {
	out := make([]FileDrift, 0, len(r.Files))
	for i := range r.Files {
		if r.Files[i].Drifted() {
			out = append(out, r.Files[i])
		}
	}
	return out
}

// DetectDrift computes the drift report for the repository rooted at root,
// comparing the on-disk working tree against the expected output stamped for the
// given CLI version (e.g. "1.0.0"). It performs zero filesystem writes.
//
// It is the primary entrypoint for F5 drift consumers: render the reference
// output in memory, diff each managed artifact against disk, and return a
// classified DriftReport. Owned (`golem:keep`) files are surfaced as
// DriftOwned and never counted as drift.
func DetectDrift(root, version string) (*DriftReport, error) {
	ctx := NewWizardContext(root)
	ctx.MajorVersion = ParseMajorVersion(version)
	ctx.CLIVersion = version
	return DetectDriftForContext(ctx)
}

// DetectDriftForContext is the lower-level entrypoint used when the caller has
// already built and tuned a WizardContext (e.g. to inject a detected structure
// or a specific MajorVersion). It diffs the expected output against the working
// tree at ctx.Root and returns the classified report. Like DetectDrift, it
// performs zero filesystem writes.
func DetectDriftForContext(ctx *WizardContext) (*DriftReport, error) {
	files, err := ExpectedOutputForContext(ctx)
	if err != nil {
		return nil, err
	}
	report := &DriftReport{Files: make([]FileDrift, 0, len(files))}
	for _, ef := range files {
		fd, classifyErr := classifyFile(ctx.Root, ef)
		if classifyErr != nil {
			return nil, classifyErr
		}
		report.Files = append(report.Files, fd)
	}
	return report, nil
}

// classifyFile compares one expected artifact against its on-disk counterpart
// and returns the drift verdict. It reads the on-disk file but never writes. An
// unexpected read error (anything other than "not found") is returned to the
// caller; a missing file is classified as DriftMissing.
//
// The whole-file verdict is the OR of two independent questions: do the bytes
// differ, and has any managed section drifted? Both are needed. Once only
// the byte comparison could ever fire on a merge-mode artifact, because its
// expected content was computed from the file on disk — so a gutted managed body
// left the bytes equal to their own expectation and the file read as up to date.
func classifyFile(root string, ef ExpectedFile) (FileDrift, error) {
	fd := FileDrift{Path: ef.Path, Expected: ef.Content}
	if ef.Owned {
		fd.State = DriftOwned
		return fd, nil
	}
	actual, err := os.ReadFile(filepath.Join(root, ef.Path))
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			fd.State = DriftMissing
			return fd, nil
		}
		return FileDrift{}, err
	}
	fd.Actual = actual
	fd.Reference = claimedReference(ef, referenceForFile(ef, actual), actual)
	fd.Sections = diffSections(ef.Path, fd.Reference, actual, beginMarkerHashes(ef.Content, MarkerStyleForFilename(ef.Path)))
	fd.State = classifyContent(ef, actual, fd.Sections)
	return fd, nil
}

// claimedReference drops the reference sections golem does not claim in this
// file: those absent both from disk and from the merge result.
//
// A merge-mode renderer decides for itself whether a unit is covered. The
// .gitignore and sonar merges treat a required entry or key written anywhere in
// the file as present, and the taskfile merge leaves a task the user defined
// without markers as theirs (claimedTaskSet). In each case the merge result
// carries no managed section, because there is nothing for golem to insert.
// Reporting the section as missing anyway contradicts the renderer: it is drift
// no write can resolve, so `update workspace` names it "unreconciled" and the
// nag never clears.
//
// A section the merge DOES emit but the disk lacks is kept — that is genuine
// drift, and accepting it inserts the section. So is any section on disk.
//
// Every kept section is also narrowed to the lines the user does not already
// provide OUTSIDE the managed sections (coveredOutside). When some entries sit
// outside a block and one is missing, the merge emits a block holding only the
// missing one; the reference must say the same, or reconciliation copies the
// user's entries into the block — duplicating .gitignore lines, and on sonar
// defining a key twice, which is refused and never converges.
func claimedReference(ef ExpectedFile, reference []ManagedSection, actual []byte) []ManagedSection {
	if len(ef.Reference) == 0 {
		return reference
	}
	style := MarkerStyleForFilename(ef.Path)
	onDisk := sectionContentByName(ParseManagedSections(string(actual), style))
	merged := sectionContentByName(ParseManagedSections(string(ef.Content), style))
	covered := coveredOutside(ef.Path, actual)
	kept := make([]ManagedSection, 0, len(reference))
	for _, s := range reference {
		_, disk := onDisk[s.Name]
		_, merge := merged[s.Name]
		if disk || merge {
			s.Content = withoutCoveredLines(s.Content, covered)
			kept = append(kept, s)
		}
	}
	return kept
}

// classifyContent resolves the whole-file verdict for an existing, unowned
// artifact.
//
// Two independent questions decide drift, and both are needed. The BYTES may
// differ, or a managed SECTION may have drifted. Once only the byte
// comparison could ever fire on a merge-mode artifact, because its expected
// content is computed from the file on disk — so a gutted managed body left the
// file byte-equal to its own expectation and read as up to date.
//
// The scaffold-seed check keeps its precedence over DriftModified deliberately:
// a create-mode artifact the user has written into is theirs, and that
// holds however its content differs. A seed carries no Reference, so its
// sections are still derived from Content and cannot manufacture drift for it.
func classifyContent(ef ExpectedFile, actual []byte, sections []SectionDrift) DriftState {
	if bytes.Equal(actual, ef.Content) && !anySectionDrifted(sections) {
		return DriftUpToDate
	}
	if seedAuthored(ef.Mode, actual) {
		return DriftSeeded
	}
	return DriftModified
}

// anySectionDrifted reports whether any managed section requires action.
func anySectionDrifted(sections []SectionDrift) bool {
	for i := range sections {
		if sections[i].Drifted() {
			return true
		}
	}
	return false
}

// diffSections computes per-section drift between the pristine reference and the
// on-disk content of a file, choosing the marker style from the file name. It
// returns nil when neither side carries any managed `golem:generated` section,
// so a marker-less file falls back to whole-file diffing.
//
// rendered holds the content-hash stamps the merge render gives each section
// (beginMarkerHashes of the expected content). An on-disk section without a
// stamp is judged by the render's stamp when that stamp certifies its body; see
// withRenderedStamp.
func diffSections(path string, reference []ManagedSection, actual []byte, rendered map[string]string) []SectionDrift {
	style := MarkerStyleForFilename(path)
	exp := make(map[string]string, len(reference))
	refs := make(map[string]ManagedSection, len(reference))
	for _, s := range reference {
		exp[s.Name] = s.Content
		refs[s.Name] = s
	}
	parsed := ParseManagedSections(string(actual), style)
	act := sectionContentByName(parsed)
	if len(exp) == 0 && len(act) == 0 {
		return nil
	}
	provenance := sectionProvenance(parsed, refs, rendered)
	names := unionSortedNames(exp, act)
	drifts := make([]SectionDrift, 0, len(names))
	for _, name := range names {
		drifts = append(drifts, withProvenance(classifySection(name, exp, act), provenance[name]))
	}
	return drifts
}

// withProvenance adjusts a section verdict for what its content-hash stamp
// proves. A body an older golem wrote, unedited since, is stale even
// when no reference line is missing (the template dropped a line), and update
// replaces it. A body a newer golem wrote, unedited since, is that newer
// template's and is not drift for this one.
func withProvenance(sd SectionDrift, p stampProvenance) SectionDrift {
	switch p {
	case provenanceOlder:
		if sd.Kind == SectionUpToDate && !sameBody(sd.Expected, sd.Actual) {
			sd.Kind = SectionModified
		}
	case provenanceNewer:
		if sd.Kind == SectionModified {
			sd.Kind = SectionUpToDate
		}
	case provenanceUnknown:
		// No usable stamp: the content comparison stands.
	}
	return sd
}

// stampProvenance is what a section's content-hash stamp proves about its body
// relative to the reference template.
type stampProvenance int

const (
	// provenanceUnknown: no stamp, an edited body, or no version order.
	provenanceUnknown stampProvenance = iota
	// provenanceOlder: an older golem wrote the body, unedited since.
	provenanceOlder
	// provenanceNewer: a newer golem wrote the body, unedited since.
	provenanceNewer
)

// sectionProvenance classifies each on-disk section's stamp, or the stamp the
// merge render gives it (rendered), against its reference. A name that repeats
// in the file stays unknown: the duplicate is damage, and its blocks are
// coalesced for repair rather than trusted.
func sectionProvenance(sections []ManagedSection, refs map[string]ManagedSection, rendered map[string]string) map[string]stampProvenance {
	count := make(map[string]int, len(sections))
	for _, s := range sections {
		count[s.Name]++
	}
	out := make(map[string]stampProvenance, len(sections))
	for _, s := range sections {
		ref, ok := refs[s.Name]
		s = withRenderedStamp(s, rendered[s.Name])
		switch {
		case !ok || count[s.Name] != 1:
		case s.Upgradable(ref):
			out[s.Name] = provenanceOlder
		case s.WrittenByNewer(ref):
			out[s.Name] = provenanceNewer
		}
	}
	return out
}

// classifySection classifies one section by name against the reference and
// on-disk section maps.
//
// A present section is SectionModified when the on-disk body is MISSING a line
// the reference requires — not merely when the two bodies differ. That is the
// managed block's own semantics (upsertManagedBlock appends what is absent and
// keeps everything else verbatim), so a line the user added inside the markers
// stays a supported edit rather than becoming permanent drift. See
// missingReferenceLines.
func classifySection(name string, exp, act map[string]string) SectionDrift {
	e, hasE := exp[name]
	a, hasA := act[name]
	sd := SectionDrift{Name: name, Expected: e, Actual: a}
	switch {
	case hasE && !hasA:
		sd.Kind = SectionAdded
	case !hasE && hasA:
		sd.Kind = SectionRemoved
	case len(missingReferenceLines(e, a)) > 0:
		sd.Kind = SectionModified
	default:
		sd.Kind = SectionUpToDate
	}
	return sd
}

// sectionContentByName keys managed sections by Name, coalescing a name that
// repeats within a file so the caller sees the UNION of the blocks rather than
// one arbitrary half of it. A well-formed file never repeats a name (RenderPlan
// rejects generators that do); the coalescing exists so a file poisoned by the
// older delta-append still diffs against the whole managed region and is
// repaired rather than truncated.
func sectionContentByName(sections []ManagedSection) map[string]string {
	coalesced := coalesceSections(sections)
	byName := make(map[string]string, len(coalesced))
	for _, s := range coalesced {
		byName[s.Name] = s.Content
	}
	return byName
}

// unionSortedNames returns the sorted union of the keys of two section maps, so
// section drift is reported deterministically.
func unionSortedNames(a, b map[string]string) []string {
	set := make(map[string]struct{}, len(a)+len(b))
	for name := range a {
		set[name] = struct{}{}
	}
	for name := range b {
		set[name] = struct{}{}
	}
	names := make([]string, 0, len(set))
	for name := range set {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}
