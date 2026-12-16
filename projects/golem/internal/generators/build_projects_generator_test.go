package generators

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestBuildProjectsGeneratorName(t *testing.T) {
	ctx := &WizardContext{Mapping: make(ArtifactMapping)}
	gen := NewBuildProjectsGenerator(ctx)
	if gen.Name() != "Build Projects" {
		t.Errorf("expected Name() = %q, got %q", "Build Projects", gen.Name())
	}
}

func TestBuildProjectsGeneratorDescription(t *testing.T) {
	ctx := &WizardContext{Mapping: make(ArtifactMapping)}
	gen := NewBuildProjectsGenerator(ctx)
	desc := gen.Description()
	if desc == "" {
		t.Error("Description() should not be empty")
	}
	if !strings.Contains(desc, "build") {
		t.Error("Description() should mention building")
	}
}

func TestBuildProjectsGeneratorRequires(t *testing.T) {
	ctx := &WizardContext{Mapping: make(ArtifactMapping)}
	gen := NewBuildProjectsGenerator(ctx)
	reqs := gen.Requires()
	want := []string{"Taskfile Generation", "CI Orchestrator"}
	if len(reqs) != len(want) {
		t.Fatalf("expected Requires() = %v, got %v", want, reqs)
	}
	for i, req := range reqs {
		if req != want[i] {
			t.Errorf("expected Requires() = %v, got %v", want, reqs)
		}
	}
}

func TestBuildProjectsGeneratorDetectWithProjects(t *testing.T) {
	ctx := &WizardContext{Projects: []string{"api"}, Mapping: make(ArtifactMapping)}
	gen := NewBuildProjectsGenerator(ctx)
	if !gen.Detect(t.TempDir()) {
		t.Error("Detect should return true when projects exist")
	}
}

func TestBuildProjectsGeneratorDetectWithoutProjects(t *testing.T) {
	ctx := &WizardContext{Mapping: make(ArtifactMapping)}
	gen := NewBuildProjectsGenerator(ctx)
	if gen.Detect(t.TempDir()) {
		t.Error("Detect should return false when no projects exist")
	}
}

func TestBuildProjectsGeneratorSetConfirmed(t *testing.T) {
	ctx := &WizardContext{Mapping: make(ArtifactMapping)}
	gen := NewBuildProjectsGenerator(ctx)
	gen.SetConfirmed(true)
	if !gen.confirmed {
		t.Error("SetConfirmed(true) should set confirmed to true")
	}
	gen.SetConfirmed(false)
	if gen.confirmed {
		t.Error("SetConfirmed(false) should set confirmed to false")
	}
}

func TestBuildProjectsGeneratorGenerateSkipsWhenNotConfirmed(t *testing.T) {
	tempDir := t.TempDir()
	ctx := &WizardContext{Projects: []string{"api"}, Mapping: make(ArtifactMapping)}
	gen := NewBuildProjectsGenerator(ctx)

	if err := gen.Generate(tempDir); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	wfPath := filepath.Join(tempDir, ".github", "workflows", "build_projects.yaml")
	if FileExists(wfPath) {
		t.Error("should not generate workflow when not confirmed")
	}
}

func TestBuildProjectsGeneratorGenerateDoesNotCreateWrapper(t *testing.T) {
	tempDir := t.TempDir()
	ctx := &WizardContext{
		Root:         tempDir,
		Projects:     []string{"api", "worker", "shared-lib"},
		Mapping:      make(ArtifactMapping),
		MajorVersion: "4",
	}
	gen := NewBuildProjectsGenerator(ctx)
	gen.confirmed = true

	if err := gen.Generate(tempDir); err != nil {
		t.Fatalf("Generate failed: %v", err)
	}

	wfPath := filepath.Join(tempDir, ".github", "workflows", "build_projects.yaml")
	if FileExists(wfPath) {
		t.Error("build_projects.yaml wrapper should not be generated")
	}
}
