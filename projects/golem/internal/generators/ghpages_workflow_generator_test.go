package generators

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGHPagesWorkflowGeneratorName(t *testing.T) {
	gen := NewGHPagesWorkflowGenerator(&WizardContext{MajorVersion: "4"})
	if gen.Name() != "GitHub Pages Workflow" {
		t.Errorf("expected %q, got %q", "GitHub Pages Workflow", gen.Name())
	}
}

func TestGHPagesWorkflowGeneratorDescription(t *testing.T) {
	gen := NewGHPagesWorkflowGenerator(&WizardContext{MajorVersion: "4"})
	desc := gen.Description()
	if !strings.Contains(desc, "Pages") {
		t.Error("Description should mention Pages")
	}
}

func TestGHPagesWorkflowGeneratorRequiresNil(t *testing.T) {
	gen := NewGHPagesWorkflowGenerator(&WizardContext{MajorVersion: "4"})
	if reqs := gen.Requires(); reqs != nil {
		t.Errorf("expected nil, got %v", reqs)
	}
}

func TestGHPagesWorkflowGeneratorDetectAlwaysTrue(t *testing.T) {
	gen := NewGHPagesWorkflowGenerator(&WizardContext{MajorVersion: "4"})
	if !gen.Detect(t.TempDir()) {
		t.Error("Detect should always return true")
	}
}

func TestGHPagesWorkflowGeneratorSetConfirmed(t *testing.T) {
	gen := NewGHPagesWorkflowGenerator(&WizardContext{MajorVersion: "4"})
	gen.SetConfirmed(true)
	if !gen.confirmed {
		t.Error("SetConfirmed(true) should set confirmed")
	}
}

func TestGHPagesWorkflowGeneratorSkipsWhenNotConfirmed(t *testing.T) {
	tempDir := t.TempDir()
	gen := NewGHPagesWorkflowGenerator(&WizardContext{MajorVersion: "4"})

	if err := gen.Generate(tempDir); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if FileExists(filepath.Join(tempDir, ".github", "workflows", "documentation.yaml")) {
		t.Error("should not generate workflow when not confirmed")
	}
}

func TestGHPagesWorkflowGeneratorGenerateCreatesFile(t *testing.T) {
	tempDir := t.TempDir()
	gen := NewGHPagesWorkflowGenerator(&WizardContext{MajorVersion: "4"})
	gen.confirmed = true

	if err := gen.Generate(tempDir); err != nil {
		t.Fatalf("Generate failed: %v", err)
	}

	path := filepath.Join(tempDir, ".github", "workflows", "documentation.yaml")
	assertFileExists(t, path)
}

func TestGHPagesWorkflowGeneratorContentIsValidYAML(t *testing.T) {
	tempDir := t.TempDir()
	gen := NewGHPagesWorkflowGenerator(&WizardContext{MajorVersion: "4"})
	gen.confirmed = true

	if err := gen.Generate(tempDir); err != nil {
		t.Fatalf("Generate failed: %v", err)
	}

	content := readFileStr(t, filepath.Join(tempDir, ".github", "workflows", "documentation.yaml"))
	// Should contain essential workflow structure
	assertContains(t, content, "name:")
	assertContains(t, content, "uses: "+reusableWorkflow("docs"))
	assertContains(t, content, "      - "+fallbackDefaultBranch+"\n")
	if strings.Contains(content, "secrets") {
		t.Errorf("the docs workflow declares no secret, yet it is passed some:\n%s", content)
	}
}

func TestGHPagesWorkflowGeneratorCreatesDirectories(t *testing.T) {
	tempDir := t.TempDir()
	gen := NewGHPagesWorkflowGenerator(&WizardContext{MajorVersion: "4"})
	gen.confirmed = true

	if err := gen.Generate(tempDir); err != nil {
		t.Fatalf("Generate failed: %v", err)
	}

	assertFileExists(t, filepath.Join(tempDir, ".github", "workflows", "documentation.yaml"))
}

func TestGHPagesWorkflowGeneratorReadOnlyRoot(t *testing.T) {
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

	gen := NewGHPagesWorkflowGenerator(&WizardContext{MajorVersion: "4"})
	gen.confirmed = true

	origAO := AutoOverwrite
	AutoOverwrite = true
	defer func() { AutoOverwrite = origAO }()

	err := gen.Generate(roDir)
	if err == nil {
		t.Fatal("expected error for read-only root directory")
	}
}
