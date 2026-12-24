package generators

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
	"udit.ca/golem/internal/builder"
	"udit.ca/golem/internal/chartprofile"
)

func TestMergeVarsInjectsStandardVars(t *testing.T) {
	// Simulate an existing taskfile with no vars section.
	input := `version: "3"
tasks:
  default:
    cmds:
      - echo hello
`
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(input), &doc); err != nil {
		t.Fatalf("failed to parse input YAML: %v", err)
	}
	root := doc.Content[0]

	gen := &TaskfileGenerator{ctx: &WizardContext{}}
	gen.mergeVars(root)

	varsNode := findMappingValue(root, "vars")
	if varsNode == nil {
		t.Fatal("expected vars node to be created")
	}

	keys := collectMappingKeys(varsNode)

	if !keys["SEMVER"] {
		t.Error("expected SEMVER to be present in vars")
	}
	if !keys["SKIP_VALIDATION_ARG"] {
		t.Error("expected SKIP_VALIDATION_ARG to be present in vars")
	}
	if !keys["VERBOSE_ARG"] {
		t.Error("expected VERBOSE_ARG to be present in vars")
	}

	unwanted := []string{"RELEASE_TAG", "IS_CI", "PROJECT_NAME", "PROJECT_ARTIFACTS_DIR"}
	for _, k := range unwanted {
		if keys[k] {
			t.Errorf("variable %s should NOT be injected by mergeVars", k)
		}
	}
}

func TestMergeVarsPreservesExistingSEMVER(t *testing.T) {
	// If SEMVER already exists, mergeVars should not duplicate it.
	input := `version: "3"
vars:
  SEMVER:
    sh: gol repo-version
tasks:
  default:
    cmds:
      - echo hello
`
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(input), &doc); err != nil {
		t.Fatalf("failed to parse input YAML: %v", err)
	}
	root := doc.Content[0]

	gen := &TaskfileGenerator{ctx: &WizardContext{}}
	gen.mergeVars(root)

	varsNode := findMappingValue(root, "vars")
	if varsNode == nil {
		t.Fatal("expected vars node to exist")
	}

	// Count SEMVER occurrences — should be exactly 1
	count := 0
	for i := 0; i < len(varsNode.Content)-1; i += 2 {
		if varsNode.Content[i].Value == "SEMVER" {
			count++
		}
	}
	if count != 1 {
		t.Errorf("expected exactly 1 SEMVER entry, got %d", count)
	}
}

func TestStandardVarsYAMLContainsSEMVERAndSKIPVALIDATION(t *testing.T) {
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(standardVarsYAML), &doc); err != nil {
		t.Fatalf("failed to parse standardVarsYAML: %v", err)
	}
	mapping := doc.Content[0]

	keys := collectMappingKeys(mapping)
	if len(keys) != 3 {
		t.Errorf("expected standardVarsYAML to have exactly 3 keys, got %d: %v", len(keys), keys)
	}
	if !keys["SEMVER"] {
		t.Error("expected standardVarsYAML to contain SEMVER")
	}
	if !keys["SKIP_VALIDATION_ARG"] {
		t.Error("expected standardVarsYAML to contain SKIP_VALIDATION_ARG")
	}
	if !keys["VERBOSE_ARG"] {
		t.Error("expected standardVarsYAML to contain VERBOSE_ARG")
	}
}

// ---------- Merge comment / UX tests ----------

func TestTaskfileGeneratorMergeAddsTODOComments(t *testing.T) {
	tempDir := t.TempDir()
	existingTaskfile := "version: \"3\"\n\ntasks:\n  build:\n    cmds:\n      - echo \"my custom build\"\n"
	taskfilePath := filepath.Join(tempDir, "taskfile.yml")
	if err := os.WriteFile(taskfilePath, []byte(existingTaskfile), 0644); err != nil {
		t.Fatal(err)
	}

	ctx := &WizardContext{
		Root:       tempDir,
		Projects:   []string{"api"},
		Containers: []string{"runner"},
		Mapping:    ArtifactMapping{"runner": {"api"}},
	}
	gen := NewTaskfileGenerator(ctx)
	gen.confirmed = true

	if err := gen.Generate(tempDir); err != nil {
		t.Fatalf("Generate failed: %v", err)
	}

	content := readFileStr(t, taskfilePath)

	// TODO guidance comments should appear in the merged output
	assertContains(t, content, "TODO(golem)")
	assertContains(t, content, "Managed by golem")
}

func TestTaskfileGeneratorMergeAddsADDEDMarker(t *testing.T) {
	tempDir := t.TempDir()
	existingTaskfile := "version: \"3\"\n\ntasks:\n  build:\n    cmds:\n      - echo \"existing\"\n"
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

	if err := gen.Generate(tempDir); err != nil {
		t.Fatalf("Generate failed: %v", err)
	}

	content := readFileStr(t, taskfilePath)
	assertContains(t, content, addedTaskComment)
}

func TestTaskfileGeneratorMergeAddsSectionDividers(t *testing.T) {
	tempDir := t.TempDir()
	existingTaskfile := "version: \"3\"\n\ntasks:\n  custom:\n    cmds:\n      - echo hi\n"
	taskfilePath := filepath.Join(tempDir, "taskfile.yml")
	if err := os.WriteFile(taskfilePath, []byte(existingTaskfile), 0644); err != nil {
		t.Fatal(err)
	}

	ctx := &WizardContext{
		Root:       tempDir,
		Projects:   []string{"api"},
		Containers: []string{"runner"},
		Mapping:    ArtifactMapping{"runner": {"api"}},
	}
	gen := NewTaskfileGenerator(ctx)
	gen.confirmed = true

	if err := gen.Generate(tempDir); err != nil {
		t.Fatalf("Generate failed: %v", err)
	}

	content := readFileStr(t, taskfilePath)
	assertContains(t, content, "Build Tasks")
	assertContains(t, content, "Stage Tasks")
	assertContains(t, content, "Utility Tasks")
}

