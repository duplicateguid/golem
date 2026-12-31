package generators

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"udit.ca/golem/internal/builder"
)

func TestStageArtifactsContainerTaskYAML(t *testing.T) {
	result := stageArtifactsContainerTaskYAML("images", "runner", []string{"api", "worker"})
	assertContains(t, result, "runner")
	assertContains(t, result, "api")
	assertContains(t, result, "worker")
	assertContains(t, result, "mkdir -p")
	assertContains(t, result, "cp -r")
}

func TestStageArtifactsContainerTaskYAML_NestedName(t *testing.T) {
	result := stageArtifactsContainerTaskYAML("images", "base/secure/go", []string{"api"})
	// Container paths in mkdir/cp should keep slashes (valid filesystem path).
	assertContains(t, result, "images/base/secure/go/artifacts/api")
	assertContains(t, result, "base/secure/go")
}

func TestStageArtifactsParentTaskYAMLFrom_NestedNames(t *testing.T) {
	gen := &TaskfileGenerator{ctx: &WizardContext{}}
	result := gen.stageArtifactsParentTaskYAMLFrom([]string{"base/secure/go", "runner"})
	// Task names must sanitize slashes to dashes.
	assertContains(t, result, "stage-artifacts-base-secure-go")
	assertContains(t, result, "stage-artifacts-runner")
	// Must NOT contain slashes in task names.
	assertNotContains(t, result, "stage-artifacts-base/secure/go")
}

// ---------- Dockerfile-based stage-artifacts detection ----------

func TestDetectStagingNeeds_NoContainersNoMapping(t *testing.T) {
	gen := &TaskfileGenerator{cachedExternal: make(map[string][]builder.ExternalCopySource), ctx: &WizardContext{
		Root:    t.TempDir(),
		Mapping: make(ArtifactMapping),
	}}
	result := gen.detectStagingNeeds()
	if len(result) != 0 {
		t.Errorf("expected 0 staging needs, got %d", len(result))
	}
}

func TestDetectStagingNeeds_ArtifactMappingOnly(t *testing.T) {
	gen := &TaskfileGenerator{cachedExternal: make(map[string][]builder.ExternalCopySource), ctx: &WizardContext{
		Root:    t.TempDir(),
		Mapping: ArtifactMapping{"runner": {"api"}},
	}}
	result := gen.detectStagingNeeds()
	if len(result) != 1 {
		t.Fatalf("expected 1 staging need, got %d", len(result))
	}
	if _, ok := result["runner"]; !ok {
		t.Error("expected runner in staging needs")
	}
}

func TestDetectStagingNeeds_DockerfileExternalSources(t *testing.T) {
	tmp := t.TempDir()

	// Create container with Dockerfile referencing external file
	containerDir := filepath.Join(tmp, "images", "myapp")
	if err := os.MkdirAll(containerDir, 0755); err != nil {
		t.Fatal(err)
	}
	dockerfile := "FROM alpine\nCOPY config.json /app/\n"
	if err := os.WriteFile(filepath.Join(containerDir, "Dockerfile"), []byte(dockerfile), 0644); err != nil {
		t.Fatal(err)
	}

	// Create the external file at repo root
	if err := os.WriteFile(filepath.Join(tmp, "config.json"), []byte("{}"), 0644); err != nil {
		t.Fatal(err)
	}

	gen := &TaskfileGenerator{ctx: &WizardContext{
		Root:       tmp,
		Containers: []string{"myapp"},
		Mapping:    make(ArtifactMapping),
	}}
	// Populate the cache as Generate() would before calling detectStagingNeeds.
	gen.detectAndCacheExternalSources()
	result := gen.detectStagingNeeds()
	if len(result) != 1 {
		t.Fatalf("expected 1 staging need, got %d", len(result))
	}
	yamlString := result["myapp"]
	assertContains(t, yamlString, "cp -r config.json images/myapp/config.json")
}

func TestDetectStagingNeeds_LocalFilesNoStaging(t *testing.T) {
	tmp := t.TempDir()

	// Create container with Dockerfile referencing a local file
	containerDir := filepath.Join(tmp, "images", "myapp")
	if err := os.MkdirAll(containerDir, 0755); err != nil {
		t.Fatal(err)
	}
	// File exists in build context
	if err := os.WriteFile(filepath.Join(containerDir, "app.bin"), []byte("bin"), 0644); err != nil {
		t.Fatal(err)
	}
	dockerfile := "FROM alpine\nCOPY app.bin /usr/bin/\n"
	if err := os.WriteFile(filepath.Join(containerDir, "Dockerfile"), []byte(dockerfile), 0644); err != nil {
		t.Fatal(err)
	}

	gen := &TaskfileGenerator{ctx: &WizardContext{
		Root:       tmp,
		Containers: []string{"myapp"},
		Mapping:    make(ArtifactMapping),
	}}
	gen.detectAndCacheExternalSources()
	result := gen.detectStagingNeeds()
	if len(result) != 0 {
		t.Errorf("expected 0 staging needs for local files, got %d", len(result))
	}
}

