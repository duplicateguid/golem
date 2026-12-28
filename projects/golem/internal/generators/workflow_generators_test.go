package generators

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// ---------- CIOrchestratorGenerator tests ----------

func TestCIOrchestratorGeneratorDetect(t *testing.T) {
	ctx := &WizardContext{Mapping: make(ArtifactMapping)}
	gen := NewCIOrchestratorGenerator(ctx)
	if !gen.Detect("/tmp") {
		t.Error("CIOrchestratorGenerator.Detect should always return true")
	}
}

func TestCIOrchestratorGeneratorGenerateSkipsWhenNotConfirmed(t *testing.T) {
	ctx := &WizardContext{Mapping: make(ArtifactMapping)}
	gen := NewCIOrchestratorGenerator(ctx)
	err := gen.Generate(t.TempDir())
	if err != nil {
		t.Fatalf("Expected no error, got %v", err)
	}
}

func TestCIOrchestratorGeneratorGenerateCreatesFiles(t *testing.T) {
	ctx := &WizardContext{
		Root:       t.TempDir(),
		Projects:   []string{"api", "worker"},
		Containers: []string{"api-image"},
		Charts:     []string{"my-chart"},
		Mapping:    ArtifactMapping{"api-image": {"api"}},
	}

	// The fat orchestrator (eject output) wires every leaf reusable workflow.
	ciContent := renderFatCI(t, ctx)
	assertContains(t, ciContent, "build_projects:")
	assertContains(t, ciContent, "build_docker:")
	assertContains(t, ciContent, "build_helm:")
	assertContains(t, ciContent, "publish_helm:")
	assertContains(t, ciContent, "publish_release:")
	assertContains(t, ciContent, reusableWorkflow("build-projects"))
	assertContains(t, ciContent, reusableWorkflow("build-docker"))
	assertContains(t, ciContent, reusableWorkflow("build-helm"))
	assertContains(t, ciContent, reusableWorkflow("publish-helm"))
	assertContains(t, ciContent, reusableWorkflow("publish-release"))
	assertContains(t, ciContent, "permissions:")
	assertContains(t, ciContent, "contents: write")

	// build_docker produces the sbom-images artifact publish_release attaches,
	// so the release must gate on it wherever it is emitted.
	if got, want := parseCIJobs(t, ciContent)["publish_release"], []string{"set_version", "build_projects", "build_docker"}; !reflect.DeepEqual(got, want) {
		t.Errorf("publish_release needs = %v, want %v", got, want)
	}
}

func TestCIOrchestratorGeneratorCIWithoutContainers(t *testing.T) {
	ctx := &WizardContext{
		Root:     t.TempDir(),
		Projects: []string{"myapp"},
		Mapping:  make(ArtifactMapping),
	}

	// Fat-orchestrator conditionals: no containers/charts ⇒ no docker/helm jobs.
	ciContent := renderFatCI(t, ctx)
	if strings.Contains(ciContent, "build_docker:") {
		t.Error("ci.yaml should not contain build_docker when no containers exist")
	}
	if strings.Contains(ciContent, "build_helm:") {
		t.Error("ci.yaml should not contain build_helm when no charts exist")
	}
	if strings.Contains(ciContent, "publish_helm:") {
		t.Error("ci.yaml should not contain publish_helm when no charts exist")
	}
}

// ---------- BuildProjectsGenerator tests ----------

func TestBuildProjectsGeneratorDetect(t *testing.T) {
	ctx := &WizardContext{Projects: []string{"api"}, Mapping: make(ArtifactMapping)}
	gen := NewBuildProjectsGenerator(ctx)
	if !gen.Detect("/tmp") {
		t.Error("BuildProjectsGenerator.Detect should return true when projects exist")
	}

	ctxEmpty := &WizardContext{Mapping: make(ArtifactMapping)}
	genEmpty := NewBuildProjectsGenerator(ctxEmpty)
	if genEmpty.Detect("/tmp") {
		t.Error("BuildProjectsGenerator.Detect should return false when no projects exist")
	}
}

func TestBuildProjectsGeneratorGenerate(t *testing.T) {
	tempDir := t.TempDir()
	ctx := &WizardContext{
		Root:     tempDir,
		Projects: []string{"api", "worker"},
		Mapping:  make(ArtifactMapping),
	}
	gen := NewBuildProjectsGenerator(ctx)
	gen.confirmed = true

	err := gen.Generate(tempDir)
	if err != nil {
		t.Fatalf("Generate failed: %v", err)
	}

	if FileExists(filepath.Join(tempDir, ".github", "workflows", "build_projects.yaml")) {
		t.Error("build_projects.yaml wrapper should not be generated")
	}
}

// ---------- DockerWorkflowGenerator tests ----------

func TestDockerWorkflowGeneratorDetect(t *testing.T) {
	tempDir := t.TempDir()
	ctx := &WizardContext{
		Root:       tempDir,
		Containers: []string{"my-container"},
		Mapping:    make(ArtifactMapping),
	}
	gen := NewDockerWorkflowGenerator(ctx)
	if gen.Detect(tempDir) {
		t.Error("Should not detect without images/ directory")
	}
	mkdirs(t, filepath.Join(tempDir, "images", "my-container"))
	if !gen.Detect(tempDir) {
		t.Error("Should detect with images/ directory and entries")
	}
}

