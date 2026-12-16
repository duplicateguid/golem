package generators

import (
	"bytes"
	"fmt"
	"path/filepath"
	"reflect"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// This file owns the PRISTINE REFERENCE for managed `golem:generated` sections:
// the template body of each section, computed WITHOUT reading the body on disk.
//
// WHY IT EXISTS. Drift detection asks "does this section match what golem would
// generate?" and answered it, for the three merge-mode artifacts, by diffing the
// on-disk bytes against RenderedFile.Content. For a merge-mode file Content is
// the MERGE RESULT, and a merge — correctly — reads what is on disk:
//
//   - taskfile.yml: renderTaskfileFromSource strips the on-disk markers, merges
//     in only the MISSING tasks, and re-wraps the on-disk bodies verbatim.
//   - sonar-project.properties / .gitignore: upsertManagedBlock keeps the block
//     body verbatim and appends only the missing lines.
//
// So `expected = f(actual)`, and a section present with a wrong body was
// compared against itself. diffSections could only ever return SectionUpToDate,
// the version stamp was the sole byte that could differ, and `update workspace`
// rewrote that stamp — announcing a change it had not made and erasing the only
// evidence the body predated the current template.
//
// Neither half was wrong on its own, which is why it survived review: the merge
// is right for WRITING (write_plan.go: "WriteModeMerge: RenderedFile.Content
// already is the full merge result"), and reusing it for DETECTING is what makes
// the detector vacuous. The fix is therefore not in the renderer. It is a second,
// independent quantity — this file — that the merge result cannot influence.
//
// WHAT THE REFERENCE DOES NOT AUTHORISE. A merge-mode managed block carries a
// documented promise that the user's lines inside the markers survive (see
// managed_block.go, and the sonar-project.properties header). The reference
// makes a divergence VISIBLE; it does not make it golem's to overwrite.
// Reconciliation stays additive by default and a diverged body is reported, not
// replaced — see reconcileSections in suggested_review.go.

// dominantLineEnding reports the line terminator a document uses: CRLF when any
// CRLF pair is present, LF otherwise.
//
// It exists because the reference is rendered from an in-memory template and is
// therefore always LF, while the file it is diffed against may be a CRLF
// checkout. Comparing the two raw would report every managed section of every
// file on such a checkout as diverged — a false positive on every line, which is
// strictly worse than the blindness this package is fixing.
func dominantLineEnding(content []byte) string {
	if bytes.Contains(content, []byte(lineEndingCRLF)) {
		return lineEndingCRLF
	}
	return lineEndingLF
}

// withLineEnding rewrites body to use the given line terminator, normalising any
// mixture first so the result is uniform.
func withLineEnding(body, ending string) string {
	normalized := strings.ReplaceAll(body, lineEndingCRLF, lineEndingLF)
	if ending == lineEndingLF {
		return normalized
	}
	return strings.ReplaceAll(normalized, lineEndingLF, lineEndingCRLF)
}

// adaptReference returns the reference sections with their bodies rewritten to
// the line endings of the document they will be compared against and written
// into, so a CRLF checkout neither reports spurious drift nor acquires mixed
// terminators when a section is reconciled.
func adaptReference(sections []ManagedSection, actual []byte) []ManagedSection {
	if len(sections) == 0 {
		return nil
	}
	ending := dominantLineEnding(actual)
	out := make([]ManagedSection, len(sections))
	for i, s := range sections {
		s.Content = withLineEnding(s.Content, ending)
		out[i] = s
	}
	return out
}

// lineEndingLF and lineEndingCRLF name the two terminators this file reconciles
// between. They are constants because the reference is always rendered LF from
// an in-memory template while the file it is compared against may be a CRLF
// checkout, so both appear repeatedly and a typo in either would silently
// disable the adaptation rather than fail.
const (
	lineEndingLF   = "\n"
	lineEndingCRLF = "\r\n"
)

// referenceForFile resolves the reference sections to diff an artifact against.
//
// A file that declares a Reference is a merge-mode artifact whose Content cannot
// serve as one. A file that declares none is wholly golem-generated (create or
// overwrite-guarded), so its Content IS the template render and parsing it back
// is a genuine reference — that is the pre-existing behaviour, preserved
// verbatim for every artifact outside the three merge-mode ones.
func referenceForFile(ef ExpectedFile, actual []byte) []ManagedSection {
	if len(ef.Reference) > 0 {
		return adaptReference(ef.Reference, actual)
	}
	return coalesceSections(ParseManagedSections(string(ef.Content), MarkerStyleForFilename(ef.Path)))
}

// missingReferenceLines returns the reference lines the on-disk body does not
// already contain, in template order. It is the definition of drift for a
// managed block, and it is deliberately ADDITIVE: a line the template requires
// is missing, or it is not.
//
// The definition follows the shipped semantics of the managed block rather than
// imposing new ones. upsertManagedBlock keeps the body verbatim and appends
// every addLine not already present, so lines the USER added inside the markers
// are a documented feature, not drift. Defining drift as "the reference body
// differs" would report every supported edit and nag forever; defining it as
// "a required line is absent" is a property of the template alone, which is
// exactly the independence from the on-disk body that the old comparison lacked.
func missingReferenceLines(reference, actual string) []string {
	var missing []string
	for _, line := range strings.Split(reference, lineEndingLF) {
		if strings.TrimSpace(line) == "" {
			continue
		}
		if !containsLine(actual, line) {
			missing = append(missing, line)
		}
	}
	return missing
}

// coveredOutside returns a predicate reporting whether a reference line is
// already provided by the user's content OUTSIDE every managed section of the
// file, judged the way that file's merge judges it when deciding not to add a
// line: .gitignore by the entry itself (containsLine), sonar-project.properties
// by the key alone, whatever its value (mergeSonarProperties). Other files have
// no such notion and cover nothing.
func coveredOutside(path string, actual []byte) func(string) bool {
	outside := outsideSectionsText(actual, MarkerStyleForFilename(path))
	switch filepath.Base(path) {
	case gitignoreFile:
		return func(line string) bool { return containsLine(outside, line) }
	case sonarPropertiesFile:
		keys := propertyKeys(outside)
		return func(line string) bool { return keys[propertyKey(line)] }
	default:
		return func(string) bool { return false }
	}
}

// outsideSectionsText returns content with every managed section, markers
// included, removed.
func outsideSectionsText(content []byte, style MarkerStyle) string {
	doc := ParseSectionDocument(string(content), style)
	var b strings.Builder
	for i := range doc.segments {
		if doc.segments[i].section == nil {
			b.WriteString(doc.segments[i].raw)
		}
	}
	return b.String()
}

// propertyKeys returns the key of every entry in a properties document, skipping
// comments and the continuation lines of multi-line values.
func propertyKeys(text string) map[string]bool {
	keys := make(map[string]bool)
	lines := strings.Split(text, lineEndingLF)
	for i := 0; i < len(lines); i++ {
		trimmed := strings.TrimSpace(lines[i])
		if trimmed == "" || strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, "!") {
			continue
		}
		keys[propertyKey(trimmed)] = true
		for isContinuation(strings.TrimRight(lines[i], "\r")) && i+1 < len(lines) {
			i++
		}
	}
	return keys
}