func TestTaskfileGeneratorMergeAddsSummaryBlock(t *testing.T) {
	tempDir := t.TempDir()
	// Include a "default" task so it gets reported as "kept as-is"
	existingTaskfile := "version: \"3\"\n\ntasks:\n  default:\n    cmds:\n      - echo \"existing\"\n"
	taskfilePath := filepath.Join(tempDir, "taskfile.yml")
	if err := os.WriteFile(taskfilePath, []byte(existingTaskfile), 0644); err != nil {
		t.Fatal(err)
	}

	ctx := &WizardContext{
		Root:     tempDir,
		Projects: []string{"api"},
		Mapping:  make(ArtifactMapping),
	}
	gen := NewTaskfileGenerator(ctx)
	gen.confirmed = true

	if err := gen.Generate(tempDir); err != nil {
		t.Fatalf("Generate failed: %v", err)
	}

	content := readFileStr(t, taskfilePath)
	assertContains(t, content, mergeSummaryPrefix)
	assertContains(t, content, "Added tasks:")
	assertContains(t, content, "Kept as-is:")
}

func TestTaskfileGeneratorMergeCommentIdempotency(t *testing.T) {
	tempDir := t.TempDir()
	existingTaskfile := "version: \"3\"\n\ntasks:\n  custom:\n    cmds:\n      - echo hi\n"
	taskfilePath := filepath.Join(tempDir, "taskfile.yml")
	if err := os.WriteFile(taskfilePath, []byte(existingTaskfile), 0644); err != nil {
		t.Fatal(err)
	}

	ctx := &WizardContext{
		Root:     tempDir,
		Projects: []string{"api"},
		Mapping:  make(ArtifactMapping),
	}
	gen := NewTaskfileGenerator(ctx)
	gen.confirmed = true

	// First merge
	if err := gen.Generate(tempDir); err != nil {
		t.Fatalf("First Generate failed: %v", err)
	}

	firstContent := readFileStr(t, taskfilePath)

	// Second merge (re-run)
	gen2 := NewTaskfileGenerator(ctx)
	gen2.confirmed = true
	if err := gen2.Generate(tempDir); err != nil {
		t.Fatalf("Second Generate failed: %v", err)
	}

	secondContent := readFileStr(t, taskfilePath)

	// The merge summary should not be duplicated
	if strings.Count(secondContent, mergeSummaryPrefix) > strings.Count(firstContent, mergeSummaryPrefix) {
		t.Error("Merge summary comment was duplicated on second run")
	}

	// Section dividers should not be duplicated
	if strings.Count(secondContent, "Build Tasks") > strings.Count(firstContent, "Build Tasks") {
		t.Error("Build Tasks section divider was duplicated on second run")
	}

	// ADDED markers should not be duplicated — they survive round-trip
	// because yaml.v3 preserves HeadComment on nodes.
	firstAdded := strings.Count(firstContent, addedTaskComment)
	secondAdded := strings.Count(secondContent, addedTaskComment)
	if secondAdded > firstAdded {
		t.Errorf("ADDED markers were duplicated: first run had %d, second run had %d", firstAdded, secondAdded)
	}
}

func TestMergeVarsAddsSEMVERComment(t *testing.T) {
	input := `version: "3"
tasks:
  default:
    cmds:
      - echo hello
`
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(input), &doc); err != nil {
		t.Fatalf("failed to parse input YAML: %v", err)
	}
	root := doc.Content[0]

	gen := &TaskfileGenerator{ctx: &WizardContext{}}
	gen.mergeVars(root)

	varsNode := findMappingValue(root, "vars")
	if varsNode == nil {
		t.Fatal("expected vars node to be created")
	}

	// Find the SEMVER key node and check its comment
	for i := 0; i < len(varsNode.Content)-1; i += 2 {
		if varsNode.Content[i].Value == "SEMVER" {
			if !strings.Contains(varsNode.Content[i].HeadComment, "Required by golem") {
				t.Errorf("expected SEMVER HeadComment to contain 'Required by golem', got %q", varsNode.Content[i].HeadComment)
			}
			return
		}
	}
	t.Error("SEMVER key node not found")
}

func TestBuildMergeSummary(t *testing.T) {
	added := []string{"build-api", "stage-artifacts"}
	skipped := []string{"default", "build"}

	summary := buildMergeSummary(added, skipped)
	assertContains(t, summary, mergeSummaryPrefix)
	assertContains(t, summary, "build-api, stage-artifacts")
	assertContains(t, summary, "default, build")
	assertContains(t, summary, "TODO(golem)")
}

func TestBuildMergeSummaryNoSkipped(t *testing.T) {
	added := []string{"default", "build"}
	var skipped []string

	summary := buildMergeSummary(added, skipped)
	assertContains(t, summary, "Added tasks:")
	if strings.Contains(summary, "Kept as-is") {
		t.Error("should not contain 'Kept as-is' when nothing was skipped")
	}
}

func TestSectionAlreadyPresent(t *testing.T) {
	yamlStr := "build:\n  cmds: []\n"
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(yamlStr), &doc); err != nil {
		t.Fatal(err)
	}
	mapping := doc.Content[0]

	// Initially no section present
	if sectionAlreadyPresent(mapping, sectionBuild) {
		t.Error("should not find section before it's added")
	}

	// Add a section comment to the key node
	mapping.Content[0].HeadComment = sectionBuild
	if !sectionAlreadyPresent(mapping, sectionBuild) {
		t.Error("should find section after it's been added")
	}
}

func TestAppendComment(t *testing.T) {
	if got := appendComment("", "hello"); got != "hello" {
		t.Errorf("expected 'hello', got %q", got)
	}
	if got := appendComment("line1", "line2"); got != "line1\nline2" {
		t.Errorf("expected 'line1\\nline2', got %q", got)
	}
}

func TestTaskfileGeneratorCreateNewHasTODOComments(t *testing.T) {
	tempDir := t.TempDir()
	ctx := &WizardContext{
		Root:       tempDir,
		Projects:   []string{"api"},
		Containers: []string{"runner"},
		Mapping:    ArtifactMapping{"runner": {"api"}},
	}
	gen := NewTaskfileGenerator(ctx)
	gen.confirmed = true

	if err := gen.Generate(tempDir); err != nil {
		t.Fatalf("Generate failed: %v", err)
	}

	content := readFileStr(t, filepath.Join(tempDir, "taskfile.yml"))
	assertContains(t, content, "TODO(golem)")
	assertContains(t, content, "Managed by golem")
	assertContains(t, content, "Required by golem")
}

// ---------- Merge with conflicting task names ----------

