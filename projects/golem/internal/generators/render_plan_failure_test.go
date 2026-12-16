package generators

import (
	"strings"
	"testing"
)

// This file covers RenderPlan's failure paths and the SINGLE-BLOCK guard it
// calls. Both are error branches, which is exactly where a read-only seam is
// most dangerous: RenderPlan is what `generate`, `update workspace` and `eject`
// all converge on, so a guard that never fires is indistinguishable from a guard
// that does not work.

// deltaAppendRenderer is a Renderer that reproduces the delta-append defect on
// purpose: it reconciles by APPENDING a second managed block that reuses the
// name of the block already in the file, carrying only the delta.
//
// That shape satisfied write_plan.go's file-level contract while breaking the
// section-level invariant, and the two consumers then disagreed about what
// the section WAS — drift.go keyed a repeated name by its LAST occurrence, while
// SectionDocument.ReplaceSection replaced the FIRST. Applying one expectation
// through the other overwrote the real managed block with the delta, destroying
// user data and never converging. validateSingleBlock exists to make that
// unshippable, so this type is the adversary it must catch.
type deltaAppendRenderer struct {
	path string
}

func (r deltaAppendRenderer) Render(string) ([]RenderedFile, error) {
	content := blockDoc("entries", "v4", "a/\n") + "\n" + blockDoc("entries", "v5", "b/\n")
	return []RenderedFile{newRenderedFile(r.path, []byte(content), WriteModeMerge, KindGitignore)}, nil
}

// TestValidateSingleBlockFiresOnDeltaAppend proves the guard actually
// rejects the pattern it was written to reject, rather than merely existing.
func TestValidateSingleBlockFiresOnDeltaAppend(t *testing.T) {
	t.Parallel()
	files, err := deltaAppendRenderer{path: ".gitignore"}.Render(t.TempDir())
	if err != nil {
		t.Fatalf("stub Render: %v", err)
	}
	// The stub really does emit the poisoned shape, so the guard is being asked
	// a question with a known answer.
	if got := len(unitsFromContent(".gitignore", files[0].Content)); got != 2 {
		t.Fatalf("stub emitted %d units, want the 2 blocks of a delta append", got)
	}

	err = validateSingleBlock(t.TempDir(), "delta-append", files)
	if err == nil {
		t.Fatal("validateSingleBlock accepted a delta append; the single-block guard does not fire")
	}
	for _, want := range []string{"delta-append", ".gitignore", "entries", "exactly one block"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q is missing %q", err.Error(), want)
		}
	}
}

// TestValidateSingleBlockAccepts covers the shapes the guard must let through,
// so it cannot be satisfied by a rule that simply rejects everything. The
// interesting ones are the near misses: two DIFFERENT names in one file, and
// the SAME name in two different files. The invariant is scoped per file, so
// both are legal, and a guard implemented with a document-wide or plan-wide name
// set would wrongly reject them.
func TestValidateSingleBlockAccepts(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		files []RenderedFile
	}{
		{
			name: "distinct section names in one file",
			files: []RenderedFile{newRenderedFile(
				".gitignore",
				[]byte(blockDoc("entries", "v5", "a/\n")+"\n"+blockDoc("other", "v5", "b/\n")),
				WriteModeMerge, KindGitignore)},
		},
		{
			name: "the same section name in different files",
			files: []RenderedFile{
				newRenderedFile(".gitignore", []byte(blockDoc("entries", "v5", "a/\n")), WriteModeMerge, KindGitignore),
				newRenderedFile("sub/.gitignore", []byte(blockDoc("entries", "v5", "b/\n")), WriteModeMerge, KindGitignore),
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if err := validateSingleBlock(t.TempDir(), "gen", tt.files); err != nil {
				t.Errorf("validateSingleBlock rejected a valid plan: %v", err)
			}
		})
	}
}

