package generators

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// Coverage for the update-workspace orchestration seams that the flow tests do
// not reach: the manifest classifier construction (which renders the plan once
// to resolve whole-file kinds) and the CI-migration append.

// updateFixtureRoot scaffolds a minimal Go repo under t.TempDir(), which is the
// only writable location available in CI.
func updateFixtureRoot(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	mustWriteFixture(t, filepath.Join(root, "version.yaml"), "major: 1\nminor: 0\npatch: 0\n")
	mustWriteFixture(t, filepath.Join(root, "projects", "api", "go.mod"), "module example.com/api\n\ngo 1.25.3\n")
	return root
}

func mustWriteFixture(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatalf("mkdir %s: %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

// TestRenderPathKinds asserts the path→kind map the classifier depends on to
// resolve whole-file (section-less) drift.
func TestRenderPathKinds(t *testing.T) {
	t.Parallel()
	kinds, err := renderPathKinds(updateFixtureRoot(t), "5.0.0")
	if err != nil {
		t.Fatalf("renderPathKinds: %v", err)
	}
	if len(kinds) == 0 {
		t.Fatal("renderPathKinds returned no entries for a Go repo")
	}
	for _, path := range []string{"taskfile.yml", ".gitignore"} {
		if kinds[path] == "" {
			t.Errorf("no kind recorded for %s (got %v)", path, kinds)
		}
	}
}

// TestManifestClassifierFor exercises the real classifier end to end: a drifted
// file whose kind is not mandatory in the embedded manifest must be offered as a
// suggested change.
func TestManifestClassifierFor(t *testing.T) {
	t.Parallel()
	classify, err := manifestClassifierFor(updateFixtureRoot(t), "5.0.0")
	if err != nil {
		t.Fatalf("manifestClassifierFor: %v", err)
	}
	if classify == nil {
		t.Fatal("manifestClassifierFor returned a nil classifier")
	}
	suggested, _ := classify(FileDrift{Path: ".gitignore", State: DriftModified})
	if !suggested {
		t.Error("a drifted .gitignore should be offered as a suggested change")
	}
}

func TestContainsChangePath(t *testing.T) {
	t.Parallel()
	changes := []SuggestedChange{{Path: "a.yaml"}, {Path: "b.yaml"}}
	tests := []struct {
		name string
		path string
		want bool
	}{
		{name: "first entry", path: "a.yaml", want: true},
		{name: "last entry", path: "b.yaml", want: true},
		{name: "absent", path: "c.yaml", want: false},
		{name: "empty path", path: "", want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := containsChangePath(changes, tt.path); got != tt.want {
				t.Errorf("containsChangePath(%q) = %v, want %v", tt.path, got, tt.want)
			}
		})
	}
}

// TestAppendCIMigration covers every branch of the migration append: detector
// error, no migration, a migration already surfaced by ordinary drift, and a
// migration that must be added.
func TestAppendCIMigration(t *testing.T) {
	t.Parallel()
	migration := SuggestedChange{Path: ".github/workflows/ci.yaml", Reason: "fat→thin"}
	detectErr := errors.New("detect boom")
	tests := []struct {
		name     string
		detect   func(string) (SuggestedChange, bool, error)
		changes  []SuggestedChange
		wantLen  int
		wantErr  bool
		wantLast string
	}{
		{
			name:    "detector error propagates",
			detect:  func(string) (SuggestedChange, bool, error) { return SuggestedChange{}, false, detectErr },
			changes: nil,
			wantErr: true,
		},
		{
			name:    "no migration leaves the changes alone",
			detect:  func(string) (SuggestedChange, bool, error) { return SuggestedChange{}, false, nil },
			changes: []SuggestedChange{{Path: "taskfile.yml"}},
			wantLen: 1,
		},
		{
			name:    "migration already present is not duplicated",
			detect:  func(string) (SuggestedChange, bool, error) { return migration, true, nil },
			changes: []SuggestedChange{{Path: ".github/workflows/ci.yaml"}},
			wantLen: 1,
		},
		{
			name:     "migration is appended",
			detect:   func(string) (SuggestedChange, bool, error) { return migration, true, nil },
			changes:  []SuggestedChange{{Path: "taskfile.yml"}},
			wantLen:  2,
			wantLast: ".github/workflows/ci.yaml",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			restore := updateDetectCIMigrationFn
			updateDetectCIMigrationFn = tt.detect
			t.Cleanup(func() { updateDetectCIMigrationFn = restore })

			got, err := appendCIMigration(t.TempDir(), tt.changes, nil)
			if tt.wantErr {
				if err == nil {
					t.Fatal("appendCIMigration succeeded, want an error")
				}
				return
			}
			if err != nil {
				t.Fatalf("appendCIMigration: %v", err)
			}
			if len(got) != tt.wantLen {
				t.Fatalf("got %d changes, want %d: %+v", len(got), tt.wantLen, got)
			}
			if tt.wantLast != "" && got[len(got)-1].Path != tt.wantLast {
				t.Errorf("last change = %q, want %q", got[len(got)-1].Path, tt.wantLast)
			}
		})
	}
}
