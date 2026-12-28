package generators

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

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

	// Merged tasks should be separated by blank lines, and the user's own
	// lines left as they were.
	_, userLines, _ := strings.Cut(existingTaskfile, "tasks:\n")
	assertContains(t, content, userLines)
	_, merged, _ := strings.Cut(content, userLines)
	assertTasksSeparatedByBlankLines(t, "tasks:\n"+merged)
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
	assertContains(t, content, "gol repo-version")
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