func TestTaskfileGeneratorMergeWithConflictingTaskNames(t *testing.T) {
	tempDir := t.TempDir()
	// Existing taskfile has tasks that share names with what golem generates
	existingTaskfile := `version: "3"

tasks:
  default:
    cmds:
      - echo "my default"
  build-projects:
    cmds:
      - echo "custom build-projects"
  clean-projects:
    cmds:
      - echo "custom clean"
`
	taskfilePath := filepath.Join(tempDir, "taskfile.yml")
	if err := os.WriteFile(taskfilePath, []byte(existingTaskfile), 0644); err != nil {
		t.Fatal(err)
	}

	ctx := &WizardContext{
		Root:     tempDir,
		Projects: []string{"api"},
		Mapping:  make(ArtifactMapping),
	}
	gen := NewTaskfileGenerator(ctx)
	gen.confirmed = true

	if err := gen.Generate(tempDir); err != nil {
		t.Fatalf("Generate failed: %v", err)
	}

	content := readFileStr(t, taskfilePath)
	// Existing tasks should be preserved (not duplicated)
	assertContains(t, content, "default:")
	// build-projects should exist (either original or merged)
	assertContains(t, content, "build-projects")
	// The merge should succeed without error
}

// ---------- Malformed YAML input ----------

func TestTaskfileGeneratorMergeWithMinimalYAML(t *testing.T) {
	tempDir := t.TempDir()
	// Minimal valid YAML with no tasks section
	existingTaskfile := `version: "3"
`
	taskfilePath := filepath.Join(tempDir, "taskfile.yml")
	if err := os.WriteFile(taskfilePath, []byte(existingTaskfile), 0644); err != nil {
		t.Fatal(err)
	}

	ctx := &WizardContext{
		Root:     tempDir,
		Projects: []string{"api"},
		Mapping:  make(ArtifactMapping),
	}
	gen := NewTaskfileGenerator(ctx)
	gen.confirmed = true

	if err := gen.Generate(tempDir); err != nil {
		t.Fatalf("Generate failed: %v", err)
	}

	content := readFileStr(t, taskfilePath)
	assertContains(t, content, "version:")
	assertContains(t, content, "build-api")
}

func TestTaskfileGeneratorMergeWithExistingVars(t *testing.T) {
	tempDir := t.TempDir()
	existingTaskfile := `version: "3"

vars:
  MY_VAR: "hello"
  ANOTHER: "world"

tasks:
  build:
    cmds:
      - echo "{{.MY_VAR}}"
`
	taskfilePath := filepath.Join(tempDir, "taskfile.yml")
	if err := os.WriteFile(taskfilePath, []byte(existingTaskfile), 0644); err != nil {
		t.Fatal(err)
	}

	ctx := &WizardContext{
		Root:     tempDir,
		Projects: []string{"api"},
		Mapping:  make(ArtifactMapping),
	}
	gen := NewTaskfileGenerator(ctx)
	gen.confirmed = true

	if err := gen.Generate(tempDir); err != nil {
		t.Fatalf("Generate failed: %v", err)
	}

	content := readFileStr(t, taskfilePath)
	// Existing vars should be preserved
	assertContains(t, content, "MY_VAR")
	assertContains(t, content, "ANOTHER")
	// SEMVER should be added
	assertContains(t, content, "SEMVER")
}

func TestTaskfileGeneratorMergePreservesExistingTaskContent(t *testing.T) {
	tempDir := t.TempDir()
	existingTaskfile := `version: "3"

tasks:
  custom-deploy:
    desc: "Deploy to production"
    cmds:
      - echo "deploying..."
      - kubectl apply -f deploy.yaml
`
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

	if err := gen.Generate(tempDir); err != nil {
		t.Fatalf("Generate failed: %v", err)
	}

	content := readFileStr(t, taskfilePath)
	// Custom task should be fully preserved
	assertContains(t, content, "custom-deploy")
	assertContains(t, content, "deploying...")
	assertContains(t, content, "kubectl apply")
	// New tasks should be added
	assertContains(t, content, "build-svc")
}

func TestTaskfileGeneratorDetectWithProjects(t *testing.T) {
	ctx := &WizardContext{Projects: []string{"api"}, Mapping: make(ArtifactMapping)}
	gen := NewTaskfileGenerator(ctx)
	if !gen.Detect("") {
		t.Error("Detect should return true with projects")
	}
}

func TestTaskfileGeneratorDetectWithCharts(t *testing.T) {
	ctx := &WizardContext{Charts: []string{"chart"}, Mapping: make(ArtifactMapping)}
	gen := NewTaskfileGenerator(ctx)
	if !gen.Detect("") {
		t.Error("Detect should return true with charts")
	}
}

func TestTaskfileGeneratorDetectWithArtifactMapping(t *testing.T) {
	ctx := &WizardContext{
		Mapping: ArtifactMapping{"c1": {"p1"}},
	}
	gen := NewTaskfileGenerator(ctx)
	if !gen.Detect("") {
		t.Error("Detect should return true when mapping has artifacts")
	}
}

func TestTaskfileGeneratorDetectWithContainers(t *testing.T) {
	ctx := &WizardContext{Containers: []string{"my-app"}, Mapping: make(ArtifactMapping)}
	gen := NewTaskfileGenerator(ctx)
	if !gen.Detect("") {
		t.Error("Detect should return true with containers")
	}
}

func TestTaskfileGeneratorDetectEmpty(t *testing.T) {
	ctx := &WizardContext{Mapping: make(ArtifactMapping)}
	gen := NewTaskfileGenerator(ctx)
	if gen.Detect("") {
		t.Error("Detect should return false when no projects, charts, containers, or artifacts")
	}
}

func TestTaskfileGeneratorName(t *testing.T) {
	gen := NewTaskfileGenerator(&WizardContext{Mapping: make(ArtifactMapping)})
	if gen.Name() != "Taskfile Generation" {
		t.Errorf("expected 'Taskfile Generation', got %q", gen.Name())
	}
}

func TestTaskfileGeneratorDescriptionContent(t *testing.T) {
	gen := NewTaskfileGenerator(&WizardContext{Mapping: make(ArtifactMapping)})
	desc := gen.Description()
	if desc == "" {
		t.Error("expected non-empty description")
	}
	if !strings.Contains(desc, "taskfile.yml") {
		t.Error("expected description to mention taskfile.yml")
	}
}

