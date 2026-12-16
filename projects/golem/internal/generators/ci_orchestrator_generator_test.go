package generators

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/builder"
	"github.com/duplicateguid/golem/projects/golem/internal/config"
)

func TestCIOrchestratorGeneratorName(t *testing.T) {
	ctx := &WizardContext{Mapping: make(ArtifactMapping)}
	gen := NewCIOrchestratorGenerator(ctx)
	if gen.Name() != "CI Orchestrator" {
		t.Errorf("expected %q, got %q", "CI Orchestrator", gen.Name())
	}
}

func TestCIOrchestratorGeneratorDescription(t *testing.T) {
	ctx := &WizardContext{Mapping: make(ArtifactMapping)}
	gen := NewCIOrchestratorGenerator(ctx)
	desc := gen.Description()
	if desc == "" {
		t.Error("Description() should not be empty")
	}
	if !strings.Contains(desc, "ci.yaml") {
		t.Error("Description should mention ci.yaml")
	}
}

func TestCIOrchestratorGeneratorRequiresEmpty(t *testing.T) {
	ctx := &WizardContext{Mapping: make(ArtifactMapping)}
	gen := NewCIOrchestratorGenerator(ctx)
	if reqs := gen.Requires(); len(reqs) != 0 {
		t.Errorf("expected no requirements for empty context, got %v", reqs)
	}
}

func TestCIOrchestratorGeneratorRequiresOnlyProjects(t *testing.T) {
	ctx := &WizardContext{Projects: []string{"app"}, Mapping: make(ArtifactMapping)}
	gen := NewCIOrchestratorGenerator(ctx)
	reqs := gen.Requires()
	if len(reqs) != 1 || reqs[0] != "Build Projects" {
		t.Errorf("expected [Build Projects], got %v", reqs)
	}
}

func TestCIOrchestratorGeneratorRequiresOnlyContainers(t *testing.T) {
	ctx := &WizardContext{Containers: []string{"c1"}, Mapping: make(ArtifactMapping)}
	gen := NewCIOrchestratorGenerator(ctx)
	reqs := gen.Requires()
	if len(reqs) != 1 || reqs[0] != "Build Containers" {
		t.Errorf("expected [Build Containers], got %v", reqs)
	}
}

func TestCIOrchestratorGeneratorRequiresOnlyCharts(t *testing.T) {
	ctx := &WizardContext{Charts: []string{"ch1"}, Mapping: make(ArtifactMapping)}
	gen := NewCIOrchestratorGenerator(ctx)
	reqs := gen.Requires()
	if len(reqs) != 1 || reqs[0] != "Build Helm Charts" {
		t.Errorf("expected [Build Helm Charts], got %v", reqs)
	}
}

func TestCIOrchestratorGeneratorRequiresAll(t *testing.T) {
	ctx := &WizardContext{
		Projects:   []string{"p"},
		Containers: []string{"c"},
		Charts:     []string{"ch"},
		Mapping:    make(ArtifactMapping),
	}
	gen := NewCIOrchestratorGenerator(ctx)
	reqs := gen.Requires()
	expected := map[string]bool{
		"Build Projects":    true,
		"Build Containers":  true,
		"Build Helm Charts": true,
	}
	if len(reqs) != 3 {
		t.Fatalf("expected 3 requirements, got %d: %v", len(reqs), reqs)
	}
	for _, r := range reqs {
		if !expected[r] {
			t.Errorf("unexpected requirement: %q", r)
		}
	}
}

func TestCIOrchestratorGeneratorDetectAlwaysTrue(t *testing.T) {
	ctx := &WizardContext{Mapping: make(ArtifactMapping)}
	gen := NewCIOrchestratorGenerator(ctx)
	if !gen.Detect(t.TempDir()) {
		t.Error("Detect should always return true")
	}
}

func TestCIOrchestratorGeneratorSetConfirmed(t *testing.T) {
	ctx := &WizardContext{Mapping: make(ArtifactMapping)}
	gen := NewCIOrchestratorGenerator(ctx)
	gen.SetConfirmed(true)
	if !gen.confirmed {
		t.Error("SetConfirmed(true) should set confirmed")
	}
}

func TestCIOrchestratorGeneratorGenerateCreatesAllFiles(t *testing.T) {
	tempDir := t.TempDir()
	ctx := &WizardContext{
		Root:         tempDir,
		Projects:     []string{"api"},
		Containers:   []string{"runner"},
		Charts:       []string{"my-chart"},
		Mapping:      ArtifactMapping{"runner": {"api"}},
		MajorVersion: "4",
	}
	gen := NewCIOrchestratorGenerator(ctx)
	gen.confirmed = true

	if err := gen.Generate(tempDir); err != nil {
		t.Fatalf("Generate failed: %v", err)
	}

	wfDir := filepath.Join(tempDir, ".github", "workflows")
	assertFileExists(t, filepath.Join(wfDir, "ci.yaml"))
	if FileExists(filepath.Join(wfDir, "publish_release.yaml")) {
		t.Error("publish_release.yaml wrapper should not be generated")
	}
}