// withoutCoveredLines returns body without the lines covered reports as already
// provided elsewhere, preserving each kept line byte-for-byte.
func withoutCoveredLines(body string, covered func(string) bool) string {
	var b strings.Builder
	for _, line := range splitKeepNewlines(body) {
		if !covered(line) {
			b.WriteString(line)
		}
	}
	return b.String()
}

// unionBody returns the managed body an additive reconciliation would produce:
// the on-disk body with every missing reference line appended, exactly as
// mergeBlockBody does for .gitignore and sonar-project.properties.
func unionBody(reference, actual string) string {
	return mergeBlockBody(actual, missingReferenceLines(reference, actual))
}

// unionConflict reports why an additive reconciliation of path cannot be written,
// or nil when it is safe.
//
// APPENDING IS NOT UNIFORMLY SAFE, and which damage it can repair is a property
// of the FILE FORMAT, not of the damage:
//
//   - .gitignore is an unordered SET of entries. Two entries never conflict, so
//     appending is always safe. A corrupted entry simply sits beside the
//     restored one and both are honoured.
//   - taskfile.yml is YAML. Appending `cmds:` to a body that already carries
//     `cmds: []` produces two mapping keys in one mapping, and `task` then
//     refuses to parse the ENTIRE file — one silently-broken task becomes an
//     unrunnable workspace. Verified against go-task 3.52.0, not assumed.
//     A conflict need not be a duplicate key, either: an appended `- cmd:` line
//     lands in the user's existing `cmds:` list and runs as an EXTRA step, and
//     an appended `deps:` beside the user's own `cmds:` makes the task run both.
//     Both parse cleanly, so the task body is also compared structurally — see
//     taskUnionConflict.
//   - sonar-project.properties is last-wins key/value. Appending
//     `sonar.sources=<template>` beside a user's `sonar.sources=<theirs>` leaves
//     their line in the file but silently changes the effective value, which is
//     overwriting in all but the letter. It is refused for that reason alone —
//     golem does not need to take a position on how a scanner resolves a
//     duplicate key in order to decline to create one.
//
// The rule is therefore one rule: an additive reconciliation is safe exactly
// when it creates no CONFLICTING DEFINITION. It splits by damage shape rather
// than by file — a body that merely LOST lines is repaired on all three, and a
// body whose lines were CHANGED is reported on the two formats where a
// definition means something.
func unionConflict(path string, repaired []byte, section sectionUnion) error {
	switch filepath.Base(path) {
	case taskfileFile:
		if err := yamlUnionConflict(repaired); err != nil {
			return err
		}
		return taskUnionConflict(section)
	case sonarPropertiesFile:
		return propertiesUnionConflict(repaired)
	default:
		return nil
	}
}