func TestTaskfileGeneratorRequiresNil(t *testing.T) {
	gen := NewTaskfileGenerator(&WizardContext{Mapping: make(ArtifactMapping)})
	reqs := gen.Requires()
	if reqs != nil {
		t.Errorf("expected nil Requires, got %v", reqs)
	}
}

func TestTaskfileGeneratorSetConfirmed(t *testing.T) {
	tests := []struct {
		name  string
		value bool
	}{
		{"set true", true},
		{"set false", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gen := NewTaskfileGenerator(&WizardContext{Mapping: make(ArtifactMapping)})
			gen.SetConfirmed(tt.value)
			if gen.confirmed != tt.value {
				t.Errorf("expected confirmed=%v, got %v", tt.value, gen.confirmed)
			}
		})
	}
}

func TestTaskfileGeneratorGenerateNotConfirmed(t *testing.T) {
	tempDir := t.TempDir()
	ctx := &WizardContext{
		Root:     tempDir,
		Projects: []string{"api"},
		Mapping:  make(ArtifactMapping),
	}
	gen := NewTaskfileGenerator(ctx)
	// confirmed is false by default

	err := gen.Generate(tempDir)
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if FileExists(filepath.Join(tempDir, "taskfile.yml")) {
		t.Error("should not create taskfile when not confirmed")
	}
}

func TestTaskfileGeneratorGenerateConfirmed(t *testing.T) {
	tempDir := t.TempDir()
	ctx := &WizardContext{
		Root:     tempDir,
		Projects: []string{"svc"},
		Mapping:  make(ArtifactMapping),
	}
	gen := NewTaskfileGenerator(ctx)
	gen.SetConfirmed(true)

	err := gen.Generate(tempDir)
	if err != nil {
		t.Fatalf("Generate failed: %v", err)
	}

	content := readFileStr(t, filepath.Join(tempDir, "taskfile.yml"))
	assertContains(t, content, "version:")
	assertContains(t, content, "build-svc")
}

func TestTaskfileGeneratorDetectTableDriven(t *testing.T) {
	tests := []struct {
		name string
		ctx  *WizardContext
		want bool
	}{
		{
			name: "has projects",
			ctx:  &WizardContext{Projects: []string{"api"}, Mapping: make(ArtifactMapping)},
			want: true,
		},
		{
			name: "has charts",
			ctx:  &WizardContext{Charts: []string{"chart1"}, Mapping: make(ArtifactMapping)},
			want: true,
		},
		{
			name: "has artifact mapping",
			ctx:  &WizardContext{Mapping: ArtifactMapping{"c1": {"p1"}}},
			want: true,
		},
		{
			name: "has containers",
			ctx:  &WizardContext{Containers: []string{"my-app"}, Mapping: make(ArtifactMapping)},
			want: true,
		},
		{
			name: "empty",
			ctx:  &WizardContext{Mapping: make(ArtifactMapping)},
			want: false,
		},
		{
			name: "projects and charts",
			ctx:  &WizardContext{Projects: []string{"api"}, Charts: []string{"chart"}, Mapping: make(ArtifactMapping)},
			want: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gen := NewTaskfileGenerator(tt.ctx)
			got := gen.Detect("")
			if got != tt.want {
				t.Errorf("Detect() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestDefaultTaskYAMLBranches(t *testing.T) {
	tests := []struct {
		name     string
		projects []string
		wantStr  string
	}{
		{
			name:     "with projects delegates to build-projects",
			projects: []string{"api"},
			wantStr:  "build-projects",
		},
		{
			name:     "without projects still delegates to build-projects",
			projects: nil,
			wantStr:  "build-projects",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gen := &TaskfileGenerator{ctx: &WizardContext{Projects: tt.projects, Mapping: make(ArtifactMapping)}}
			result := gen.defaultTaskYAML()
			if !strings.Contains(result, tt.wantStr) {
				t.Errorf("expected %q in defaultTaskYAML output, got %q", tt.wantStr, result)
			}
		})
	}
}

func TestBuildProjectsTaskYAMLUsesParallelDeps(t *testing.T) {
	tests := []struct {
		name         string
		projects     []string
		wantContains []string
	}{
		{
			name:     "single project",
			projects: []string{"api"},
			wantContains: []string{
				"deps:",
				"- build-api",
			},
		},
		{
			name:     "multiple projects",
			projects: []string{"api", "svc"},
			wantContains: []string{
				"deps:",
				"- build-api",
				"- build-svc",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gen := &TaskfileGenerator{ctx: &WizardContext{Projects: tt.projects, Mapping: make(ArtifactMapping)}}
			result := gen.buildProjectsTaskYAML()

			for _, want := range tt.wantContains {
				assertContains(t, result, want)
			}
			// Per-project builds run in parallel via deps; no aggregate
			// clean-projects step and no sequential shell-outs.
			assertNotContains(t, result, "clean-projects")
			assertNotContains(t, result, "cmd: |")
			assertNotContains(t, result, "task build-")
		})
	}
}

func TestBuildProjectsTaskYAMLNoProjectsUnchanged(t *testing.T) {
	gen := &TaskfileGenerator{ctx: &WizardContext{Mapping: make(ArtifactMapping)}}
	result := gen.buildProjectsTaskYAML()

	assertContains(t, result, "No projects detected")
	assertContains(t, result, "cmd: 'echo")
}

func TestProjectBuildTaskYAMLDetectsLanguage(t *testing.T) {
	tests := []struct {
		name     string
		marker   string
		content  string
		wantCmd  string
		wantTODO bool
	}{
		{name: "go", marker: "go.mod", content: "module x\n", wantCmd: "gol build go api"},
		{name: "java", marker: "pom.xml", content: "<project></project>", wantCmd: "gol build java api"},
		{name: "dotnet", marker: "api.csproj", content: "<Project></Project>", wantCmd: "gol build dotnet api"},
		{name: "python", marker: "requirements.txt", content: "requests\n", wantCmd: "gol build python api"},
		{name: "pnpm", marker: "pnpm-lock.yaml", content: "", wantCmd: "gol build pnpm api"},
		{name: "unknown", marker: "README.md", content: "hi\n", wantTODO: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			mkProject(t, root, "api", tt.marker, tt.content)
			gen := &TaskfileGenerator{ctx: &WizardContext{Root: root, Projects: []string{"api"}, Mapping: make(ArtifactMapping)}}

			result := gen.projectBuildTaskYAML("api")

			// clean-project dependency is kept in both cases.
			assertContains(t, result, "task: clean-project")
			if tt.wantTODO {
				assertContains(t, result, "TODO: implement build for api")
				return
			}
			assertContains(t, result, tt.wantCmd+" {{.SKIP_VALIDATION_ARG}} {{.VERBOSE_ARG}}")
			assertNotContains(t, result, "TODO: implement build")
		})
	}
}

func TestBuildTaskNode(t *testing.T) {
	tests := []struct {
		name    string
		yaml    string
		wantErr bool
	}{
		{"valid mapping", "cmds:\n  - echo hello", false},
		{"valid scalar", "hello", false},
		{"invalid yaml", ":\n  :\n    : :", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			node, err := buildTaskNode(tt.yaml)
			if (err != nil) != tt.wantErr {
				t.Errorf("wantErr=%v, got err=%v", tt.wantErr, err)
			}
			if !tt.wantErr && node == nil {
				t.Error("expected non-nil node for valid YAML")
			}
		})
	}
}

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

func TestListContainerDirs(t *testing.T) {
	tmp := t.TempDir()

	// Create flat and nested container directories with Dockerfiles.
	for _, rel := range []string{"runner", "base/secure/go", "base/secure/java/17"} {
		dir := filepath.Join(tmp, filepath.FromSlash(rel))
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "Dockerfile"), []byte("FROM scratch\n"), 0644); err != nil {
			t.Fatal(err)
		}
	}

	// Create a directory without a Dockerfile — immediate subdirs are still
	// discovered (flat layout backward compat), but nested dirs without
	// Dockerfiles are not.
	if err := os.MkdirAll(filepath.Join(tmp, "no-docker"), 0755); err != nil {
		t.Fatal(err)
	}

	got := listContainerDirs(tmp)

	// "base" is an immediate subdir so it appears; nested "base/secure/go" and
	// "base/secure/java/17" are included because they contain Dockerfiles.
	want := []string{"base", "base/secure/go", "base/secure/java/17", "no-docker", "runner"}
	if len(got) != len(want) {
		t.Fatalf("expected %d entries, got %d: %v", len(want), len(got), got)
	}
	for i, w := range want {
		if got[i] != w {
			t.Errorf("entry[%d] = %q, want %q", i, got[i], w)
		}
	}
}

