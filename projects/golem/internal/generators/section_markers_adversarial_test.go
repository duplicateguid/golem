package generators

import (
	"os"
	"path/filepath"
	"testing"
)

// This file holds the adversarial half of the section-marker tests: input that a
// user's working tree can legitimately contain but that no generator emits.
// ParseManagedSections' contract is that malformed input "yields no section for
// that marker and never panics", and every consumer of the render seam parses
// on-disk content (drift.go's diffSections parses the ACTUAL bytes), so that
// promise is load-bearing for arbitrary user content — not just for what golem
// wrote.

// minimalOverlapLine returns the shortest line whose trimmed body BOTH starts
// with the style's open delimiter and ends with its close delimiter, by letting
// the two delimiters SHARE their adjoining character, and reports whether the
// style can express such a line at all.
//
// The shared character is a space: open carries a trailing one and close a
// leading one, so for MarkerStyleHTML `<!-- -->` (8 bytes) matches the 5-byte
// open at 0..4 and the 4-byte close at 4..7 — byte 4 is counted twice. The
// result happens to be the language's canonical EMPTY comment, which is why the
// trigger is ordinary user content, but emptiness is NOT the cause: `<!--->` is
// also an empty-ish comment and is harmless because it does not match the open
// delimiter at all. The cause is DELIMITER OVERLAP, and any style whose open and
// close can overlap inherits it. Do not simplify this to an empty-comment
// special case.
//
// A style with no close delimiter cannot overlap and is reported as such.
func minimalOverlapLine(d markerDelims) (string, bool) {
	if d.close == "" {
		return "", false
	}
	return d.open + d.close[1:], true
}

// TestClassifyLineDelimiterOverlapIsNotAMarker locks in the fix for the panic
// described on minimalOverlapLine. It enumerates every MarkerStyle constant
// rather than only the two the bug was found in, because the defect lived in
// classifyLine's shared, delims-parameterised arithmetic — it is a property of
// the DELIMITER PAIR, not of the file type.
//
// For each style it asserts one of two things: a style that can overlap must
// classify its minimal overlapping line as ordinary text, and a style that
// cannot overlap must say so for the right reason — an empty close delimiter.
// Pinning the reason matters because the hash style's immunity is incidental:
// give it a non-empty close and it inherits the panic, and this test is what
// would fail instead of a user's CLI.
//
// Every style is also asserted in the positive direction, so the guard is proven
// not to swallow a legitimate marker.
func TestClassifyLineDelimiterOverlapIsNotAMarker(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name        string
		style       MarkerStyle
		wantOverlap string // the exact minimal panicking line, or "" when immune
	}{
		{name: "hash", style: MarkerStyleHash, wantOverlap: ""},
		{name: "hugo", style: MarkerStyleHugo, wantOverlap: "{{/* */}}"},
		{name: "html", style: MarkerStyleHTML, wantOverlap: "<!-- -->"},
		{name: "unknown", style: MarkerStyle(99), wantOverlap: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			d := tt.style.delims()
			assertOverlapIsNotAMarker(t, d, tt.wantOverlap)
			assertValidMarkerStillParses(t, tt.style)
		})
	}
}

// assertOverlapIsNotAMarker checks a style's overlap behaviour against the
// expected minimal overlapping line, treating "" as "this style cannot overlap".
func assertOverlapIsNotAMarker(t *testing.T, d markerDelims, wantOverlap string) {
	t.Helper()
	line, canOverlap := minimalOverlapLine(d)
	if wantOverlap == "" {
		if canOverlap {
			t.Fatalf("style gained an overlapping shape %q; it now inherits the classifyLine panic", line)
		}
		// Immune, and here is why: with no close delimiter there is no body
		// slice to take, so no bound can go negative.
		if d.close != "" {
			t.Errorf("close delimiter = %q, want empty; immunity from the overlap panic depends on it", d.close)
		}
		return
	}
	if !canOverlap {
		t.Fatalf("style can no longer express the overlapping line %q that this test exists to pin", wantOverlap)
	}
	if line != wantOverlap {
		t.Fatalf("minimal overlapping line = %q, want %q", line, wantOverlap)
	}
	// Self-check: the line really is the overlap shape (shorter than the two
	// delimiters together), so the assertion below has a known answer.
	if len(line) >= len(d.open)+len(d.close) {
		t.Fatalf("line %q is not an overlap: it is at least as long as open+close", line)
	}
	isBegin, isEnd, name, version := classifyLine(line, d)
	if isBegin || isEnd || name != "" || version != "" {
		t.Errorf("classifyLine(%q) = (%v, %v, %q, %q), want a non-marker",
			line, isBegin, isEnd, name, version)
	}
}

