package generators

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// This file owns the SINGLE-BLOCK invariant for `golem:generated` managed
// sections and the helpers that enforce it.
//
// THE INVARIANT: within one file, a managed-section name identifies exactly one
// block. The section IS the managed region — not one arbitrary slice of it.
//
// WHY IT EXISTS. The merge-mode generators (.gitignore, sonar-project.properties)
// originally reconciled by APPENDING a delta block holding only the entries that
// were missing from disk. That satisfied write_plan.go's file-level contract
// ("RenderedFile.Content already is the full merge result") while quietly
// breaking the section-level invariant, because the appended block reused the
// name of the block already in the file. The delta append was sound while
// `gol generate` was the only consumer; later work added two more consumers with
// incompatible section semantics:
//
//   - drift.go keyed repeated names by their LAST occurrence, so the expected
//     content of the section read as the delta alone;
//   - SectionDocument.ReplaceSection replaces the FIRST match, so applying that
//     expectation overwrote the real block with the delta.
//
// Together those destroyed managed content and never converged (each run flipped
// the block between the two halves). upsertManagedBlock removes the cause by
// rendering the full union as one block, and coalesceSections / setSection make
// the consumers repair a file already poisoned by the old behaviour.

// upsertManagedBlock reconciles the managed block named name into existing,
// keeping the SINGLE-BLOCK invariant.
//
// When existing already carries the block, its body is kept verbatim (so user
// lines added inside the markers survive), every addLine not already present is
// appended to it, the block is restamped at version, and any duplicate block of
// the same name left behind by an older golem is collapsed away. When existing
// carries no such block and there is something to add, a fresh block is appended
// after a blank-line separator. When there is nothing to add and nothing to
// repair the input is returned unchanged, so callers can detect a no-op by
// comparing the result with their input.
//
// Every line it adds adopts the line ending of the body it joins (or of the file,
// for a fresh block or an empty body), so a CRLF file stays uniformly CRLF.
func upsertManagedBlock(existing string, style MarkerStyle, name, version string, addLines []string) string {
	doc := ParseSectionDocument(existing, style)
	bodies := doc.sectionBodies(name)
	if len(bodies) == 0 {
		if len(addLines) == 0 {
			return existing
		}
		block := wrapBlockSection(style, "", name, version, joinBlockLines(addLines))
		return appendManagedBlockWithEnding(existing, block, dominantLineEnding([]byte(existing)))
	}
	body := strings.Join(bodies, "")
	ending := dominantLineEnding([]byte(existing))
	if strings.Contains(body, lineEndingLF) {
		ending = dominantLineEnding([]byte(body))
	}
	doc.setSection(name, version, mergeBlockBodyWithEnding(body, addLines, ending))
	return doc.Render()
}

// mergeBlockBody appends every line of addLines that the body does not already
// contain, preserving the body's existing order and content byte-for-byte. The
// appended lines use the body's own line ending.
func mergeBlockBody(body string, addLines []string) string {
	return mergeBlockBodyWithEnding(body, addLines, dominantLineEnding([]byte(body)))
}

// mergeBlockBodyWithEnding is mergeBlockBody with the terminator of every
// appended line (and of an unterminated final body line) set to ending.
func mergeBlockBodyWithEnding(body string, addLines []string, ending string) string {
	if body != "" && !strings.HasSuffix(body, lineEndingLF) {
		body += ending
	}
	for _, line := range addLines {
		if !containsLine(body, line) {
			body += line + ending
		}
	}
	return body
}

// appendManagedBlockWithEnding is appendManagedBlock for a document terminated
// by ending: the separator and the LF-rendered block are both converted to
// ending, while content itself is kept byte-for-byte.
func appendManagedBlockWithEnding(content, block, ending string) string {
	if ending == lineEndingLF {
		return appendManagedBlock(content, block)
	}
	normalized := withLineEnding(content, lineEndingLF)
	separator := strings.TrimPrefix(appendManagedBlock(normalized, ""), normalized)
	return content + withLineEnding(separator+block, ending)
}

// joinBlockLines renders lines as a newline-terminated block body.
func joinBlockLines(lines []string) string {
	var b strings.Builder
	for _, line := range lines {
		b.WriteString(line)
		b.WriteString("\n")
	}
	return b.String()
}

// appendManagedBlock appends a rendered managed block to content, separated from
// it by exactly one blank line. An empty document still gets the leading blank
// line, which keeps the historical .gitignore layout byte-stable.
func appendManagedBlock(content, block string) string {
	if content == "" {
		return "\n" + block
	}
	if !strings.HasSuffix(content, "\n") {
		content += "\n"
	}
	if !strings.HasSuffix(content, "\n\n") {
		content += "\n"
	}
	return content + block
}

// sectionBodies returns the verbatim bodies of every managed section named name,
// in document order. It is the read half of the duplicate-block repair: callers
// concatenate the bodies to recover the union a poisoned file split in two.
func (d *SectionDocument) sectionBodies(name string) []string {
	var out []string
	for i := range d.segments {
		seg := d.segments[i].section
		if seg != nil && seg.section.Name == name {
			out = append(out, seg.section.Content)
		}
	}
	return out
}

// setSection replaces the body and version stamp of the FIRST managed section
// named name and drops every later section of that name, collapsing a duplicated
// managed block into the single canonical one required by the invariant. The
// blank-line separator that introduced a dropped block is removed with it, so a
// repair leaves no stray blank line. It reports whether a matching section was
// found. The rewritten begin marker carries no content hash; see
// setStampedSection.
func (d *SectionDocument) setSection(name, version, content string) bool {
	return d.setStampedSection(ManagedSection{Name: name, Version: version, Content: content})
}