func TestListContainerDirs_MissingDir(t *testing.T) {
	got := listContainerDirs("/nonexistent/path/12345")
	if got != nil {
		t.Errorf("expected nil for missing dir, got %v", got)
	}
}

func TestListContainerDirs_EmptyDir(t *testing.T) {
	tmp := t.TempDir()
	got := listContainerDirs(tmp)
	if got != nil {
		t.Errorf("expected nil for empty dir, got %v", got)
	}
}

func TestFindFirstAddedKeyNode(t *testing.T) {
	yamlStr := "build:\n  cmds: []\ntest:\n  cmds: []\n"
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(yamlStr), &doc); err != nil {
		t.Fatal(err)
	}
	mapping := doc.Content[0]

	// find existing key
	node := findFirstAddedKeyNode(mapping, []string{"test"})
	if node == nil || node.Value != "test" {
		t.Errorf("expected to find 'test' key, got %v", node)
	}

	// find non-existing key
	node = findFirstAddedKeyNode(mapping, []string{"nonexistent"})
	if node != nil {
		t.Error("expected nil for non-existing key")
	}
}

func TestHasMergeSummary(t *testing.T) {
	yamlStr := "build:\n  cmds: []\n"
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(yamlStr), &doc); err != nil {
		t.Fatal(err)
	}
	mapping := doc.Content[0]

	if hasMergeSummary(mapping) {
		t.Error("should not have merge summary initially")
	}

	// Add merge summary prefix to a key node
	mapping.Content[0].HeadComment = mergeSummaryPrefix + " summary"
	if !hasMergeSummary(mapping) {
		t.Error("should detect merge summary after adding prefix")
	}
}

func TestNormalizeBlockScalars(t *testing.T) {
	// Test with a scalar node containing multiline content
	node := &yaml.Node{
		Kind:  yaml.ScalarNode,
		Tag:   "!!str",
		Value: "line1\nline2  \n",
	}
	normalizeBlockScalars(node)
	// Should set literal style for multiline content
	if node.Style != yaml.LiteralStyle {
		t.Errorf("expected LiteralStyle, got %d", node.Style)
	}
	// Should strip trailing whitespace from lines
	if strings.Contains(node.Value, "line2  ") {
		t.Error("expected trailing whitespace to be stripped from lines")
	}
}

func TestTaskfileGeneratorCreateWithChartsOnly(t *testing.T) {
	tempDir := t.TempDir()
	ctx := &WizardContext{
		Root:    tempDir,
		Charts:  []string{"my-chart"},
		Mapping: make(ArtifactMapping),
	}
	gen := NewTaskfileGenerator(ctx)
	gen.confirmed = true

	if err := gen.Generate(tempDir); err != nil {
		t.Fatalf("Generate failed: %v", err)
	}

	content := readFileStr(t, filepath.Join(tempDir, "taskfile.yml"))
	assertContains(t, content, "install-charts")
	assertContains(t, content, "my-chart")
}

func TestMergeTaskfileInvalidYAML(t *testing.T) {
	tempDir := t.TempDir()
	taskfilePath := filepath.Join(tempDir, "taskfile.yml")
	// Use YAML that has an empty document (empty string → empty document)
	if err := os.WriteFile(taskfilePath, []byte(""), 0644); err != nil {
		t.Fatal(err)
	}

	gen := &TaskfileGenerator{
		ctx:       &WizardContext{Projects: []string{"api"}, Mapping: make(ArtifactMapping)},
		confirmed: true,
	}
	err := gen.mergeTaskfile(taskfilePath)
	if err == nil {
		t.Error("expected error for empty YAML document")
	}
}

func TestMergeTaskfileNonMappingRoot(t *testing.T) {
	tempDir := t.TempDir()
	taskfilePath := filepath.Join(tempDir, "taskfile.yml")
	if err := os.WriteFile(taskfilePath, []byte("- item1\n- item2\n"), 0644); err != nil {
		t.Fatal(err)
	}

	gen := &TaskfileGenerator{
		ctx:       &WizardContext{Projects: []string{"api"}, Mapping: make(ArtifactMapping)},
		confirmed: true,
	}
	err := gen.mergeTaskfile(taskfilePath)
	if err == nil {
		t.Error("expected error for non-mapping root")
	}
}

