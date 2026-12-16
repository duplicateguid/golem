package generators

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// ---------- WizardContext tests ----------

func TestNewWizardContext(t *testing.T) {
	tempDir := t.TempDir()
	mkdirs(t,
		filepath.Join(tempDir, "projects", "api"),
		filepath.Join(tempDir, "projects", "worker"),
		filepath.Join(tempDir, "containers", "api-image"),
		filepath.Join(tempDir, "containers", "infra-image"),
		filepath.Join(tempDir, "charts", "my-chart"),
	)
	ctx := NewWizardContext(tempDir)
	assertSliceEqual(t, []string{"api", "worker"}, ctx.Projects, "projects")
	assertSliceEqual(t, []string{"api-image", "infra-image"}, ctx.Containers, "containers")
	assertSliceEqual(t, []string{"my-chart"}, ctx.Charts, "charts")
}

func TestNewWizardContextEmpty(t *testing.T) {
	tempDir := t.TempDir()
	ctx := NewWizardContext(tempDir)
	if len(ctx.Projects) != 0 {
		t.Errorf("Expected no projects, got %v", ctx.Projects)
	}
	if len(ctx.Containers) != 0 {
		t.Errorf("Expected no containers, got %v", ctx.Containers)
	}
	if len(ctx.Charts) != 0 {
		t.Errorf("Expected no charts, got %v", ctx.Charts)
	}
}

// ---------- ParseMajorVersion tests ----------

func TestParseMajorVersion(t *testing.T) {
	tests := []struct {
		input string
		want  string
	}{
		{"4.8.0", "4"},
		{"5.0.0-alpha.1", "5"},
		{"10.2.3", "10"},
		{"1.0.0", "1"},
		{"dev", "dev"},
		{"", ""},
		{"3", "3"},
	}
	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			got := ParseMajorVersion(tt.input)
			if got != tt.want {
				t.Errorf("ParseMajorVersion(%q) = %q, want %q", tt.input, got, tt.want)
			}
		})
	}
}

// ---------- ArtifactMapping tests ----------

func TestArtifactMappingHasArtifacts(t *testing.T) {
	am := ArtifactMapping{}
	if am.HasArtifacts() {
		t.Error("Empty mapping should not have artifacts")
	}
	am["container1"] = []string{}
	if am.HasArtifacts() {
		t.Error("Mapping with empty slices should not have artifacts")
	}
	am["container1"] = []string{"project1"}
	if !am.HasArtifacts() {
		t.Error("Mapping with entries should have artifacts")
	}
}

