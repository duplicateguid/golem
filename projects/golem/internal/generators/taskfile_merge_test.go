package generators

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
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
