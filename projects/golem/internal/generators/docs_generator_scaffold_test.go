package generators

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// ---------- DocsGenerator tests ----------

func TestDocsGeneratorScaffold(t *testing.T) {
	tempDir := t.TempDir()
	gen := NewDocsGenerator()
	gen.confirmed = true

	err := gen.Generate(tempDir)
	if err != nil {
		t.Fatalf("Generate failed: %v", err)
	}

	assertFileExists(t, filepath.Join(tempDir, "docs", "hugo.toml"))
	assertFileExists(t, filepath.Join(tempDir, "docs", "go.mod"))
	assertFileExists(t, filepath.Join(tempDir, "docs", "content", "_index.md"))
	assertFileExists(t, filepath.Join(tempDir, "docs", "content", "docs", "_index.md"))
	assertFileExists(t, filepath.Join(tempDir, "docs", "content", "docs", "getting-started", "_index.md"))
	assertFileExists(t, filepath.Join(tempDir, "docs", "content", "docs", "configuration", "_index.md"))
	assertFileExists(t, filepath.Join(tempDir, "docs", "content", "docs", "contributing", "_index.md"))
	assertFileExists(t, filepath.Join(tempDir, "docs", "layouts", "index.html"))

	// Verify Lotus Docs theme is referenced
	hugoToml, _ := os.ReadFile(filepath.Join(tempDir, "docs", "hugo.toml"))
	if !strings.Contains(string(hugoToml), "colinwilson/lotusdocs") {
		t.Error("hugo.toml should reference lotusdocs theme")
	}
	goMod, _ := os.ReadFile(filepath.Join(tempDir, "docs", "go.mod"))
	if !strings.Contains(string(goMod), "colinwilson/lotusdocs") {
		t.Error("go.mod should reference lotusdocs theme")
	}
}

func TestDocsGeneratorSkipsScaffoldIfDocsExists(t *testing.T) {
	tempDir := t.TempDir()
	mkdirs(t, filepath.Join(tempDir, "docs"))
	if err := os.WriteFile(filepath.Join(tempDir, "docs", "hugo.toml"), []byte("existing"), 0644); err != nil {
		t.Fatal(err)
	}

	gen := NewDocsGenerator()
	gen.confirmed = true

	err := gen.Generate(tempDir)
	if err != nil {
		t.Fatalf("Generate failed: %v", err)
	}

	// DocsGenerator should not create the workflow — that's GHPagesWorkflowGenerator's job
	wfPath := filepath.Join(tempDir, ".github", "workflows", "documentation.yaml")
	if _, err := os.Stat(wfPath); err == nil {
		t.Error("DocsGenerator should not generate documentation.yaml workflow")
	}
}