// TestValidateSingleBlockReportsTheFirstViolation pins the documented "returns
// the first violation found" behaviour, so a multi-file plan names the file a
// user can actually go and look at.
func TestValidateSingleBlockReportsTheFirstViolation(t *testing.T) {
	t.Parallel()
	dup := func(name string) []byte {
		return []byte(blockDoc(name, "v5", "1\n") + blockDoc(name, "v5", "2\n"))
	}
	files := []RenderedFile{
		newRenderedFile("first.yml", dup("alpha"), WriteModeMerge, KindTaskfile),
		newRenderedFile("second.yml", dup("beta"), WriteModeMerge, KindTaskfile),
	}
	err := validateSingleBlock(t.TempDir(), "gen", files)
	if err == nil {
		t.Fatal("validateSingleBlock accepted two poisoned files")
	}
	if !strings.Contains(err.Error(), "first.yml") || !strings.Contains(err.Error(), "alpha") {
		t.Errorf("error %q does not name the first violation", err.Error())
	}
	if strings.Contains(err.Error(), "second.yml") {
		t.Errorf("error %q reports past the first violation", err.Error())
	}
}

// TestRenderPlanRejectsDuplicateManagedSection drives the guard through the real
// seam. A .gitignore left carrying a duplicated managed block — the exact
// wreckage once written into real repos — is passed through verbatim by the
// gitignore generator whenever the duplicated name is not the one it owns, so
// RenderPlan is the last thing standing between that shape and the drift/apply
// engines that reconcile it in opposite directions.
func TestRenderPlanRejectsDuplicateManagedSection(t *testing.T) {
	t.Parallel()
	root, ctx := buildDetectedRepo(t)
	poisoned := blockDoc("legacy-entries", "v4", "old/\n") + "\n" + blockDoc("legacy-entries", "v4", "delta/\n")
	writeRepoFile(t, root, ".gitignore", poisoned)
	before := snapshotTree(t, root)

	plan, err := RenderPlan(ctx)
	if err == nil {
		t.Fatal("RenderPlan accepted a plan that violates the single-block invariant")
	}
	if plan != nil {
		t.Errorf("RenderPlan returned %d files alongside its error; a rejected plan must be empty", len(plan))
	}
	for _, want := range []string{".gitignore on disk", "legacy-entries", "exactly one block", "remove one of the blocks"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q is missing %q", err.Error(), want)
		}
	}
	assertSnapshotsEqual(t, before, snapshotTree(t, root))
}

// TestRenderPlanWrapsGeneratorRenderError covers the render-failure branch: a
// generator that cannot render must abort the whole plan, and the error must
// name the generator so the user knows which artifact to look at. An
// unparseable taskfile.yml is the realistic trigger — it is a file users hand
// edit.
func TestRenderPlanWrapsGeneratorRenderError(t *testing.T) {
	t.Parallel()
	root, ctx := buildDetectedRepo(t)
	writeRepoFile(t, root, "taskfile.yml", "version: '3'\ntasks:\n  build:\n   - : : not yaml\n")
	before := snapshotTree(t, root)

	plan, err := RenderPlan(ctx)
	if err == nil {
		t.Fatal("RenderPlan succeeded on an unparseable taskfile.yml")
	}
	if plan != nil {
		t.Errorf("RenderPlan returned %d files alongside its error; a failed plan must be empty", len(plan))
	}
	if !strings.Contains(err.Error(), "rendering ") {
		t.Errorf("error %q does not identify the failing generator", err.Error())
	}
	assertSnapshotsEqual(t, before, snapshotTree(t, root))
}

// TestRenderPlanFailurePropagatesToConsumers proves the failure reaches the
// three consumers of the seam rather than being swallowed somewhere in the
// middle. A consumer that silently rendered an empty plan would report "no
// drift" for an entire workspace.
func TestRenderPlanFailurePropagatesToConsumers(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		call func(root string) error
	}{
		{
			name: "drift detection",
			call: func(root string) error {
				_, err := DetectDrift(root, "5.0.0")
				return err
			},
		},
		{
			name: "mandatory apply",
			call: func(root string) error {
				_, err := ApplyMandatory(root, "5.0.0")
				return err
			},
		},
		{
			name: "marker migration",
			call: func(root string) error {
				_, err := MigrateMarkers(root, "5.0.0")
				return err
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root, _ := buildDetectedRepo(t)
			writeRepoFile(t, root, "taskfile.yml", "version: '3'\ntasks:\n  build:\n   - : : not yaml\n")
			before := snapshotTree(t, root)

			err := tt.call(root)
			if err == nil {
				t.Fatal("consumer succeeded despite an unrenderable plan")
			}
			if !strings.Contains(err.Error(), "rendering ") {
				t.Errorf("error %q lost the render context", err.Error())
			}
			assertSnapshotsEqual(t, before, snapshotTree(t, root))
		})
	}
}
