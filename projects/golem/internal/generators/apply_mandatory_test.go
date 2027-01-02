package generators

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// applyTestManifest builds a manifest exercising every apply decision: a
// mandatory section ("set-version"), a mandatory kind ("workflow"), a suggested
// section ("ci.yaml") and the default suggested policy for everything else. The
// changes carry no Since, so they always apply regardless of the on-disk marker
// version.
func applyTestManifest() *Manifest {
	return &Manifest{
		Schema:          severityManifestSchema,
		DefaultSeverity: SeveritySuggested,
		Changes: []Change{
			{ID: "mand-section", Severity: SeverityMandatory, Sections: []string{"set-version"}},
			{ID: "mand-kind", Severity: SeverityMandatory, Kinds: []string{"workflow"}},
			{ID: "sugg-section", Severity: SeveritySuggested, Sections: []string{"ci.yaml"}},
		},
	}
}

// predecessorMarked marks an on-disk fixture as generated under the tool's
// previous name: golem's own, yet neither kept nor sectioned.
const predecessorMarked = "# " + PreviousName + ":keep\n"

// readRepoFile reads a repo-relative file as a string, failing the test on error.
func readRepoFile(t *testing.T, root, rel string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, rel))
	if err != nil {
		t.Fatalf("read %s: %v", rel, err)
	}
	return string(data)
}

// TestApplyMandatoryPlan drives the core apply engine through every scenario in
// the F5 matrix: mandatory whole-file replace, mandatory in-place section
// replace (preserving user-owned content), suggested-skipped, owned-skipped and
// missing-skipped. Each case writes only under t.TempDir().
func TestApplyMandatoryPlan(t *testing.T) {
	const sectionPath = ".github/workflows/ci.yaml"

	// A sectioned file: user-owned raw lines surround a mandatory section
	// ("set-version") and a suggested section ("ci.yaml").
	expectedSet := section(t, "set-version", "5", "image: registry/v5\n")
	onDiskSet := section(t, "set-version", "5", "image: registry/OLD\n")
	expectedCI := section(t, "ci.yaml", "5", "timeout-minutes: 30\n")
	onDiskCI := section(t, "ci.yaml", "5", "timeout-minutes: 99\n")

	expectedSectioned := "header: golem\n" + expectedSet + "middle: golem\n" + expectedCI
	onDiskSectioned := "header: user-edit\n" + onDiskSet + "middle: user-edit\n" + onDiskCI
	// Mandatory set-version is forced to the reference; the suggested ci.yaml
	// section and every user-owned raw line are preserved verbatim.
	wantSectioned := "header: user-edit\n" + expectedSet + "middle: user-edit\n" + onDiskCI

	cases := []struct {
		name string
		// file is the rendered artifact. Mode is set EXPLICITLY on every
		// fixture, matching what RenderPlan really assigns: WriteModeCreate is
		// the zero WriteMode, so an omitted Mode declares the artifact a
		// user-owned scaffold seed that mandatory apply must never touch.
		// These fixtures previously relied on that zero value being
		// meaningless to drift detection, which it no longer is.
		file        RenderedFile
		onDisk      string // "" means the file is absent
		wantContent string // "" means the file must remain absent
		wantApplied *AppliedFile
	}{
		{
			name:        "mandatory whole-file replaced verbatim",
			file:        RenderedFile{Path: ".github/workflows/rel.yaml", Content: []byte("name: rel\nnew\n"), Kind: "workflow", Mode: WriteModeOverwriteGuarded},
			onDisk:      predecessorMarked + "name: rel\nold-tampered\n",
			wantContent: "name: rel\nnew\n",
			wantApplied: &AppliedFile{Path: ".github/workflows/rel.yaml", WholeFile: true},
		},
		{
			name:        "hand-written whole file left untouched even when mandatory",
			file:        RenderedFile{Path: ".github/workflows/hand.yaml", Content: []byte("name: golem\n"), Kind: "workflow", Mode: WriteModeOverwriteGuarded},
			onDisk:      "name: mine\n",
			wantContent: "name: mine\n",
		},
		{
			name:        "mandatory section replaced in place, user content preserved",
			file:        RenderedFile{Path: sectionPath, Content: []byte(expectedSectioned), Kind: "workflow", Mode: WriteModeOverwriteGuarded},
			onDisk:      onDiskSectioned,
			wantContent: wantSectioned,
			wantApplied: &AppliedFile{Path: sectionPath, Sections: []string{"set-version"}},
		},
		{
			name:        "suggested whole-file left untouched",
			file:        RenderedFile{Path: "taskfile.yml", Content: []byte("version: 3\nnew\n"), Kind: "taskfile", Mode: WriteModeMerge},
			onDisk:      "version: 3\nuser\n",
			wantContent: "version: 3\nuser\n",
			wantApplied: nil,
		},
		{
			name:        "owned file skipped even when mandatory",
			file:        RenderedFile{Path: ".github/workflows/own.yaml", Content: []byte("name: own\nnew\n"), Kind: "workflow", Owned: true, Mode: WriteModeOverwriteGuarded},
			onDisk:      GolemKeepLine + "\nname: own\nuser\n",
			wantContent: GolemKeepLine + "\nname: own\nuser\n",
			wantApplied: nil,
		},
		{
			name:        "missing file skipped",
			file:        RenderedFile{Path: ".github/workflows/missing.yaml", Content: []byte("name: m\n"), Kind: "workflow", Mode: WriteModeOverwriteGuarded},
			onDisk:      "",
			wantContent: "",
			wantApplied: nil,
		},
		{
			name:        "up-to-date file not reapplied",
			file:        RenderedFile{Path: ".github/workflows/clean.yaml", Content: []byte("name: clean\n"), Kind: "workflow", Mode: WriteModeOverwriteGuarded},
			onDisk:      "name: clean\n",
			wantContent: "name: clean\n",
			wantApplied: nil,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			if tc.onDisk != "" {
				writeRepoFile(t, root, tc.file.Path, tc.onDisk)
			}

			res, err := applyMandatoryPlan(root, []RenderedFile{tc.file}, applyTestManifest())
			if err != nil {
				t.Fatalf("applyMandatoryPlan: %v", err)
			}
			assertApplied(t, res, tc.wantApplied)

			if tc.wantContent == "" {
				if _, statErr := os.Stat(filepath.Join(root, tc.file.Path)); !os.IsNotExist(statErr) {
					t.Fatalf("expected %s to remain absent", tc.file.Path)
				}
				return
			}
			if got := readRepoFile(t, root, tc.file.Path); got != tc.wantContent {
				t.Errorf("on-disk content mismatch\n got: %q\nwant: %q", got, tc.wantContent)
			}
		})
	}
}