func TestArtifactMappingAllProjects(t *testing.T) {
	am := ArtifactMapping{
		"container1": {"api", "worker"},
		"container2": {"api", "shared"},
	}
	projects := am.AllProjects()
	if len(projects) != 3 {
		t.Errorf("Expected 3 unique projects, got %d: %v", len(projects), projects)
	}
	for _, expected := range []string{"api", "worker", "shared"} {
		found := false
		for _, p := range projects {
			if p == expected {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("Expected project %q in AllProjects result", expected)
		}
	}
}

// ---------- Helper function tests ----------

func TestDirExistsGenerator(t *testing.T) {
	dir := t.TempDir()
	if !DirExists(dir) {
		t.Error("DirExists should return true for existing directory")
	}
	if DirExists(filepath.Join(dir, "nonexistent")) {
		t.Error("DirExists should return false for nonexistent directory")
	}
}

func TestListSubdirs(t *testing.T) {
	dir := t.TempDir()
	mkdirs(t, filepath.Join(dir, "alpha"), filepath.Join(dir, "beta"))
	if err := os.WriteFile(filepath.Join(dir, "file.txt"), []byte("hi"), 0644); err != nil {
		t.Fatal(err)
	}
	subs := listSubdirs(dir)
	assertSliceEqual(t, []string{"alpha", "beta"}, subs, "subdirs")
}

func TestListSubdirsNonexistent(t *testing.T) {
	subs := listSubdirs("/nonexistent/path")
	if subs != nil {
		t.Errorf("Expected nil for nonexistent dir, got %v", subs)
	}
}

// ---------- BackupWorkflows tests ----------

func TestBackupWorkflowsMovesDirectory(t *testing.T) {
	dir := t.TempDir()
	wfDir := filepath.Join(dir, ".github", "workflows")
	mkdirs(t, wfDir)
	if err := os.WriteFile(filepath.Join(wfDir, "ci.yml"), []byte("name: CI"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wfDir, "build.yaml"), []byte("name: Build"), 0644); err != nil {
		t.Fatal(err)
	}

	backed, err := BackupWorkflows(dir)
	if err != nil {
		t.Fatalf("BackupWorkflows failed: %v", err)
	}
	if !backed {
		t.Error("Expected backup to be performed")
	}

	backupDir := filepath.Join(dir, ".github", "workflows.old")
	if !DirExists(backupDir) {
		t.Error("Expected .github/workflows.old/ to exist")
	}
	if DirExists(wfDir) {
		t.Error("Expected .github/workflows/ to be removed after backup")
	}
	assertFileExists(t, filepath.Join(backupDir, "ci.yml"))
	assertFileExists(t, filepath.Join(backupDir, "build.yaml"))
}

func TestBackupWorkflowsNoopWithoutDirectory(t *testing.T) {
	dir := t.TempDir()

	backed, err := BackupWorkflows(dir)
	if err != nil {
		t.Fatalf("BackupWorkflows failed: %v", err)
	}
	if backed {
		t.Error("Expected no backup when workflows directory does not exist")
	}
}

func TestBackupWorkflowsNoopWithEmptyDirectory(t *testing.T) {
	dir := t.TempDir()
	wfDir := filepath.Join(dir, ".github", "workflows")
	mkdirs(t, wfDir)

	backed, err := BackupWorkflows(dir)
	if err != nil {
		t.Fatalf("BackupWorkflows failed: %v", err)
	}
	if backed {
		t.Error("Expected no backup when workflows directory has no workflow files")
	}
}

func TestBackupWorkflowsErrorsWhenBackupExists(t *testing.T) {
	dir := t.TempDir()
	wfDir := filepath.Join(dir, ".github", "workflows")
	backupDir := filepath.Join(dir, ".github", "workflows.old")
	mkdirs(t, wfDir, backupDir)
	if err := os.WriteFile(filepath.Join(wfDir, "ci.yml"), []byte("name: CI"), 0644); err != nil {
		t.Fatal(err)
	}

	_, err := BackupWorkflows(dir)
	if err == nil {
		t.Fatal("Expected error when backup directory already exists")
	}
	if !strings.Contains(err.Error(), "already exists") {
		t.Errorf("Expected error about existing backup dir, got: %v", err)
	}
}

func TestRenderTemplate(t *testing.T) {
	tmpl := `Hello {{.Name}}, items: {{join .Items ", "}}`
	data := struct {
		Name  string
		Items []string
	}{Name: "world", Items: []string{"a", "b", "c"}}
	result, err := RenderTemplate("test", tmpl, data)
	if err != nil {
		t.Fatalf("RenderTemplate failed: %v", err)
	}
	expected := "Hello world, items: a, b, c"
	if result != expected {
		t.Errorf("Expected %q, got %q", expected, result)
	}
}

func TestRenderTemplateInvalid(t *testing.T) {
	_, err := RenderTemplate("bad", "{{.Invalid", nil)
	if err == nil {
		t.Error("Expected error for invalid template")
	}
}

func TestWriteFileWithPromptCreatesNew(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "subdir", "file.txt")
	err := WriteFileWithPrompt(path, "hello world")
	if err != nil {
		t.Fatalf("WriteFileWithPrompt failed: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("Failed to read created file: %v", err)
	}
	if string(data) != "hello world" {
		t.Errorf("Expected hello world, got %q", string(data))
	}
}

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
	assertContains(t, ciContent, "duplicateguid/orion-workflows/.github/workflows/golem-build-projects.yaml@"+ReusableWorkflowsVersion)
	assertContains(t, ciContent, "duplicateguid/orion-workflows/.github/workflows/golem-build-docker.yaml@"+ReusableWorkflowsVersion)
	assertContains(t, ciContent, "duplicateguid/orion-workflows/.github/workflows/golem-build-helm.yaml@"+ReusableWorkflowsVersion)
	assertContains(t, ciContent, "duplicateguid/orion-workflows/.github/workflows/golem-publish-helm.yaml@"+ReusableWorkflowsVersion)
	assertContains(t, ciContent, "duplicateguid/orion-workflows/.github/workflows/golem-publish-release.yaml@"+ReusableWorkflowsVersion)
	assertContains(t, ciContent, "permissions:")
	assertContains(t, ciContent, "contents: write")

	// build_docker produces the sbom-images artifact publish_release attaches,
	// so the release must gate on it wherever it is emitted.
	if got, want := parseCIJobs(t, ciContent)["publish_release"], []string{"build_projects", "build_docker"}; !reflect.DeepEqual(got, want) {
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
		t.Error("Should not detect without containers/ directory")
	}
	mkdirs(t, filepath.Join(tempDir, "containers", "my-container"))
	if !gen.Detect(tempDir) {
		t.Error("Should detect with containers/ directory and entries")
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
		t.Error("Should not detect without charts/ directory")
	}
	mkdirs(t, filepath.Join(tempDir, "charts", "my-chart"))
	if !gen.Detect(tempDir) {
		t.Error("Should detect with charts/ directory and entries")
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

// ---------- TaskfileGenerator tests ----------

func TestTaskfileGeneratorCreateNew(t *testing.T) {
	tempDir := t.TempDir()
	ctx := &WizardContext{
		Root:       tempDir,
		Projects:   []string{"api", "worker"},
		Containers: []string{"api-image"},
		Mapping: ArtifactMapping{
			"api-image": {"api"},
		},
	}
	gen := NewTaskfileGenerator(ctx)
	gen.confirmed = true

	err := gen.Generate(tempDir)
	if err != nil {
		t.Fatalf("Generate failed: %v", err)
	}

	content := readFileStr(t, filepath.Join(tempDir, "taskfile.yml"))
	assertContains(t, content, "version:")
	assertContains(t, content, "build-api")
	assertContains(t, content, "build-worker")
	assertContains(t, content, "build-projects")
	assertContains(t, content, "stage-artifacts-api-image")
	assertContains(t, content, "stage-artifacts")
	assertContains(t, content, "artifacts/projects/api")
	assertContains(t, content, "rm -rf artifacts/projects")
	assertContains(t, content, "clean-project")
	assertContains(t, content, "clean-projects")

	// Blank lines should separate task definitions
	assertTasksSeparatedByBlankLines(t, content)
}

func TestTaskfileGeneratorCreateNewWithoutContainers(t *testing.T) {
	tempDir := t.TempDir()
	ctx := &WizardContext{
		Root:     tempDir,
		Projects: []string{"myapp"},
		Mapping:  make(ArtifactMapping),
	}
	gen := NewTaskfileGenerator(ctx)
	gen.confirmed = true

	err := gen.Generate(tempDir)
	if err != nil {
		t.Fatalf("Generate failed: %v", err)
	}

	content := readFileStr(t, filepath.Join(tempDir, "taskfile.yml"))
	assertContains(t, content, "build-myapp")
	assertContains(t, content, "build-projects")
	assertContains(t, content, "clean-project")
	assertContains(t, content, "clean-projects")

}

func TestTaskfileGeneratorMergeRemovesResetPermissions(t *testing.T) {
	tempDir := t.TempDir()
	// Simulate an older taskfile where resetPermissions still exists.
	existingTaskfile := `version: "3"

tasks:
  default:
    cmds:
      - task: build-projects
  build-myapp:
    desc: "Build myapp project"
    cmds:
      - echo "build"
  build-projects:
    desc: Build all projects
    cmds:
      - echo "build all"
  clean-project:
    desc: Clean a single project
    cmds:
      - echo "clean"
  clean-projects:
    desc: Clean all project artifacts
    cmds:
      - echo "clean all"
  resetPermissions:
    internal: true
    platforms: [linux, darwin]
    desc: Reset file permissions for build directories
    cmds:
      - cmd: |
          sudo chown -R $(whoami):$(whoami) . || true
        ignore_error: true
`
	taskfilePath := filepath.Join(tempDir, "taskfile.yml")
	if err := os.WriteFile(taskfilePath, []byte(existingTaskfile), 0644); err != nil {
		t.Fatal(err)
	}

	ctx := &WizardContext{
		Root:     tempDir,
		Projects: []string{"myapp"},
		Mapping:  make(ArtifactMapping),
	}
	gen := NewTaskfileGenerator(ctx)
	gen.confirmed = true

	err := gen.Generate(tempDir)
	if err != nil {
		t.Fatalf("Generate failed: %v", err)
	}

	content := readFileStr(t, taskfilePath)
	assertNotContains(t, content, "resetPermissions")
	assertNotContains(t, content, "chown -R")
}

func TestTaskfileGeneratorMerge(t *testing.T) {
	tempDir := t.TempDir()
	existingTaskfile := "version: \"3\"\n\nvars:\n  CUSTOM_VAR: \"hello\"\n\ntasks:\n  build:\n    cmds:\n      - echo \"my custom build\"\n  custom-task:\n    cmds:\n      - echo \"custom\"\n"
	taskfilePath := filepath.Join(tempDir, "taskfile.yml")
	if err := os.WriteFile(taskfilePath, []byte(existingTaskfile), 0644); err != nil {
		t.Fatal(err)
	}

	ctx := &WizardContext{
		Root:       tempDir,
		Projects:   []string{"api"},
		Containers: []string{"api-image"},
		Mapping:    ArtifactMapping{"api-image": {"api"}},
	}
	gen := NewTaskfileGenerator(ctx)
	gen.confirmed = true

	err := gen.Generate(tempDir)
	if err != nil {
		t.Fatalf("Generate failed: %v", err)
	}

	content := readFileStr(t, taskfilePath)
	assertContains(t, content, "custom-task")
	assertContains(t, content, "build-api")
	assertContains(t, content, "build-projects")
	assertContains(t, content, "stage-artifacts-api-image")
	assertContains(t, content, "stage-artifacts")
	assertContains(t, content, "rm -rf artifacts/projects")
	assertContains(t, content, "clean-project")
	assertContains(t, content, "clean-projects")

	// Merged tasks should be separated by blank lines
	assertTasksSeparatedByBlankLines(t, content)
}

func TestTaskfileGeneratorMergePreservesBlankLines(t *testing.T) {
	tempDir := t.TempDir()
	// Existing taskfile already has blank lines between tasks
	existingTaskfile := "version: \"3\"\n\ntasks:\n  build:\n    cmds:\n      - echo \"build\"\n\n  deploy:\n    cmds:\n      - echo \"deploy\"\n"
	taskfilePath := filepath.Join(tempDir, "taskfile.yml")
	if err := os.WriteFile(taskfilePath, []byte(existingTaskfile), 0644); err != nil {
		t.Fatal(err)
	}

	ctx := &WizardContext{
		Root:     tempDir,
		Projects: []string{"svc"},
		Mapping:  make(ArtifactMapping),
	}
	gen := NewTaskfileGenerator(ctx)
	gen.confirmed = true

	err := gen.Generate(tempDir)
	if err != nil {
		t.Fatalf("Generate failed: %v", err)
	}

	content := readFileStr(t, taskfilePath)
	assertContains(t, content, "build:") // existing task preserved
	assertContains(t, content, "deploy:")
	assertContains(t, content, "build-svc")

	// All tasks should be separated by blank lines, no triple-blank-lines
	assertTasksSeparatedByBlankLines(t, content)
	if strings.Contains(content, "\n\n\n") {
		t.Error("Found triple blank line — blank lines should not be duplicated")
	}
}

func TestTaskfileGeneratorSkipsWhenNotConfirmed(t *testing.T) {
	tempDir := t.TempDir()
	ctx := &WizardContext{Root: tempDir, Mapping: make(ArtifactMapping)}
	gen := NewTaskfileGenerator(ctx)

	err := gen.Generate(tempDir)
	if err != nil {
		t.Fatalf("Expected no error, got %v", err)
	}
	if FileExists(filepath.Join(tempDir, "taskfile.yml")) {
		t.Error("Should not create taskfile when not confirmed")
	}
}

func TestTaskfileGeneratorInstallChartsUsesSEMVER(t *testing.T) {
	tempDir := t.TempDir()
	ctx := &WizardContext{
		Root:     tempDir,
		Projects: []string{"api"},
		Charts:   []string{"my-chart", "other-chart"},
		Mapping:  make(ArtifactMapping),
	}
	gen := NewTaskfileGenerator(ctx)
	gen.confirmed = true

	err := gen.Generate(tempDir)
	if err != nil {
		t.Fatalf("Generate failed: %v", err)
	}

	content := readFileStr(t, filepath.Join(tempDir, "taskfile.yml"))

	// install-charts task should use gol deploy chart
	assertContains(t, content, "install-charts")
	assertContains(t, content, "gol deploy chart")

	// vars section should define SEMVER
	assertContains(t, content, "SEMVER:")
	assertContains(t, content, "mintaka repo-version")
}

func TestTaskfileGeneratorMergeInstallChartsUsesSEMVER(t *testing.T) {
	tempDir := t.TempDir()
	existingTaskfile := "version: \"3\"\n\ntasks:\n  build:\n    cmds:\n      - echo \"build\"\n"
	taskfilePath := filepath.Join(tempDir, "taskfile.yml")
	if err := os.WriteFile(taskfilePath, []byte(existingTaskfile), 0644); err != nil {
		t.Fatal(err)
	}

	ctx := &WizardContext{
		Root:     tempDir,
		Projects: []string{"api"},
		Charts:   []string{"web-chart"},
		Mapping:  make(ArtifactMapping),
	}
	gen := NewTaskfileGenerator(ctx)
	gen.confirmed = true

	err := gen.Generate(tempDir)
	if err != nil {
		t.Fatalf("Generate failed: %v", err)
	}

	content := readFileStr(t, taskfilePath)

	// Merged taskfile should use gol deploy chart in install-charts
	assertContains(t, content, "install-charts")
	assertContains(t, content, "gol deploy chart")

	// vars section should exist with SEMVER
	assertContains(t, content, "SEMVER:")
}

// ---------- GitignoreGenerator tests ----------

func TestGitignoreGeneratorCreatesNew(t *testing.T) {
	tempDir := t.TempDir()
	gen := NewGitignoreGenerator(nil)
	gen.confirmed = true

	err := gen.Generate(tempDir)
	if err != nil {
		t.Fatalf("Generate failed: %v", err)
	}

	content := readFileStr(t, filepath.Join(tempDir, ".gitignore"))
	assertContains(t, content, "artifacts/")
	assertContains(t, content, "logs/")
	assertContains(t, content, "docs/public/")
	assertContains(t, content, "docs/resources/_gen/")
	assertContains(t, content, "docs/.hugo_build.lock")
}

func TestGitignoreGeneratorAppendsToExisting(t *testing.T) {
	tempDir := t.TempDir()
	existing := "node_modules/\n.env\n"
	if err := os.WriteFile(filepath.Join(tempDir, ".gitignore"), []byte(existing), 0644); err != nil {
		t.Fatal(err)
	}

	gen := NewGitignoreGenerator(nil)
	gen.confirmed = true

	err := gen.Generate(tempDir)
	if err != nil {
		t.Fatalf("Generate failed: %v", err)
	}

	content := readFileStr(t, filepath.Join(tempDir, ".gitignore"))
	assertContains(t, content, "node_modules/")
	assertContains(t, content, ".env")
	assertContains(t, content, "artifacts/")
	assertContains(t, content, "logs/")
	assertContains(t, content, "docs/public/")
	assertContains(t, content, "docs/resources/_gen/")
	assertContains(t, content, "docs/.hugo_build.lock")
}

func TestGitignoreGeneratorSkipsDuplicates(t *testing.T) {
	tempDir := t.TempDir()
	existing := "artifacts/\nlogs/\ndocs/public/\ndocs/resources/_gen/\ndocs/.hugo_build.lock\n"
	if err := os.WriteFile(filepath.Join(tempDir, ".gitignore"), []byte(existing), 0644); err != nil {
		t.Fatal(err)
	}

	gen := NewGitignoreGenerator(nil)
	gen.confirmed = true

	err := gen.Generate(tempDir)
	if err != nil {
		t.Fatalf("Generate failed: %v", err)
	}

	content := readFileStr(t, filepath.Join(tempDir, ".gitignore"))
	if strings.Contains(content, "# Golem generated files") {
		t.Error("Should not add header when all entries already exist")
	}
}

// ---------- YAML merge helper tests ----------

func TestFindMappingValue(t *testing.T) {
	yamlStr := "tasks:\n  build:\n    cmds: []\nvars:\n  FOO: bar\n"
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(yamlStr), &doc); err != nil {
		t.Fatal(err)
	}
	root := doc.Content[0]
	tasks := findMappingValue(root, "tasks")
	if tasks == nil {
		t.Fatal("Expected to find tasks key")
	}
	vars := findMappingValue(root, "vars")
	if vars == nil {
		t.Fatal("Expected to find vars key")
	}
	nope := findMappingValue(root, "nonexistent")
	if nope != nil {
		t.Error("Expected nil for nonexistent key")
	}
}

func TestCollectMappingKeys(t *testing.T) {
	yamlStr := "build:\n  cmds: []\ntest:\n  cmds: []\ndeploy:\n  cmds: []\n"
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(yamlStr), &doc); err != nil {
		t.Fatal(err)
	}
	keys := collectMappingKeys(doc.Content[0])
	for _, expected := range []string{"build", "test", "deploy"} {
		if !keys[expected] {
			t.Errorf("Expected key %q", expected)
		}
	}
	if keys["nonexistent"] {
		t.Error("Should not have nonexistent key")
	}
}

