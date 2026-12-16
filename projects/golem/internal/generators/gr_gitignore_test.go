package generators

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestGrGitignoreGenerateMkdirError drives the directory-creation failure branch
// of GitignoreGenerator.Generate. Rooting the repo at a dangling symlink makes
// the target's parent unresolvable, so os.MkdirAll fails after the content merge
// determines there is something to write.
func TestGrGitignoreGenerateMkdirError(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "root")
	// A symlink to a non-existent target: reads through it report "not exist"
	// (so the merge treats .gitignore as new), but MkdirAll on it fails.
	if err := os.Symlink(filepath.Join(base, "missing-target"), root); err != nil {
		t.Fatalf("symlink: %v", err)
	}

	ctx := &WizardContext{Root: root}
	gen := NewGitignoreGenerator(ctx)
	gen.SetConfirmed(true)

	err := gen.Generate(root)
	if err == nil {
		t.Fatal("expected Generate to fail when the .gitignore parent cannot be created")
	}
	if strings.Contains(err.Error(), "reading") {
		t.Errorf("error should come from directory creation, not reading: %v", err)
	}
	// Nothing should have been written through the dangling link.
	if _, statErr := os.Stat(filepath.Join(root, gitignoreFile)); statErr == nil {
		t.Error(".gitignore should not exist after a failed Generate")
	}
}

// TestGrGitignoreGenerateNoConfirm confirms the unconfirmed generator is inert:
// Generate returns nil and writes no file.
func TestGrGitignoreGenerateNoConfirm(t *testing.T) {
	root := t.TempDir()
	gen := NewGitignoreGenerator(&WizardContext{Root: root})

	if err := gen.Generate(root); err != nil {
		t.Fatalf("unconfirmed Generate should be nil, got %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, gitignoreFile)); err == nil {
		t.Error("unconfirmed Generate should not write .gitignore")
	}
}
