package generators

import (
	"testing"
)

// cleanExpectedByPath renders the expected output for a fresh detected repo and
// keys it by path, so a test can obtain the byte-exact reference content of an
// artifact independent of any on-disk state.
func cleanExpectedByPath(t *testing.T) map[string]ExpectedFile {
	t.Helper()
	root, _ := buildDetectedRepo(t)
	byPath, err := ExpectedOutputByPath(root, "5.0.0")
	if err != nil {
		t.Fatalf("ExpectedOutputByPath: %v", err)
	}
	return byPath
}

// findDrift returns the FileDrift for path in the report.
func findDrift(report *DriftReport, path string) (FileDrift, bool) {
	for i := range report.Files {
		if report.Files[i].Path == path {
			return report.Files[i], true
		}
	}
	return FileDrift{}, false
}

// TestDetectDriftFileStates drives the whole-file classifier through every
// DriftState against a generated artifact whose expected content carries no
// `golem:keep` marker, so writing the reference bytes back yields an
// up-to-date (not owned) verdict.
func TestDetectDriftFileStates(t *testing.T) {
	const wf = "docs/layouts/partials/docs/sidebar.html"
	want := cleanExpectedByPath(t)[wf].Content
	if len(want) == 0 {
		t.Fatalf("no expected content for %s", wf)
	}

	cases := []struct {
		name      string
		setup     func(t *testing.T, root string)
		wantState DriftState
		drifted   bool
	}{
		{
			name:      "missing file drifts",
			setup:     func(_ *testing.T, _ string) {},
			wantState: DriftMissing,
			drifted:   true,
		},
		{
			name:      "up-to-date file does not drift",
			setup:     func(t *testing.T, root string) { writeRepoFile(t, root, wf, string(want)) },
			wantState: DriftUpToDate,
			drifted:   false,
		},
		{
			name: "stale prior render drifts",
			setup: func(t *testing.T, root string) {
				writeRepoFile(t, root, wf, previousNameFiles(t)[wf])
			},
			wantState: DriftModified,
			drifted:   true,
		},
		{
			name:      "customised docs file is owned",
			setup:     func(t *testing.T, root string) { writeRepoFile(t, root, wf, "tampered content\n") },
			wantState: DriftOwned,
			drifted:   false,
		},
		{
			name:      "owned file is skipped",
			setup:     func(t *testing.T, root string) { writeRepoFile(t, root, wf, GolemKeepLine+"\ntampered\n") },
			wantState: DriftOwned,
			drifted:   false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root, ctx := buildDetectedRepo(t)
			tc.setup(t, root)

			report, err := DetectDriftForContext(ctx)
			if err != nil {
				t.Fatalf("DetectDriftForContext: %v", err)
			}
			fd, ok := findDrift(report, wf)
			if !ok {
				t.Fatalf("path %q absent from drift report", wf)
			}
			if fd.State != tc.wantState {
				t.Errorf("State = %v, want %v", fd.State, tc.wantState)
			}
			if fd.Drifted() != tc.drifted {
				t.Errorf("Drifted() = %v, want %v", fd.Drifted(), tc.drifted)
			}
			if len(fd.Expected) == 0 {
				t.Errorf("expected non-empty Expected bytes for %q", wf)
			}
		})
	}
}

// TestDetectDriftReadOnlyPreservesTree proves DetectDrift performs zero writes
// by scanning a read-only tree and asserting it is unchanged afterwards.
func TestDetectDriftReadOnlyPreservesTree(t *testing.T) {
	root, _ := buildDetectedRepo(t)
	before := snapshotTree(t, root)

	restore := makeTreeReadOnly(t, root)
	defer restore()

	report, err := DetectDrift(root, "5.0.0")
	if err != nil {
		t.Fatalf("DetectDrift: %v", err)
	}
	if len(report.Files) == 0 {
		t.Fatal("DetectDrift returned no files")
	}

	restore()
	after := snapshotTree(t, root)
	assertSnapshotsEqual(t, before, after)
}

// TestDetectDriftReportHelpers checks HasDrift and Drifted against a report with
// a mix of states.
func TestDetectDriftReportHelpers(t *testing.T) {
	report := &DriftReport{Files: []FileDrift{
		{Path: "a", State: DriftUpToDate},
		{Path: "b", State: DriftOwned},
		{Path: "c", State: DriftMissing},
		{Path: "d", State: DriftModified},
	}}

	if !report.HasDrift() {
		t.Fatal("HasDrift() = false, want true")
	}
	drifted := report.Drifted()
	if len(drifted) != 2 {
		t.Fatalf("Drifted() returned %d files, want 2", len(drifted))
	}
	if drifted[0].Path != "c" || drifted[1].Path != "d" {
		t.Errorf("Drifted() = %v, want [c d]", []string{drifted[0].Path, drifted[1].Path})
	}

	clean := &DriftReport{Files: []FileDrift{
		{Path: "a", State: DriftUpToDate},
		{Path: "b", State: DriftOwned},
	}}
	if clean.HasDrift() {
		t.Error("HasDrift() = true for a clean report, want false")
	}
	if len(clean.Drifted()) != 0 {
		t.Error("Drifted() should be empty for a clean report")
	}
}