// ---------- OutputSink tests ----------

func TestSetOutputRedirects(t *testing.T) {
	var buf strings.Builder
	SetOutput(&buf)
	defer ResetOutput()

	PrintInfo("hello from test")
	got := buf.String()
	if !strings.Contains(got, "hello from test") {
		t.Errorf("Expected output to contain 'hello from test', got %q", got)
	}
}

func TestResetOutputRestoresStdout(t *testing.T) {
	var buf strings.Builder
	SetOutput(&buf)
	ResetOutput()

	// After reset, output should go to os.Stdout (not buf)
	PrintInfo("after reset")
	if strings.Contains(buf.String(), "after reset") {
		t.Error("Output should not go to buf after ResetOutput()")
	}
}

func TestPrintStatusThroughSink(t *testing.T) {
	var buf strings.Builder
	SetOutput(&buf)
	defer ResetOutput()

	PrintStatus("file created")
	PrintSkip("file skipped")
	PrintWarn("warning msg")

	got := buf.String()
	if !strings.Contains(got, "file created") {
		t.Error("Expected 'file created' in output")
	}
	if !strings.Contains(got, "file skipped") {
		t.Error("Expected 'file skipped' in output")
	}
	if !strings.Contains(got, "warning msg") {
		t.Error("Expected 'warning msg' in output")
	}
}

// ---------- ConfirmOverwrite tests ----------

func TestConfirmOverwriteFileDoesNotExist(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "nonexistent.txt")
	if !ConfirmOverwrite(path) {
		t.Error("ConfirmOverwrite should return true for non-existent file")
	}
}

func TestConfirmOverwriteAutoOverwrite(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "existing.txt")
	if err := os.WriteFile(path, []byte("data"), 0644); err != nil {
		t.Fatal(err)
	}

	orig := AutoOverwrite
	AutoOverwrite = true
	defer func() { AutoOverwrite = orig }()

	if !ConfirmOverwrite(path) {
		t.Error("ConfirmOverwrite should return true when AutoOverwrite is set")
	}
}

func TestConfirmOverwriteAutoOverwriteFalseSkipped(t *testing.T) {
	// When file exists and AutoOverwrite is false, ConfirmOverwrite
	// attempts an interactive huh prompt that hangs in non-TTY environments.
	// This test documents the expected behavior without triggering the prompt.
	t.Skip("requires interactive TTY — tested via integration tests")
}

// ---------- detectExisting tests ----------

func TestDetectExistingAllPresent(t *testing.T) {
	dir := t.TempDir()
	wfDir := filepath.Join(dir, ".github", "workflows")
	mkdirs(t, wfDir, filepath.Join(dir, "docs"))
	for _, f := range []string{"ci.yaml", "build_projects.yaml", "build_docker.yaml", "build_helm.yaml", "documentation.yaml"} {
		if err := os.WriteFile(filepath.Join(wfDir, f), []byte("name: test"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "taskfile.yml"), []byte("version: 3"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".gitignore"), []byte("artifacts/\nlogs/\ndocs/public/\ndocs/resources/_gen/\ndocs/.hugo_build.lock\n"), 0644); err != nil {
		t.Fatal(err)
	}

	ctx := NewWizardContext(dir)
	expected := map[string]bool{
		"Taskfile Generation":   true,
		"CI Orchestrator":       true,
		"Build Projects":        true,
		"Build Containers":      true,
		"Build Helm Charts":     true,
		"GitHub Pages Workflow": true,
		"Documentation":         true,
		".gitignore Updates":    true,
	}
	for k, v := range expected {
		if ctx.Existing[k] != v {
			t.Errorf("expected Existing[%q]=%v, got %v", k, v, ctx.Existing[k])
		}
	}
}

func TestDetectExistingNonePresent(t *testing.T) {
	dir := t.TempDir()
	ctx := NewWizardContext(dir)
	for _, name := range []string{"Taskfile Generation", "CI Orchestrator", "Build Projects", "Build Containers", ".gitignore Updates"} {
		if ctx.Existing[name] {
			t.Errorf("expected Existing[%q]=false for empty dir", name)
		}
	}
}

func TestDetectExistingDirectReusableWorkflows(t *testing.T) {
	dir := t.TempDir()
	wfDir := filepath.Join(dir, ".github", "workflows")
	mkdirs(t, wfDir)
	ciContent := strings.Join([]string{
		"uses: duplicateguid/golem/.github/workflows/golem-build-projects.yaml@v4",
		"uses: duplicateguid/golem/.github/workflows/golem-build-docker.yaml@v4",
		"uses: duplicateguid/golem/.github/workflows/golem-build-helm.yaml@v4",
	}, "\n")
	if err := os.WriteFile(filepath.Join(wfDir, "ci.yaml"), []byte(ciContent), 0644); err != nil {
		t.Fatal(err)
	}

	ctx := NewWizardContext(dir)
	for _, name := range []string{"Build Projects", "Build Containers", "Build Helm Charts"} {
		if !ctx.Existing[name] {
			t.Errorf("expected Existing[%q]=true for ci.yaml direct reference", name)
		}
	}
}

func TestDetectExistingGitignoreWithoutArtifacts(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".gitignore"), []byte("node_modules/\n.env\n"), 0644); err != nil {
		t.Fatal(err)
	}
	ctx := NewWizardContext(dir)
	if ctx.Existing[".gitignore Updates"] {
		t.Error("expected .gitignore Updates=false when artifacts/ is not in .gitignore")
	}
}