// yamlUnionConflict reports a duplicate mapping key in a YAML document.
//
// It decodes into a plain map rather than through parseTaskfileYAMLBytes: node
// decoding builds a raw tree and accepts a duplicated key silently, so a check
// written against it PASSES on the exact damage this guard exists to catch. A
// validity check that cannot fail is the defect this package is fixing.
func yamlUnionConflict(repaired []byte) error {
	var doc map[string]interface{}
	return yaml.Unmarshal(repaired, &doc)
}

// sectionUnion carries the three bodies of one managed section an additive
// reconciliation reasons over: the template's, the one on disk, and the union
// that appending the missing template lines would write.
type sectionUnion struct {
	reference string
	actual    string
	union     string
}

// taskBehaviorKeys are the Taskfile task keys that decide what a task RUNS. A
// task carrying more than one of them runs all of them, so restoring one beside
// a user's own definition of another doubles the work rather than repairing it.
var taskBehaviorKeys = []string{"cmds", "deps"}

// taskUnionConflict reports why the union body of a managed task would change
// what the user's task does, or nil when the union only restores what was lost.
//
// Line-level appending is blind to YAML structure, so a valid document is not
// enough. The union is safe exactly when:
//
//   - every key already on disk either keeps its value or becomes exactly the
//     template's — appending may put back a lost step, but must not extend a
//     list or mapping the user defined (a changed `- cmd:` step reappears as an
//     EXTRA step at the end of the user's `cmds:`);
//   - every key the union introduces equals the template's value for it; and
//   - a restored behaviour key (cmds, deps) is added only while the task's
//     existing behaviour keys still match the template, so a task the user
//     rewrote to run its own `cmds:` does not also gain the template's `deps:`.
func taskUnionConflict(s sectionUnion) error {
	ref, err := decodeTaskBody(s.reference)
	if err != nil {
		return fmt.Errorf("template task body is not a YAML mapping: %w", err)
	}
	act, err := decodeTaskBody(s.actual)
	if err != nil {
		return fmt.Errorf("on-disk task body is not a YAML mapping: %w", err)
	}
	uni, err := decodeTaskBody(s.union)
	if err != nil {
		return fmt.Errorf("reconciled task body is not a YAML mapping: %w", err)
	}
	if err := changedExistingKey(ref, act, uni); err != nil {
		return err
	}
	introduced, err := introducedKeys(ref, act, uni)
	if err != nil {
		return err
	}
	return customizedBehavior(ref, act, introduced)
}

// decodeTaskBody decodes a managed task body — the indented mapping between a
// task's markers — into its key/value form. A body holding only comments
// decodes to an empty mapping. The result is normalised so that comparing two
// bodies ignores differences Task itself ignores; see normalizeDeps.
func decodeTaskBody(body string) (map[string]interface{}, error) {
	out := map[string]interface{}{}
	if err := yaml.Unmarshal([]byte(body), &out); err != nil {
		return nil, err
	}
	normalizeDeps(out)
	return out, nil
}