// section builds a canonical managed-section block in hash marker style.
func section(t *testing.T, name, version, content string) string {
	t.Helper()
	return RenderSection(MarkerStyleHash, ManagedSection{Name: name, Version: version, Content: content})
}

// TestDiffSections drives the per-section classifier through every
// SectionDriftKind plus the no-markers whole-file fallback.
func TestDiffSections(t *testing.T) {
	const path = "taskfile.yml" // hash marker style

	cases := []struct {
		name      string
		expected  string
		actual    string
		wantNil   bool
		wantName  string
		wantKind  SectionDriftKind
		wantCount int
	}{
		{
			name:     "no markers falls back to whole file",
			expected: "plain: expected\n",
			actual:   "plain: actual\n",
			wantNil:  true,
		},
		{
			name:      "section up-to-date",
			expected:  section(t, "build", "5", "cmd: go build\n"),
			actual:    section(t, "build", "5", "cmd: go build\n"),
			wantName:  "build",
			wantKind:  SectionUpToDate,
			wantCount: 1,
		},
		{
			name:      "section modified",
			expected:  section(t, "build", "5", "cmd: go build ./...\n"),
			actual:    section(t, "build", "5", "cmd: go build\n"),
			wantName:  "build",
			wantKind:  SectionModified,
			wantCount: 1,
		},
		{
			name:      "section added",
			expected:  section(t, "build", "5", "cmd: go build\n"),
			actual:    "plain: no sections\n",
			wantName:  "build",
			wantKind:  SectionAdded,
			wantCount: 1,
		},
		{
			name:      "section removed",
			expected:  "plain: no sections\n",
			actual:    section(t, "build", "5", "cmd: go build\n"),
			wantName:  "build",
			wantKind:  SectionRemoved,
			wantCount: 1,
		},
		{
			// A line the user added inside the markers is a documented feature
			// of the managed block, not drift. Classifying it as modified would
			// nag such a repo on every command forever.
			name:      "extra line inside the markers is up-to-date",
			expected:  section(t, "build", "5", "cmd: go build\n"),
			actual:    section(t, "build", "5", "cmd: go build\nsilent: true\n"),
			wantName:  "build",
			wantKind:  SectionUpToDate,
			wantCount: 1,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			reference := coalesceSections(ParseManagedSections(tc.expected, MarkerStyleForFilename(path)))
			got := diffSections(path, reference, []byte(tc.actual), nil)
			if tc.wantNil {
				if got != nil {
					t.Fatalf("diffSections = %v, want nil (whole-file fallback)", got)
				}
				return
			}
			if len(got) != tc.wantCount {
				t.Fatalf("diffSections returned %d sections, want %d", len(got), tc.wantCount)
			}
			sd := got[0]
			if sd.Name != tc.wantName {
				t.Errorf("Name = %q, want %q", sd.Name, tc.wantName)
			}
			if sd.Kind != tc.wantKind {
				t.Errorf("Kind = %v, want %v", sd.Kind, tc.wantKind)
			}
			if sd.Drifted() != (tc.wantKind != SectionUpToDate) {
				t.Errorf("Drifted() = %v for kind %v", sd.Drifted(), sd.Kind)
			}
		})
	}
}

// TestDriftStateString and TestSectionDriftKindString lock the stable string
// identifiers, including the unknown fallback.
func TestDriftStateString(t *testing.T) {
	cases := []struct {
		state DriftState
		want  string
	}{
		{DriftUpToDate, "up-to-date"},
		{DriftMissing, "missing"},
		{DriftModified, "modified"},
		{DriftOwned, "owned-skipped"},
		{DriftState(99), "unknown"},
	}
	for _, tc := range cases {
		if got := tc.state.String(); got != tc.want {
			t.Errorf("DriftState(%d).String() = %q, want %q", tc.state, got, tc.want)
		}
	}
}

func TestSectionDriftKindString(t *testing.T) {
	cases := []struct {
		kind SectionDriftKind
		want string
	}{
		{SectionUpToDate, "up-to-date"},
		{SectionAdded, "added"},
		{SectionRemoved, "removed"},
		{SectionModified, "modified"},
		{SectionDriftKind(99), "unknown"},
	}
	for _, tc := range cases {
		if got := tc.kind.String(); got != tc.want {
			t.Errorf("SectionDriftKind(%d).String() = %q, want %q", tc.kind, got, tc.want)
		}
	}
}
