package generators

import (
	"strings"
	"testing"
)

func TestMarkerStyleForFilename(t *testing.T) {
	tests := []struct {
		name     string
		filename string
		want     MarkerStyle
	}{
		{"yaml workflow", ".github/workflows/ci.yaml", MarkerStyleHash},
		{"yml taskfile", "taskfile.yml", MarkerStyleHash},
		{"dockerfile", "Dockerfile", MarkerStyleHash},
		{"dockerfile suffix", "app.dockerfile", MarkerStyleHash},
		{"dockerfile variant", "Dockerfile.build", MarkerStyleHash},
		{"markdown", "docs/index.md", MarkerStyleHTML},
		{"markdown long ext", "readme.markdown", MarkerStyleHTML},
		{"hugo html", "layouts/_default/baseof.html", MarkerStyleHugo},
		{"gohtml", "layouts/page.gohtml", MarkerStyleHugo},
		{"unknown defaults to hash", "some.txt", MarkerStyleHash},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := MarkerStyleForFilename(tt.filename); got != tt.want {
				t.Errorf("MarkerStyleForFilename(%q) = %v, want %v", tt.filename, got, tt.want)
			}
		})
	}
}

func TestMarkerStyleString(t *testing.T) {
	tests := []struct {
		style MarkerStyle
		want  string
	}{
		{MarkerStyleHash, "hash"},
		{MarkerStyleHugo, "hugo"},
		{MarkerStyleHTML, "html"},
		{MarkerStyle(99), "unknown"},
	}
	for _, tt := range tests {
		t.Run(tt.want, func(t *testing.T) {
			if got := tt.style.String(); got != tt.want {
				t.Errorf("String() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestSectionMarkers(t *testing.T) {
	tests := []struct {
		name      string
		style     MarkerStyle
		wantBegin string
		wantEnd   string
	}{
		{
			name:      "hash",
			style:     MarkerStyleHash,
			wantBegin: "# golem:generated ci.yaml 4.7.1",
			wantEnd:   "# golem:generated-end ci.yaml",
		},
		{
			name:      "hugo",
			style:     MarkerStyleHugo,
			wantBegin: "{{/* golem:generated ci.yaml 4.7.1 */}}",
			wantEnd:   "{{/* golem:generated-end ci.yaml */}}",
		},
		{
			name:      "html",
			style:     MarkerStyleHTML,
			wantBegin: "<!-- golem:generated ci.yaml 4.7.1 -->",
			wantEnd:   "<!-- golem:generated-end ci.yaml -->",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := SectionBeginMarker(tt.style, "ci.yaml", "4.7.1"); got != tt.wantBegin {
				t.Errorf("SectionBeginMarker = %q, want %q", got, tt.wantBegin)
			}
			if got := SectionEndMarker(tt.style, "ci.yaml"); got != tt.wantEnd {
				t.Errorf("SectionEndMarker = %q, want %q", got, tt.wantEnd)
			}
		})
	}
}

func TestRenderSection(t *testing.T) {
	tests := []struct {
		name    string
		style   MarkerStyle
		section ManagedSection
		want    string
	}{
		{
			name:    "hash with trailing newline content",
			style:   MarkerStyleHash,
			section: ManagedSection{Name: "set-version", Version: "4.7.1", Content: "run: build\n"},
			want:    "# golem:generated set-version 4.7.1\nrun: build\n# golem:generated-end set-version\n",
		},
		{
			name:    "hash without trailing newline content",
			style:   MarkerStyleHash,
			section: ManagedSection{Name: "set-version", Version: "4.7.1", Content: "run: build"},
			want:    "# golem:generated set-version 4.7.1\nrun: build\n# golem:generated-end set-version\n",
		},
		{
			name:    "empty content",
			style:   MarkerStyleHash,
			section: ManagedSection{Name: "empty", Version: "1.0", Content: ""},
			want:    "# golem:generated empty 1.0\n# golem:generated-end empty\n",
		},
		{
			name:    "html markdown",
			style:   MarkerStyleHTML,
			section: ManagedSection{Name: "intro", Version: "2.0", Content: "hello\n"},
			want:    "<!-- golem:generated intro 2.0 -->\nhello\n<!-- golem:generated-end intro -->\n",
		},
		{
			name:    "hugo layout",
			style:   MarkerStyleHugo,
			section: ManagedSection{Name: "head", Version: "3.1", Content: "<title>x</title>\n"},
			want:    "{{/* golem:generated head 3.1 */}}\n<title>x</title>\n{{/* golem:generated-end head */}}\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := RenderSection(tt.style, tt.section); got != tt.want {
				t.Errorf("RenderSection =\n%q\nwant\n%q", got, tt.want)
			}
		})
	}
}

func TestParseManagedSections(t *testing.T) {
	tests := []struct {
		name    string
		style   MarkerStyle
		content string
		want    []ManagedSection
	}{
		{
			name:  "single hash section",
			style: MarkerStyleHash,
			content: "header\n" +
				"# golem:generated a 1.0\n" +
				"body1\nbody2\n" +
				"# golem:generated-end a\n" +
				"footer\n",
			want: []ManagedSection{{Name: "a", Version: "1.0", Content: "body1\nbody2\n"}},
		},
		{
			name:  "two sequential sections",
			style: MarkerStyleHash,
			content: "# golem:generated a 1.0\naa\n# golem:generated-end a\n" +
				"middle\n" +
				"# golem:generated b 2.0\nbb\n# golem:generated-end b\n",
			want: []ManagedSection{
				{Name: "a", Version: "1.0", Content: "aa\n"},
				{Name: "b", Version: "2.0", Content: "bb\n"},
			},
		},
		{
			name:  "indented markers",
			style: MarkerStyleHash,
			content: "jobs:\n" +
				"  # golem:generated set-version 4.7.1\n" +
				"  set_version:\n    runs-on: x\n" +
				"  # golem:generated-end set-version\n",
			want: []ManagedSection{
				{Name: "set-version", Version: "4.7.1", Content: "  set_version:\n    runs-on: x\n"},
			},
		},
		{
			name:  "hugo section",
			style: MarkerStyleHugo,
			content: "{{/* golem:generated head 3.1 */}}\n" +
				"<title>x</title>\n" +
				"{{/* golem:generated-end head */}}\n",
			want: []ManagedSection{{Name: "head", Version: "3.1", Content: "<title>x</title>\n"}},
		},
		{
			name:  "markdown section",
			style: MarkerStyleHTML,
			content: "# Doc\n" +
				"<!-- golem:generated intro 2.0 -->\nhello\n<!-- golem:generated-end intro -->\n",
			want: []ManagedSection{{Name: "intro", Version: "2.0", Content: "hello\n"}},
		},
		{
			name:    "empty content section",
			style:   MarkerStyleHash,
			content: "# golem:generated empty 1.0\n# golem:generated-end empty\n",
			want:    []ManagedSection{{Name: "empty", Version: "1.0", Content: ""}},
		},
		{
			name:    "no sections",
			style:   MarkerStyleHash,
			content: "just some\nplain text\n",
			want:    nil,
		},
		{
			name:    "missing end marker yields no section",
			style:   MarkerStyleHash,
			content: "# golem:generated a 1.0\nbody\nno end here\n",
			want:    nil,
		},
		{
			name:  "mismatched end name yields no section",
			style: MarkerStyleHash,
			content: "# golem:generated a 1.0\nbody\n" +
				"# golem:generated-end b\n",
			want: nil,
		},
		{
			name:  "file level stamp without end is not a section",
			style: MarkerStyleHash,
			content: GolemKeepLine + "\n" +
				"# golem:generated ci.yaml 4.7.1\n" +
				"name: ci\n",
			want: nil,
		},
		{
			name:  "keep marker coexists with real section",
			style: MarkerStyleHash,
			content: "# golem:keep\n" +
				"# golem:generated jobs 4.7.1\nx\n# golem:generated-end jobs\n",
			want: []ManagedSection{{Name: "jobs", Version: "4.7.1", Content: "x\n"}},
		},
		{
			name:    "empty input",
			style:   MarkerStyleHash,
			content: "",
			want:    nil,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ParseManagedSections(tt.content, tt.style)
			if !equalSections(got, tt.want) {
				t.Errorf("ParseManagedSections =\n%#v\nwant\n%#v", got, tt.want)
			}
		})
	}
}

func TestRoundTripByteStable(t *testing.T) {
	tests := []struct {
		name    string
		style   MarkerStyle
		content string
	}{
		{
			name:  "hash with surrounding content",
			style: MarkerStyleHash,
			content: "# golem:keep\n" +
				"header\n" +
				"# golem:generated a 1.0\n" +
				"body1\nbody2\n" +
				"# golem:generated-end a\n" +
				"footer without newline",
		},
		{
			name:  "indented markers preserved",
			style: MarkerStyleHash,
			content: "jobs:\n" +
				"  # golem:generated set-version 4.7.1\n" +
				"  set_version:\n    runs-on: x\n" +
				"  # golem:generated-end set-version\n\n" +
				"  my_custom_job:\n    runs-on: y\n",
		},
		{
			name:    "hugo layout",
			style:   MarkerStyleHugo,
			content: "before\n{{/* golem:generated head 3.1 */}}\n<title>x</title>\n{{/* golem:generated-end head */}}\nafter\n",
		},
		{
			name:    "markdown",
			style:   MarkerStyleHTML,
			content: "# Doc\n<!-- golem:generated intro 2.0 -->\nhello\n<!-- golem:generated-end intro -->\nbye\n",
		},
		{
			name:    "malformed missing end preserved verbatim",
			style:   MarkerStyleHash,
			content: "# golem:generated a 1.0\nbody\nno end\n",
		},
		{
			name:    "crlf line endings",
			style:   MarkerStyleHash,
			content: "header\r\n# golem:generated a 1.0\r\nbody\r\n# golem:generated-end a\r\ntail\r\n",
		},
		{
			name:    "empty input",
			style:   MarkerStyleHash,
			content: "",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doc := ParseSectionDocument(tt.content, tt.style)
			if got := doc.Render(); got != tt.content {
				t.Errorf("round trip not byte-stable:\n got %q\nwant %q", got, tt.content)
			}
		})
	}
}