// ---------- InjectDependsOnLabels tests ----------

func TestInjectDependsOnLabelsUpdatesExisting(t *testing.T) {
	dir := t.TempDir()
	containerDir := filepath.Join(dir, "containers", "runner")
	mkdirs(t, containerDir)
	dockerfile := filepath.Join(containerDir, "Dockerfile")
	if err := os.WriteFile(dockerfile, []byte("FROM alpine\nLABEL golem.depends-on=\"old\"\n"), 0644); err != nil {
		t.Fatal(err)
	}
	mapping := ArtifactMapping{"runner": {"api", "worker"}}
	if err := InjectDependsOnLabels(dir, []string{"runner"}, mapping); err != nil {
		t.Fatal(err)
	}
	content := readFileStr(t, dockerfile)
	assertContains(t, content, `LABEL golem.depends-on="api,worker"`)
}

func TestInjectDependsOnLabelsSkipsMissing(t *testing.T) {
	dir := t.TempDir()
	mapping := ArtifactMapping{"runner": {"api"}}
	// No Dockerfile exists — should not error
	if err := InjectDependsOnLabels(dir, []string{"runner"}, mapping); err != nil {
		t.Fatal(err)
	}
}

// ---------- WriteFileWithPrompt tests ----------

func TestWriteFileWithPromptAutoOverwrite(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "test.txt")
	if err := os.WriteFile(path, []byte("old"), 0644); err != nil {
		t.Fatal(err)
	}

	orig := AutoOverwrite
	AutoOverwrite = true
	defer func() { AutoOverwrite = orig }()

	if err := WriteFileWithPrompt(path, "new content"); err != nil {
		t.Fatal(err)
	}
	content := readFileStr(t, path)
	if content != "new content" {
		t.Errorf("expected 'new content', got %q", content)
	}
}

// ---------- Misc helper tests ----------

func TestContainsLine(t *testing.T) {
	tests := []struct {
		name string
		text string
		line string
		want bool
	}{
		{"found", "foo\nbar\nbaz", "bar", true},
		{"not found", "foo\nbar", "qux", false},
		{"with whitespace", "  artifacts/  \n", "artifacts/", true},
		{"empty text", "", "foo", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := containsLine(tt.text, tt.line)
			if got != tt.want {
				t.Errorf("containsLine(%q, %q) = %v, want %v", tt.text, tt.line, got, tt.want)
			}
		})
	}
}

