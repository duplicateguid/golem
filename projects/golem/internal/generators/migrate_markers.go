package generators

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// This file implements the one-time `golem:generated` marker migration (F5,
// the pre-step that makes an EXISTING repo — one carrying only file-level
// `golem:keep` markers, with no section markers — section-drift-detectable
// without a "big bang" rewrite (see the "Convention-Based Workspace
// Generation" ADR).
//
// Templates emit `golem:generated` section markers for NEW generations;
// this covers repos generated before that. On the first `gol update
// workspace` against such a repo, MigrateMarkers best-effort INSERTs the section
// markers by matching known template sections, so subsequent drift detection can
// reason at section granularity.
//
// The matching strategy is deliberately conservative and reuses the shared
// section-marker model rather than re-deriving marker placement per file type:
//
//   - The reference render (RenderPlan) already produces each managed file with
//     its `golem:generated` markers in canonical position. Parsing it yields,
//     for every expected section, the exact begin/end marker lines (indentation
//     and line ending included) and the verbatim body they wrap.
//   - For each expected section, if that verbatim body appears — at a line
//     boundary — in the unmarked on-disk file, the body is wrapped in place with
//     those exact marker lines. A fully matching file therefore becomes
//     byte-identical to the reference render (so drift reports it up-to-date).
//   - A section whose body cannot be located (the user edited it, or an older
//     template produced different bytes) is left alone: the file stays
//     whole-file / conservative and its drift is surfaced normally.
//   - For a merge-mode file the reference render wraps only the sections golem
//     claims (claimedTaskSet for taskfile.yml), so a task the user customised is
//     never wrapped here either. It is recorded as Kept so the command can tell
//     the user golem will not update it.
//
// Invariants:
//
//   - Idempotent. A file that already carries any `golem:generated` marker is
//     skipped, so a re-run never duplicates markers.
//   - Never clobbers user content. `golem:keep` files are skipped entirely, and
//     only exact, line-aligned body spans are wrapped — content between and
//     around them is untouched.
//   - Write-only where it matched. Files with no matched section are not
//     rewritten, so the working tree is left byte-for-byte unchanged.

// MigratedFile records the `golem:generated` section markers inserted into one
// pre-marker artifact during migration.
type MigratedFile struct {
	// Path is the repo-relative path of the migrated artifact.
	Path string
	// Sections holds the names of the sections wrapped with markers, in the
	// reference render's section order.
	Sections []string
}

// KeptFile records the managed units a pre-marker artifact already defines but
// that the migration left unmarked, because their body differs from the current
// template. They stay the user's: golem neither marks nor updates them.
type KeptFile struct {
	// Path is the repo-relative path of the artifact.
	Path string
	// Units holds the names of the units left unmarked, in render order.
	Units []string
}

// MigrationResult reports every file the marker migration touched, in
// render-plan (Path) order. It is the value the update flow uses to summarise
// the one-time migration.
type MigrationResult struct {
	// Migrated holds one entry per rewritten artifact, in Path order.
	Migrated []MigratedFile
	// Kept holds one entry per pre-marker artifact that defines units left
	// unmarked, in Path order — whether or not anything else in the file was
	// wrapped. A file whose every unit was customised is exactly the one whose
	// owner most needs to hear that golem will not update it. Because such a
	// file stays marker-free, it is re-examined and re-reported on every run.
	Kept []KeptFile
}

// Changed reports whether the migration wrote any markers.
func (r *MigrationResult) Changed() bool {
	return len(r.Migrated) > 0
}

// SectionCount returns the total number of section markers inserted across all
// migrated files.
func (r *MigrationResult) SectionCount() int {
	n := 0
	for i := range r.Migrated {
		n += len(r.Migrated[i].Sections)
	}
	return n
}

// MigrateMarkers performs the one-time `golem:generated` marker migration for
// the repository rooted at root against the reference render stamped for the
// given CLI version (e.g. "1.0.0"). It writes only files whose known template
// sections it could confidently match, and returns a record of what it wrapped.
//
// It issues no prompts and MUST NOT run in CI: it is a mutation and the update
// flow gates it on a non-CI run. Owned (`golem:keep`) and missing files are
// left untouched, and the migration is idempotent.
func MigrateMarkers(root, version string) (*MigrationResult, error) {
	ctx := NewWizardContext(root)
	ctx.MajorVersion = ParseMajorVersion(version)
	ctx.CLIVersion = version
	return MigrateMarkersForContext(ctx)
}

// MigrateMarkersForContext is the lower-level entrypoint used when the caller
// has already built and tuned a WizardContext (e.g. to inject a detected
// structure or a specific MajorVersion). It renders the plan once and migrates
// each artifact against the working tree at ctx.Root.
func MigrateMarkersForContext(ctx *WizardContext) (*MigrationResult, error) {
	plan, err := RenderPlan(ctx)
	if err != nil {
		return nil, err
	}
	res := &MigrationResult{}
	for i := range plan {
		if err := migrateFileMarkers(ctx.Root, plan[i], res); err != nil {
			return nil, err
		}
	}
	return res, nil
}

