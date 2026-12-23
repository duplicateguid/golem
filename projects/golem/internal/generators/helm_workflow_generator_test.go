package generators

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestHelmWorkflowGeneratorName(t *testing.T) {
	ctx := &WizardContext{}
	gen := NewHelmWorkflowGenerator(ctx)
	if gen.Name() != "Build Helm Charts" {
		t.Errorf("expected %q, got %q", "Build Helm Charts", gen.Name())
	}
}

func TestHelmWorkflowGeneratorDescription(t *testing.T) {
	ctx := &WizardContext{}
	gen := NewHelmWorkflowGenerator(ctx)
	desc := gen.Description()
	if !strings.Contains(desc, "Helm") {
		t.Error("Description should mention Helm")
	}
}

func TestHelmWorkflowGeneratorRequiresTaskfileAndCIOrchestrator(t *testing.T) {
	ctx := &WizardContext{}
	gen := NewHelmWorkflowGenerator(ctx)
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

func TestHelmWorkflowGeneratorDetectNoChartsDir(t *testing.T) {
	tempDir := t.TempDir()
	ctx := &WizardContext{Charts: []string{"my-chart"}}
	gen := NewHelmWorkflowGenerator(ctx)
	if gen.Detect(tempDir) {
		t.Error("should not detect without helm-charts/ directory")
	}
}

func TestHelmWorkflowGeneratorDetectEmptyChartsList(t *testing.T) {
	tempDir := t.TempDir()
	mkdirs(t, filepath.Join(tempDir, "helm-charts"))
	ctx := &WizardContext{}
	gen := NewHelmWorkflowGenerator(ctx)
	if gen.Detect(tempDir) {
		t.Error("should not detect with empty charts list")
	}
}

func TestHelmWorkflowGeneratorDetectWithCharts(t *testing.T) {
	tempDir := t.TempDir()
	mkdirs(t, filepath.Join(tempDir, "helm-charts", "my-chart"))
	ctx := &WizardContext{Charts: []string{"my-chart"}}
	gen := NewHelmWorkflowGenerator(ctx)
	if !gen.Detect(tempDir) {
		t.Error("should detect with helm-charts/ directory and entries")
	}
}

func TestHelmWorkflowGeneratorSetConfirmed(t *testing.T) {
	ctx := &WizardContext{}
	gen := NewHelmWorkflowGenerator(ctx)
	gen.SetConfirmed(true)
	if !gen.confirmed {
		t.Error("SetConfirmed(true) should set confirmed")
	}
}

func TestHelmWorkflowGeneratorSkipsWhenNotConfirmed(t *testing.T) {
	tempDir := t.TempDir()
	ctx := &WizardContext{Charts: []string{"my-chart"}}
	gen := NewHelmWorkflowGenerator(ctx)

	if err := gen.Generate(tempDir); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if FileExists(filepath.Join(tempDir, ".github", "workflows", "build_helm.yaml")) {
		t.Error("should not generate workflows when not confirmed")
	}
}

func TestHelmWorkflowGeneratorGenerateDoesNotCreateWrappers(t *testing.T) {
	tempDir := t.TempDir()
	ctx := &WizardContext{
		Root:         tempDir,
		Charts:       []string{"my-chart"},
		MajorVersion: "4",
	}
	gen := NewHelmWorkflowGenerator(ctx)
	gen.confirmed = true

	if err := gen.Generate(tempDir); err != nil {
		t.Fatalf("Generate failed: %v", err)
	}

	wfDir := filepath.Join(tempDir, ".github", "workflows")
	if FileExists(filepath.Join(wfDir, "build_helm.yaml")) {
		t.Error("build_helm.yaml wrapper should not be generated")
	}
	if FileExists(filepath.Join(wfDir, "publish_helm.yaml")) {
		t.Error("publish_helm.yaml wrapper should not be generated")
	}
}