func TestListWorkflowFiles(t *testing.T) {
	dir := t.TempDir()
	for _, f := range []string{"ci.yaml", "build.yml", "readme.md"} {
		if err := os.WriteFile(filepath.Join(dir, f), []byte("test"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	mkdirs(t, filepath.Join(dir, "subdir"))
	files := listWorkflowFiles(dir)
	assertSliceEqual(t, []string{"build.yml", "ci.yaml"}, files, "workflow files")
}

func TestListWorkflowFilesNonexistent(t *testing.T) {
	files := listWorkflowFiles("/nonexistent/path")
	if files != nil {
		t.Errorf("expected nil for nonexistent dir, got %v", files)
	}
}

func TestIndentStr(t *testing.T) {
	tests := []struct {
		name  string
		n     int
		input string
		want  string
	}{
		{"basic", 2, "hello\nworld", "  hello\n  world"},
		{"empty lines preserved", 2, "hello\n\nworld", "  hello\n\n  world"},
		{"zero indent", 0, "hello", "hello"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := indentStr(tt.n, tt.input)
			if got != tt.want {
				t.Errorf("indentStr(%d, %q) = %q, want %q", tt.n, tt.input, got, tt.want)
			}
		})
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

func TestInjectDependsOnLabelsInsertNew(t *testing.T) {
	dir := t.TempDir()
	containerDir := filepath.Join(dir, "containers", "runner")
	mkdirs(t, containerDir)
	dockerfile := filepath.Join(containerDir, "Dockerfile")
	content := "FROM alpine\nRUN echo hello\n"
	if err := os.WriteFile(dockerfile, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
	mapping := ArtifactMapping{"runner": {"api"}}
	if err := InjectDependsOnLabels(dir, []string{"runner"}, mapping); err != nil {
		t.Fatal(err)
	}
	result := readFileStr(t, dockerfile)
	assertContains(t, result, `LABEL golem.depends-on="api"`)
}

func TestInjectDependsOnLabelsWithVersionLabel(t *testing.T) {
	dir := t.TempDir()
	containerDir := filepath.Join(dir, "containers", "svc")
	mkdirs(t, containerDir)
	dockerfile := filepath.Join(containerDir, "Dockerfile")
	content := "FROM alpine\nRUN echo hello\n# Version label\nARG version=latest\nLABEL version=$version\n"
	if err := os.WriteFile(dockerfile, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
	mapping := ArtifactMapping{"svc": {"api", "worker"}}
	if err := InjectDependsOnLabels(dir, []string{"svc"}, mapping); err != nil {
		t.Fatal(err)
	}
	result := readFileStr(t, dockerfile)
	assertContains(t, result, `LABEL golem.depends-on="api,worker"`)
	assertContains(t, result, "LABEL version=")
}

func TestInjectDependsOnLabelsEmptyDeps(t *testing.T) {
	dir := t.TempDir()
	containerDir := filepath.Join(dir, "containers", "svc")
	mkdirs(t, containerDir)
	dockerfile := filepath.Join(containerDir, "Dockerfile")
	if err := os.WriteFile(dockerfile, []byte("FROM alpine\n"), 0644); err != nil {
		t.Fatal(err)
	}
	mapping := ArtifactMapping{}
	if err := InjectDependsOnLabels(dir, []string{"svc"}, mapping); err != nil {
		t.Fatal(err)
	}
	result := readFileStr(t, dockerfile)
	assertContains(t, result, `LABEL golem.depends-on=""`)
}

func TestArtifactMappingAllProjectsEmpty(t *testing.T) {
	am := ArtifactMapping{}
	projects := am.AllProjects()
	if len(projects) != 0 {
		t.Errorf("expected 0 projects, got %v", projects)
	}
}

func TestNewWizardContextWithWorkflows(t *testing.T) {
	dir := t.TempDir()
	wfDir := filepath.Join(dir, ".github", "workflows")
	mkdirs(t, wfDir)
	if err := os.WriteFile(filepath.Join(wfDir, "ci.yaml"), []byte("name: CI"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wfDir, "build.yml"), []byte("name: Build"), 0644); err != nil {
		t.Fatal(err)
	}
	ctx := NewWizardContext(dir)
	if len(ctx.GHWorkflows) != 2 {
		t.Errorf("expected 2 workflows, got %v", ctx.GHWorkflows)
	}
}

func TestNewWizardContextWithDocs(t *testing.T) {
	dir := t.TempDir()
	mkdirs(t, filepath.Join(dir, "docs"))
	ctx := NewWizardContext(dir)
	if !ctx.HasDocs {
		t.Error("expected HasDocs=true")
	}
}

func TestWriteFileWithPromptCreatesDirectories(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "a", "b", "c", "file.txt")
	if err := WriteFileWithPrompt(path, "nested content"); err != nil {
		t.Fatal(err)
	}
	content := readFileStr(t, path)
	if content != "nested content" {
		t.Errorf("expected 'nested content', got %q", content)
	}
}

func TestInjectDependsOnLabelsWithCommentBeforeVersion(t *testing.T) {
	dir := t.TempDir()
	containerDir := filepath.Join(dir, "containers", "svc")
	mkdirs(t, containerDir)
	dockerfile := filepath.Join(containerDir, "Dockerfile")
	content := "FROM alpine\nRUN echo hello\n# Version label for tracking\nARG version=latest\nLABEL version=$version\n"
	if err := os.WriteFile(dockerfile, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
	mapping := ArtifactMapping{"svc": {"api"}}
	if err := InjectDependsOnLabels(dir, []string{"svc"}, mapping); err != nil {
		t.Fatal(err)
	}
	result := readFileStr(t, dockerfile)
	assertContains(t, result, `LABEL golem.depends-on="api"`)
	// The depends-on label should come before the version comment block
	depIdx := strings.Index(result, "golem.depends-on")
	verIdx := strings.Index(result, "# Version label")
	if depIdx > verIdx {
		t.Error("expected depends-on label to be inserted before version comment block")
	}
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

func TestWriteFileWithPromptWriteError(t *testing.T) {
	tempDir := t.TempDir()
	path := filepath.Join(tempDir, "file.txt")
	if err := os.MkdirAll(path, 0755); err != nil {
		t.Fatal(err)
	}

	orig := AutoOverwrite
	AutoOverwrite = true
	defer func() { AutoOverwrite = orig }()

	err := WriteFileWithPrompt(path, "content")
	if err == nil {
		t.Error("expected error when writing to a directory path")
	}
}

func TestBackupWorkflowsRenameError(t *testing.T) {
	tempDir := t.TempDir()
	ghDir := filepath.Join(tempDir, ".github")
	wfDir := filepath.Join(ghDir, "workflows")
	mkdirs(t, wfDir)
	if err := os.WriteFile(filepath.Join(wfDir, "ci.yaml"), []byte("name: ci"), 0644); err != nil {
		t.Fatal(err)
	}

	// A regular file at the backup path is not a directory, so the existence
	// guard lets it through and rename(2) of a directory onto it fails with
	// ENOTDIR for every uid, unlike a read-only .github, which root ignores.
	if err := os.WriteFile(filepath.Join(ghDir, "workflows.old"), []byte("not a directory"), 0644); err != nil {
		t.Fatal(err)
	}

	backed, err := BackupWorkflows(tempDir)
	if err == nil {
		t.Fatal("expected an error when the workflows directory cannot be renamed")
	}
	if backed {
		t.Error("BackupWorkflows reported a backup despite failing")
	}
	assertContains(t, err.Error(), "renaming")
}

func TestBackupWorkflowsAlreadyBackedUp(t *testing.T) {
	tempDir := t.TempDir()
	wfDir := filepath.Join(tempDir, ".github", "workflows")
	backupDir := filepath.Join(tempDir, ".github", "workflows.old")
	mkdirs(t, wfDir, backupDir)
	if err := os.WriteFile(filepath.Join(wfDir, "ci.yaml"), []byte("name: ci"), 0644); err != nil {
		t.Fatal(err)
	}

	_, err := BackupWorkflows(tempDir)
	if err == nil {
		t.Error("expected error when backup directory already exists")
	}
	assertContains(t, err.Error(), "already exists")
}

func TestInjectDependsOnLabelsWriteError(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("chmod does not constrain uid 0, so this permission-based failure cannot be produced")
	}
	dir := t.TempDir()
	containerDir := filepath.Join(dir, "containers", "svc")
	mkdirs(t, containerDir)
	dockerfile := filepath.Join(containerDir, "Dockerfile")
	if err := os.WriteFile(dockerfile, []byte("FROM alpine\n"), 0644); err != nil {
		t.Fatal(err)
	}
	// Make file read-only after writing
	if err := os.Chmod(dockerfile, 0444); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chmod(dockerfile, 0644) }()

	mapping := ArtifactMapping{"svc": {"api"}}
	err := InjectDependsOnLabels(dir, []string{"svc"}, mapping)
	if err == nil {
		t.Fatal("expected an error when the Dockerfile cannot be written")
	}
}

func TestInjectDependsOnLabelsUpdateExisting(t *testing.T) {
	dir := t.TempDir()
	containerDir := filepath.Join(dir, "containers", "svc")
	mkdirs(t, containerDir)
	dockerfile := filepath.Join(containerDir, "Dockerfile")
	content := "FROM alpine\nLABEL golem.depends-on=\"old\"\nRUN echo hello\n"
	if err := os.WriteFile(dockerfile, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
	mapping := ArtifactMapping{"svc": {"new-dep"}}
	if err := InjectDependsOnLabels(dir, []string{"svc"}, mapping); err != nil {
		t.Fatal(err)
	}
	result := readFileStr(t, dockerfile)
	assertContains(t, result, `LABEL golem.depends-on="new-dep"`)
	if strings.Contains(result, "old") {
		t.Error("expected old depends-on value to be replaced")
	}
}

func TestBackupWorkflowsCreatesBackupDir(t *testing.T) {
	tempDir := t.TempDir()
	wfDir := filepath.Join(tempDir, ".github", "workflows")
	mkdirs(t, wfDir)
	if err := os.WriteFile(filepath.Join(wfDir, "ci.yaml"), []byte("name: ci"), 0644); err != nil {
		t.Fatal(err)
	}

	backed, err := BackupWorkflows(tempDir)
	if err != nil {
		t.Fatalf("BackupWorkflows failed: %v", err)
	}
	if !backed {
		t.Error("expected backup to succeed")
	}
	backupDir := filepath.Join(tempDir, ".github", "workflows.old")
	assertFileExists(t, filepath.Join(backupDir, "ci.yaml"))
}

func TestGitignoreReadError(t *testing.T) {
	tempDir := t.TempDir()
	gitignorePath := filepath.Join(tempDir, ".gitignore")
	if err := os.MkdirAll(gitignorePath, 0755); err != nil {
		t.Fatal(err)
	}

	gen := NewGitignoreGenerator(nil)
	gen.confirmed = true

	err := gen.Generate(tempDir)
	if err == nil {
		t.Error("expected error when .gitignore is a directory")
	}
}

func TestGitignoreWriteError(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("chmod does not constrain uid 0, so this permission-based failure cannot be produced")
	}
	tempDir := t.TempDir()
	gitignorePath := filepath.Join(tempDir, ".gitignore")
	if err := os.WriteFile(gitignorePath, []byte(""), 0444); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chmod(gitignorePath, 0644) }()

	gen := NewGitignoreGenerator(nil)
	gen.confirmed = true

	err := gen.Generate(tempDir)
	if err == nil {
		t.Fatal("expected an error when .gitignore cannot be written")
	}
}

func TestInjectDependsOnLabelsReadError(t *testing.T) {
	dir := t.TempDir()
	containerDir := filepath.Join(dir, "containers", "svc")
	mkdirs(t, containerDir)
	// A directory named Dockerfile exists but cannot be read (EISDIR) for
	// every uid, unlike a mode-0000 file, which root reads anyway.
	mkdirs(t, filepath.Join(containerDir, "Dockerfile"))

	mapping := ArtifactMapping{"svc": {"api"}}
	err := InjectDependsOnLabels(dir, []string{"svc"}, mapping)
	if err == nil {
		t.Fatal("expected an error when the Dockerfile cannot be read")
	}
	assertContains(t, err.Error(), "reading Dockerfile")
}

func mkdirs(t *testing.T, paths ...string) {
	t.Helper()
	for _, p := range paths {
		if err := os.MkdirAll(p, 0755); err != nil {
			t.Fatalf("Failed to create dir %s: %v", p, err)
		}
	}
}

func assertFileExists(t *testing.T, path string) {
	t.Helper()
	if !FileExists(path) {
		t.Errorf("Expected file to exist: %s", path)
	}
}

func assertContains(t *testing.T, content, substr string) {
	t.Helper()
	if !strings.Contains(content, substr) {
		t.Errorf("Expected content to contain %q, got:\n%s", substr, content)
	}
}

func assertNotContains(t *testing.T, content, substr string) {
	t.Helper()
	if strings.Contains(content, substr) {
		t.Errorf("Expected content NOT to contain %q, got:\n%s", substr, content)
	}
}

func assertSliceEqual(t *testing.T, expected, actual []string, label string) {
	t.Helper()
	if len(expected) != len(actual) {
		t.Errorf("%s: expected %v, got %v", label, expected, actual)
		return
	}
	for i := range expected {
		if expected[i] != actual[i] {
			t.Errorf("%s[%d]: expected %q, got %q", label, i, expected[i], actual[i])
		}
	}
}

func readFileStr(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("Failed to read %s: %v", path, err)
	}
	return string(data)
}

// assertTasksSeparatedByBlankLines verifies that between the first task key
// (under "tasks:") and subsequent task keys there is always at least one
// blank line. It scans lines for the "  <name>:" pattern that identifies
// top-level task keys (2-space indent, no further indent).
func assertTasksSeparatedByBlankLines(t *testing.T, content string) {
	t.Helper()
	lines := strings.Split(content, "\n")

	inTasks := false
	var prevNonBlank int
	firstTask := true

	for i, line := range lines {
		trimmed := strings.TrimSpace(line)

		// Detect "tasks:" section
		if trimmed == "tasks:" {
			inTasks = true
			prevNonBlank = i
			continue
		}

		if !inTasks {
			continue
		}

		// Stop at next top-level key (no indent)
		if len(trimmed) > 0 && line[0] != ' ' && line[0] != '\t' {
			break
		}

		if trimmed == "" {
			continue
		}

		// Comment-only lines at task indent level belong to the next task
		// definition, so don't count them as "content" that needs a
		// separator after it.
		if strings.HasPrefix(line, "  ") && !strings.HasPrefix(line, "    ") && strings.HasPrefix(trimmed, "#") {
			continue
		}

		// A task key is at exactly 2-space indent: "  <name>:" (not a comment)
		if strings.HasPrefix(line, "  ") && !strings.HasPrefix(line, "    ") && strings.HasSuffix(trimmed, ":") && !strings.HasPrefix(trimmed, "#") {
			if firstTask {
				firstTask = false
				prevNonBlank = i
				continue
			}

			// Check that there's at least one blank line or comment-only line
			// between prevNonBlank and this task key
			hasSeparator := false
			for j := prevNonBlank + 1; j < i; j++ {
				lt := strings.TrimSpace(lines[j])
				if lt == "" || strings.HasPrefix(lt, "#") {
					hasSeparator = true
					break
				}
			}
			if !hasSeparator {
				t.Errorf("No blank line before task %s (line %d)", trimmed, i+1)
			}
		}

		prevNonBlank = i
	}
}

// ── RenderTemplate additional tests ────────────────────────────────────────

func TestRenderTemplateWithIndent(t *testing.T) {
	tmpl := `items:
{{indent 4 .Body}}`
	data := struct{ Body string }{Body: "line1\nline2\nline3"}
	result, err := RenderTemplate("indent-test", tmpl, data)
	if err != nil {
		t.Fatalf("RenderTemplate failed: %v", err)
	}
	assertContains(t, result, "    line1")
	assertContains(t, result, "    line2")
	assertContains(t, result, "    line3")
}

func TestRenderTemplateWithContains(t *testing.T) {
	tmpl := `{{if contains .Text "hello"}}found{{else}}not found{{end}}`
	data := struct{ Text string }{Text: "say hello world"}
	result, err := RenderTemplate("contains-test", tmpl, data)
	if err != nil {
		t.Fatalf("RenderTemplate failed: %v", err)
	}
	if result != "found" {
		t.Errorf("expected 'found', got %q", result)
	}
}

func TestRenderTemplateExecutionError(t *testing.T) {
	tmpl := `{{.NonExistentMethod}}`
	_, err := RenderTemplate("exec-err", tmpl, struct{}{})
	if err == nil {
		t.Error("expected error for invalid field access")
	}
}

func TestRenderTemplateEmptyData(t *testing.T) {
	tmpl := `static content only`
	result, err := RenderTemplate("static", tmpl, nil)
	if err != nil {
		t.Fatalf("RenderTemplate failed: %v", err)
	}
	if result != "static content only" {
		t.Errorf("expected 'static content only', got %q", result)
	}
}

// ── BackupWorkflows additional tests ──────────────────────────────────────

func TestBackupWorkflowsIgnoresNonWorkflowFiles(t *testing.T) {
	dir := t.TempDir()
	wfDir := filepath.Join(dir, ".github", "workflows")
	mkdirs(t, wfDir)
	// Only non-workflow files (no .yml/.yaml)
	if err := os.WriteFile(filepath.Join(wfDir, "README.md"), []byte("readme"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wfDir, "notes.txt"), []byte("notes"), 0644); err != nil {
		t.Fatal(err)
	}

	backed, err := BackupWorkflows(dir)
	if err != nil {
		t.Fatalf("BackupWorkflows failed: %v", err)
	}
	if backed {
		t.Error("should not backup when no workflow files exist (only non-yaml files)")
	}
}

// ── WizardContext.detectExisting tests ─────────────────────────────────────

func TestDetectExistingWithPartialWorkflows(t *testing.T) {
	tempDir := t.TempDir()
	wfDir := filepath.Join(tempDir, ".github", "workflows")
	mkdirs(t, wfDir)
	if err := os.WriteFile(filepath.Join(wfDir, "ci.yaml"), []byte("name: ci"), 0644); err != nil {
		t.Fatal(err)
	}
	// Only ci.yaml exists, others do not

	ctx := NewWizardContext(tempDir)
	if !ctx.Existing["CI Orchestrator"] {
		t.Error("CI Orchestrator should be detected")
	}
	if ctx.Existing["Build Projects"] {
		t.Error("Build Projects should not be detected")
	}
	if ctx.Existing["Build Containers"] {
		t.Error("Build Containers should not be detected")
	}
}

func TestDetectExistingWithTaskfileOnly(t *testing.T) {
	tempDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(tempDir, "taskfile.yml"), []byte("version: 3"), 0644); err != nil {
		t.Fatal(err)
	}

	ctx := NewWizardContext(tempDir)
	if !ctx.Existing["Taskfile Generation"] {
		t.Error("Taskfile Generation should be detected")
	}
	if ctx.Existing["CI Orchestrator"] {
		t.Error("CI Orchestrator should not be detected without ci.yaml")
	}
}

func TestDetectExistingGitignoreReadError(t *testing.T) {
	// When .gitignore doesn't exist, the existing flag should be false
	tempDir := t.TempDir()
	ctx := NewWizardContext(tempDir)
	if ctx.Existing[".gitignore Updates"] {
		t.Error(".gitignore Updates should not be detected in clean dir")
	}
}

// ── InjectDependsOnLabels tests ────────────────────────────────────────────

func TestInjectDependsOnLabels_InsertsLabel(t *testing.T) {
	AutoOverwrite = true
	defer func() { AutoOverwrite = false }()

	root := t.TempDir()
	containerDir := filepath.Join(root, "containers", "my-app")
	if err := os.MkdirAll(containerDir, 0755); err != nil {
		t.Fatal(err)
	}
	dockerfile := filepath.Join(containerDir, "Dockerfile")
	original := "FROM scratch\n\n# Always apply the version label last since it causes cache misses during the build process on each version change.\nARG   version=1.0.9999\nLABEL version=\"$version\"\n"
	if err := os.WriteFile(dockerfile, []byte(original), 0644); err != nil {
		t.Fatal(err)
	}

	mapping := ArtifactMapping{
		"my-app": {"api", "worker"},
	}
	err := InjectDependsOnLabels(root, []string{"my-app"}, mapping)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	data, err := os.ReadFile(dockerfile)
	if err != nil {
		t.Fatal(err)
	}
	content := string(data)
	assertContains(t, content, `LABEL golem.depends-on="api,worker"`)
	assertContains(t, content, `LABEL version="$version"`)
}

func TestInjectDependsOnLabels_UpdatesExistingLabel(t *testing.T) {
	AutoOverwrite = true
	defer func() { AutoOverwrite = false }()

	root := t.TempDir()
	containerDir := filepath.Join(root, "containers", "my-app")
	if err := os.MkdirAll(containerDir, 0755); err != nil {
		t.Fatal(err)
	}
	dockerfile := filepath.Join(containerDir, "Dockerfile")
	original := "FROM scratch\nLABEL golem.depends-on=\"old-project\"\nLABEL version=\"$version\"\n"
	if err := os.WriteFile(dockerfile, []byte(original), 0644); err != nil {
		t.Fatal(err)
	}

	mapping := ArtifactMapping{
		"my-app": {"new-project"},
	}
	err := InjectDependsOnLabels(root, []string{"my-app"}, mapping)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	data, err := os.ReadFile(dockerfile)
	if err != nil {
		t.Fatal(err)
	}
	content := string(data)
	assertContains(t, content, `LABEL golem.depends-on="new-project"`)
	// Old value should be gone
	if strings.Contains(content, "old-project") {
		t.Error("old label value should have been replaced")
	}
}

func TestInjectDependsOnLabels_EmptyMapping(t *testing.T) {
	AutoOverwrite = true
	defer func() { AutoOverwrite = false }()

	root := t.TempDir()
	containerDir := filepath.Join(root, "containers", "standalone")
	if err := os.MkdirAll(containerDir, 0755); err != nil {
		t.Fatal(err)
	}
	dockerfile := filepath.Join(containerDir, "Dockerfile")
	original := "FROM scratch\nLABEL version=\"$version\"\n"
	if err := os.WriteFile(dockerfile, []byte(original), 0644); err != nil {
		t.Fatal(err)
	}

	mapping := ArtifactMapping{} // no dependencies
	err := InjectDependsOnLabels(root, []string{"standalone"}, mapping)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	data, err := os.ReadFile(dockerfile)
	if err != nil {
		t.Fatal(err)
	}
	content := string(data)
	assertContains(t, content, `LABEL golem.depends-on=""`)
}

func TestInjectDependsOnLabels_SkipsMissingDockerfile(t *testing.T) {
	root := t.TempDir()
	// Don't create any container directories

	mapping := ArtifactMapping{}
	err := InjectDependsOnLabels(root, []string{"nonexistent"}, mapping)
	if err != nil {
		t.Fatalf("expected no error for missing Dockerfile, got: %v", err)
	}
}

// ── InjectDockerfileLabels tests ───────────────────────────────────────────

func TestInjectDockerfileLabels_FullSet_InsertsAllLabels(t *testing.T) {
	AutoOverwrite = true
	defer func() { AutoOverwrite = false }()

	root := t.TempDir()
	containerDir := filepath.Join(root, "containers", "my-app")
	if err := os.MkdirAll(containerDir, 0755); err != nil {
		t.Fatal(err)
	}
	dockerfile := filepath.Join(containerDir, "Dockerfile")
	original := "FROM scratch\nENTRYPOINT [\"/bin/sh\"]\n"
	if err := os.WriteFile(dockerfile, []byte(original), 0644); err != nil {
		t.Fatal(err)
	}

	cl := ContainerLabels{
		Title:       "my-app",
		Description: "A test application",
		Vendor:      "acme-corp",
		DependsOn:   "api,worker",
	}
	err := InjectDockerfileLabels(root, "my-app", cl, true)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	data, _ := os.ReadFile(dockerfile)
	content := string(data)
	assertContains(t, content, `LABEL org.opencontainers.image.title="my-app"`)
	assertContains(t, content, `LABEL org.opencontainers.image.description="A test application"`)
	assertContains(t, content, `LABEL org.opencontainers.image.vendor="acme-corp"`)
	assertContains(t, content, `LABEL golem.depends-on="api,worker"`)
}

func TestInjectDockerfileLabels_FullSet_UpdatesExisting(t *testing.T) {
	AutoOverwrite = true
	defer func() { AutoOverwrite = false }()

	root := t.TempDir()
	containerDir := filepath.Join(root, "containers", "svc")
	if err := os.MkdirAll(containerDir, 0755); err != nil {
		t.Fatal(err)
	}
	dockerfile := filepath.Join(containerDir, "Dockerfile")
	original := "FROM scratch\nLABEL org.opencontainers.image.title=\"old-title\"\nLABEL org.opencontainers.image.vendor=\"old-vendor\"\nLABEL golem.depends-on=\"old\"\n"
	if err := os.WriteFile(dockerfile, []byte(original), 0644); err != nil {
		t.Fatal(err)
	}

	cl := ContainerLabels{
		Title:       "new-title",
		Description: "updated desc",
		Vendor:      "new-vendor",
		DependsOn:   "proj-a",
	}
	err := InjectDockerfileLabels(root, "svc", cl, true)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	data, _ := os.ReadFile(dockerfile)
	content := string(data)
	assertContains(t, content, `LABEL org.opencontainers.image.title="new-title"`)
	assertContains(t, content, `LABEL org.opencontainers.image.vendor="new-vendor"`)
	assertContains(t, content, `LABEL golem.depends-on="proj-a"`)
	assertContains(t, content, `LABEL org.opencontainers.image.description="updated desc"`)
	// Old values should be gone
	if strings.Contains(content, "old-title") {
		t.Error("old title should have been replaced")
	}
	if strings.Contains(content, "old-vendor") {
		t.Error("old vendor should have been replaced")
	}
}

func TestInjectDockerfileLabels_NotFullSet_OnlyDependsOn(t *testing.T) {
	AutoOverwrite = true
	defer func() { AutoOverwrite = false }()

	root := t.TempDir()
	containerDir := filepath.Join(root, "containers", "slim")
	if err := os.MkdirAll(containerDir, 0755); err != nil {
		t.Fatal(err)
	}
	dockerfile := filepath.Join(containerDir, "Dockerfile")
	original := "FROM scratch\n"
	if err := os.WriteFile(dockerfile, []byte(original), 0644); err != nil {
		t.Fatal(err)
	}

	cl := ContainerLabels{
		Title:     "should-be-ignored",
		Vendor:    "should-be-ignored",
		DependsOn: "only-this",
	}
	// fullSet=false means only golem.depends-on is injected.
	err := InjectDockerfileLabels(root, "slim", cl, false)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	data, _ := os.ReadFile(dockerfile)
	content := string(data)
	assertContains(t, content, `LABEL golem.depends-on="only-this"`)
	if strings.Contains(content, "org.opencontainers.image.title") {
		t.Error("title label should NOT be injected when fullSet=false")
	}
	if strings.Contains(content, "org.opencontainers.image.vendor") {
		t.Error("vendor label should NOT be injected when fullSet=false")
	}
}

func TestInjectDockerfileLabels_InsertsBeforeLegacyVersionBlock(t *testing.T) {
	AutoOverwrite = true
	defer func() { AutoOverwrite = false }()

	root := t.TempDir()
	containerDir := filepath.Join(root, "containers", "app")
	if err := os.MkdirAll(containerDir, 0755); err != nil {
		t.Fatal(err)
	}
	dockerfile := filepath.Join(containerDir, "Dockerfile")
	original := "FROM scratch\nENTRYPOINT [\"/bin/sh\"]\n\n# Always apply the version label last\nARG   version=1.0.9999\nLABEL version=\"$version\"\n"
	if err := os.WriteFile(dockerfile, []byte(original), 0644); err != nil {
		t.Fatal(err)
	}

	cl := ContainerLabels{
		Title:     "app",
		Vendor:    "test",
		DependsOn: "proj",
	}
	err := InjectDockerfileLabels(root, "app", cl, true)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	data, _ := os.ReadFile(dockerfile)
	content := string(data)

	// OCI labels should appear before the legacy version block.
	titleIdx := strings.Index(content, `org.opencontainers.image.title`)
	versionIdx := strings.Index(content, `LABEL version=`)
	if titleIdx < 0 || versionIdx < 0 {
		t.Fatalf("expected both title and version labels, got:\n%s", content)
	}
	if titleIdx > versionIdx {
		t.Errorf("OCI labels should appear before legacy version block")
	}
}

func TestInjectDockerfileLabels_DefaultTitleFromContainerName(t *testing.T) {
	AutoOverwrite = true
	defer func() { AutoOverwrite = false }()

	root := t.TempDir()
	containerDir := filepath.Join(root, "containers", "my-svc")
	if err := os.MkdirAll(containerDir, 0755); err != nil {
		t.Fatal(err)
	}
	dockerfile := filepath.Join(containerDir, "Dockerfile")
	if err := os.WriteFile(dockerfile, []byte("FROM scratch\n"), 0644); err != nil {
		t.Fatal(err)
	}

	// Title is empty — should default to container name.
	cl := ContainerLabels{Vendor: "v"}
	err := InjectDockerfileLabels(root, "my-svc", cl, true)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	data, _ := os.ReadFile(dockerfile)
	assertContains(t, string(data), `LABEL org.opencontainers.image.title="my-svc"`)
}

func TestInjectDockerfileLabels_PreservesExistingDescription(t *testing.T) {
	AutoOverwrite = true
	defer func() { AutoOverwrite = false }()

	root := t.TempDir()
	containerDir := filepath.Join(root, "containers", "svc")
	if err := os.MkdirAll(containerDir, 0755); err != nil {
		t.Fatal(err)
	}
	dockerfile := filepath.Join(containerDir, "Dockerfile")
	original := "FROM scratch\nLABEL org.opencontainers.image.description=\"My important service\"\n"
	if err := os.WriteFile(dockerfile, []byte(original), 0644); err != nil {
		t.Fatal(err)
	}

	// Description is empty — should preserve existing value, not overwrite.
	cl := ContainerLabels{
		Title:     "svc",
		Vendor:    "acme",
		DependsOn: "api",
	}
	err := InjectDockerfileLabels(root, "svc", cl, true)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	data, err := os.ReadFile(dockerfile)
	if err != nil {
		t.Fatal(err)
	}
	content := string(data)
	assertContains(t, content, `LABEL org.opencontainers.image.description="My important service"`)
	if strings.Contains(content, `description=""`) {
		t.Error("existing description was overwritten with empty string")
	}
}

func TestNewWizardContext_SetsDefaultVendor(t *testing.T) {
	tests := []struct {
		name   string
		remote string
		want   string
	}{
		{name: "owner of the origin remote", remote: "git@github.com:acme/app.git", want: "acme"},
		{name: "no remote", remote: "", want: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			withStubbedOriginRemote(t, tt.remote)
			if got := NewWizardContext(t.TempDir()).Vendor; got != tt.want {
				t.Errorf("Vendor = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestBuildDesiredLabels_OmitsEmptyVendor(t *testing.T) {
	for _, lbl := range buildDesiredLabels("app", ContainerLabels{}, true) {
		if lbl.key == "org.opencontainers.image.vendor" {
			t.Errorf("an unknown vendor must not be written, got %q", lbl.value)
		}
	}
}

// ---------- HasKeepMarker tests ----------

func TestHasKeepMarker_Present(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "ci.yaml")
	_ = os.WriteFile(path, []byte(GolemKeepLine+"\nname: ci\n"), 0644)

	if !HasKeepMarker(path) {
		t.Error("Expected HasKeepMarker to return true")
	}
}

func TestHasKeepMarker_Absent(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "ci.yaml")
	os.WriteFile(path, []byte("name: ci\non:\n  push:\n"), 0644)

	if HasKeepMarker(path) {
		t.Error("Expected HasKeepMarker to return false")
	}
}

func TestHasKeepMarker_NotFirstLine(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "ci.yaml")
	os.WriteFile(path, []byte("# some comment\n# another\n# golem:keep\nname: ci\n"), 0644)

	if !HasKeepMarker(path) {
		t.Error("Expected HasKeepMarker to detect marker within first 5 lines")
	}
}

func TestHasKeepMarker_BeyondFirstFiveLines(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "ci.yaml")
	os.WriteFile(path, []byte("line1\nline2\nline3\nline4\nline5\n# golem:keep\n"), 0644)

	if HasKeepMarker(path) {
		t.Error("Expected HasKeepMarker to return false when marker is on line 6")
	}
}

func TestHasKeepMarker_EmptyFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "ci.yaml")
	os.WriteFile(path, []byte(""), 0644)

	if HasKeepMarker(path) {
		t.Error("Expected HasKeepMarker to return false for empty file")
	}
}