func TestCIOrchestratorGeneratorCIContainsDockerDeps(t *testing.T) {
	ctx := &WizardContext{
		Root:         t.TempDir(),
		Projects:     []string{"api", "worker"},
		Containers:   []string{"runner"},
		Mapping:      ArtifactMapping{"runner": {"api", "worker"}},
		MajorVersion: "4",
	}

	// Docker dependency wiring lives in the fat orchestrator (the eject output),
	// not the thin default, so exercise it through RenderEject.
	content := renderFatCI(t, ctx)
	assertContains(t, content, "build_docker:")
	assertContains(t, content, "needs: [build_projects]")
	assertContains(t, content, "build_projects:")
	assertContains(t, content, "uses: duplicateguid/orion-workflows/.github/workflows/golem-build-docker.yaml@"+ReusableWorkflowsVersion)
	// With no release or prerelease remote configured, the generated ci.yaml
	// must not emit registry overrides.
	assertNotContains(t, content, "prerelease-registry:")
	assertNotContains(t, content, "release-registry:")
}

func TestCIOrchestratorGeneratorEmitsRegistryOverrides(t *testing.T) {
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

	ctx := &WizardContext{
		Root:         t.TempDir(),
		Projects:     []string{"api"},
		Containers:   []string{"runner"},
		Mapping:      ArtifactMapping{"runner": {"api"}},
		MajorVersion: "4",
	}

	// Registry overrides are emitted by the fat orchestrator (eject output).
	content := renderFatCI(t, ctx)
	assertContains(t, content, "with:")
	assertContains(t, content, `prerelease-registry: "custom-prerelease.example.com"`)
	assertContains(t, content, `release-registry: "custom-release.example.com"`)
}

// TestCIOrchestratorGeneratorUsesRunnerImage holds the fat orchestrator's job
// container to the golem-runner image under the shared registry prefix.
func TestCIOrchestratorGeneratorUsesRunnerImage(t *testing.T) {
	ctx := &WizardContext{
		Root:         t.TempDir(),
		Projects:     []string{"api"},
		Mapping:      make(ArtifactMapping),
		MajorVersion: "1",
	}

	content := renderFatCI(t, ctx)
	assertContains(t, content, "image: "+builder.ImageRegistryPrefix+"golem-runner:1-latest")
}

func TestCIOrchestratorGeneratorPublishReleaseContentInCI(t *testing.T) {
	ctx := &WizardContext{
		Root:         t.TempDir(),
		Projects:     []string{"api"},
		Mapping:      make(ArtifactMapping),
		MajorVersion: "4",
	}

	// publish_release is a fat-orchestrator job; it lives in the eject output.
	content := renderFatCI(t, ctx)
	assertContains(t, content, "publish_release:")
	assertContains(t, content, "duplicateguid/orion-workflows/.github/workflows/golem-publish-release.yaml@"+ReusableWorkflowsVersion)
	assertContains(t, content, "contents: write")

	// This repo has no containers, so build_docker is not emitted and
	// publish_release must not name it.
	jobs := parseCIJobs(t, content)
	if _, ok := jobs["build_docker"]; ok {
		t.Fatal("build_docker must not be emitted for a container-less repo")
	}
	if got, want := jobs["publish_release"], []string{"build_projects"}; !reflect.DeepEqual(got, want) {
		t.Errorf("publish_release needs = %v, want %v", got, want)
	}
}

func TestCIOrchestratorDockerDependencies(t *testing.T) {
	ctx := &WizardContext{
		Mapping: ArtifactMapping{
			"c1": {"api", "worker"},
			"c2": {"api", "shared"},
		},
	}
	gen := NewCIOrchestratorGenerator(ctx)
	deps := gen.dockerDependencies()

	// Should be sorted and deduplicated
	expected := []string{"api", "shared", "worker"}
	if len(deps) != len(expected) {
		t.Fatalf("expected %d deps, got %d: %v", len(expected), len(deps), deps)
	}
	for i, e := range expected {
		if deps[i] != e {
			t.Errorf("deps[%d] = %q, want %q", i, deps[i], e)
		}
	}
}

func TestCIOrchestratorDockerDependenciesEmpty(t *testing.T) {
	ctx := &WizardContext{Mapping: make(ArtifactMapping)}
	gen := NewCIOrchestratorGenerator(ctx)
	deps := gen.dockerDependencies()
	if len(deps) != 0 {
		t.Errorf("expected no deps, got %v", deps)
	}
}