// assertApplied checks the single-file apply outcome against the expected
// AppliedFile (or nil for no change).
func assertApplied(t *testing.T, res *ApplyResult, want *AppliedFile) {
	t.Helper()
	if want == nil {
		if res.Changed() {
			t.Fatalf("expected no changes, got %v", res.Applied)
		}
		return
	}
	if len(res.Applied) != 1 {
		t.Fatalf("expected exactly one applied file, got %d: %v", len(res.Applied), res.Applied)
	}
	got := res.Applied[0]
	if got.Path != want.Path || got.WholeFile != want.WholeFile {
		t.Errorf("applied = %+v, want %+v", got, *want)
	}
	if strings.Join(got.Sections, ",") != strings.Join(want.Sections, ",") {
		t.Errorf("applied sections = %v, want %v", got.Sections, want.Sections)
	}
}

// TestApplyMandatoryIdempotent proves a second apply is a no-op and does not
// rewrite the file, for both the whole-file and section paths.
func TestApplyMandatoryIdempotent(t *testing.T) {
	sectionPath := ".github/workflows/ci.yaml"
	expected := "keep\n" + section(t, "set-version", "5", "image: registry/v5\n")
	drifted := "keep\n" + section(t, "set-version", "5", "image: OLD\n")

	cases := []struct {
		name    string
		file    RenderedFile
		onDisk  string
		wantWF  bool
		wantSec []string
	}{
		{
			name:   "whole file",
			file:   RenderedFile{Path: ".github/workflows/rel.yaml", Content: []byte("name: rel\nv2\n"), Kind: "workflow", Mode: WriteModeOverwriteGuarded},
			onDisk: predecessorMarked + "name: rel\nv1\n",
			wantWF: true,
		},
		{
			name:    "section",
			file:    RenderedFile{Path: sectionPath, Content: []byte(expected), Kind: "workflow", Mode: WriteModeOverwriteGuarded},
			onDisk:  drifted,
			wantSec: []string{"set-version"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			writeRepoFile(t, root, tc.file.Path, tc.onDisk)
			plan := []RenderedFile{tc.file}

			first, err := applyMandatoryPlan(root, plan, applyTestManifest())
			if err != nil {
				t.Fatalf("first apply: %v", err)
			}
			if !first.Changed() {
				t.Fatal("first apply made no changes")
			}
			afterFirst := readRepoFile(t, root, tc.file.Path)

			second, err := applyMandatoryPlan(root, plan, applyTestManifest())
			if err != nil {
				t.Fatalf("second apply: %v", err)
			}
			if second.Changed() {
				t.Errorf("second apply changed files: %v", second.Applied)
			}
			if afterSecond := readRepoFile(t, root, tc.file.Path); afterSecond != afterFirst {
				t.Errorf("second apply rewrote file:\n got: %q\nwant: %q", afterSecond, afterFirst)
			}
		})
	}
}

