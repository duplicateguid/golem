package generators

import (
	"os"
	"path/filepath"
	"testing"
)

// writePlanCase describes one WritePlan reconciliation scenario for a single
// rendered file laid over an optional pre-existing on-disk file.
type writePlanCase struct {
	name        string
	mode        WriteMode
	owned       bool   // RenderedFile.Owned (golem:keep on disk)
	update      bool   // WritePlan update flag
	existing    string // pre-existing on-disk content ("" = file absent)
	rendered    string // RenderedFile.Content
	wantWritten bool   // expected file rewritten
	wantContent string // expected content after WritePlan
}

func TestWritePlan_Reconciliation(t *testing.T) {
	cases := []writePlanCase{
		{
			name: "create writes when absent", mode: WriteModeCreate,
			rendered: "seed\n", wantWritten: true, wantContent: "seed\n",
		},
		{
			name: "create preserves existing", mode: WriteModeCreate,
			existing: "user\n", rendered: "seed\n", wantWritten: false, wantContent: "user\n",
		},
		{
			name: "merge writes full content when absent", mode: WriteModeMerge,
			rendered: "merged\n", wantWritten: true, wantContent: "merged\n",
		},
		{
			name: "merge overwrites with merge result", mode: WriteModeMerge,
			existing: "old\n", rendered: "old+new\n", wantWritten: true, wantContent: "old+new\n",
		},
		{
			name: "guarded writes when absent", mode: WriteModeOverwriteGuarded,
			rendered: "tmpl\n", wantWritten: true, wantContent: "tmpl\n",
		},
		{
			name: "guarded preserves existing without update", mode: WriteModeOverwriteGuarded,
			existing: "user\n", rendered: "tmpl\n", wantWritten: false, wantContent: "user\n",
		},
		{
			name: "guarded refreshes existing with update", mode: WriteModeOverwriteGuarded,
			update: true, existing: "user\n", rendered: "tmpl\n", wantWritten: true, wantContent: "tmpl\n",
		},
		{
			name: "guarded preserves owned even with update", mode: WriteModeOverwriteGuarded,
			owned: true, update: true, existing: "keep\n", rendered: "tmpl\n", wantWritten: false, wantContent: "keep\n",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			const rel = "dir/file.txt"
			if tc.existing != "" {
				writeRepoFile(t, root, rel, tc.existing)
			}

			plan := []RenderedFile{{
				Path:    rel,
				Content: []byte(tc.rendered),
				Mode:    tc.mode,
				Owned:   tc.owned,
			}}

			res, err := WritePlan(root, plan, tc.update)
			if err != nil {
				t.Fatalf("WritePlan: %v", err)
			}

			assertWriteOutcome(t, res, rel, tc.wantWritten)

			got, err := os.ReadFile(filepath.Join(root, rel))
			if err != nil {
				t.Fatalf("read result: %v", err)
			}
			if string(got) != tc.wantContent {
				t.Errorf("content = %q, want %q", got, tc.wantContent)
			}
		})
	}
}

// assertWriteOutcome checks that rel is reported in the expected bucket.
func assertWriteOutcome(t *testing.T, res WritePlanResult, rel string, wantWritten bool) {
	t.Helper()
	inCreated := contains(res.Created, rel)
	inSkipped := contains(res.Skipped, rel)
	if wantWritten && !inCreated {
		t.Errorf("expected %s in Created, got Created=%v Skipped=%v", rel, res.Created, res.Skipped)
	}
	if !wantWritten && !inSkipped {
		t.Errorf("expected %s in Skipped, got Created=%v Skipped=%v", rel, res.Created, res.Skipped)
	}
}

// TestWritePlan_CreatesParentDirs proves WritePlan creates missing parent
// directories for a nested artifact path.
func TestWritePlan_CreatesParentDirs(t *testing.T) {
	root := t.TempDir()
	plan := []RenderedFile{{
		Path:    filepath.Join("a", "b", "c", "out.yaml"),
		Content: []byte("x\n"),
		Mode:    WriteModeMerge,
	}}
	if _, err := WritePlan(root, plan, false); err != nil {
		t.Fatalf("WritePlan: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "a", "b", "c", "out.yaml")); err != nil {
		t.Fatalf("nested file not written: %v", err)
	}
}

// TestWritePlan_UnknownModeErrors ensures an unrecognised WriteMode is a hard
// error rather than a silent skip.
func TestWritePlan_UnknownModeErrors(t *testing.T) {
	root := t.TempDir()
	plan := []RenderedFile{{
		Path:    "bad.txt",
		Content: []byte("x\n"),
		Mode:    WriteMode(99),
	}}
	if _, err := WritePlan(root, plan, false); err == nil {
		t.Fatal("expected error for unknown write mode, got nil")
	}
}

// TestWritePlan_HonoursKeepMarkerFromPlan verifies that a plan flagged Owned via
// RenderPlan's IsOwned (golem:keep) is preserved by the guarded write.
func TestWritePlan_HonoursKeepMarkerFromPlan(t *testing.T) {
	root := t.TempDir()
	const rel = ".github/workflows/ci.yaml"
	original := GolemKeepMarker + "\nname: user ci\n"
	writeRepoFile(t, root, rel, original)

	plan := []RenderedFile{{
		Path:    rel,
		Content: []byte("name: fresh ci\n"),
		Mode:    WriteModeOverwriteGuarded,
		Owned:   IsOwned(OwnershipTarget{Root: root, Path: rel, Kind: KindWorkflow}),
	}}

	res, err := WritePlan(root, plan, true)
	if err != nil {
		t.Fatalf("WritePlan: %v", err)
	}
	if !contains(res.Skipped, rel) {
		t.Fatalf("keep-marked file was not preserved: %+v", res)
	}
	got, err := os.ReadFile(filepath.Join(root, rel))
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if string(got) != original {
		t.Errorf("keep-marked file mutated:\n%s", got)
	}
}

// TestGuardedWriteSkipped covers the overwrite guard's decision table,
// including this case: a path whose state cannot be determined is an
// error, never a skip reported as "preserved".
func TestGuardedWriteSkipped(t *testing.T) {
	dir := t.TempDir()
	existing := filepath.Join(dir, "existing.txt")
	if err := os.WriteFile(existing, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	unknowable := filepath.Join(existing, "child.txt")
	missing := filepath.Join(dir, "missing.txt")

	tests := []struct {
		name     string
		path     string
		owned    bool
		update   bool
		wantSkip bool
		wantErr  bool
	}{
		{name: "owned is always skipped", path: missing, owned: true, update: true, wantSkip: true},
		{name: "owned wins over an unknowable path", path: unknowable, owned: true, wantSkip: true},
		{name: "update refreshes an existing file", path: existing, update: true},
		{name: "existing file preserved without update", path: existing, wantSkip: true},
		{name: "missing file is written", path: missing},
		{name: "unknowable path is an error", path: unknowable, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			skip, err := guardedWriteSkipped(tt.path, tt.owned, tt.update)
			if (err != nil) != tt.wantErr {
				t.Fatalf("guardedWriteSkipped error = %v, wantErr %v", err, tt.wantErr)
			}
			if skip != tt.wantSkip {
				t.Errorf("guardedWriteSkipped = %v, want %v", skip, tt.wantSkip)
			}
		})
	}
}
