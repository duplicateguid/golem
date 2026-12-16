package generators

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// wrapAt renders a managed-section block whose begin/end markers carry the given
// indentation, mirroring how the taskfile generator emits indented markers. The
// captured beginRaw/endRaw therefore include that indentation, so a migration
// round-trip reproduces indented markers byte-for-byte.
func wrapAt(indent, name, version, body string) string {
	return indent + SectionBeginMarker(MarkerStyleHash, name, version) + "\n" +
		body + indent + SectionEndMarker(MarkerStyleHash, name) + "\n"
}

// TestLineAlignedIndex covers the line-boundary substring search that guards
// against wrapping a coincidental mid-line match.
func TestLineAlignedIndex(t *testing.T) {
	cases := []struct {
		name    string
		content string
		body    string
		want    int
	}{
		{name: "match at start", content: "abc\ndef\n", body: "abc\n", want: 0},
		{name: "match after newline", content: "abc\ndef\n", body: "def\n", want: 4},
		{name: "absent", content: "abc\ndef\n", body: "xyz\n", want: -1},
		{name: "mid-line occurrence is skipped", content: "prefixbody\nbody\n", body: "body\n", want: 11},
		{name: "only mid-line occurrence yields no match", content: "prefixbody\n", body: "body\n", want: -1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := lineAlignedIndex(tc.content, tc.body); got != tc.want {
				t.Errorf("lineAlignedIndex = %d, want %d", got, tc.want)
			}
		})
	}
}

// TestWrapSectionBody proves a located body is spliced with the exact marker
// lines and that an empty or absent body is left untouched.
func TestWrapSectionBody(t *testing.T) {
	sec := expectedMarkerSection{
		name:     "build-projects",
		beginRaw: "    # golem:generated build-projects 5\n",
		endRaw:   "    # golem:generated-end build-projects\n",
		body:     "    desc: Build\n",
	}
	content := "tasks:\n  build-projects:\n    desc: Build\n  other:\n    desc: x\n"

	got, ok := wrapSectionBody(content, sec)
	if !ok {
		t.Fatal("expected the body to be wrapped")
	}
	want := "tasks:\n  build-projects:\n" + sec.beginRaw + sec.body + sec.endRaw + "  other:\n    desc: x\n"
	if got != want {
		t.Errorf("wrapSectionBody = %q, want %q", got, want)
	}

	if _, ok := wrapSectionBody(content, expectedMarkerSection{body: ""}); ok {
		t.Error("an empty body must never match")
	}
	if _, ok := wrapSectionBody(content, expectedMarkerSection{body: "absent\n"}); ok {
		t.Error("an absent body must not match")
	}
}

// TestExpectedMarkerSections proves the reference-render parser captures every
// section with its exact marker lines, and returns none for marker-free content.
func TestExpectedMarkerSections(t *testing.T) {
	content := "head\n" + section(t, "a", "5", "body-a\n") + "mid\n" + section(t, "b", "5", "body-b\n")
	got := expectedMarkerSections([]byte(content), MarkerStyleHash)
	if len(got) != 2 {
		t.Fatalf("got %d sections, want 2", len(got))
	}
	if got[0].name != "a" || got[1].name != "b" {
		t.Errorf("section order = %q,%q; want a,b", got[0].name, got[1].name)
	}
	if got[0].body != "body-a\n" {
		t.Errorf("section a body = %q, want %q", got[0].body, "body-a\n")
	}
	if got[0].beginRaw != "# golem:generated a 5\n" {
		t.Errorf("section a beginRaw = %q", got[0].beginRaw)
	}

	if none := expectedMarkerSections([]byte("just text\nno markers\n"), MarkerStyleHash); none != nil {
		t.Errorf("marker-free content should yield no sections, got %v", none)
	}
}

// TestHasSectionMarker distinguishes marked from unmarked content.
func TestHasSectionMarker(t *testing.T) {
	marked := "tasks:\n" + section(t, "a", "5", "body\n")
	if !hasSectionMarker(marked, MarkerStyleHash) {
		t.Error("marked content should report a marker")
	}
	if hasSectionMarker("tasks:\n  a:\n    desc: x\n", MarkerStyleHash) {
		t.Error("unmarked content should report no marker")
	}
}

// TestMigrationResultAccounting checks the summary accessors.
func TestMigrationResultAccounting(t *testing.T) {
	empty := &MigrationResult{}
	if empty.Changed() || empty.SectionCount() != 0 {
		t.Error("empty result should be unchanged with zero sections")
	}
	res := &MigrationResult{Migrated: []MigratedFile{
		{Path: "taskfile.yml", Sections: []string{"build-projects", "clean-projects"}},
		{Path: "b", Sections: []string{"x"}},
	}}
	if !res.Changed() {
		t.Error("non-empty result should report Changed")
	}
	if got := res.SectionCount(); got != 3 {
		t.Errorf("SectionCount = %d, want 3", got)
	}
}