// setStampedSection is setSection for a section whose begin marker carries
// s.Hash (empty for none).
func (d *SectionDocument) setStampedSection(s ManagedSection) bool {
	name := s.Name
	if !d.replaceStampedSection(s) {
		return false
	}
	kept := make([]docSegment, 0, len(d.segments))
	seen := false
	for i := range d.segments {
		seg := d.segments[i].section
		if seg == nil || seg.section.Name != name {
			kept = append(kept, d.segments[i])
			continue
		}
		if !seen {
			seen = true
			kept = append(kept, d.segments[i])
			continue
		}
		dropSeparator(kept)
	}
	d.segments = kept
	return true
}

// dropSeparator removes the blank line that separated a dropped duplicate block
// from the segment before it, so collapsing duplicates does not accumulate blank
// lines. It is a no-op unless the preceding segment is raw text ending in a
// blank line.
func dropSeparator(kept []docSegment) {
	if len(kept) == 0 {
		return
	}
	last := &kept[len(kept)-1]
	if last.section != nil || !endsWithBlankLine(last.raw) {
		return
	}
	last.raw = strings.TrimSuffix(last.raw, "\n")
}

// endsWithBlankLine reports whether raw's final line is empty, which is the shape
// of the separator emitted between two managed blocks.
func endsWithBlankLine(raw string) bool {
	return raw == "\n" || strings.HasSuffix(raw, "\n\n")
}

// coalesceSections collapses managed sections that repeat within a document into
// one entry per name, in order of first appearance: the bodies are concatenated
// in document order and the FIRST occurrence's version stamp is kept, since that
// is the stamp the file was originally generated at. It is what makes the drift
// and apply engines see the union of a poisoned file rather than one arbitrary
// half of it.
func coalesceSections(sections []ManagedSection) []ManagedSection {
	out := make([]ManagedSection, 0, len(sections))
	index := make(map[string]int, len(sections))
	for _, s := range sections {
		if at, ok := index[s.Name]; ok {
			out[at].Content += s.Content
			continue
		}
		index[s.Name] = len(out)
		out = append(out, s)
	}
	return out
}

// duplicateSectionName returns the first managed-section name that appears more
// than once in the rendered content of path, or "" when the content honours the
// SINGLE-BLOCK invariant. RenderPlan uses it to fail loudly rather than let a
// generator emit a shape the drift and apply engines cannot reconcile.
func duplicateSectionName(path string, content []byte) string {
	seen := make(map[string]bool)
	for _, s := range ParseManagedSections(string(content), MarkerStyleForFilename(path)) {
		if seen[s.Name] {
			return s.Name
		}
		seen[s.Name] = true
	}
	return ""
}

// validateSingleBlock enforces the SINGLE-BLOCK invariant over one generator's
// rendered files: a managed-section name must identify exactly one
// `golem:generated` block within a file. RenderPlan calls it so a generator
// that reintroduces the older delta-append pattern fails loudly instead of
// silently emitting a shape the drift and apply engines reconcile in opposite
// directions — which destroyed user data. It returns the first violation found.
//
// A merge-mode generator passes the on-disk file through verbatim, so the
// duplicate may be the user's rather than the generator's. When the file under
// root already carries the same duplicate the error points at that file;
// otherwise the generator emitted it and is named as the culprit. An empty root
// skips the on-disk check.
func validateSingleBlock(root, generator string, files []RenderedFile) error {
	for i := range files {
		dup := duplicateSectionName(files[i].Path, files[i].Content)
		if dup == "" {
			continue
		}
		if onDiskHasDuplicateSection(root, files[i].Path, dup) {
			return errDuplicateSectionOnDisk(files[i].Path, dup)
		}
		return errDuplicateSection(generator, files[i].Path, dup)
	}
	return nil
}

// onDiskHasDuplicateSection reports whether the file at path under root already
// holds more than one managed section named name. A missing or unreadable file
// reports false, so the duplicate is attributed to the generator.
func onDiskHasDuplicateSection(root, path, name string) bool {
	if root == "" {
		return false
	}
	content, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(path)))
	if err != nil {
		return false
	}
	count := 0
	for _, s := range ParseManagedSections(string(content), MarkerStyleForFilename(path)) {
		if s.Name == name {
			count++
		}
	}
	return count > 1
}

// errDuplicateSection builds the RenderPlan error for a rendered file that holds
// the same managed-section name twice when the file on disk does not, i.e. the
// generator itself emitted the duplicate. That is a golem bug, so the generator
// is named.
func errDuplicateSection(generator, path, name string) error {
	return fmt.Errorf(
		"rendering %s: the generator emitted the golem:generated section %q twice in %s; "+
			"a managed section name must identify exactly one block per file (this is a golem bug)",
		generator, name, path)
}

// errDuplicateSectionOnDisk builds the RenderPlan error for a duplicate that is
// already present in the user's file on disk and was merely passed through.
func errDuplicateSectionOnDisk(path, name string) error {
	return fmt.Errorf(
		"%s on disk already contains the golem:generated section %q twice; "+
			"a managed section name must identify exactly one block per file, "+
			"so remove one of the blocks from %s and run the command again",
		path, name, path)
}
