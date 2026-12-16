package generators

import (
	"os"
	"path/filepath"
	"testing"
)

// grMarkeredGitignore renders a .gitignore body carrying golem:generated
// section markers, so migration helpers have a file with a real managed section
// to reason about.
func grMarkeredGitignore(t *testing.T) []byte {
	t.Helper()
	root := t.TempDir()
	gen := NewGitignoreGenerator(&WizardContext{Root: root})
	files, err := gen.Render(root)
	if err != nil {
		t.Fatalf("render gitignore: %v", err)
	}
	if len(files) == 0 {
		t.Fatal("expected a rendered .gitignore with managed entries")
	}
	return files[0].Content
}

// TestGrMigrateFileMarkersNoMatch covers the branch where a file carries a
// managed section in the reference render but none of that section's body is
// found verbatim in the on-disk file: migration must leave the file untouched
// and record nothing.
func TestGrMigrateFileMarkersNoMatch(t *testing.T) {
	content := grMarkeredGitignore(t)
	if len(expectedMarkerSections(content, MarkerStyleHash)) == 0 {
		t.Fatal("precondition: rendered .gitignore should expose a managed section")
	}

	root := t.TempDir()
	onDisk := filepath.Join(root, gitignoreFile)
	original := "# entirely unrelated content\nnode_modules/\n"
	if err := os.WriteFile(onDisk, []byte(original), 0o644); err != nil {
		t.Fatalf("seed on-disk file: %v", err)
	}

	rf := RenderedFile{Path: gitignoreFile, Content: content, Kind: KindGitignore}
	res := &MigrationResult{}

	if err := migrateFileMarkers(root, rf, res); err != nil {
		t.Fatalf("migrateFileMarkers should be a silent no-op, got %v", err)
	}
	if res.Changed() {
		t.Errorf("no section matched, so nothing should be recorded: %+v", res.Migrated)
	}
	// The file on disk must be byte-for-byte unchanged.
	got, err := os.ReadFile(onDisk)
	if err != nil {
		t.Fatalf("read back: %v", err)
	}
	if string(got) != original {
		t.Errorf("unmatched file must not be rewritten, got %q want %q", got, original)
	}
}

// TestGrMigrateFileMarkersOwnedSkip confirms an owned (golem:keep) artifact is
// skipped before any section work, so migration never rewrites user-owned files.
func TestGrMigrateFileMarkersOwnedSkip(t *testing.T) {
	root := t.TempDir()
	rf := RenderedFile{Path: gitignoreFile, Content: grMarkeredGitignore(t), Kind: KindGitignore, Owned: true}
	res := &MigrationResult{}

	if err := migrateFileMarkers(root, rf, res); err != nil {
		t.Fatalf("owned file should be skipped without error, got %v", err)
	}
	if res.Changed() {
		t.Error("owned file must not be migrated")
	}
	if _, err := os.Stat(filepath.Join(root, gitignoreFile)); err == nil {
		t.Error("owned skip must not create the file")
	}
}
