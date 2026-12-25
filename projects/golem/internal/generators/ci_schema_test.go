package generators

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// otherProseKeepLine and otherProseStampLine are keep markers whose prose is not
// the current one. Parsing keys on the marker and the schema stamp only.
const (
	otherProseKeepLine  = "# golem:keep \u2014 mine"
	otherProseStampLine = "# golem:keep ci-schema=3 \u2014 mine"
)

func TestParseCISchema(t *testing.T) {
	tests := []struct {
		name       string
		line       string
		wantSchema int
		wantOK     bool
	}{
		{"thin stamp with other prose", otherProseStampLine, CISchemaThinPathsIgnore, true},
		{"current thin stamp with suffix", CISchemaMarkerLine(CISchemaThin), CISchemaThin, true},
		{"fat stamp bare", "# golem:keep ci-schema=1", 1, true},
		{"filtered thin stamp bare", "# golem:keep ci-schema=3", 3, true},
		{"thin stamp bare", "# golem:keep ci-schema=4", 4, true},
		{"runner-image thin stamp", "# golem:keep ci-schema=2", CISchemaThinRunnerImage, true},
		{"leading whitespace", "   # golem:keep ci-schema=2", 2, true},
		{"double digit schema", "# golem:keep ci-schema=42", 42, true},
		{"unstamped marker with other prose", otherProseKeepLine, CISchemaLegacy, false},
		{"current unstamped keep marker", GolemKeepLine, CISchemaLegacy, false},
		{"unstamped bare marker", "# golem:keep", CISchemaLegacy, false},
		{"malformed non-numeric", "# golem:keep ci-schema=abc", CISchemaLegacy, false},
		{"malformed empty value", "# golem:keep ci-schema=", CISchemaLegacy, false},
		{"not a keep marker", "# some other comment", CISchemaLegacy, false},
		{"empty line", "", CISchemaLegacy, false},
		{"schema-like but wrong key", "# golem:keep other-schema=2", CISchemaLegacy, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotSchema, gotOK := ParseCISchema(tt.line)
			if gotSchema != tt.wantSchema || gotOK != tt.wantOK {
				t.Errorf("ParseCISchema(%q) = (%d, %t), want (%d, %t)",
					tt.line, gotSchema, gotOK, tt.wantSchema, tt.wantOK)
			}
		})
	}
}

func TestCISchemaMarkerLineRoundTrip(t *testing.T) {
	for _, schema := range []int{CISchemaFat, CISchemaThinRunnerImage, CISchemaThin, 7} {
		line := CISchemaMarkerLine(schema)
		got, ok := ParseCISchema(line)
		if !ok {
			t.Fatalf("ParseCISchema(%q) not recognised as a stamped marker", line)
		}
		if got != schema {
			t.Errorf("round-trip schema = %d, want %d (line %q)", got, schema, line)
		}
		if !strings.HasPrefix(line, GolemKeepMarker) {
			t.Errorf("CISchemaMarkerLine(%d) = %q must retain the golem:keep prefix", schema, line)
		}
	}
}

func TestExtractCISchema(t *testing.T) {
	tests := []struct {
		name    string
		content string
		want    int
	}{
		{
			name:    "thin file first line",
			content: CISchemaMarkerLine(CISchemaThin) + "\nname: ci (golem)\n",
			want:    CISchemaThin,
		},
		{
			name:    "fat stamp first line",
			content: "# golem:keep ci-schema=1\nname: ci (golem)\n",
			want:    CISchemaFat,
		},
		{
			name:    "unstamped legacy keep marker",
			content: GolemKeepLine + "\nname: ci (golem)\n",
			want:    CISchemaLegacy,
		},
		{
			name:    "marker within first five lines",
			content: "# a\n# b\n# golem:keep ci-schema=3\nname: ci\n",
			want:    CISchemaThinPathsIgnore,
		},
		{
			name:    "marker beyond first five lines is ignored",
			content: "1\n2\n3\n4\n5\n# golem:keep ci-schema=2\n",
			want:    CISchemaLegacy,
		},
		{
			name:    "no keep marker at all",
			content: "name: ci (golem)\non:\n  push:\n",
			want:    CISchemaLegacy,
		},
		{
			name:    "malformed stamp reads as legacy",
			content: "# golem:keep ci-schema=nine\nname: ci\n",
			want:    CISchemaLegacy,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "ci.yaml")
			if err := os.WriteFile(path, []byte(tt.content), 0o644); err != nil {
				t.Fatalf("write fixture: %v", err)
			}
			if got := ExtractCISchema(path); got != tt.want {
				t.Errorf("ExtractCISchema = %d, want %d", got, tt.want)
			}
			// A stamped or unstamped keep file must still be HasKeepMarker=true;
			// a file with no marker must be false. This guards the
			// backward-compatibility contract (D3a / AC).
			wantMarker := tt.name != "no keep marker at all" &&
				tt.name != "marker beyond first five lines is ignored"
			if got := HasKeepMarker(path); got != wantMarker {
				t.Errorf("HasKeepMarker = %t, want %t", got, wantMarker)
			}
		})
	}
}