// TestDetectStagingNeeds_RepoRelativeLocalPath verifies that when a Dockerfile
// uses a repo-root-relative path (e.g. images/myapp/lib/) but the base
// name already exists locally in the build context, no staging task is generated.
// The Dockerfile still gets its path rewritten, but no cp is emitted.
func TestDetectStagingNeeds_RepoRelativeLocalPath(t *testing.T) {
	tmp := t.TempDir()

	containerDir := filepath.Join(tmp, "images", "myapp")
	libDir := filepath.Join(containerDir, "lib")
	if err := os.MkdirAll(libDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(libDir, "util.py"), []byte("code"), 0644); err != nil {
		t.Fatal(err)
	}
	// Dockerfile references the local dir using a repo-root-relative path
	dockerfile := "FROM alpine\nCOPY images/myapp/lib/ /app/lib/\n"
	if err := os.WriteFile(filepath.Join(containerDir, "Dockerfile"), []byte(dockerfile), 0644); err != nil {
		t.Fatal(err)
	}

	gen := &TaskfileGenerator{ctx: &WizardContext{
		Root:       tmp,
		Containers: []string{"myapp"},
		Mapping:    make(ArtifactMapping),
	}}
	gen.detectAndCacheExternalSources()
	result := gen.detectStagingNeeds()
	// No staging task should be produced — the content is local
	if len(result) != 0 {
		t.Errorf("expected 0 staging needs for repo-relative local path, got %d: %v", len(result), result)
	}
}

func TestRewriteDockerfileCopyPaths(t *testing.T) {
	tmp := t.TempDir()
	df := filepath.Join(tmp, "Dockerfile")
	original := "FROM alpine\nCOPY nuget.config /app\nCOPY test/MyApp.Test /app\nRUN echo done\n"
	if err := os.WriteFile(df, []byte(original), 0644); err != nil {
		t.Fatal(err)
	}

	external := []ExternalCopySource{
		{CopySource: CopySource{Src: "nuget.config", Dest: "/app", Line: 2, Instruction: "COPY"}, RepoPath: "nuget.config", StagedPath: "nuget.config"},
		{CopySource: CopySource{Src: "test/MyApp.Test", Dest: "/app", Line: 3, Instruction: "COPY"}, RepoPath: "test/MyApp.Test", StagedPath: "MyApp.Test"},
	}

	if err := RewriteDockerfileCopyPaths(df, external); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	content := readFileStr(t, df)
	// nuget.config should stay the same (already basename)
	assertContains(t, content, "COPY nuget.config /app")
	// test/MyApp.Test should be rewritten to MyApp.Test
	assertContains(t, content, "COPY MyApp.Test /app")
	// RUN should be unchanged
	assertContains(t, content, "RUN echo done")
}

func TestRewriteDockerfileCopyPaths_SkipsFromStage(t *testing.T) {
	tmp := t.TempDir()
	df := filepath.Join(tmp, "Dockerfile")
	original := "FROM alpine AS build\nCOPY src/ /app/\nFROM alpine\nCOPY --from=build /app/ /final/\nCOPY external.txt /data/\n"
	if err := os.WriteFile(df, []byte(original), 0644); err != nil {
		t.Fatal(err)
	}

	external := []ExternalCopySource{
		{CopySource: CopySource{Src: "external.txt", Dest: "/data/", Line: 5, Instruction: "COPY"}, RepoPath: "external.txt", StagedPath: "external.txt"},
	}

	if err := RewriteDockerfileCopyPaths(df, external); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	content := readFileStr(t, df)
	// --from=build line should be unchanged
	assertContains(t, content, "COPY --from=build /app/ /final/")
}

func TestRewriteDockerfileCopyPaths_EmptyExternal(t *testing.T) {
	tmp := t.TempDir()
	df := filepath.Join(tmp, "Dockerfile")
	original := "FROM alpine\nCOPY src/ /app/\n"
	if err := os.WriteFile(df, []byte(original), 0644); err != nil {
		t.Fatal(err)
	}

	if err := RewriteDockerfileCopyPaths(df, nil); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	content := readFileStr(t, df)
	if content != original {
		t.Errorf("file should be unchanged with empty external list")
	}
}