func TestHasKeepMarker_MissingFile(t *testing.T) {
	if HasKeepMarker("/nonexistent/path/ci.yaml") {
		t.Error("Expected HasKeepMarker to return false for missing file")
	}
}

func TestHasKeepMarker_YmlExtension(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "ci.yml")
	_ = os.WriteFile(path, []byte(GolemKeepLine+"\nname: ci\n"), 0644)

	if !HasKeepMarker(path) {
		t.Error("Expected HasKeepMarker to work with .yml extension")
	}
}

// ---------- AddKeepMarker tests ----------

func TestAddKeepMarker_AddsToUnmarkedFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "ci.yaml")
	os.WriteFile(path, []byte("name: ci\non:\n  push:\n"), 0644)

	added, err := AddKeepMarker(path)
	if err != nil {
		t.Fatalf("AddKeepMarker error: %v", err)
	}
	if !added {
		t.Error("Expected AddKeepMarker to return true")
	}

	data, _ := os.ReadFile(path)
	if !strings.HasPrefix(string(data), GolemKeepLine) {
		t.Errorf("Expected file to start with marker, got: %s", string(data[:60]))
	}
	if !strings.Contains(string(data), "name: ci") {
		t.Error("Expected original content to be preserved")
	}
}

func TestAddKeepMarker_SkipsAlreadyMarked(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "ci.yaml")
	content := GolemKeepLine + "\nname: ci\n"
	os.WriteFile(path, []byte(content), 0644)

	added, err := AddKeepMarker(path)
	if err != nil {
		t.Fatalf("AddKeepMarker error: %v", err)
	}
	if added {
		t.Error("Expected AddKeepMarker to return false for already-marked file")
	}

	data, _ := os.ReadFile(path)
	if string(data) != content {
		t.Error("File content should not have changed")
	}
}

