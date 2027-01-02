package generators

import "sort"

// This file holds the section-granular half of the drift engine (drift.go): how
// one managed `golem:generated` section compares with its reference, and what
// its content-hash stamp proves about it.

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