// assertValidMarkerStillParses proves the overlap guard cannot swallow a real
// marker. A marker body must hold at least the keyword and a section name, so it
// is always longer than any style's close delimiter and can never overlap.
func assertValidMarkerStillParses(t *testing.T, style MarkerStyle) {
	t.Helper()
	d := style.delims()

	begin := style.beginMarker("foo", "5.0.0")
	isBegin, isEnd, name, version := classifyLine(begin, d)
	if !isBegin || isEnd || name != "foo" || version != "5.0.0" {
		t.Errorf("classifyLine(%q) = (%v, %v, %q, %q), want a begin marker for foo 5.0.0",
			begin, isBegin, isEnd, name, version)
	}

	end := style.endMarker("foo")
	isBegin, isEnd, name, _ = classifyLine(end, d)
	if isBegin || !isEnd || name != "foo" {
		t.Errorf("classifyLine(%q) = (%v, %v, %q), want an end marker for foo",
			end, isBegin, isEnd, name)
	}
}

// TestParseManagedSectionsSurvivesEmptyComments is the parser-level half of the
// same regression: an empty comment inside an otherwise ordinary document must
// parse as plain text and leave the surrounding managed sections intact.
func TestParseManagedSectionsSurvivesEmptyComments(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		path     string
		content  string
		wantName string
	}{
		{
			name:     "empty html comment in a markdown doc",
			path:     "docs/archetypes/default.md",
			content:  "# Title\n\n<!-- -->\n\nbody\n",
			wantName: "",
		},
		{
			name:    "empty html comment next to a managed section",
			path:    "docs/archetypes/adr.md",
			content: "<!-- -->\n<!-- golem:generated adr v5 -->\nbody\n<!-- golem:generated-end adr -->\n",
			// The empty comment must not consume or shadow the real marker.
			wantName: "adr",
		},
		{
			name:     "empty hugo comment in a layout",
			path:     "docs/layouts/index.html",
			content:  "{{/* */}}\n<html></html>\n",
			wantName: "",
		},
		{
			name:    "empty hugo comment next to a managed section",
			path:    "docs/layouts/docs/list.html",
			content: "{{/* */}}\n{{/* golem:generated list v5 */}}\nbody\n{{/* golem:generated-end list */}}\n",
			// The empty comment must not consume or shadow the real marker.
			wantName: "list",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := ParseManagedSections(tt.content, MarkerStyleForFilename(tt.path))
			if tt.wantName == "" {
				if len(got) != 0 {
					t.Fatalf("ParseManagedSections = %+v, want no sections", got)
				}
				return
			}
			if len(got) != 1 {
				t.Fatalf("ParseManagedSections = %+v, want exactly one section", got)
			}
			if got[0].Name != tt.wantName {
				t.Errorf("section name = %q, want %q", got[0].Name, tt.wantName)
			}
			if got[0].Content != "body\n" {
				t.Errorf("section content = %q, want %q", got[0].Content, "body\n")
			}
		})
	}
}

// TestSectionDocumentRoundTripsEmptyComments proves the empty comment is treated
// as ordinary user-owned text: re-emitting the parsed document reproduces the
// input byte-for-byte, so a drift comparison against such a file cannot report a
// phantom difference.
func TestSectionDocumentRoundTripsEmptyComments(t *testing.T) {
	t.Parallel()
	content := "intro\n<!-- -->\n<!-- golem:generated a v5 -->\nbody\n<!-- golem:generated-end a -->\n<!-- -->\noutro\n"
	if got := ParseSectionDocument(content, MarkerStyleHTML).Render(); got != content {
		t.Errorf("Render:\n got %q\nwant %q", got, content)
	}
}