// ---------- ListWorkflowEntries tests ----------

func TestListWorkflowEntries(t *testing.T) {
	dir := t.TempDir()
	wfDir := filepath.Join(dir, ".github", "workflows")
	os.MkdirAll(wfDir, 0755)

	os.WriteFile(filepath.Join(wfDir, "ci.yaml"), []byte(GolemKeepLine+"\nname: ci\n"), 0644)
	os.WriteFile(filepath.Join(wfDir, "custom.yml"), []byte("name: custom\n"), 0644)
	os.WriteFile(filepath.Join(wfDir, "build.yaml"), []byte("name: build\n"), 0644)

	entries := ListWorkflowEntries(dir)
	if len(entries) != 3 {
		t.Fatalf("Expected 3 entries, got %d", len(entries))
	}

	// Entries are sorted alphabetically.
	expected := []struct {
		name   string
		marker bool
	}{
		{"build.yaml", false},
		{"ci.yaml", true},
		{"custom.yml", false},
	}
	for i, e := range expected {
		if entries[i].Name != e.name {
			t.Errorf("Entry %d: expected name %q, got %q", i, e.name, entries[i].Name)
		}
		if entries[i].HasMarker != e.marker {
			t.Errorf("Entry %d (%s): expected HasMarker=%v, got %v", i, e.name, e.marker, entries[i].HasMarker)
		}
	}
}

