package generators

import (
	"path/filepath"
	"sort"
	"testing"
)

// TestExpectedOutputProjectsRenderPlan verifies that ExpectedOutputForContext is
// a faithful, drift-focused projection of RenderPlan: every rendered path is
// present with byte-exact Content and matching ownership, sorted by Path.
func TestExpectedOutputProjectsRenderPlan(t *testing.T) {
	root, ctx := buildDetectedRepo(t)

	// Seed a kept workflow so ownership is surfaced through the projection.
	writeRepoFile(t, root, filepath.Join(".github", "workflows", "ci.yaml"),
		GolemKeepLine+"\nname: ci\n")

	plan, err := RenderPlan(ctx)
	if err != nil {
		t.Fatalf("RenderPlan: %v", err)
	}

	files, err := ExpectedOutputForContext(ctx)
	if err != nil {
		t.Fatalf("ExpectedOutputForContext: %v", err)
	}

	if len(files) != len(plan) {
		t.Fatalf("ExpectedOutput returned %d files, RenderPlan returned %d", len(files), len(plan))
	}

	// Build a path-keyed view of the plan for comparison.
	want := make(map[string]RenderedFile, len(plan))
	for _, rf := range plan {
		want[rf.Path] = rf
	}

	for _, f := range files {
		rf, ok := want[f.Path]
		if !ok {
			t.Errorf("ExpectedOutput has path %q absent from RenderPlan", f.Path)
			continue
		}
		if string(f.Content) != string(rf.Content) {
			t.Errorf("path %q: content mismatch with RenderPlan", f.Path)
		}
		if f.Owned != rf.Owned {
			t.Errorf("path %q: Owned = %v, want %v", f.Path, f.Owned, rf.Owned)
		}
	}
}

// TestExpectedOutputSortedByPath asserts the projection is deterministically
// ordered by Path.
func TestExpectedOutputSortedByPath(t *testing.T) {
	_, ctx := buildDetectedRepo(t)

	files, err := ExpectedOutputForContext(ctx)
	if err != nil {
		t.Fatalf("ExpectedOutputForContext: %v", err)
	}
	if len(files) == 0 {
		t.Fatal("ExpectedOutput returned no files")
	}

	paths := make([]string, len(files))
	for i, f := range files {
		paths[i] = f.Path
	}
	if !sort.StringsAreSorted(paths) {
		t.Errorf("ExpectedOutput paths are not sorted: %v", paths)
	}
}

// TestExpectedOutputSurfacesOwnership drives ExpectedOutput through both the
// owned and unowned cases via a table over a shared detected repo.
func TestExpectedOutputSurfacesOwnership(t *testing.T) {
	root, _ := buildDetectedRepo(t)
	writeRepoFile(t, root, filepath.Join(".github", "workflows", "ci.yaml"),
		GolemKeepLine+"\nname: ci\n")

	byPath, err := ExpectedOutputByPath(root, "5.0.0")
	if err != nil {
		t.Fatalf("ExpectedOutputByPath: %v", err)
	}

	cases := []struct {
		name      string
		path      string
		wantOwned bool
	}{
		{"kept workflow is owned", filepath.Join(".github", "workflows", "ci.yaml"), true},
		{"taskfile is not owned", "taskfile.yml", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f, ok := byPath[tc.path]
			if !ok {
				t.Fatalf("expected path %q in output", tc.path)
			}
			if f.Owned != tc.wantOwned {
				t.Errorf("Owned = %v, want %v", f.Owned, tc.wantOwned)
			}
			if len(f.Content) == 0 {
				t.Errorf("path %q: expected non-empty Content", tc.path)
			}
		})
	}
}

// TestExpectedOutputStampsVersion asserts that the CLI version reaches the
// rendered content: the taskfile's managed set-version section carries the
// requested major version, byte-for-byte identical to RenderPlan's output.
func TestExpectedOutputStampsVersion(t *testing.T) {
	root, _ := buildDetectedRepo(t)

	byPath, err := ExpectedOutputByPath(root, "5.2.1")
	if err != nil {
		t.Fatalf("ExpectedOutputByPath: %v", err)
	}
	tf, ok := byPath["taskfile.yml"]
	if !ok {
		t.Fatal("taskfile.yml missing from expected output")
	}

	// Cross-check byte-exactness against RenderPlan at the same CLI version. The
	// full version matters: it is recorded in each task's content-hash stamp.
	ctx := NewWizardContext(root)
	ctx.MajorVersion = ParseMajorVersion("5.2.1")
	ctx.CLIVersion = "5.2.1"
	plan, err := RenderPlan(ctx)
	if err != nil {
		t.Fatalf("RenderPlan: %v", err)
	}
	var planTaskfile []byte
	for _, rf := range plan {
		if rf.Path == "taskfile.yml" {
			planTaskfile = rf.Content
			break
		}
	}
	if planTaskfile == nil {
		t.Fatal("taskfile.yml missing from RenderPlan")
	}
	if string(tf.Content) != string(planTaskfile) {
		t.Error("ExpectedOutput taskfile content differs from RenderPlan")
	}
}

// TestExpectedOutputIsReadOnly proves the expected-output API performs zero
// filesystem writes: it renders against a repo whose entire tree is read-only
// and asserts the tree is byte-for-byte unchanged afterwards.
func TestExpectedOutputIsReadOnly(t *testing.T) {
	root, _ := buildDetectedRepo(t)
	writeRepoFile(t, root, filepath.Join(".github", "workflows", "ci.yaml"),
		GolemKeepLine+"\nname: ci\n")

	before := snapshotTree(t, root)

	restore := makeTreeReadOnly(t, root)
	defer restore()

	files, err := ExpectedOutput(root, "5.0.0")
	if err != nil {
		t.Fatalf("ExpectedOutput: %v", err)
	}
	if len(files) == 0 {
		t.Fatal("ExpectedOutput returned no files")
	}

	restore()
	after := snapshotTree(t, root)
	assertSnapshotsEqual(t, before, after)
}
