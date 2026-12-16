package generators

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/config"
)

func TestDockerWorkflowGeneratorName(t *testing.T) {
	ctx := &WizardContext{Mapping: make(ArtifactMapping)}
	gen := NewDockerWorkflowGenerator(ctx)
	if gen.Name() != "Build Containers" {
		t.Errorf("expected %q, got %q", "Build Containers", gen.Name())
	}
}

func TestDockerWorkflowGeneratorDescription(t *testing.T) {
	ctx := &WizardContext{Mapping: make(ArtifactMapping)}
	gen := NewDockerWorkflowGenerator(ctx)
	desc := gen.Description()
	if !strings.Contains(desc, "container") {
		t.Error("Description should mention containers")
	}
}

func TestDockerWorkflowGeneratorRequiresCIOrchestrator(t *testing.T) {
	ctx := &WizardContext{Mapping: make(ArtifactMapping)}
	gen := NewDockerWorkflowGenerator(ctx)
	reqs := gen.Requires()
	want := []string{"CI Orchestrator"}
	if len(reqs) != len(want) {
		t.Fatalf("expected Requires() = %v, got %v", want, reqs)
	}
	for i, req := range reqs {
		if req != want[i] {
			t.Errorf("expected Requires() = %v, got %v", want, reqs)
		}
	}
}

func TestDockerWorkflowGeneratorDetectNoContainersDir(t *testing.T) {
	tempDir := t.TempDir()
	ctx := &WizardContext{Containers: []string{"app"}, Mapping: make(ArtifactMapping)}
	gen := NewDockerWorkflowGenerator(ctx)
	if gen.Detect(tempDir) {
		t.Error("should not detect without containers/ directory")
	}
}

func TestDockerWorkflowGeneratorDetectEmptyContainersList(t *testing.T) {
	tempDir := t.TempDir()
	mkdirs(t, filepath.Join(tempDir, "containers"))
	ctx := &WizardContext{Mapping: make(ArtifactMapping)}
	gen := NewDockerWorkflowGenerator(ctx)
	if gen.Detect(tempDir) {
		t.Error("should not detect with empty containers list")
	}
}

func TestDockerWorkflowGeneratorDetectWithContainers(t *testing.T) {
	tempDir := t.TempDir()
	mkdirs(t, filepath.Join(tempDir, "containers", "app"))
	ctx := &WizardContext{Containers: []string{"app"}, Mapping: make(ArtifactMapping)}
	gen := NewDockerWorkflowGenerator(ctx)
	if !gen.Detect(tempDir) {
		t.Error("should detect with containers/ directory and entries")
	}
}

func TestDockerWorkflowGeneratorSetConfirmed(t *testing.T) {
	ctx := &WizardContext{Mapping: make(ArtifactMapping)}
	gen := NewDockerWorkflowGenerator(ctx)
	gen.SetConfirmed(true)
	if !gen.confirmed {
		t.Error("SetConfirmed(true) should set confirmed")
	}
}

func TestDockerWorkflowGeneratorSkipsWhenNotConfirmed(t *testing.T) {
	tempDir := t.TempDir()
	ctx := &WizardContext{Containers: []string{"app"}, Mapping: make(ArtifactMapping)}
	gen := NewDockerWorkflowGenerator(ctx)

	if err := gen.Generate(tempDir); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if FileExists(filepath.Join(tempDir, ".github", "workflows", "build_docker.yaml")) {
		t.Error("should not generate workflow when not confirmed")
	}
}

func stubDockerRemoteFn(t *testing.T) {
	t.Helper()
	origFn := getDockerRemoteFn
	getDockerRemoteFn = func(name string) (*config.DockerRemoteConfig, error) {
		switch name {
		case "prerelease":
			return &config.DockerRemoteConfig{URL: "docker-prerelease-local.example.com"}, nil
		case "release":
			return &config.DockerRemoteConfig{URL: "docker-release-local.example.com"}, nil
		default:
			return nil, fmt.Errorf("not configured")
		}
	}
	t.Cleanup(func() { getDockerRemoteFn = origFn })
}

func TestDockerWorkflowGeneratorGenerateDoesNotCreateWrapper(t *testing.T) {
	stubDockerRemoteFn(t)
	tempDir := t.TempDir()
	ctx := &WizardContext{
		Root:         tempDir,
		Projects:     []string{"api", "worker"},
		Containers:   []string{"runner"},
		Mapping:      ArtifactMapping{"runner": {"api", "worker"}},
		MajorVersion: "4",
	}
	gen := NewDockerWorkflowGenerator(ctx)
	gen.confirmed = true

	if err := gen.Generate(tempDir); err != nil {
		t.Fatalf("Generate failed: %v", err)
	}

	if FileExists(filepath.Join(tempDir, ".github", "workflows", "build_docker.yaml")) {
		t.Error("build_docker.yaml wrapper should not be generated")
	}
}

func TestDockerRegistryURLsDefault(t *testing.T) {
	stubDockerRemoteFn(t)

	prereleaseRegistry, releaseRegistry := dockerRegistryURLs()
	if prereleaseRegistry != "docker-prerelease-local.example.com" {
		t.Errorf("unexpected prerelease registry %q", prereleaseRegistry)
	}
	if releaseRegistry != "docker-release-local.example.com" {
		t.Errorf("unexpected release registry %q", releaseRegistry)
	}
}

func TestDockerWorkflowGeneratorGenerateCustomRegistries(t *testing.T) {
	origFn := getDockerRemoteFn
	getDockerRemoteFn = func(name string) (*config.DockerRemoteConfig, error) {
		switch name {
		case "prerelease":
			return &config.DockerRemoteConfig{URL: "custom-prerelease.example.com"}, nil
		case "release":
			return &config.DockerRemoteConfig{URL: "custom-release.example.com"}, nil
		default:
			return nil, fmt.Errorf("not configured")
		}
	}
	t.Cleanup(func() { getDockerRemoteFn = origFn })

	prereleaseRegistry, releaseRegistry := dockerRegistryURLs()
	if prereleaseRegistry != "custom-prerelease.example.com" {
		t.Errorf("unexpected prerelease registry %q", prereleaseRegistry)
	}
	if releaseRegistry != "custom-release.example.com" {
		t.Errorf("unexpected release registry %q", releaseRegistry)
	}
	if strings.Contains(prereleaseRegistry, "docker-prerelease-local.example.com") {
		t.Error("should not contain default prerelease registry")
	}
	if strings.Contains(releaseRegistry, "docker-release-local.example.com") {
		t.Error("should not contain default release registry")
	}
}
