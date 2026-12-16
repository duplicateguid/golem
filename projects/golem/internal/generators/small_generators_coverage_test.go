package generators

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestWriteFileWithPromptMkdirErrorNotDir forces the parent-directory creation to
// fail via ENOTDIR path nesting (a regular file used as a directory component).
func TestWriteFileWithPromptMkdirErrorNotDir(t *testing.T) {
	restore := AutoOverwrite
	AutoOverwrite = true
	t.Cleanup(func() { AutoOverwrite = restore })

	tmp := t.TempDir()
	filePath := filepath.Join(tmp, "file.txt")
	if err := os.WriteFile(filePath, []byte("x"), 0o644); err != nil {
		t.Fatalf("seed file: %v", err)
	}
	// filePath is a regular file, so using it as a directory component fails.
	target := filepath.Join(filePath, "child", "out.txt")
	err := WriteFileWithPrompt(target, "content")
	if err == nil {
		t.Fatal("expected an error creating directory under a regular file")
	}
	if !strings.Contains(err.Error(), "creating directory") {
		t.Errorf("error = %v, want a directory-creation failure", err)
	}
}

// TestRenderProgressDotsNarrowWidth covers the pad<0 clamp when the available
// width is smaller than the rendered dots line.
func TestRenderProgressDotsNarrowWidth(t *testing.T) {
	out := RenderProgressDots(StepWelcome, map[WizardStep]bool{}, 1, nil)
	if out == "" {
		t.Error("expected non-empty progress dots even at narrow width")
	}
}

// TestRenderGoModTemplateFallback swaps the go.mod template for an invalid one so
// renderGoMod exercises its placeholder-substitution fallback.
func TestRenderGoModTemplateFallback(t *testing.T) {
	restore := goModTmpl
	goModTmpl = "module x\ngo {{.GoVersion}}\n{{" // trailing incomplete action → parse error
	t.Cleanup(func() { goModTmpl = restore })

	out := renderGoMod()
	if !strings.Contains(out, "module x") {
		t.Errorf("fallback output missing literal content: %q", out)
	}
	if strings.Contains(out, "{{.GoVersion}") {
		t.Errorf("fallback did not substitute the version placeholder: %q", out)
	}
}

// TestDetectCIMigrationReadError covers the non-ErrNotExist read failure when the
// CI workflow path is a directory.
func TestDetectCIMigrationReadError(t *testing.T) {
	root := t.TempDir()
	ciPath := filepath.Join(root, filepath.FromSlash(CIWorkflowPath))
	if err := os.MkdirAll(ciPath, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	_, ok, err := DetectCIMigration(root)
	if err == nil {
		t.Fatal("expected a read error when the CI workflow path is a directory")
	}
	if ok {
		t.Error("expected ok=false on error")
	}
}

// TestDetectDriftForContextClassifyError covers the classify-error propagation
// when an expected whole-file artifact's on-disk path is a directory, so the
// expected-output render succeeds but classifyFile's read fails.
func TestDetectDriftForContextClassifyError(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, ".github", "workflows", "ci.yaml"), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	ctx := NewWizardContext(root)
	if _, err := DetectDriftForContext(ctx); err == nil {
		t.Fatal("expected a classify error when ci.yaml is a directory")
	}
}

// TestMigrateMarkersForContextError covers MigrateMarkersForContext's error
// propagation from RenderPlan: a managed merge artifact (.gitignore) whose
// on-disk path is a directory makes the expected-output render fail, which the
// function returns to the caller.
func TestMigrateMarkersForContextError(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, ".gitignore"), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	ctx := NewWizardContext(root)
	if _, err := MigrateMarkersForContext(ctx); err == nil {
		t.Fatal("expected a render error when .gitignore is a directory")
	}
}

// TestTaskfileGenerateCreateWriteError drives Generate against a root nested
// under a regular file (ENOTDIR). FileExists treats the stat error as "present",
// so Generate takes the merge branch and returns mergeTaskfile's error — the
// error-propagation arm of Generate.
func TestTaskfileGenerateCreateWriteError(t *testing.T) {
	tmp := t.TempDir()
	filePath := filepath.Join(tmp, "blocker.txt")
	if err := os.WriteFile(filePath, []byte("x"), 0o644); err != nil {
		t.Fatalf("seed file: %v", err)
	}
	// A path under a regular file cannot host a taskfile.yml.
	root := filepath.Join(filePath, "workspace")

	g := &TaskfileGenerator{ctx: &WizardContext{Root: root, Mapping: make(ArtifactMapping)}}
	g.SetConfirmed(true)
	err := g.Generate(root)
	if err == nil {
		t.Fatal("expected an error when the taskfile path is unusable")
	}
}