// TestApplyMandatoryEndToEnd exercises the public ApplyMandatory against a fully
// detected repo: it seeds the reference output, tampers a mandatory whole-file
// workflow, and confirms apply forces it back to the reference while leaving a
// suggested-kind artifact and a clean workflow untouched.
func TestApplyMandatoryEndToEnd(t *testing.T) {
	const version = "5.0.0"
	root, _ := buildDetectedRepo(t)

	expected, err := ExpectedOutputByPath(root, version)
	if err != nil {
		t.Fatalf("ExpectedOutputByPath: %v", err)
	}

	const workflow = ".github/workflows/ci.yaml"
	const suggested = "docs/archetypes/default.md" // kind "docs" -> default suggested
	ref := expected[workflow].Content
	if len(ref) == 0 {
		t.Fatalf("no expected content for %s", workflow)
	}
	// Seed the reference output, then tamper the mandatory workflow and the
	// suggested docs artifact.
	writeRepoFile(t, root, workflow, predecessorMarked+"name: tampered\n")
	writeRepoFile(t, root, suggested, "tampered docs\n")

	res, err := ApplyMandatory(root, version)
	if err != nil {
		t.Fatalf("ApplyMandatory: %v", err)
	}
	if !res.Changed() {
		t.Fatal("ApplyMandatory made no changes for a tampered mandatory workflow")
	}
	if got := readRepoFile(t, root, workflow); got != string(ref) {
		t.Errorf("mandatory workflow not forced to reference\n got: %q\nwant: %q", got, string(ref))
	}
	if got := readRepoFile(t, root, suggested); got != "tampered docs\n" {
		t.Errorf("suggested docs artifact was modified: %q", got)
	}

	// A second run is idempotent.
	rerun, err := ApplyMandatory(root, version)
	if err != nil {
		t.Fatalf("ApplyMandatory rerun: %v", err)
	}
	if rerun.Changed() {
		t.Errorf("rerun applied changes: %v", rerun.Applied)
	}
}

// TestApplyResultReporting locks the ApplyResult summary/warning surface handed
// to the update command.
func TestApplyResultReporting(t *testing.T) {
	empty := &ApplyResult{}
	if empty.Changed() {
		t.Error("empty result should report no change")
	}
	if len(empty.Warnings()) != 0 {
		t.Error("empty result should have no warnings")
	}
	if empty.Summary() != "No mandatory updates were required." {
		t.Errorf("empty summary = %q", empty.Summary())
	}

	res := &ApplyResult{Applied: []AppliedFile{
		{Path: "a.yaml", WholeFile: true},
		{Path: "b.yaml", Sections: []string{"set-version", "runner"}},
	}}
	if !res.Changed() {
		t.Fatal("result should report change")
	}
	warnings := res.Warnings()
	if len(warnings) != 2 {
		t.Fatalf("expected 2 warnings, got %d", len(warnings))
	}
	if !strings.Contains(warnings[0], "a.yaml") || !strings.Contains(warnings[0], "current golem template") {
		t.Errorf("whole-file warning unexpected: %q", warnings[0])
	}
	if !strings.Contains(warnings[1], "set-version, runner") {
		t.Errorf("section warning should name both sections: %q", warnings[1])
	}
	summary := res.Summary()
	for _, want := range []string{"2 file(s)", "1 whole-file", "2 section(s)"} {
		if !strings.Contains(summary, want) {
			t.Errorf("summary %q missing %q", summary, want)
		}
	}
}

// TestApplyResultPrintWarnings verifies the warnings and summary are emitted
// through the styled printer and that an empty result prints nothing.
func TestApplyResultPrintWarnings(t *testing.T) {
	var buf bytes.Buffer
	SetOutput(&buf)
	defer ResetOutput()

	(&ApplyResult{}).PrintWarnings()
	if buf.Len() != 0 {
		t.Errorf("empty result printed %q", buf.String())
	}

	res := &ApplyResult{Applied: []AppliedFile{{Path: "x.yaml", Sections: []string{"set-version"}}}}
	res.PrintWarnings()
	out := buf.String()
	if !strings.Contains(out, "x.yaml") || !strings.Contains(out, "set-version") {
		t.Errorf("printed warnings missing detail: %q", out)
	}
	if !strings.Contains(out, "Applied mandatory updates") {
		t.Errorf("printed output missing summary: %q", out)
	}
}