// TestDetectDriftSurvivesEmptyCommentInManagedDoc is the end-to-end half of the
// regression, and the reason the panic mattered: DocsGenerator.Detect is
// unconditionally true, so `docs/archetypes/default.md` is in every expected
// output set, and classifyFile parses the file's ON-DISK bytes. A user typing an
// empty comment into a golem-managed doc therefore reached classifyLine from
// the report-only drift check that runs on every CLI invocation.
func TestDetectDriftSurvivesEmptyCommentInManagedDoc(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		rel     string
		content string
	}{
		{
			name:    "empty html comment in a managed markdown archetype",
			rel:     filepath.Join("docs", "archetypes", "default.md"),
			content: "---\ntitle: x\n---\n\n<!-- -->\n",
		},
		{
			name:    "empty hugo comment in a managed layout",
			rel:     filepath.Join("docs", "layouts", "index.html"),
			content: "{{/* */}}\n{{ define \"main\" }}{{ end }}\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			path := filepath.Join(root, tt.rel)
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatalf("mkdir: %v", err)
			}
			if err := os.WriteFile(path, []byte(tt.content), 0o644); err != nil {
				t.Fatalf("write: %v", err)
			}
			report, err := DetectDrift(root, "5.0.0")
			if err != nil {
				t.Fatalf("DetectDrift: %v", err)
			}
			if report == nil {
				t.Fatal("DetectDrift returned a nil report")
			}
			fd, ok := findDrift(report, filepath.ToSlash(tt.rel))
			if !ok {
				t.Fatalf("no drift entry for %s", tt.rel)
			}
			// The file exists and matches no golem render, so the repo has
			// customised it: it is user-owned (isCustomisedDocsFile) and the
			// drift check must report it without crashing.
			if fd.State != DriftOwned {
				t.Errorf("state = %v, want %v", fd.State, DriftOwned)
			}
		})
	}
}

// TestClassifyLineRejectsMalformedMarkers covers the non-marker branches of
// classifyLine: a line that is not a comment at all, a comment the style cannot
// close, a comment with no content, and marker keywords with too few fields to
// name a section.
func TestClassifyLineRejectsMalformedMarkers(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		style MarkerStyle
		line  string
	}{
		{name: "not a comment", style: MarkerStyleHash, line: "golem:generated a v5\n"},
		{name: "html comment never closed", style: MarkerStyleHTML, line: "<!-- golem:generated a v5\n"},
		{name: "hugo comment never closed", style: MarkerStyleHugo, line: "{{/* golem:generated a v5\n"},
		{name: "html comment with no content", style: MarkerStyleHTML, line: "<!--  -->\n"},
		{name: "hugo comment with no content", style: MarkerStyleHugo, line: "{{/*  */}}\n"},
		{name: "begin marker without a version", style: MarkerStyleHash, line: "# golem:generated a\n"},
		{name: "begin marker without a name", style: MarkerStyleHash, line: "# golem:generated\n"},
		{name: "end marker without a name", style: MarkerStyleHash, line: "# golem:generated-end\n"},
		{name: "unrelated golem marker", style: MarkerStyleHash, line: "# golem:keep\n"},
		{name: "blank line", style: MarkerStyleHash, line: "\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			isBegin, isEnd, name, version := classifyLine(tt.line, tt.style.delims())
			if isBegin || isEnd || name != "" || version != "" {
				t.Errorf("classifyLine(%q) = (%v, %v, %q, %q), want a non-marker",
					tt.line, isBegin, isEnd, name, version)
			}
		})
	}
}