func TestTaskfileGeneratorWithExternalDockerfileSources(t *testing.T) {
	tmp := t.TempDir()

	// Create container with Dockerfile referencing external files
	containerDir := filepath.Join(tmp, "images", "tests")
	if err := os.MkdirAll(containerDir, 0755); err != nil {
		t.Fatal(err)
	}
	dockerfile := "FROM alpine\nCOPY nuget.config /app\nCOPY test/MyTests /app\n"
	if err := os.WriteFile(filepath.Join(containerDir, "Dockerfile"), []byte(dockerfile), 0644); err != nil {
		t.Fatal(err)
	}

	// Create external files at repo root
	if err := os.WriteFile(filepath.Join(tmp, "nuget.config"), []byte("config"), 0644); err != nil {
		t.Fatal(err)
	}
	testDir := filepath.Join(tmp, "test", "MyTests")
	if err := os.MkdirAll(testDir, 0755); err != nil {
		t.Fatal(err)
	}

	ctx := &WizardContext{
		Root:       tmp,
		Containers: []string{"tests"},
		Charts:     []string{},
		Mapping:    make(ArtifactMapping),
	}
	gen := NewTaskfileGenerator(ctx)
	gen.confirmed = true

	if err := gen.Generate(tmp); err != nil {
		t.Fatalf("Generate failed: %v", err)
	}

	// Check taskfile has stage-artifacts tasks
	taskfileContent := readFileStr(t, filepath.Join(tmp, "taskfile.yml"))
	assertContains(t, taskfileContent, "stage-artifacts-tests")
	assertContains(t, taskfileContent, "stage-artifacts")
	assertContains(t, taskfileContent, "cp -r nuget.config images/tests/nuget.config")

	// Check Dockerfile was rewritten
	dfContent := readFileStr(t, filepath.Join(containerDir, "Dockerfile"))
	assertContains(t, dfContent, "COPY MyTests /app")
	// nuget.config stays the same (it's already the basename)
	assertContains(t, dfContent, "COPY nuget.config /app")
}

// ExternalCopySource is used by tests — re-export from builder.
type ExternalCopySource = builder.ExternalCopySource

type CopySource = builder.CopySource

// ---------- containers-only stage-artifacts generation ----------

func TestGenerateContainersOnlyCreatesStageArtifacts(t *testing.T) {
	tempDir := t.TempDir()
	ctx := &WizardContext{
		Root:       tempDir,
		Containers: []string{"app"},
		Mapping:    make(ArtifactMapping),
	}
	gen := NewTaskfileGenerator(ctx)
	gen.SetConfirmed(true)

	if err := gen.Generate(tempDir); err != nil {
		t.Fatalf("Generate failed: %v", err)
	}

	content := readFileStr(t, filepath.Join(tempDir, "taskfile.yml"))
	assertContains(t, content, "version:")
	assertContains(t, content, "SEMVER")
	assertContains(t, content, "SKIP_VALIDATION_ARG")
	assertContains(t, content, "stage-artifacts")
	assertContains(t, content, "Stage artifacts into container build contexts")
	// Should NOT have per-container stubs, build, or clean tasks
	assertNotContains(t, content, "stage-artifacts-app")
	assertNotContains(t, content, "default:")
	assertNotContains(t, content, "build-projects")
	assertNotContains(t, content, "clean-project")
	assertNotContains(t, content, "clean-projects")
}

func TestGenerateContainersOnlyMultipleContainers(t *testing.T) {
	tempDir := t.TempDir()
	ctx := &WizardContext{
		Root:       tempDir,
		Containers: []string{"worker", "api"},
		Mapping:    make(ArtifactMapping),
	}
	gen := NewTaskfileGenerator(ctx)
	gen.SetConfirmed(true)

	if err := gen.Generate(tempDir); err != nil {
		t.Fatalf("Generate failed: %v", err)
	}

	content := readFileStr(t, filepath.Join(tempDir, "taskfile.yml"))
	assertContains(t, content, "stage-artifacts")
	// Should be a simple no-op, no per-container stubs
	assertNotContains(t, content, "stage-artifacts-api")
	assertNotContains(t, content, "stage-artifacts-worker")
	assertNotContains(t, content, "build-projects")
}

func TestGenerateContainersWithMappingUsesRealStaging(t *testing.T) {
	tempDir := t.TempDir()
	ctx := &WizardContext{
		Root:       tempDir,
		Containers: []string{"app"},
		Mapping:    ArtifactMapping{"app": {"svc"}},
	}
	gen := NewTaskfileGenerator(ctx)
	gen.SetConfirmed(true)

	if err := gen.Generate(tempDir); err != nil {
		t.Fatalf("Generate failed: %v", err)
	}

	content := readFileStr(t, filepath.Join(tempDir, "taskfile.yml"))
	assertContains(t, content, "stage-artifacts-app")
	assertContains(t, content, "cp -r artifacts/projects/svc/")
	assertNotContains(t, content, "No staging configured")
}

func TestNoopStageTaskYAML(t *testing.T) {
	if !strings.Contains(stageArtifactsNoopYAML, "desc:") {
		t.Error("expected desc field in output")
	}
	if !strings.Contains(stageArtifactsNoopYAML, "Stage artifacts") {
		t.Error("expected stage artifacts description in output")
	}
}
