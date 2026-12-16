package generators

import "strings"

// This file implements the EMIT side of the `golem:generated` section-marker
// model (the parse/replace side lives in section_markers.go). Generators call
// these helpers to wrap the managed regions of their rendered artifacts in
// begin/end markers, which activates per-section ownership (eject), drift
// (`update workspace`) and severity classification without any change at the
// consumer call sites — those already read RenderedFile.Units parsed from these
// same markers.
//
// Two invariants keep generation safe:
//
//   - Idempotent & round-trip byte-stable: a strip immediately followed by a
//     wrap reproduces byte-identical output. Every generator therefore strips
//     any pre-existing markers from its input before re-rendering and re-wraps
//     the result, so re-running `gol generate` never drifts or duplicates
//     markers.
//   - Markers are comments in every target format (chosen via
//     MarkerStyleForFilename), so wrapped output stays valid YAML / properties /
//     gitignore.

// markerVersion returns the section-marker version stamp for a context: the CLI
// major version (e.g. "5"), or "dev" when the major version is unknown (e.g. a
// context built without a resolved CLI version).
func markerVersion(ctx *WizardContext) string {
	if ctx != nil && ctx.MajorVersion != "" {
		return ctx.MajorVersion
	}
	return "dev"
}

// isSectionMarkerLine reports whether a single text line is a golem:generated
// begin or end marker for the given style, tolerating surrounding whitespace.
func isSectionMarkerLine(line string, style MarkerStyle) bool {
	isBegin, isEnd, _, _ := classifyLine(line, style.delims())
	return isBegin || isEnd
}

// stripSectionMarkerLines removes every golem:generated begin/end marker line
// from content, leaving all other lines (including the wrapped body) untouched.
// It is the inverse of the emit wrappers: wrapping the stripped result
// reproduces byte-identical output, which is what keeps generation idempotent
// and the parse→re-emit round-trip byte-stable.
func stripSectionMarkerLines(content string, style MarkerStyle) string {
	if content == "" {
		return ""
	}
	var b strings.Builder
	for _, ln := range splitKeepNewlines(content) {
		if isSectionMarkerLine(ln, style) {
			continue
		}
		b.WriteString(ln)
	}
	return b.String()
}

// wrapBlockSection renders a single managed block as a section: the begin
// marker, the block body, and the end marker, each on its own line at the given
// indentation, using the given style. The body is written verbatim; a trailing
// newline is added only when the body does not already end with one. It is used
// by the properties/gitignore generators, whose managed region is one
// contiguous block rather than many independently-keyed sections.
func wrapBlockSection(style MarkerStyle, indent, name, version, body string) string {
	var b strings.Builder
	b.WriteString(indent)
	b.WriteString(SectionBeginMarker(style, name, version))
	b.WriteString("\n")
	b.WriteString(body)
	if body != "" && !strings.HasSuffix(body, "\n") {
		b.WriteString("\n")
	}
	b.WriteString(indent)
	b.WriteString(SectionEndMarker(style, name))
	b.WriteString("\n")
	return b.String()
}