func TestMergeTaskfileNonexistentFile(t *testing.T) {
	gen := &TaskfileGenerator{
		ctx:       &WizardContext{Projects: []string{"api"}, Mapping: make(ArtifactMapping)},
		confirmed: true,
	}
	err := gen.mergeTaskfile("/nonexistent/path/taskfile.yml")
	if err == nil {
		t.Fatal("expected error for nonexistent file")
	}
	assertContains(t, err.Error(), "reading taskfile")
}

func TestCreateTaskfileWriteError(t *testing.T) {
	// A regular file where the parent directory must be makes the write fail
	// with ENOTDIR for every uid, unlike a read-only directory, which root
	// ignores.
	tempDir := t.TempDir()
	blocker := filepath.Join(tempDir, "blocker")
	if err := os.WriteFile(blocker, []byte("not a directory"), 0644); err != nil {
		t.Fatal(err)
	}

	gen := &TaskfileGenerator{
		ctx:       &WizardContext{Projects: []string{"api"}, Mapping: make(ArtifactMapping)},
		confirmed: true,
	}

	orig := AutoOverwrite
	AutoOverwrite = true
	defer func() { AutoOverwrite = orig }()

	err := gen.createTaskfile(filepath.Join(blocker, "taskfile.yml"))
	if err == nil {
		t.Fatal("expected an error when the taskfile cannot be written")
	}
	assertContains(t, err.Error(), "writing taskfile")
}

func TestEnsureBlankLineBetweenMappingEntriesEmptyMapping(t *testing.T) {
	node := &yaml.Node{Kind: yaml.MappingNode, Content: []*yaml.Node{}}
	ensureBlankLineBetweenMappingEntries(node)
}

func TestEnsureBlankLineBetweenMappingEntriesNilNode(t *testing.T) {
	ensureBlankLineBetweenMappingEntries(nil)
}

func TestEnsureBlankLineBetweenMappingEntriesAlreadyPrefixed(t *testing.T) {
	// Node already has \n prefix — should be left untouched
	mapping := &yaml.Node{
		Kind: yaml.MappingNode,
		Content: []*yaml.Node{
			{Kind: yaml.ScalarNode, Value: "key1"},
			{Kind: yaml.ScalarNode, Value: "val1"},
			{Kind: yaml.ScalarNode, Value: "key2", HeadComment: "\nalready prefixed"},
			{Kind: yaml.ScalarNode, Value: "val2"},
		},
	}
	ensureBlankLineBetweenMappingEntries(mapping)
	// The comment should remain unchanged
	if mapping.Content[2].HeadComment != "\nalready prefixed" {
		t.Errorf("expected comment to be unchanged, got %q", mapping.Content[2].HeadComment)
	}
}

func TestEnsureBlankLineBetweenMappingEntriesWithComment(t *testing.T) {
	// Node has a comment but no \n prefix — should get \n prepended
	mapping := &yaml.Node{
		Kind: yaml.MappingNode,
		Content: []*yaml.Node{
			{Kind: yaml.ScalarNode, Value: "key1"},
			{Kind: yaml.ScalarNode, Value: "val1"},
			{Kind: yaml.ScalarNode, Value: "key2", HeadComment: "some comment"},
			{Kind: yaml.ScalarNode, Value: "val2"},
		},
	}
	ensureBlankLineBetweenMappingEntries(mapping)
	want := "\nsome comment"
	if mapping.Content[2].HeadComment != want {
		t.Errorf("expected %q, got %q", want, mapping.Content[2].HeadComment)
	}
}

func TestMergeVarsNoExistingVars(t *testing.T) {
	// A root mapping with only "version: 3" (2 elements)
	yamlStr := "version: '3'\ntasks:\n  build:\n    cmds: []\n"
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(yamlStr), &doc); err != nil {
		t.Fatal(err)
	}
	root := doc.Content[0]

	gen := &TaskfileGenerator{ctx: &WizardContext{Mapping: make(ArtifactMapping)}}
	gen.mergeVars(root)

	// Should have added vars
	varsNode := findMappingValue(root, "vars")
	if varsNode == nil {
		t.Error("expected vars to be added")
	}
}

func TestMergeVarsEmptyRoot(t *testing.T) {
	// Empty mapping node (< 2 elements)
	root := &yaml.Node{Kind: yaml.MappingNode, Content: []*yaml.Node{}}

	gen := &TaskfileGenerator{ctx: &WizardContext{Mapping: make(ArtifactMapping)}}
	gen.mergeVars(root)

	// Should have appended vars
	varsNode := findMappingValue(root, "vars")
	if varsNode == nil {
		t.Error("expected vars to be added to empty root")
	}
}

func TestBuildTaskNodeNonDocument(t *testing.T) {
	// Scalar YAML — won't be DocumentNode
	node, err := buildTaskNode("simple string without newline")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if node == nil {
		t.Error("expected non-nil node")
	}
}

func TestNormalizeBlockScalarsNilNode(t *testing.T) {
	normalizeBlockScalars(nil)
	// Should not panic
}

func TestNormalizeBlockScalarsRecursive(t *testing.T) {
	doc := &yaml.Node{
		Kind: yaml.MappingNode,
		Content: []*yaml.Node{
			{Kind: yaml.ScalarNode, Value: "key"},
			{Kind: yaml.ScalarNode, Value: "line1\nline2  "},
		},
	}
	normalizeBlockScalars(doc)
	// Should set literal style on the multiline scalar
	if doc.Content[1].Style != yaml.LiteralStyle {
		t.Errorf("expected LiteralStyle, got %d", doc.Content[1].Style)
	}
}

func TestFindMappingValueMissing(t *testing.T) {
	yamlStr := "tasks:\n  build:\n    cmds: []\n"
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(yamlStr), &doc); err != nil {
		t.Fatal(err)
	}
	root := doc.Content[0]
	result := findMappingValue(root, "nonexistent")
	if result != nil {
		t.Error("expected nil for missing key")
	}
}