func TestListWorkflowEntries_EmptyDir(t *testing.T) {
	dir := t.TempDir()
	entries := ListWorkflowEntries(dir)
	if len(entries) != 0 {
		t.Errorf("Expected 0 entries for missing dir, got %d", len(entries))
	}
}

// ---------- BackupUnmarkedWorkflows tests ----------

func TestBackupUnmarkedWorkflows_PreservesMarked(t *testing.T) {
	dir := t.TempDir()
	wfDir := filepath.Join(dir, ".github", "workflows")
	os.MkdirAll(wfDir, 0755)

	os.WriteFile(filepath.Join(wfDir, "ci.yaml"), []byte(GolemKeepLine+"\nname: ci\n"), 0644)
	os.WriteFile(filepath.Join(wfDir, "build.yaml"), []byte("name: build\n"), 0644)

	count, err := BackupUnmarkedWorkflows(dir)
	if err != nil {
		t.Fatalf("BackupUnmarkedWorkflows error: %v", err)
	}
	if count != 1 {
		t.Errorf("Expected 1 file backed up, got %d", count)
	}

	// ci.yaml should still be in workflows/
	if !FileExists(filepath.Join(wfDir, "ci.yaml")) {
		t.Error("ci.yaml (marked) should be preserved")
	}

	// build.yaml should be in workflows.old/
	backupDir := filepath.Join(dir, ".github", "workflows.old")
	if !FileExists(filepath.Join(backupDir, "build.yaml")) {
		t.Error("build.yaml should be in workflows.old/")
	}
	if FileExists(filepath.Join(wfDir, "build.yaml")) {
		t.Error("build.yaml should not be in workflows/ anymore")
	}
}

func TestBackupUnmarkedWorkflows_AllMarked(t *testing.T) {
	dir := t.TempDir()
	wfDir := filepath.Join(dir, ".github", "workflows")
	os.MkdirAll(wfDir, 0755)

	os.WriteFile(filepath.Join(wfDir, "ci.yaml"), []byte(GolemKeepLine+"\nname: ci\n"), 0644)

	count, err := BackupUnmarkedWorkflows(dir)
	if err != nil {
		t.Fatalf("BackupUnmarkedWorkflows error: %v", err)
	}
	if count != 0 {
		t.Errorf("Expected 0 files backed up, got %d", count)
	}

	// No backup dir should be created.
	backupDir := filepath.Join(dir, ".github", "workflows.old")
	if DirExists(backupDir) {
		t.Error("No backup directory should be created when all files are marked")
	}
}

func TestBackupUnmarkedWorkflows_EmptyDir(t *testing.T) {
	dir := t.TempDir()
	count, err := BackupUnmarkedWorkflows(dir)
	if err != nil {
		t.Fatalf("BackupUnmarkedWorkflows error: %v", err)
	}
	if count != 0 {
		t.Errorf("Expected 0, got %d", count)
	}
}

// ---------- WriteFileSkipKept tests ----------

func TestWriteFileSkipKept_WritesNewFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "new.yaml")
	AutoOverwrite = true
	defer func() { AutoOverwrite = false }()

	err := WriteFileSkipKept(path, "name: test\n")
	if err != nil {
		t.Fatalf("WriteFileSkipKept error: %v", err)
	}
	if !FileExists(path) {
		t.Error("Expected file to be created")
	}
}

func TestWriteFileSkipKept_SkipsMarkedFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "kept.yaml")
	originalContent := GolemKeepLine + "\nname: original\n"
	os.WriteFile(path, []byte(originalContent), 0644)
	AutoOverwrite = true
	defer func() { AutoOverwrite = false }()

	err := WriteFileSkipKept(path, "name: replacement\n")
	if err != nil {
		t.Fatalf("WriteFileSkipKept error: %v", err)
	}

	data, _ := os.ReadFile(path)
	if string(data) != originalContent {
		t.Error("Expected marked file to be preserved")
	}
}