func TestCIOrchestratorGenerateReadOnlyRoot(t *testing.T) {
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

	ctx := &WizardContext{
		Projects:     []string{"api"},
		Mapping:      make(ArtifactMapping),
		MajorVersion: "4",
	}
	gen := NewCIOrchestratorGenerator(ctx)
	gen.confirmed = true

	// Use AutoOverwrite so the huh prompt is skipped.
	origAO := AutoOverwrite
	AutoOverwrite = true
	defer func() { AutoOverwrite = origAO }()

	err := gen.Generate(roDir)
	if err == nil {
		t.Fatal("expected error for read-only root directory")
	}
}

func TestCIOrchestratorGenerateNotConfirmed(t *testing.T) {
	ctx := &WizardContext{Mapping: make(ArtifactMapping)}
	gen := NewCIOrchestratorGenerator(ctx)
	gen.confirmed = false

	if err := gen.Generate(t.TempDir()); err != nil {
		t.Fatalf("expected nil when not confirmed, got %v", err)
	}
}

func TestCIOrchestratorGeneratorCIPathsIgnore(t *testing.T) {
	tempDir := t.TempDir()
	ctx := &WizardContext{
		Root:         tempDir,
		Projects:     []string{"api"},
		Mapping:      make(ArtifactMapping),
		MajorVersion: "4",
	}
	gen := NewCIOrchestratorGenerator(ctx)
	gen.confirmed = true

	if err := gen.Generate(tempDir); err != nil {
		t.Fatalf("Generate failed: %v", err)
	}

	content := readFileStr(t, filepath.Join(tempDir, ".github", "workflows", "ci.yaml"))
	assertContains(t, content, "paths-ignore:")
	assertContains(t, content, "'docs/**'")
	assertContains(t, content, "'*.md'")
}

// renderFatCI renders the fat orchestrator ci.yaml (the `gol eject ci`
// output) for a context and returns its content. Fat-shape behaviour (leaf
// jobs, docker deps, registry overrides, per-job permissions) is asserted
// through this path since the default generate output is now the thin wrapper.
func renderFatCI(t *testing.T, ctx *WizardContext) string {
	t.Helper()
	gen := NewCIOrchestratorGenerator(ctx)
	files, err := gen.RenderEject("")
	if err != nil {
		t.Fatalf("RenderEject failed: %v", err)
	}
	if len(files) != 1 {
		t.Fatalf("RenderEject returned %d files, want 1", len(files))
	}
	return string(files[0].Content)
}

// wantThinCIJob is the exact ci job every thin ci.yaml must end with.
const wantThinCIJob = `jobs:
  ci:
    uses: duplicateguid/orion-workflows/.github/workflows/golem-ci.yaml@` + ReusableWorkflowsVersion + `
    secrets: inherit
    permissions:
      actions: write
      contents: write
      pages: write
      id-token: write
    with:
      # The runner image tag is the version contract: it carries the CLI together
      # with the aqua-pinned toolchain and the baked private ` + "`mintaka`" + `, all
      # version-matched.
      runner-image-tag: 1-latest
`

// TestCIOrchestratorGeneratorGeneratesThinDefault asserts the DEFAULT generate
// output is the thin single-entry wrapper (F7 / D1): a stamped keep marker, a
// single meta-call job with union permissions, and none of the fat leaf jobs.
func TestCIOrchestratorGeneratorGeneratesThinDefault(t *testing.T) {
	tempDir := t.TempDir()
	ctx := &WizardContext{
		Root:         tempDir,
		Projects:     []string{"api"},
		Containers:   []string{"runner"},
		Charts:       []string{"my-chart"},
		Mapping:      ArtifactMapping{"runner": {"api"}},
		MajorVersion: "4",
	}
	gen := NewCIOrchestratorGenerator(ctx)
	gen.confirmed = true
	if err := gen.Generate(tempDir); err != nil {
		t.Fatalf("Generate failed: %v", err)
	}

	path := filepath.Join(tempDir, ".github", "workflows", "ci.yaml")
	content := readFileStr(t, path)

	// The whole ci job, byte for byte: the floating major tag, the union
	// permissions (D5) and the runner image tag that carries the CLI,
	// ending in a newline.
	if !strings.HasSuffix(content, wantThinCIJob) {
		t.Errorf("thin ci.yaml does not end with the expected ci job.\ngot:\n%s\nwant suffix:\n%s", content, wantThinCIJob)
	}

	// The thin wrapper never inlines the fat orchestrator jobs.
	for _, absent := range []string{"set_version:", "build_projects:", "build_docker:", "build_helm:", "publish_helm:", "publish_release:"} {
		assertNotContains(t, content, absent)
	}

	// ci-schema=2 stamp is the literal first line and is HasKeepMarker-detected.
	if got := ExtractCISchema(path); got != CISchemaThin {
		t.Errorf("ExtractCISchema = %d, want %d", got, CISchemaThin)
	}
	if !HasKeepMarker(path) {
		t.Error("thin ci.yaml must be HasKeepMarker-detected")
	}
	assertContains(t, content, CISchemaMarkerLine(CISchemaThin))
}