func TestRenderSectionParseRoundTrip(t *testing.T) {
	styles := []MarkerStyle{MarkerStyleHash, MarkerStyleHugo, MarkerStyleHTML}
	section := ManagedSection{Name: "call-reusable-workflows", Version: "4.9.0", Content: "build_projects:\n  uses: ./x\n"}
	for _, style := range styles {
		t.Run(style.String(), func(t *testing.T) {
			rendered := RenderSection(style, section)
			got := ParseManagedSections(rendered, style)
			if len(got) != 1 {
				t.Fatalf("expected 1 section, got %d", len(got))
			}
			if got[0] != section {
				t.Errorf("emit->parse mismatch:\n got %#v\nwant %#v", got[0], section)
			}
		})
	}
}

func TestReplaceSection(t *testing.T) {
	content := "jobs:\n" +
		"  # golem:generated set-version 4.7.1\n" +
		"  old: content\n" +
		"  # golem:generated-end set-version\n" +
		"  custom: job\n"

	doc := ParseSectionDocument(content, MarkerStyleHash)
	if ok := doc.ReplaceSection("set-version", "4.9.0", "  new: content\n"); !ok {
		t.Fatal("ReplaceSection returned false for existing section")
	}

	want := "jobs:\n" +
		"  # golem:generated set-version 4.9.0\n" +
		"  new: content\n" +
		"  # golem:generated-end set-version\n" +
		"  custom: job\n"
	if got := doc.Render(); got != want {
		t.Errorf("Render after replace =\n%q\nwant\n%q", got, want)
	}

	sections := doc.Sections()
	if len(sections) != 1 {
		t.Fatalf("expected 1 section, got %d", len(sections))
	}
	if sections[0].Version != "4.9.0" {
		t.Errorf("version = %q, want 4.9.0", sections[0].Version)
	}
}