// normalizeDeps sorts a task's `deps:` list into a canonical order. Task runs
// deps in parallel, so their order carries no meaning. Without this, a lost dep
// that was not the last entry would be appended at the end, the repaired list
// would match neither the on-disk nor the template order, and a plain repair
// would be reported as a conflict.
func normalizeDeps(task map[string]interface{}) {
	deps, ok := task["deps"].([]interface{})
	if !ok {
		return
	}
	sorted := make([]interface{}, len(deps))
	copy(sorted, deps)
	sort.SliceStable(sorted, func(i, j int) bool {
		return fmt.Sprint(sorted[i]) < fmt.Sprint(sorted[j])
	})
	task["deps"] = sorted
}

// changedExistingKey reports the first key on disk whose value the union alters
// into something other than the template's. A key the union brings back to the
// template value exactly (a list that merely lost items) is a repair, not a
// change.
func changedExistingKey(ref, act, uni map[string]interface{}) error {
	for _, k := range sortedKeys(act) {
		if !reflect.DeepEqual(uni[k], act[k]) && !reflect.DeepEqual(uni[k], ref[k]) {
			return fmt.Errorf("restoring the template lines would change the task's existing %q definition", k)
		}
	}
	return nil
}

// introducedKeys returns the keys the union adds to the on-disk body, failing on
// the first one whose value differs from the template's.
func introducedKeys(ref, act, uni map[string]interface{}) ([]string, error) {
	var added []string
	for _, k := range sortedKeys(uni) {
		if _, ok := act[k]; ok {
			continue
		}
		if !reflect.DeepEqual(uni[k], ref[k]) {
			return nil, fmt.Errorf("restoring the template lines would define %q differently from the template", k)
		}
		added = append(added, k)
	}
	return added, nil
}

// customizedBehavior reports a restored behaviour key landing beside a
// behaviour key the user defined differently from the template.
func customizedBehavior(ref, act map[string]interface{}, introduced []string) error {
	restored := firstBehaviorKey(introduced)
	if restored == "" {
		return nil
	}
	for _, k := range taskBehaviorKeys {
		v, ok := act[k]
		if ok && !reflect.DeepEqual(v, ref[k]) {
			return fmt.Errorf("the task defines its own %q; restoring the template's %q would run both", k, restored)
		}
	}
	return nil
}

// firstBehaviorKey returns the first of keys that is a task behaviour key, or "".
func firstBehaviorKey(keys []string) string {
	for _, k := range keys {
		for _, b := range taskBehaviorKeys {
			if k == b {
				return k
			}
		}
	}
	return ""
}

// sortedKeys returns the keys of m in lexical order, so the first conflict
// reported is deterministic.
func sortedKeys(m map[string]interface{}) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// propertiesUnionConflict reports a key defined more than once in a properties
// document, where a later definition silently supersedes an earlier one.
func propertiesUnionConflict(repaired []byte) error {
	seen := make(map[string]bool)
	for _, line := range strings.Split(string(repaired), lineEndingLF) {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, "!") {
			continue
		}
		key := propertyKey(trimmed)
		if seen[key] {
			return fmt.Errorf("property %q would be defined twice", key)
		}
		seen[key] = true
	}
	return nil
}

// validateMergeReference enforces that a WriteModeMerge file whose rendered
// Content carries `golem:generated` sections also declares the pristine
// Reference drift detection needs.
//
// It is the guard that stops this defect class recurring rather than only fixing
// today's three instances. Without it a new merge-mode generator can wrap its
// output in markers, satisfy every existing test, and ship a section that can
// never be found to have drifted — which is exactly how taskfile.yml,
// sonar-project.properties and .gitignore each acquired decorative markers.
// RenderPlan calls it so the plan fails loudly instead.
func validateMergeReference(generator string, files []RenderedFile) error {
	for i := range files {
		f := files[i]
		if f.Mode != WriteModeMerge || len(f.Reference) > 0 {
			continue
		}
		if len(ParseManagedSections(string(f.Content), MarkerStyleForFilename(f.Path))) == 0 {
			continue
		}
		return errMissingReference(generator, f.Path)
	}
	return nil
}

// errMissingReference builds the RenderPlan error for a merge-mode generator
// that emits managed sections without the pristine reference to diff them
// against.
func errMissingReference(generator, path string) error {
	return fmt.Errorf(
		"rendering %s: %s emits golem:generated section(s) in WriteModeMerge but declares no "+
			"RenderedFile.Reference; a merge result is computed from the file on disk, so diffing it "+
			"against disk compares each section with itself and can never detect a changed body",
		generator, path)
}