func TestExtractCISchemaMissingFile(t *testing.T) {
	if got := ExtractCISchema(filepath.Join(t.TempDir(), "absent.yaml")); got != CISchemaLegacy {
		t.Errorf("ExtractCISchema(missing) = %d, want %d", got, CISchemaLegacy)
	}
}

func TestCurrentCISchemaIsThin(t *testing.T) {
	if CurrentCISchema != CISchemaThin {
		t.Errorf("CurrentCISchema = %d, want %d (thin)", CurrentCISchema, CISchemaThin)
	}
	if !(CISchemaLegacy < CISchemaFat && CISchemaFat < CISchemaThinRunnerImage &&
		CISchemaThinRunnerImage < CISchemaThinPathsIgnore && CISchemaThinPathsIgnore < CISchemaThin) {
		t.Errorf("schema ordering broken: legacy=%d fat=%d runner-image thin=%d thin=%d",
			CISchemaLegacy, CISchemaFat, CISchemaThinRunnerImage, CISchemaThin)
	}
}

func TestIsEjectedCIWorkflow(t *testing.T) {
	tests := []struct {
		name    string
		content string
		want    bool
	}{
		{"canonical ejected marker", CIEjectedMarkerLine() + "\nname: ci\n", true},
		{"reworded prose keeps the token", GolemKeepMarker + " ci-ejected \u2014 anything\n", true},
		{"marker after a leading comment", "# header\n" + CIEjectedMarkerLine() + "\n", true},
		{"canonical ejected marker, CRLF", CIEjectedMarkerLine() + "\r\nname: ci\r\n", true},
		{"bare keep marker is not ejected", GolemKeepMarker + "\nname: ci\n", false},
		{"thin schema marker is not ejected", CISchemaMarkerLine(CISchemaThin) + "\n", false},
		{"token outside the keep marker is ignored", "name: ci\n# ci-ejected\n", false},
		{"token as a substring is ignored", GolemKeepMarker + " not-ci-ejected\n", false},
		{"marker beyond the scan window is ignored", strings.Repeat("#\n", keepMarkerScanLines) + CIEjectedMarkerLine() + "\n", false},
		{"empty content", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := IsEjectedCIWorkflow([]byte(tt.content)); got != tt.want {
				t.Errorf("IsEjectedCIWorkflow(%q) = %v, want %v", tt.content, got, tt.want)
			}
		})
	}
}

// TestCIEjectedMarkerLineStampsFatSchema asserts the ejected marker still reads
// back as a fat ci-schema stamp and is keep-marker detected.
func TestCIEjectedMarkerLineStampsFatSchema(t *testing.T) {
	line := CIEjectedMarkerLine()
	if got, ok := ParseCISchema(line); !ok || got != CISchemaFat {
		t.Errorf("ParseCISchema(%q) = (%d, %v), want (%d, true)", line, got, ok, CISchemaFat)
	}
	path := filepath.Join(t.TempDir(), "ci.yaml")
	if err := os.WriteFile(path, []byte(line+"\nname: ci\n"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	if !HasKeepMarker(path) {
		t.Errorf("ejected marker must be HasKeepMarker-detected")
	}
}
