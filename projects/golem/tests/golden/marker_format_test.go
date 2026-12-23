//go:build golden && linux

package golden

import (
	"fmt"
	"strings"
	"testing"
)

// The `golem:generated` marker format is the contract every managed
// region depends on: the drift reconciler locates managed content by parsing
// these markers, so a malformed or unbalanced marker is not a cosmetic defect —
// it silently changes which bytes golem believes it owns.
//
// The per-file goldens pin the marker format only for the handful of paths
// listed in a driver's checkFiles. A generator that emitted a malformed marker
// into any *other* file would go completely undetected. These tests close that
// gap by asserting the invariants structurally, across every file `generate
// all` writes, whether or not a golden pins it.

// markerKind classifies a line's golem marker, if any.
type markerKind int

const (
	markerNone markerKind = iota
	markerBegin
	markerEnd
	markerKeep
)

// marker is one parsed marker occurrence.
type marker struct {
	kind    markerKind
	name    string
	version string
	line    int
	text    string
}

// parseMarkerLine classifies a single line. Marker comments are always `#`
// prefixed in the formats golem emits; a line carrying the marker token
// without that prefix is reported as malformed by the caller.
func parseMarkerLine(line string, lineNo int) (marker, bool) {
	trimmed := strings.TrimSpace(line)
	if !strings.Contains(trimmed, "golem:generated") && !strings.Contains(trimmed, "golem:keep") {
		return marker{}, false
	}
	m := marker{line: lineNo, text: trimmed}
	fields := strings.Fields(trimmed)
	switch {
	case len(fields) >= 2 && fields[0] == "#" && fields[1] == "golem:generated-end":
		m.kind = markerEnd
		if len(fields) >= 3 {
			m.name = fields[2]
		}
	case len(fields) >= 2 && fields[0] == "#" && fields[1] == "golem:generated":
		m.kind = markerBegin
		if len(fields) >= 3 {
			m.name = fields[2]
		}
		if len(fields) >= 4 {
			m.version = fields[3]
		}
	case len(fields) >= 2 && fields[0] == "#" && fields[1] == "golem:keep":
		m.kind = markerKeep
	default:
		m.kind = markerNone
	}
	return m, true
}

// collectMarkers parses every marker in content.
func collectMarkers(content string) []marker {
	var out []marker
	for i, line := range strings.Split(content, "\n") {
		if m, ok := parseMarkerLine(line, i+1); ok {
			out = append(out, m)
		}
	}
	return out
}

// checkMarkerPairing verifies begin/end markers nest as a flat, balanced,
// correctly-named sequence and reports every violation.
func checkMarkerPairing(markers []marker) []string {
	var problems []string
	var openName string
	var openLine int
	for _, m := range markers {
		switch m.kind {
		case markerNone:
			problems = append(problems, fmt.Sprintf(
				"line %d: malformed marker %q (expected `# golem:generated <name> <version>`, "+
					"`# golem:generated-end <name>` or `# golem:keep ...`)", m.line, m.text))
		case markerKeep:
			// A keep marker is standalone and carries no pairing obligation.
		case markerBegin:
			problems = append(problems, checkBegin(m, openName, openLine)...)
			openName, openLine = m.name, m.line
		case markerEnd:
			problems = append(problems, checkEnd(m, openName)...)
			openName, openLine = "", 0
		}
	}
	if openName != "" {
		problems = append(problems, fmt.Sprintf(
			"line %d: begin marker %q is never closed by `# golem:generated-end %s`",
			openLine, openName, openName))
	}
	return problems
}

// checkBegin validates one begin marker against the currently open section.
func checkBegin(m marker, openName string, openLine int) []string {
	var problems []string
	if openName != "" {
		problems = append(problems, fmt.Sprintf(
			"line %d: begin marker %q opens while %q (line %d) is still open; sections must not nest",
			m.line, m.name, openName, openLine))
	}
	if m.name == "" {
		problems = append(problems, fmt.Sprintf("line %d: begin marker has no section name: %q", m.line, m.text))
	}
	if m.version == "" {
		problems = append(problems, fmt.Sprintf(
			"line %d: begin marker %q carries no version stamp; the format is "+
				"`# golem:generated <name> <version>`", m.line, m.name))
	}
	return problems
}