func TestDockerWorkflowGeneratorGenerateWithMapping(t *testing.T) {
	tempDir := t.TempDir()
	ctx := &WizardContext{
		Root:       tempDir,
		Projects:   []string{"api", "worker"},
		Containers: []string{"api-image", "all-in-one"},
		Mapping: ArtifactMapping{
			"api-image":  {"api"},
			"all-in-one": {"api", "worker"},
		},
	}
	gen := NewDockerWorkflowGenerator(ctx)
	gen.confirmed = true

	err := gen.Generate(tempDir)
	if err != nil {
		t.Fatalf("Generate failed: %v", err)
	}

	if FileExists(filepath.Join(tempDir, ".github", "workflows", "build_docker.yaml")) {
		t.Error("build_docker.yaml wrapper should not be generated")
	}
}

func TestDockerWorkflowGeneratorGenerateWithoutMapping(t *testing.T) {
	tempDir := t.TempDir()
	ctx := &WizardContext{
		Root:       tempDir,
		Containers: []string{"my-container"},
		Mapping:    make(ArtifactMapping),
	}
	gen := NewDockerWorkflowGenerator(ctx)
	gen.confirmed = true

	err := gen.Generate(tempDir)
	if err != nil {
		t.Fatalf("Generate failed: %v", err)
	}

	if FileExists(filepath.Join(tempDir, ".github", "workflows", "build_docker.yaml")) {
		t.Error("build_docker.yaml wrapper should not be generated")
	}
}

// ---------- HelmWorkflowGenerator tests ----------

func TestHelmWorkflowGeneratorDetect(t *testing.T) {
	tempDir := t.TempDir()
	ctx := &WizardContext{
		Root:   tempDir,
		Charts: []string{"my-chart"},
	}
	gen := NewHelmWorkflowGenerator(ctx)
	if gen.Detect(tempDir) {
		t.Error("Should not detect without helm-charts/ directory")
	}
	mkdirs(t, filepath.Join(tempDir, "helm-charts", "my-chart"))
	if !gen.Detect(tempDir) {
		t.Error("Should detect with helm-charts/ directory and entries")
	}
}

func TestHelmWorkflowGeneratorGenerate(t *testing.T) {
	tempDir := t.TempDir()
	ctx := &WizardContext{
		Root:   tempDir,
		Charts: []string{"my-chart"},
	}
	gen := NewHelmWorkflowGenerator(ctx)
	gen.confirmed = true

	err := gen.Generate(tempDir)
	if err != nil {
		t.Fatalf("Generate failed: %v", err)
	}

	if FileExists(filepath.Join(tempDir, ".github", "workflows", "build_helm.yaml")) {
		t.Error("build_helm.yaml wrapper should not be generated")
	}
	if FileExists(filepath.Join(tempDir, ".github", "workflows", "publish_helm.yaml")) {
		t.Error("publish_helm.yaml wrapper should not be generated")
	}
}

// ---------- GHPagesWorkflowGenerator tests ----------

func TestGHPagesWorkflowGenerator(t *testing.T) {
	tempDir := t.TempDir()
	gen := NewGHPagesWorkflowGenerator(&WizardContext{MajorVersion: "4"})
	gen.confirmed = true

	err := gen.Generate(tempDir)
	if err != nil {
		t.Fatalf("Generate failed: %v", err)
	}

	assertFileExists(t, filepath.Join(tempDir, ".github", "workflows", "documentation.yaml"))
}

func TestGHPagesWorkflowGeneratorNotConfirmed(t *testing.T) {
	tempDir := t.TempDir()
	gen := NewGHPagesWorkflowGenerator(&WizardContext{MajorVersion: "4"})

	err := gen.Generate(tempDir)
	if err != nil {
		t.Fatalf("Generate failed: %v", err)
	}

	wfPath := filepath.Join(tempDir, ".github", "workflows", "documentation.yaml")
	if _, err := os.Stat(wfPath); err == nil {
		t.Error("Should not generate workflow when not confirmed")
	}
}

// ---------- Additional generator edge case tests ----------

func TestCIOrchestratorGeneratorWithChartsOnly(t *testing.T) {
	ctx := &WizardContext{
		Root:    t.TempDir(),
		Charts:  []string{"chart1"},
		Mapping: make(ArtifactMapping),
	}

	// build_helm is a fat-orchestrator job (eject output).
	ciContent := renderFatCI(t, ctx)
	assertContains(t, ciContent, "build_helm:")
}

func TestBuildProjectsGeneratorSkipsWhenNotConfirmed(t *testing.T) {
	ctx := &WizardContext{Projects: []string{"api"}, Mapping: make(ArtifactMapping)}
	gen := NewBuildProjectsGenerator(ctx)
	// Not confirmed
	err := gen.Generate(t.TempDir())
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
}

func TestHelmWorkflowGeneratorGenerateSkipsWhenNotConfirmed(t *testing.T) {
	ctx := &WizardContext{Charts: []string{"chart1"}}
	gen := NewHelmWorkflowGenerator(ctx)
	err := gen.Generate(t.TempDir())
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
}

func TestCIOrchestratorGeneratorGenerateWithContainersAndCharts(t *testing.T) {
	ctx := &WizardContext{
		Root:       t.TempDir(),
		Projects:   []string{"api"},
		Containers: []string{"runner"},
		Charts:     []string{"chart1"},
		Mapping:    ArtifactMapping{"runner": {"api"}},
	}

	// Full fat orchestrator (eject output) with every leaf job present.
	ciContent := renderFatCI(t, ctx)
	assertContains(t, ciContent, "build_projects:")
	assertContains(t, ciContent, "build_docker:")
	assertContains(t, ciContent, "build_helm:")
	assertContains(t, ciContent, "publish_helm:")
	assertContains(t, ciContent, "publish_release:")

	// Every needs entry must resolve to an emitted job, and publish_release must
	// gate on build_docker wherever build_docker exists.
	jobs := parseCIJobs(t, ciContent)
	assertNeedsResolve(t, jobs)
	assertPublishReleaseGatesOnDocker(t, jobs)
}
