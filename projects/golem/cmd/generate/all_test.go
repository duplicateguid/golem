package generate

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"udit.ca/golem/internal/generators"
)

// TestRunAll_FreshRepo verifies that `generate all` renders and writes every
// applicable generator's files for a detectable repo, in one batch.
func TestRunAll_FreshRepo(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, filepath.Join("projects", "api", "go.mod"), "module api\n\ngo 1.25.3\n")
	withWorkdir(t, dir)

	if err := runAll(testDeps(), false); err != nil {
		t.Fatalf("runAll: %v", err)
	}

	// A representative set of the applicable generators' outputs must exist.
	for _, rel := range []string{
		".github/workflows/ci.yaml",
		".gitignore",
		"taskfile.yml",
	} {
		if _, err := os.Stat(filepath.Join(dir, rel)); err != nil {
			t.Errorf("expected %s to be generated: %v", rel, err)
		}
	}
}

// TestRunAll_PreservesKeepMarkedFile verifies that a golem:keep workflow is
// never overwritten by the batch, even with --update.
func TestRunAll_PreservesKeepMarkedFile(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, filepath.Join("projects", "api", "go.mod"), "module api\n\ngo 1.25.3\n")
	kept := generators.GolemKeepMarker + "\nname: user ci\n"
	writeFile(t, dir, filepath.Join(".github", "workflows", "ci.yaml"), kept)
	withWorkdir(t, dir)

	if err := runAll(testDeps(), true); err != nil {
		t.Fatalf("runAll --update: %v", err)
	}

	got, err := os.ReadFile(filepath.Join(dir, ".github", "workflows", "ci.yaml"))
	if err != nil {
		t.Fatalf("read ci.yaml: %v", err)
	}
	if string(got) != kept {
		t.Errorf("keep-marked ci.yaml was overwritten:\n%s", got)
	}
}

// TestRunAll_GuardedPreservedWithoutUpdate verifies that an existing, unmarked
// overwrite-guarded file is preserved without --update and refreshed with it.
func TestRunAll_GuardedPreservedWithoutUpdate(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, filepath.Join("projects", "api", "go.mod"), "module api\n\ngo 1.25.3\n")
	const rel = ".github/workflows/ci.yaml"
	writeFile(t, dir, filepath.FromSlash(rel), "# user edited\n")
	withWorkdir(t, dir)

	if err := runAll(testDeps(), false); err != nil {
		t.Fatalf("runAll: %v", err)
	}
	if got := readString(t, filepath.Join(dir, rel)); got != "# user edited\n" {
		t.Errorf("guarded file changed without --update:\n%s", got)
	}

	if err := runAll(testDeps(), true); err != nil {
		t.Fatalf("runAll --update: %v", err)
	}
	if got := readString(t, filepath.Join(dir, rel)); got == "# user edited\n" {
		t.Error("guarded file was not refreshed with --update")
	}
}

// writeFile writes content to a repo-relative path under dir, creating parents.
func writeFile(t *testing.T, dir, rel, content string) {
	t.Helper()
	path := filepath.Join(dir, rel)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir for %s: %v", rel, err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", rel, err)
	}
}

// readString reads a file as a string, failing the test on error.
func readString(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(data)
}

// TestRunAll_PrintsMiseNoteForANewDocsSite pins that generate all, which writes
// the render plan without running the docs generator, still says what to add to
// a repository's own mise.toml.
func TestRunAll_PrintsMiseNoteForANewDocsSite(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "mise.toml", "[tools]\n")
	withWorkdir(t, root)

	var buf bytes.Buffer
	generators.SetOutput(&buf)
	t.Cleanup(generators.ResetOutput)
	if err := runAll(testDeps(), false); err != nil {
		t.Fatalf("runAll: %v", err)
	}
	if got := buf.String(); !strings.Contains(got, "mise.toml already exists") {
		t.Errorf("output = %q, want the mise note", got)
	}
}