// checkEnd validates one end marker against the currently open section.
func checkEnd(m marker, openName string) []string {
	var problems []string
	switch {
	case openName == "":
		problems = append(problems, fmt.Sprintf(
			"line %d: end marker %q has no matching begin marker", m.line, m.name))
	case m.name != openName:
		problems = append(problems, fmt.Sprintf(
			"line %d: end marker %q does not match the open begin marker %q", m.line, m.name, openName))
	}
	if m.name == "" {
		problems = append(problems, fmt.Sprintf("line %d: end marker has no section name: %q", m.line, m.text))
	}
	return problems
}

// TestGeneratedMarkerFormatIsWellFormed runs `generate all` over a rich repo
// and asserts the marker invariants on every file it produces.
//
// Regression caught: any generator that emits an unbalanced marker pair, a
// begin/end name mismatch, a nested section, a begin marker missing its version
// stamp, or a marker whose comment prefix drifts away from `#`. None of these
// are caught by the per-file goldens for files those goldens do not list.
func TestGeneratedMarkerFormatIsWellFormed(t *testing.T) {
	t.Parallel()
	fixture := repoFixture{
		versionYAML: "major: 1\nminor: 0\npatch: 0\n",
		dirs:        []string{"projects/api", "projects/web", "helm-charts/my-chart", "images/runner"},
		files: map[string]string{
			"projects/api/go.mod":             goGoMod,
			"projects/web/package.json":       "{\n  \"name\": \"web\",\n  \"version\": \"1.0.0\"\n}\n",
			"projects/web/pnpm-lock.yaml":     "lockfileVersion: \"9.0\"\n",
			"helm-charts/my-chart/Chart.yaml": "apiVersion: v2\nname: my-chart\nversion: 1.0.0\n",
			"images/runner/Dockerfile":        "FROM scratch\n",
		},
		remoteURL: "https://github.com/duplicateguid/example.git",
	}
	dir := fixture.scaffold(t)
	if out, code := runGolemWithExit(t, dir, "generate", "all"); code != 0 {
		t.Fatalf("generate all exited with %d:\n%s", code, out)
	}

	checked := 0
	tree := snapshotTree(t, dir)
	for _, rel := range sortedKeys(tree) {
		content := tree[rel]
		if content == dirMarker {
			continue
		}
		markers := collectMarkers(content)
		if len(markers) == 0 {
			continue
		}
		checked++
		for _, problem := range checkMarkerPairing(markers) {
			t.Errorf("%s: %s", rel, problem)
		}
	}
	if checked == 0 {
		t.Fatal("no generated file contained a golem marker; the assertion ran vacuously")
	}
}

// TestCheckMarkerPairing exercises the validator itself against hand-built
// malformed inputs. Without this, a validator that silently accepted everything
// would make the test above pass vacuously — the same class of defect this PR
// fixes in TestMain.
func TestCheckMarkerPairing(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		content string
		wantErr string
	}{
		{
			name:    "balanced pair is accepted",
			content: "# golem:generated build-api 5\nbody\n# golem:generated-end build-api\n",
		},
		{
			name:    "keep marker alone is accepted",
			content: "# golem:keep ci-schema=2 — golem will not overwrite this file\n",
		},
		{
			name:    "unclosed begin is rejected",
			content: "# golem:generated build-api 5\nbody\n",
			wantErr: "is never closed",
		},
		{
			name:    "end without begin is rejected",
			content: "body\n# golem:generated-end build-api\n",
			wantErr: "no matching begin marker",
		},
		{
			name:    "name mismatch is rejected",
			content: "# golem:generated build-api 5\n# golem:generated-end build-web\n",
			wantErr: "does not match the open begin marker",
		},
		{
			name:    "missing version stamp is rejected",
			content: "# golem:generated build-api\n# golem:generated-end build-api\n",
			wantErr: "carries no version stamp",
		},
		{
			name:    "nested sections are rejected",
			content: "# golem:generated outer 5\n# golem:generated inner 5\n",
			wantErr: "sections must not nest",
		},
		{
			name:    "non-hash comment prefix is rejected",
			content: "// golem:generated build-api 5\n",
			wantErr: "malformed marker",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			problems := checkMarkerPairing(collectMarkers(tt.content))
			if tt.wantErr == "" {
				if len(problems) != 0 {
					t.Fatalf("checkMarkerPairing() = %v, want no problems", problems)
				}
				return
			}
			if len(problems) == 0 {
				t.Fatalf("checkMarkerPairing() reported no problems, want one containing %q", tt.wantErr)
			}
			if !strings.Contains(strings.Join(problems, "\n"), tt.wantErr) {
				t.Errorf("checkMarkerPairing() = %v, want a problem containing %q", problems, tt.wantErr)
			}
		})
	}
}
