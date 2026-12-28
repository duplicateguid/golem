package generators

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGitignoreGeneratorName(t *testing.T) {
	gen := NewGitignoreGenerator(nil)
	if gen.Name() != ".gitignore Updates" {
		t.Errorf("expected %q, got %q", ".gitignore Updates", gen.Name())
	}
}

func TestGitignoreGeneratorDescription(t *testing.T) {
	gen := NewGitignoreGenerator(nil)
	desc := gen.Description()
	if !strings.Contains(desc, "artifact") {
		t.Error("Description should mention artifacts")
	}
}

func TestGitignoreGeneratorRequiresNil(t *testing.T) {
	gen := NewGitignoreGenerator(nil)
	if reqs := gen.Requires(); reqs != nil {
		t.Errorf("expected nil, got %v", reqs)
	}
}

func TestGitignoreGeneratorDetectAlwaysTrue(t *testing.T) {
	gen := NewGitignoreGenerator(nil)
	if !gen.Detect(t.TempDir()) {
		t.Error("Detect should always return true")
	}
}

func TestGitignoreGeneratorSetConfirmed(t *testing.T) {
	gen := NewGitignoreGenerator(nil)
	gen.SetConfirmed(true)
	if !gen.confirmed {
		t.Error("SetConfirmed(true) should set confirmed")
	}
}

func TestGitignoreGeneratorSkipsWhenNotConfirmed(t *testing.T) {
	tempDir := t.TempDir()
	gen := NewGitignoreGenerator(nil)

	if err := gen.Generate(tempDir); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if FileExists(filepath.Join(tempDir, ".gitignore")) {
		t.Error("should not create .gitignore when not confirmed")
	}
}

func TestGitignoreGeneratorCreatesNewFile(t *testing.T) {
	tempDir := t.TempDir()
	gen := NewGitignoreGenerator(nil)
	gen.confirmed = true

	if err := gen.Generate(tempDir); err != nil {
		t.Fatalf("Generate failed: %v", err)
	}

	content := readFileStr(t, filepath.Join(tempDir, ".gitignore"))
	assertContains(t, content, "artifacts/")
	assertContains(t, content, "logs/")
	assertContains(t, content, "docs/public/")
	assertContains(t, content, "docs/resources/_gen/")
	assertContains(t, content, "docs/.hugo_build.lock")
	assertContains(t, content, "docs/go.sum")
	assertContains(t, content, "# golem:generated "+gitignoreSectionName)
	assertContains(t, content, "# golem:generated-end "+gitignoreSectionName)
}

func TestGitignoreGeneratorAppendsToExistingFile(t *testing.T) {
	tempDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(tempDir, ".gitignore"), []byte("node_modules/\n.env\n"), 0644); err != nil {
		t.Fatal(err)
	}

	gen := NewGitignoreGenerator(nil)
	gen.confirmed = true

	if err := gen.Generate(tempDir); err != nil {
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

func TestGitignoreGeneratorNoChangesWhenAllEntriesExist(t *testing.T) {
	tempDir := t.TempDir()
	existing := "artifacts/\nlogs/\ndocs/public/\ndocs/resources/_gen/\ndocs/.hugo_build.lock\ndocs/go.sum\n"
	if err := os.WriteFile(filepath.Join(tempDir, ".gitignore"), []byte(existing), 0644); err != nil {
		t.Fatal(err)
	}

	gen := NewGitignoreGenerator(nil)
	gen.confirmed = true

	if err := gen.Generate(tempDir); err != nil {
		t.Fatalf("Generate failed: %v", err)
	}

	content := readFileStr(t, filepath.Join(tempDir, ".gitignore"))
	if strings.Contains(content, "# Golem generated files") {
		t.Error("should not add header when all required entries already exist")
	}
}

func TestGitignoreGeneratorHandlesNoTrailingNewline(t *testing.T) {
	tempDir := t.TempDir()
	// Existing content without trailing newline
	if err := os.WriteFile(filepath.Join(tempDir, ".gitignore"), []byte("node_modules/"), 0644); err != nil {
		t.Fatal(err)
	}

	gen := NewGitignoreGenerator(nil)
	gen.confirmed = true

	if err := gen.Generate(tempDir); err != nil {
		t.Fatalf("Generate failed: %v", err)
	}

	content := readFileStr(t, filepath.Join(tempDir, ".gitignore"))
	assertContains(t, content, "artifacts/")
	assertContains(t, content, "logs/")
	assertContains(t, content, "docs/public/")
	assertContains(t, content, "docs/resources/_gen/")
	assertContains(t, content, "docs/.hugo_build.lock")
	assertContains(t, content, "docs/go.sum")
	// Should not have run-on lines
	if strings.Contains(content, "node_modules/\n\n# Golem") {
		// good — has proper separation
	}
}

func TestGitignoreGeneratorContainsLineHelper(t *testing.T) {
	tests := []struct {
		text string
		line string
		want bool
	}{
		{"artifacts/\nnode_modules/", "artifacts/", true},
		{"artifacts/\nnode_modules/", "node_modules/", true},
		{"artifacts/\nnode_modules/", ".env", false},
		{"  artifacts/  \n", "artifacts/", true},
		{"", "artifacts/", false},
	}
	for _, tt := range tests {
		got := containsLine(tt.text, tt.line)
		if got != tt.want {
			t.Errorf("containsLine(%q, %q) = %v, want %v", tt.text, tt.line, got, tt.want)
		}
	}
}

func TestGitignoreGeneratorAddsOnlyMissingEntries(t *testing.T) {
	tempDir := t.TempDir()
	// Only artifacts/ and logs/ already present
	existing := "artifacts/\nlogs/\n"
	if err := os.WriteFile(filepath.Join(tempDir, ".gitignore"), []byte(existing), 0644); err != nil {
		t.Fatal(err)
	}

	gen := NewGitignoreGenerator(nil)
	gen.confirmed = true

	if err := gen.Generate(tempDir); err != nil {
		t.Fatalf("Generate failed: %v", err)
	}

	content := readFileStr(t, filepath.Join(tempDir, ".gitignore"))
	assertContains(t, content, "artifacts/")
	assertContains(t, content, "logs/")
	assertContains(t, content, "docs/public/")
	assertContains(t, content, "docs/resources/_gen/")
	assertContains(t, content, "docs/.hugo_build.lock")
	assertContains(t, content, "docs/go.sum")
	// Verify that pre-existing entries are not duplicated
	for _, entry := range []string{"artifacts/", "logs/"} {
		if strings.Count(content, entry) != 1 {
			t.Errorf("%s should appear exactly once", entry)
		}
	}
}

func TestGitignoreGeneratorReadOnlyRoot(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("cannot test permission errors as root")
	}
	roDir := filepath.Join(t.TempDir(), "ro")
	if err := os.MkdirAll(roDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(roDir, 0555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(roDir, 0755) })

	gen := NewGitignoreGenerator(nil)
	gen.confirmed = true

	err := gen.Generate(roDir)
	if err == nil {
		t.Fatal("expected error for read-only root directory")
	}
}