// TestKeptUnits checks that a unit the render left unmarked is reported as kept,
// while a marked unit and a unit the user owns elsewhere (ejected) are not.
func TestKeptUnits(t *testing.T) {
	rf := RenderedFile{Units: []RenderedUnit{
		{Name: "a", Managed: true}, {Name: "b", Managed: true},
		{Name: "c", Managed: true}, {Name: "ejected", Managed: true, Owned: true},
	}}
	cases := []struct {
		name     string
		rendered []expectedMarkerSection
		want     []string
	}{
		{name: "all marked", rendered: []expectedMarkerSection{{name: "a"}, {name: "b"}, {name: "c"}}, want: nil},
		{name: "some kept", rendered: []expectedMarkerSection{{name: "b"}}, want: []string{"a", "c"}},
		{name: "none marked", rendered: nil, want: []string{"a", "b", "c"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := keptUnits(rf, tc.rendered); strings.Join(got, ",") != strings.Join(tc.want, ",") {
				t.Errorf("keptUnits = %v, want %v", got, tc.want)
			}
		})
	}
}

// TestMigrateFileMarkers drives the file-level migration decision across the
// full scenario matrix: an unmarked file is migrated, an already-marked file and
// a golem:keep file are left untouched, a partial match wraps only what it can,
// and a marker-free reference render (whole-file artifact) is skipped. Every
// filesystem path is under t.TempDir().
func TestMigrateFileMarkers(t *testing.T) {
	const path = "taskfile.yml"
	buildA := wrapAt(taskBodyIndent, "build-projects", "5", taskBodyIndent+"desc: Build\n")
	cleanA := wrapAt(taskBodyIndent, "clean-projects", "5", taskBodyIndent+"desc: Clean\n")
	expected := "version: '3'\ntasks:\n  build-projects:\n" + buildA + "  clean-projects:\n" + cleanA
	unmarked := stripSectionMarkerLines(expected, MarkerStyleHash)

	cases := []struct {
		name         string
		onDisk       string   // "" means the file is absent
		writeFile    bool     // whether to create the on-disk file
		content      string   // reference-render content
		owned        bool     // golem:keep whole-file ownership
		wantSections []string // sections expected to be wrapped
		wantContent  string   // expected on-disk content afterwards ("" = unchanged/absent)
	}{
		{
			name:         "unmarked repo is fully migrated",
			onDisk:       unmarked,
			writeFile:    true,
			content:      expected,
			wantSections: []string{"build-projects", "clean-projects"},
			wantContent:  expected,
		},
		{
			name:        "already-marked file is a no-op",
			onDisk:      expected,
			writeFile:   true,
			content:     expected,
			wantContent: expected,
		},
		{
			name:      "golem:keep file is never touched",
			onDisk:    unmarked,
			writeFile: true,
			content:   expected,
			owned:     true,
			// wantSections nil, wantContent asserts the unmarked bytes survive.
			wantContent: unmarked,
		},
		{
			name: "partial match wraps only the located section",
			onDisk: strings.Replace(unmarked,
				taskBodyIndent+"desc: Clean\n", taskBodyIndent+"desc: Clean up EDITED\n", 1),
			writeFile:    true,
			content:      expected,
			wantSections: []string{"build-projects"},
		},
		{
			name:      "missing file is skipped",
			writeFile: false,
			content:   expected,
		},
		{
			name:        "marker-free reference render is skipped",
			onDisk:      "FROM scratch\n",
			writeFile:   true,
			content:     "name: ci\non: push\n",
			wantContent: "FROM scratch\n",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			if tc.writeFile {
				writeRepoFile(t, root, path, tc.onDisk)
			}
			res := &MigrationResult{}
			rf := RenderedFile{Path: path, Content: []byte(tc.content), Owned: tc.owned}
			if err := migrateFileMarkers(root, rf, res); err != nil {
				t.Fatalf("migrateFileMarkers: %v", err)
			}
			assertMigratedSections(t, res, tc.wantSections, path)
			assertOnDisk(t, root, path, tc.writeFile, tc.wantContent)

			if tc.name == "partial match wraps only the located section" {
				got := readRepoFile(t, root, path)
				if !strings.Contains(got, "golem:generated build-projects") {
					t.Error("expected build-projects to be wrapped")
				}
				if strings.Contains(got, "golem:generated clean-projects") {
					t.Error("the edited clean-projects section must be left conservative")
				}
			}
		})
	}
}

