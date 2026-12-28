package generators

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// ---------- GitignoreGenerator tests ----------

func TestGitignoreGeneratorCreatesNew(t *testing.T) {
	tempDir := t.TempDir()
	gen := NewGitignoreGenerator(nil)
	gen.confirmed = true

	err := gen.Generate(tempDir)
	if err != nil {
		t.Fatalf("Generate failed: %v", err)
	}

	content := readFileStr(t, filepath.Join(tempDir, ".gitignore"))
	assertContains(t, content, "artifacts/")
	assertContains(t, content, "logs/")
	assertContains(t, content, "docs/public/")
	assertContains(t, content, "docs/resources/_gen/")
	assertContains(t, content, "docs/.hugo_build.lock")
	assertContains(t, content, "docs/go.sum")
}

func TestGitignoreGeneratorAppendsToExisting(t *testing.T) {
	tempDir := t.TempDir()
	existing := "node_modules/\n.env\n"
	if err := os.WriteFile(filepath.Join(tempDir, ".gitignore"), []byte(existing), 0644); err != nil {
		t.Fatal(err)
	}

	gen := NewGitignoreGenerator(nil)
	gen.confirmed = true

	err := gen.Generate(tempDir)
	if err != nil {
		t.Fatalf("Generate failed: %v", err)
	}

	content := readFileStr(t, filepath.Join(tempDir, ".gitignore"))
	assertContains(t, content, "node_modules/")
	assertContains(t, content, ".env")
	assertContains(t, content, "artifacts/")
	assertContains(t, content, "logs/")
	assertContains(t, content, "docs/public/")
	assertContains(t, content, "docs/resources/_gen/")
	assertContains(t, content, "docs/.hugo_build.lock")
	assertContains(t, content, "docs/go.sum")
}

func TestGitignoreGeneratorSkipsDuplicates(t *testing.T) {
	tempDir := t.TempDir()
	existing := "artifacts/\nlogs/\ndocs/public/\ndocs/resources/_gen/\ndocs/.hugo_build.lock\ndocs/go.sum\n"
	if err := os.WriteFile(filepath.Join(tempDir, ".gitignore"), []byte(existing), 0644); err != nil {
		t.Fatal(err)
	}

	gen := NewGitignoreGenerator(nil)
	gen.confirmed = true

	err := gen.Generate(tempDir)
	if err != nil {
		t.Fatalf("Generate failed: %v", err)
	}

	content := readFileStr(t, filepath.Join(tempDir, ".gitignore"))
	if strings.Contains(content, "# Golem generated files") {
		t.Error("Should not add header when all entries already exist")
	}
}

func TestGitignoreReadError(t *testing.T) {
	tempDir := t.TempDir()
	gitignorePath := filepath.Join(tempDir, ".gitignore")
	if err := os.MkdirAll(gitignorePath, 0755); err != nil {
		t.Fatal(err)
	}

	gen := NewGitignoreGenerator(nil)
	gen.confirmed = true

	err := gen.Generate(tempDir)
	if err == nil {
		t.Error("expected error when .gitignore is a directory")
	}
}

func TestGitignoreWriteError(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("chmod does not constrain uid 0, so this permission-based failure cannot be produced")
	}
	tempDir := t.TempDir()
	gitignorePath := filepath.Join(tempDir, ".gitignore")
	if err := os.WriteFile(gitignorePath, []byte(""), 0444); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chmod(gitignorePath, 0644) }()

	gen := NewGitignoreGenerator(nil)
	gen.confirmed = true

	err := gen.Generate(tempDir)
	if err == nil {
		t.Fatal("expected an error when .gitignore cannot be written")
	}
}