// migrateFileMarkers migrates a single artifact: it wraps the on-disk bodies of
// the reference render's managed sections with markers, when they can be matched
// verbatim. It writes the file only when at least one section was wrapped,
// leaving owned, missing, already-marked and unmatched files untouched.
func migrateFileMarkers(root string, rf RenderedFile, res *MigrationResult) error {
	if rf.Owned {
		return nil // golem:keep files are user-owned; never modify them.
	}
	style := MarkerStyleForFilename(rf.Path)
	sections := expectedMarkerSections(rf.Content, style)
	if len(sections) == 0 && len(rf.Units) == 0 {
		return nil // Whole-file artifact (e.g. CI workflow): nothing to migrate.
	}
	actual, ok, err := readMigratableFile(filepath.Join(root, rf.Path), style)
	if err != nil || !ok {
		return err
	}
	if kept := keptUnits(rf, sections); len(kept) > 0 {
		res.Kept = append(res.Kept, KeptFile{Path: rf.Path, Units: kept})
	}
	migrated, names := insertMissingMarkers(actual, sections)
	if len(names) == 0 {
		return nil // No section matched: leave the file conservative/whole-file.
	}
	if err := writePlanFile(filepath.Join(root, rf.Path), []byte(migrated)); err != nil {
		return err
	}
	res.Migrated = append(res.Migrated, MigratedFile{Path: rf.Path, Sections: names})
	return nil
}

// keptUnits returns the units of rf that the render left unmarked, in render
// order: managed units the file defines that golem does not claim — for
// taskfile.yml, a task the user customised (claimedTaskSet, appendUnclaimedUnits).
// A unit the user owns elsewhere (an ejected task) is not reported; it is
// already theirs by an explicit act.
func keptUnits(rf RenderedFile, rendered []expectedMarkerSection) []string {
	claimed := make(map[string]bool, len(rendered))
	for i := range rendered {
		claimed[rendered[i].name] = true
	}
	var kept []string
	for _, u := range rf.Units {
		if !u.Owned && !claimed[u.Name] {
			kept = append(kept, u.Name)
		}
	}
	return kept
}

// readMigratableFile reads the file at path and reports whether it is a
// candidate for migration. A missing file (drift will create it fully marked)
// and an already-marked file (idempotent no-op) both yield ok=false with no
// error, so the caller skips them.
func readMigratableFile(path string, style MarkerStyle) (content string, ok bool, err error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return "", false, nil
		}
		return "", false, err
	}
	if hasSectionMarker(string(data), style) {
		return "", false, nil
	}
	return string(data), true, nil
}

// expectedMarkerSection is one managed section parsed from the reference render:
// the exact begin/end marker lines that delimit it (indentation and line ending
// included) and the verbatim body they wrap.
type expectedMarkerSection struct {
	name     string
	beginRaw string
	endRaw   string
	body     string
}

// expectedMarkerSections parses the reference-render content and returns its
// managed sections in document order, capturing the exact marker lines so a
// matched body can be re-wrapped byte-identically to the render.
func expectedMarkerSections(content []byte, style MarkerStyle) []expectedMarkerSection {
	doc := ParseSectionDocument(string(content), style)
	var sections []expectedMarkerSection
	for i := range doc.segments {
		seg := doc.segments[i].section
		if seg == nil {
			continue
		}
		sections = append(sections, expectedMarkerSection{
			name:     seg.section.Name,
			beginRaw: seg.beginRaw,
			endRaw:   seg.endRaw,
			body:     seg.section.Content,
		})
	}
	return sections
}

// insertMissingMarkers wraps, in place, the on-disk body of every expected
// section it can locate line-aligned in content, returning the rewritten content
// and the names of the wrapped sections in order. A section whose body is not
// found is skipped, leaving that region untouched.
func insertMissingMarkers(content string, sections []expectedMarkerSection) (string, []string) {
	var migrated []string
	for i := range sections {
		wrapped, ok := wrapSectionBody(content, sections[i])
		if !ok {
			continue
		}
		content = wrapped
		migrated = append(migrated, sections[i].name)
	}
	return content, migrated
}

// wrapSectionBody splices the section's begin/end marker lines around the first
// line-aligned occurrence of its body in content, reporting whether a match was
// found. An empty body never matches.
func wrapSectionBody(content string, sec expectedMarkerSection) (string, bool) {
	if sec.body == "" {
		return content, false
	}
	idx := lineAlignedIndex(content, sec.body)
	if idx < 0 {
		return content, false
	}
	return content[:idx] + sec.beginRaw + sec.body + sec.endRaw + content[idx+len(sec.body):], true
}

// lineAlignedIndex returns the index of the first occurrence of body in content
// that begins at a line boundary (start of content or immediately after a
// newline), or -1 if there is none. Requiring line alignment avoids wrapping a
// coincidental mid-line substring.
func lineAlignedIndex(content, body string) int {
	offset := 0
	for {
		rel := strings.Index(content[offset:], body)
		if rel < 0 {
			return -1
		}
		idx := offset + rel
		if idx == 0 || content[idx-1] == '\n' {
			return idx
		}
		offset = idx + 1
	}
}

// hasSectionMarker reports whether content carries any `golem:generated` begin
// or end marker for the given style — the signal that a file has already been
// migrated (or was generated with markers), used to keep migration idempotent.
func hasSectionMarker(content string, style MarkerStyle) bool {
	for _, ln := range splitKeepNewlines(content) {
		if isSectionMarkerLine(ln, style) {
			return true
		}
	}
	return false
}