// TestMarkerDelimsUnknownStyleFallsBackToHash locks in the documented fallback
// for a MarkerStyle outside the declared constants.
func TestMarkerDelimsUnknownStyleFallsBackToHash(t *testing.T) {
	t.Parallel()
	if got, want := MarkerStyle(99).delims(), MarkerStyleHash.delims(); got != want {
		t.Errorf("MarkerStyle(99).delims() = %+v, want %+v", got, want)
	}
}

// TestLineEnding covers every terminator shape a hand-edited file can present,
// including the CRLF that a Windows checkout produces and the missing final
// newline that many editors leave behind.
func TestLineEnding(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		in   string
		want string
	}{
		{name: "crlf", in: "# golem:generated a v5\r\n", want: "\r\n"},
		{name: "lf", in: "# golem:generated a v5\n", want: "\n"},
		{name: "no terminator", in: "# golem:generated a v5", want: ""},
		{name: "bare carriage return is not a terminator", in: "# golem:generated a v5\r", want: ""},
		{name: "empty", in: "", want: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := lineEnding(tt.in); got != tt.want {
				t.Errorf("lineEnding(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

// TestSectionDocumentPreservesCRLFAndIndent proves that a CRLF, indented
// document survives a section replacement with its line endings and indentation
// intact. Anything else would rewrite every line of a Windows checkout on the
// first `update workspace`, turning one section's drift into a whole-file diff.
func TestSectionDocumentPreservesCRLFAndIndent(t *testing.T) {
	t.Parallel()
	content := "prefix\r\n" +
		"    # golem:generated a v4\r\n" +
		"    old\r\n" +
		"    # golem:generated-end a\r\n" +
		"suffix\r\n"

	doc := ParseSectionDocument(content, MarkerStyleHash)
	if got := doc.Render(); got != content {
		t.Fatalf("round trip is not byte-stable:\n got %q\nwant %q", got, content)
	}
	sections := doc.Sections()
	if len(sections) != 1 {
		t.Fatalf("parsed %d sections, want 1: %+v", len(sections), sections)
	}
	if sections[0].Content != "    old\r\n" {
		t.Errorf("section content = %q, want %q", sections[0].Content, "    old\r\n")
	}

	if !doc.ReplaceSection("a", "v5", "    new\r\n") {
		t.Fatal("ReplaceSection reported no match")
	}
	want := "prefix\r\n" +
		"    # golem:generated a v5\r\n" +
		"    new\r\n" +
		"    # golem:generated-end a\r\n" +
		"suffix\r\n"
	if got := doc.Render(); got != want {
		t.Errorf("ReplaceSection:\n got %q\nwant %q", got, want)
	}
}

// TestSectionDocumentUnterminatedInputs covers documents an editor can leave
// behind: a file with no final newline, a whitespace-only file, and a begin
// marker whose end marker is missing or names a different section. None may
// yield a section, and all must re-emit byte-for-byte.
func TestSectionDocumentUnterminatedInputs(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name         string
		content      string
		wantSections int
	}{
		{name: "empty file", content: "", wantSections: 0},
		{name: "whitespace only", content: "   \n\t\n\n", wantSections: 0},
		{
			name:         "begin marker with no end marker",
			content:      "# golem:generated a v5\nbody\n",
			wantSections: 0,
		},
		{
			name:         "end marker names a different section",
			content:      "# golem:generated a v5\nbody\n# golem:generated-end b\n",
			wantSections: 0,
		},
		{
			name:         "end marker before begin marker",
			content:      "# golem:generated-end a\n# golem:generated a v5\n",
			wantSections: 0,
		},
		{
			name:         "section closed on an unterminated final line",
			content:      "# golem:generated a v5\nbody\n# golem:generated-end a",
			wantSections: 1,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			doc := ParseSectionDocument(tt.content, MarkerStyleHash)
			if got := len(doc.Sections()); got != tt.wantSections {
				t.Errorf("parsed %d sections, want %d: %+v", got, tt.wantSections, doc.Sections())
			}
			if got := doc.Render(); got != tt.content {
				t.Errorf("round trip is not byte-stable:\n got %q\nwant %q", got, tt.content)
			}
		})
	}
}