func TestFindMappingValueNonMapping(t *testing.T) {
	node := &yaml.Node{Kind: yaml.ScalarNode, Value: "hello"}
	result := findMappingValue(node, "key")
	if result != nil {
		t.Error("expected nil for non-mapping node")
	}
}

func TestCollectMappingKeysEmpty(t *testing.T) {
	node := &yaml.Node{Kind: yaml.MappingNode, Content: []*yaml.Node{}}
	keys := collectMappingKeys(node)
	if len(keys) != 0 {
		t.Errorf("expected 0 keys, got %v", keys)
	}
}

func TestCollectMappingKeysNonMapping(t *testing.T) {
	node := &yaml.Node{Kind: yaml.ScalarNode, Value: "hello"}
	keys := collectMappingKeys(node)
	if len(keys) != 0 {
		t.Errorf("expected 0 keys for non-mapping, got %v", keys)
	}
}

// ---------- installChartsTaskYAML uses HELM_TIMEOUT variable ----------

func TestInstallChartsTaskYAML_UsesHelmTimeoutVariable(t *testing.T) {
	tempDir := t.TempDir()
	chartDir := filepath.Join(tempDir, "helm-charts", "my-chart")
	if err := os.MkdirAll(chartDir, 0755); err != nil {
		t.Fatal(err)
	}

	gen := &TaskfileGenerator{ctx: &WizardContext{
		Root:    tempDir,
		Charts:  []string{"my-chart"},
		Mapping: make(ArtifactMapping),
	}}

	result := gen.installChartsTaskYAML()
	assertContains(t, result, "CLUSTER_ARG")
	assertContains(t, result, "HELM_TIMEOUT_ARG")
	assertContains(t, result, "gol deploy chart my-chart {{.CLUSTER_ARG}} {{.HELM_TIMEOUT_ARG}} {{.PROFILE_ARG}} {{.NAMESPACE_ARG}} {{.VERBOSE_ARG}}")
	assertContains(t, result, "VERBOSE_ARG")
	if strings.Contains(result, "helm upgrade --install") {
		t.Error("install-charts should use gol deploy chart, not helm upgrade --install")
	}
	if strings.Contains(result, "vars:") {
		t.Error("install-charts should not have task-level vars:")
	}
}

func TestTestChartsTaskYAML_UsesGolemTestChartCommand(t *testing.T) {
	gen := &TaskfileGenerator{ctx: &WizardContext{
		Charts:  []string{"my-chart"},
		Mapping: make(ArtifactMapping),
	}}

	result := gen.testChartsTaskYAML()
	assertContains(t, result, "CLUSTER_ARG")
	assertContains(t, result, "HELM_TIMEOUT_ARG")
	assertContains(t, result, "gol test chart my-chart {{.CLUSTER_ARG}} {{.HELM_TIMEOUT_ARG}} {{.NAMESPACE_ARG}} {{.VERBOSE_ARG}}")
	assertContains(t, result, "VERBOSE_ARG")
	if strings.Contains(result, "helm test") {
		t.Error("test-charts should use gol test chart, not helm test")
	}
	if strings.Contains(result, "vars:") {
		t.Error("test-charts should not have task-level vars:")
	}
}

func TestInstallChartsTaskYAML_ReorderCommentMultipleCharts(t *testing.T) {
	tests := []struct {
		name     string
		charts   []string
		wantTODO bool
	}{
		{
			name:     "single chart has no reorder comment",
			charts:   []string{"only-chart"},
			wantTODO: false,
		},
		{
			name:     "multiple charts have reorder comment",
			charts:   []string{"alpha", "beta"},
			wantTODO: true,
		},
		{
			name:     "three charts have reorder comment",
			charts:   []string{"a", "b", "c"},
			wantTODO: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tempDir := t.TempDir()
			for _, chart := range tt.charts {
				if err := os.MkdirAll(filepath.Join(tempDir, "helm-charts", chart), 0755); err != nil {
					t.Fatal(err)
				}
			}

			gen := &TaskfileGenerator{ctx: &WizardContext{
				Root:    tempDir,
				Charts:  tt.charts,
				Mapping: make(ArtifactMapping),
			}}

			result := gen.installChartsTaskYAML()
			hasTODO := strings.Contains(result, "# TODO: Please re-order the chart installs")
			if hasTODO != tt.wantTODO {
				t.Errorf("reorder TODO comment present = %v, want %v\nGot:\n%s", hasTODO, tt.wantTODO, result)
			}
		})
	}
}

func TestTestChartsTaskYAML_ReorderCommentMultipleCharts(t *testing.T) {
	tests := []struct {
		name     string
		charts   []string
		wantTODO bool
	}{
		{
			name:     "single chart has no reorder comment",
			charts:   []string{"only-chart"},
			wantTODO: false,
		},
		{
			name:     "multiple charts have reorder comment",
			charts:   []string{"alpha", "beta"},
			wantTODO: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gen := &TaskfileGenerator{ctx: &WizardContext{
				Charts:  tt.charts,
				Mapping: make(ArtifactMapping),
			}}

			result := gen.testChartsTaskYAML()
			hasTODO := strings.Contains(result, "TODO")
			if tt.wantTODO && !hasTODO {
				t.Error("expected TODO reorder comment for multiple charts")
			}
			if !tt.wantTODO && hasTODO {
				t.Error("did not expect TODO comment for single chart")
			}
		})
	}
}

// ---------- chart-overrides seeding ----------

func TestSeedChartOverrides_SeedsNoClusterDirectory(t *testing.T) {
	tempDir := t.TempDir()

	gen := &TaskfileGenerator{ctx: &WizardContext{
		Root:    tempDir,
		Charts:  []string{"alpha-chart", "beta-chart"},
		Mapping: make(ArtifactMapping),
	}}

	if err := gen.seedChartOverrides(tempDir); err != nil {
		t.Fatalf("seedChartOverrides failed: %v", err)
	}

	entries, err := os.ReadDir(filepath.Join(tempDir, chartprofile.RootDir))
	if err != nil {
		t.Fatalf("expected the override root to exist: %v", err)
	}
	if len(entries) != 0 {
		t.Errorf("override root holds %d entries, want none", len(entries))
	}
}

