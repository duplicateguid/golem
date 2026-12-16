package generators

// removed-vocabulary:allow-file — this guard has to name what it forbids.

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// removedCommands lists golem subcommands that no longer exist. Text golem
// writes into a user's repo must never name one: a reader who follows the
// instruction gets an "unknown command" error, and — for keep-marked files —
// the text can never be corrected in place, because WriteFileSkipKept skips any
// file already carrying the marker.
//
// `gol init` does not exist; `gol generate` and `gol preflight` do its job. Add to this list when a command is retired.
var removedCommands = []string{"gol init"}

// assertNamesNoRemovedCommand fails if s mentions a retired subcommand.
func assertNamesNoRemovedCommand(t *testing.T, what, s string) {
	t.Helper()
	for _, cmd := range removedCommands {
		if strings.Contains(s, cmd) {
			t.Errorf("%s names the removed command %q: %q", what, cmd, s)
		}
	}
}

// TestGeneratedProseNamesNoRemovedCommand pins the property that actually
// matters, rather than pinning the new strings themselves. Asserting a literal
// here would just be a second copy of the value it is meant to guard.
func TestGeneratedProseNamesNoRemovedCommand(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		text string
	}{
		{"GolemKeepLine", GolemKeepLine},
		{"CISchemaMarkerLine(fat)", CISchemaMarkerLine(CISchemaFat)},
		{"CISchemaMarkerLine(thin)", CISchemaMarkerLine(CISchemaThin)},
		{"addedTaskComment", addedTaskComment},
		{"sonar properties header", newSonarProperties("k", nil, "1.0.0")},
		{"OCI label block", strings.Join(insertLabelBlock(nil, []string{"LABEL a=b"}), "\n")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			assertNamesNoRemovedCommand(t, tt.name, tt.text)
		})
	}
}

// TestEmbeddedTemplatesNameNoRemovedCommand walks every embedded template. The
// case-by-case test above only covers strings built in Go; the defect this
// guards against was hardcoded prose in the templates, which no Go-side
// assertion would have reached.
func TestEmbeddedTemplatesNameNoRemovedCommand(t *testing.T) {
	t.Parallel()
	checked := 0
	err := fs.WalkDir(TemplatesFS, "templates", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, readErr := fs.ReadFile(TemplatesFS, path)
		if readErr != nil {
			return readErr
		}
		checked++
		assertNamesNoRemovedCommand(t, path, string(data))
		return nil
	})
	if err != nil {
		t.Fatalf("walking embedded templates: %v", err)
	}
	if checked == 0 {
		t.Fatal("no embedded template was read; the assertion ran vacuously")
	}
}

// TestTemplateKeepMarkersMatchDerivedLines guards the drift that caused this
// defect: three templates hardcoded a keep-marker line that the Go constants
// also defined, so the two copies were free to disagree — and did, for a whole
// major version. This asserts the templates agree with the code, without
// pinning either side's literal value.
func TestTemplateKeepMarkersMatchDerivedLines(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		template string
		want     string
	}{
		{"fat ci orchestrator (eject ci)", "templates/workflows/ci.yaml.tmpl", CIEjectedMarkerLine()},
		{"thin ci meta-workflow", "templates/workflows/ci.thin.yaml.tmpl", CISchemaMarkerLine(CISchemaThin)},
		{"github pages docs", "templates/docs/documentation.yaml.tmpl", GolemKeepLine},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			data, err := fs.ReadFile(TemplatesFS, tt.template)
			if err != nil {
				t.Fatalf("reading embedded %s: %v", tt.template, err)
			}
			got, ok := findKeepMarkerLine(string(data))
			if !ok {
				t.Fatalf("%s contains no %q line", tt.template, GolemKeepMarker)
			}
			if got != tt.want {
				t.Errorf("%s keep marker = %q, want %q (the template restates a line the Go "+
					"constants derive; update the template or derive it)", tt.template, got, tt.want)
			}
		})
	}
}

// findKeepMarkerLine returns the first line of content that begins with the
// keep-marker prefix.
//
// It deliberately scans the whole file rather than the keepMarkerScanLines
// window HasKeepMarker uses. That window applies to *rendered output*, and a
// template's marker need not sit within it in source: ci.yaml.tmpl opens with a
// comment block and an assignment that both collapse to nothing, placing the
// marker on line 1 only after rendering. Position in rendered output is
// verified at the golden layer, where it can be measured honestly.
func findKeepMarkerLine(content string) (string, bool) {
	for _, line := range strings.Split(content, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, GolemKeepMarker) {
			return trimmed, true
		}
	}
	return "", false
}

// TestKeepMarkerIsDetectedWhateverTheProse is the guarantee that makes rewording the
// prose safe: detection matches GolemKeepMarker, never the prose, so a file
// stays protected whatever follows the marker.
func TestKeepMarkerIsDetectedWhateverTheProse(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		line string
	}{
		{"unstamped line with other prose", otherProseKeepLine},
		{"thin-stamped line with other prose", otherProseStampLine},
		{"current unstamped line", GolemKeepLine},
		{"current thin-stamped line", CISchemaMarkerLine(CISchemaThin)},
		{"bare prefix only", GolemKeepMarker},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), "ci.yaml")
			original := tt.line + "\nname: user ci\n"
			if err := os.WriteFile(path, []byte(original), 0o644); err != nil {
				t.Fatalf("seeding %s: %v", path, err)
			}

			if !HasKeepMarker(path) {
				t.Fatalf("HasKeepMarker(%q) = false, want true; this marker is no longer detected", tt.line)
			}

			// The protection must hold end to end, not just in the predicate.
			if err := WriteFileSkipKept(path, "name: overwritten\n"); err != nil {
				t.Fatalf("WriteFileSkipKept: %v", err)
			}
			if got := readFileStr(t, path); got != original {
				t.Errorf("keep-marked file was overwritten:\ngot  %q\nwant %q", got, original)
			}

			// AddKeepMarker must not stack a second marker on top.
			added, err := AddKeepMarker(path)
			if err != nil {
				t.Fatalf("AddKeepMarker: %v", err)
			}
			if added {
				t.Errorf("AddKeepMarker added a duplicate marker to an already-marked file")
			}
		})
	}
}