// assertMigratedSections asserts the recorded migration matches the expected
// wrapped section names for path (or records nothing when none is expected).
func assertMigratedSections(t *testing.T, res *MigrationResult, want []string, path string) {
	t.Helper()
	if len(want) == 0 {
		if res.Changed() {
			t.Errorf("expected no migration, got %+v", res.Migrated)
		}
		return
	}
	if len(res.Migrated) != 1 || res.Migrated[0].Path != path {
		t.Fatalf("expected one migrated file %q, got %+v", path, res.Migrated)
	}
	got := strings.Join(res.Migrated[0].Sections, ",")
	if got != strings.Join(want, ",") {
		t.Errorf("migrated sections = %q, want %q", got, strings.Join(want, ","))
	}
}

// assertOnDisk asserts the file content after migration. When wantContent is
// empty and the file was never written, it asserts the file is still absent.
func assertOnDisk(t *testing.T, root, path string, existed bool, wantContent string) {
	t.Helper()
	full := filepath.Join(root, path)
	if !existed {
		if _, err := os.Stat(full); !os.IsNotExist(err) {
			t.Errorf("expected %s to remain absent (err=%v)", path, err)
		}
		return
	}
	if wantContent == "" {
		return
	}
	if got := readRepoFile(t, root, path); got != wantContent {
		t.Errorf("on-disk content = %q, want %q", got, wantContent)
	}
}

// TestMigrateMarkersIdempotent proves a second migration pass over an
// already-migrated tree writes nothing further.
func TestMigrateMarkersIdempotent(t *testing.T) {
	const path = "taskfile.yml"
	body := taskBodyIndent + "desc: Build\n"
	expected := "tasks:\n  build-projects:\n" + wrapAt(taskBodyIndent, "build-projects", "5", body)
	unmarked := stripSectionMarkerLines(expected, MarkerStyleHash)

	root := t.TempDir()
	writeRepoFile(t, root, path, unmarked)
	rf := RenderedFile{Path: path, Content: []byte(expected)}

	first := &MigrationResult{}
	if err := migrateFileMarkers(root, rf, first); err != nil {
		t.Fatalf("first migration: %v", err)
	}
	if !first.Changed() {
		t.Fatal("first pass should have migrated the file")
	}
	afterFirst := readRepoFile(t, root, path)

	second := &MigrationResult{}
	if err := migrateFileMarkers(root, rf, second); err != nil {
		t.Fatalf("second migration: %v", err)
	}
	if second.Changed() {
		t.Errorf("second pass should be a no-op, got %+v", second.Migrated)
	}
	if got := readRepoFile(t, root, path); got != afterFirst {
		t.Errorf("re-run changed content:\n got %q\nwant %q", got, afterFirst)
	}
}

// TestMigrateMarkersForContext exercises the render-backed entrypoint end to end
// against a detected repo: it strips the markers the taskfile generator would
// emit, writes the pre-marker file, migrates, and proves the file becomes
// byte-identical to the reference render and is section-drift-clean.
func TestMigrateMarkersForContext(t *testing.T) {
	root, ctx := buildDetectedRepo(t)

	expected := renderedContent(t, ctx, "taskfile.yml")
	if !hasSectionMarker(string(expected), MarkerStyleHash) {
		t.Skip("taskfile render carries no section markers in this build")
	}
	unmarked := stripSectionMarkerLines(string(expected), MarkerStyleHash)
	writeRepoFile(t, root, "taskfile.yml", unmarked)

	res, err := MigrateMarkersForContext(ctx)
	if err != nil {
		t.Fatalf("MigrateMarkersForContext: %v", err)
	}
	if !res.Changed() {
		t.Fatal("expected the pre-marker taskfile to be migrated")
	}

	// Re-render against the now-migrated tree: the taskfile must be up to date.
	migrated := readRepoFile(t, root, "taskfile.yml")
	reExpected := renderedContent(t, ctx, "taskfile.yml")
	if migrated != string(reExpected) {
		t.Errorf("migrated taskfile is not byte-identical to the reference render")
	}
}

// renderedContent renders the plan for ctx and returns the byte-exact content of
// the artifact at the given repo-relative path, failing if it is absent.
func renderedContent(t *testing.T, ctx *WizardContext, path string) []byte {
	t.Helper()
	plan, err := RenderPlan(ctx)
	if err != nil {
		t.Fatalf("RenderPlan: %v", err)
	}
	for i := range plan {
		if plan[i].Path == path {
			return plan[i].Content
		}
	}
	t.Fatalf("render plan has no %s", path)
	return nil
}