func TestReplaceSectionMissing(t *testing.T) {
	doc := ParseSectionDocument("# golem:generated a 1.0\nx\n# golem:generated-end a\n", MarkerStyleHash)
	if doc.ReplaceSection("does-not-exist", "2.0", "y\n") {
		t.Error("ReplaceSection should return false for a missing section")
	}
}

func TestSectionDocumentStyle(t *testing.T) {
	doc := ParseSectionDocument("", MarkerStyleHugo)
	if doc.Style() != MarkerStyleHugo {
		t.Errorf("Style() = %v, want %v", doc.Style(), MarkerStyleHugo)
	}
}

func TestSplitKeepNewlines(t *testing.T) {
	tests := []struct {
		name  string
		input string
	}{
		{"empty", ""},
		{"no newline", "abc"},
		{"trailing newline", "a\nb\n"},
		{"no trailing newline", "a\nb"},
		{"crlf", "a\r\nb\r\n"},
		{"blank lines", "\n\n\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := strings.Join(splitKeepNewlines(tt.input), ""); got != tt.input {
				t.Errorf("join(splitKeepNewlines(%q)) = %q, want %q", tt.input, got, tt.input)
			}
		})
	}
}

func equalSections(a, b []ManagedSection) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// TestIsSectionMarkerLine pins the exported marker-line predicate that consumers
// removing markers (rather than parsing sections) rely on — notably `golem
// eject task`, which must not carry an ownership marker into the user-owned
// override taskfile. The indented cases matter most: markers inside a YAML block
// are always indented, so a predicate that only matched at column zero would
// silently let every real marker through.
func TestIsSectionMarkerLine(t *testing.T) {
	tests := []struct {
		name  string
		line  string
		style MarkerStyle
		want  bool
	}{
		{name: "begin marker", line: "# golem:generated build-api 5", style: MarkerStyleHash, want: true},
		{name: "end marker", line: "# golem:generated-end build-api", style: MarkerStyleHash, want: true},
		{name: "indented begin marker", line: "    # golem:generated build-api 5", style: MarkerStyleHash, want: true},
		{name: "indented end marker", line: "    # golem:generated-end build-api", style: MarkerStyleHash, want: true},
		{name: "trailing whitespace", line: "  # golem:generated-end build-api  ", style: MarkerStyleHash, want: true},
		{name: "ordinary comment", line: "# Managed by golem — safe to customize.", style: MarkerStyleHash, want: false},
		{name: "not a comment", line: "desc: Build api project", style: MarkerStyleHash, want: false},
		{name: "empty line", line: "", style: MarkerStyleHash, want: false},
		{name: "begin marker without version", line: "# golem:generated build-api", style: MarkerStyleHash, want: false},
		{name: "end marker without name", line: "# golem:generated-end", style: MarkerStyleHash, want: false},
		{name: "keyword mentioned in prose", line: "# see the golem:generated markers above", style: MarkerStyleHash, want: false},
		{name: "hash marker under html style", line: "# golem:generated build-api 5", style: MarkerStyleHTML, want: false},
		{name: "html begin marker", line: "<!-- golem:generated docs 5 -->", style: MarkerStyleHTML, want: true},
		{name: "html end marker", line: "<!-- golem:generated-end docs -->", style: MarkerStyleHTML, want: true},
		{name: "hugo begin marker", line: "{{/* golem:generated layout 5 */}}", style: MarkerStyleHugo, want: true},
		{name: "hugo end marker", line: "{{/* golem:generated-end layout */}}", style: MarkerStyleHugo, want: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := IsSectionMarkerLine(tt.line, tt.style); got != tt.want {
				t.Errorf("IsSectionMarkerLine(%q, %v) = %v, want %v", tt.line, tt.style, got, tt.want)
			}
		})
	}
}