func TestSeedChartOverrides_NoCharts(t *testing.T) {
	tempDir := t.TempDir()
	gen := &TaskfileGenerator{ctx: &WizardContext{
		Root:    tempDir,
		Mapping: make(ArtifactMapping),
	}}

	if err := gen.seedChartOverrides(tempDir); err != nil {
		t.Fatalf("seedChartOverrides failed: %v", err)
	}

	// chart-overrides directory should not be created when there are no charts.
	if _, err := os.Stat(filepath.Join(tempDir, "chart-overrides")); err == nil {
		t.Error("chart-overrides directory should not be created when there are no charts")
	}
}

func TestInstallChartsTaskYAML_IncludesOverrideValues(t *testing.T) {
	tests := []struct {
		name       string
		charts     []string
		setupFiles func(t *testing.T, root string) // create env-specific values files
		wantParts  []string
	}{
		{
			name:   "no values files uses gol deploy chart",
			charts: []string{"my-chart"},
			wantParts: []string{
				"gol deploy chart my-chart {{.CLUSTER_ARG}} {{.HELM_TIMEOUT_ARG}} {{.PROFILE_ARG}} {{.NAMESPACE_ARG}} {{.VERBOSE_ARG}}",
			},
		},
		{
			name:   "single values file uses gol deploy chart",
			charts: []string{"my-chart"},
			setupFiles: func(t *testing.T, root string) {
				t.Helper()
				dir := filepath.Join(root, "helm-charts", "my-chart")
				if err := os.WriteFile(filepath.Join(dir, "dev.my-chart-values.yaml"), []byte(""), 0644); err != nil {
					t.Fatal(err)
				}
			},
			wantParts: []string{
				"gol deploy chart my-chart {{.CLUSTER_ARG}} {{.HELM_TIMEOUT_ARG}} {{.PROFILE_ARG}} {{.NAMESPACE_ARG}} {{.VERBOSE_ARG}}",
			},
		},
		{
			name:   "multiple values files uses gol deploy chart",
			charts: []string{"my-chart"},
			setupFiles: func(t *testing.T, root string) {
				t.Helper()
				dir := filepath.Join(root, "helm-charts", "my-chart")
				if err := os.WriteFile(filepath.Join(dir, "dev.my-chart-values.yaml"), []byte(""), 0644); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, "prod.my-chart-values.yaml"), []byte(""), 0644); err != nil {
					t.Fatal(err)
				}
			},
			wantParts: []string{
				"gol deploy chart my-chart {{.CLUSTER_ARG}} {{.HELM_TIMEOUT_ARG}} {{.PROFILE_ARG}} {{.NAMESPACE_ARG}} {{.VERBOSE_ARG}}",
			},
		},
		{
			name:   "multiple charts each get gol deploy chart",
			charts: []string{"alpha", "beta"},
			wantParts: []string{
				"gol deploy chart alpha {{.CLUSTER_ARG}} {{.HELM_TIMEOUT_ARG}} {{.PROFILE_ARG}} {{.NAMESPACE_ARG}} {{.VERBOSE_ARG}}",
				"gol deploy chart beta {{.CLUSTER_ARG}} {{.HELM_TIMEOUT_ARG}} {{.PROFILE_ARG}} {{.NAMESPACE_ARG}} {{.VERBOSE_ARG}}",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tempDir := t.TempDir()
			for _, chart := range tt.charts {
				if err := os.MkdirAll(filepath.Join(tempDir, "helm-charts", chart), 0755); err != nil {
					t.Fatal(err)
				}
			}
			if tt.setupFiles != nil {
				tt.setupFiles(t, tempDir)
			}

			gen := &TaskfileGenerator{ctx: &WizardContext{
				Root:    tempDir,
				Charts:  tt.charts,
				Mapping: make(ArtifactMapping),
			}}

			result := gen.installChartsTaskYAML()
			for _, want := range tt.wantParts {
				if !strings.Contains(result, want) {
					t.Errorf("installChartsTaskYAML() missing %q\nGot:\n%s", want, result)
				}
			}
			if strings.Contains(result, "--values chart-overrides/") {
				t.Errorf("installChartsTaskYAML() should not contain --values chart-overrides/\nGot:\n%s", result)
			}
			if strings.Contains(result, "helm upgrade --install") {
				t.Errorf("installChartsTaskYAML() should not contain helm upgrade --install\nGot:\n%s", result)
			}
		})
	}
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

func TestRemoveMappingKey(t *testing.T) {
	tests := []struct {
		name      string
		yamlInput string
		key       string
		wantFound bool
		wantKeys  []string
	}{
		{
			name:      "removes existing key",
			yamlInput: "a: 1\nb: 2\nc: 3",
			key:       "b",
			wantFound: true,
			wantKeys:  []string{"a", "c"},
		},
		{
			name:      "key not present",
			yamlInput: "a: 1\nc: 3",
			key:       "b",
			wantFound: false,
			wantKeys:  []string{"a", "c"},
		},
		{
			name:      "removes first key",
			yamlInput: "a: 1\nb: 2",
			key:       "a",
			wantFound: true,
			wantKeys:  []string{"b"},
		},
		{
			name:      "removes last key",
			yamlInput: "a: 1\nb: 2",
			key:       "b",
			wantFound: true,
			wantKeys:  []string{"a"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var node yaml.Node
			if err := yaml.Unmarshal([]byte(tt.yamlInput), &node); err != nil {
				t.Fatalf("failed to parse yaml: %v", err)
			}
			mapping := node.Content[0]

			got := removeMappingKey(mapping, tt.key)
			if got != tt.wantFound {
				t.Errorf("removeMappingKey() = %v, want %v", got, tt.wantFound)
			}

			keys := collectMappingKeys(mapping)
			if len(keys) != len(tt.wantKeys) {
				t.Fatalf("expected %d keys, got %d", len(tt.wantKeys), len(keys))
			}
			for _, k := range tt.wantKeys {
				if !keys[k] {
					t.Errorf("expected key %q to be present", k)
				}
			}
		})
	}
}

func TestRemoveMappingKeyNonMapping(t *testing.T) {
	node := &yaml.Node{Kind: yaml.ScalarNode, Value: "hello"}
	if removeMappingKey(node, "key") {
		t.Error("expected false for non-mapping node")
	}
}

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

// mkProject creates projects/<name> under root holding one marker file.
func mkProject(t *testing.T, root, name, marker, content string) {
	t.Helper()
	dir := filepath.Join(root, "projects", name)
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, marker), []byte(content), 0644); err != nil {
		t.Fatalf("write marker: %v", err)
	}
}