// TestCIOrchestratorRenderEjectFatShape asserts RenderEject expands the full fat
// orchestrator (the eject escape hatch) with every applicable leaf job.
func TestCIOrchestratorRenderEjectFatShape(t *testing.T) {
	ctx := &WizardContext{
		Root:         t.TempDir(),
		Projects:     []string{"api"},
		Containers:   []string{"runner"},
		Charts:       []string{"my-chart"},
		Mapping:      ArtifactMapping{"runner": {"api"}},
		MajorVersion: "4",
	}
	content := renderFatCI(t, ctx)
	for _, want := range []string{"set_version:", "build_projects:", "build_docker:", "build_helm:", "publish_helm:", "publish_release:"} {
		assertContains(t, content, want)
	}
	assertNotContains(t, content, "orion-workflows/.github/workflows/golem-ci.yaml@")

	// build_docker is emitted here, so publish_release must gate on it: it is
	// the sole producer of the sbom-images artifact the release attaches.
	jobs := parseCIJobs(t, content)
	if got, want := jobs["publish_release"], []string{"build_projects", "build_docker"}; !reflect.DeepEqual(got, want) {
		t.Errorf("publish_release needs = %v, want %v", got, want)
	}
}

// TestCIOrchestratorRenderEjectIsNotMigrated is a regression test: the fat
// `gol eject ci` output is user-owned, so it must carry the ejected stamp
// on line 1 and the fat→thin recognizer must never offer to migrate it back.
func TestCIOrchestratorRenderEjectIsNotMigrated(t *testing.T) {
	ctx := &WizardContext{
		Root:         t.TempDir(),
		Projects:     []string{"api"},
		Containers:   []string{"runner"},
		Charts:       []string{"my-chart"},
		Mapping:      ArtifactMapping{"runner": {"api"}},
		MajorVersion: "4",
	}
	content := renderFatCI(t, ctx)
	if first, _, _ := strings.Cut(content, "\n"); first != CIEjectedMarkerLine() {
		t.Fatalf("eject ci line 1 = %q, want %q", first, CIEjectedMarkerLine())
	}

	root := t.TempDir()
	writeCIWorkflow(t, root, content)
	if _, ok, err := DetectCIMigration(root); err != nil || ok {
		t.Errorf("DetectCIMigration on ejected ci.yaml = (ok=%v, err=%v), want (false, nil)", ok, err)
	}
}

// TestCIOrchestratorFatPerJobPermissions locks in per-job permissions for the fat
// orchestrator (the `gol eject ci` output, T4): every reusable-workflow
// job declares per-job `permissions:` matching its callee's least-privilege
// needs, plus the top-level read-only default. Table-driven over each job block.
func TestCIOrchestratorFatPerJobPermissions(t *testing.T) {
	ctx := &WizardContext{
		Root:         t.TempDir(),
		Projects:     []string{"api"},
		Containers:   []string{"runner"},
		Charts:       []string{"my-chart"},
		Mapping:      make(ArtifactMapping),
		MajorVersion: "4",
	}
	content := renderFatCI(t, ctx)

	// Top-level read-only default.
	assertContains(t, content, "permissions:\n  contents: read")

	perJob := []struct {
		job   string
		block string
	}{
		{"build_projects", "    permissions:\n      actions: write\n      contents: read"},
		{"build_docker", "    permissions:\n      actions: write\n      contents: read"},
		{"build_helm", "    permissions:\n      actions: write\n      contents: read"},
		{"publish_helm", "    permissions:\n      actions: read\n      contents: read"},
		{"publish_release", "    permissions:\n      actions: read\n      contents: write"},
	}
	for _, tc := range perJob {
		t.Run(tc.job, func(t *testing.T) {
			assertContains(t, content, tc.job+":")
			assertContains(t, content, tc.block)
		})
	}

	// The orion-actions golem-version pin is @v2 (the live line).
	assertContains(t, content, "orion-actions/actions/golem-version@v2")
	// The orion-workflows leaf pins follow the 4-latest line.
	assertContains(t, content, "golem-build-projects.yaml@"+ReusableWorkflowsVersion)
	assertNotContains(t, content, "golem-version@v1")
}
