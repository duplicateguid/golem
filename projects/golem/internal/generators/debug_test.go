package generators

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestTaskfileDebugOutput(t *testing.T) {
	tempDir := t.TempDir()
	ctx := &WizardContext{
		Root:       tempDir,
		Projects:   []string{"api", "worker"},
		Containers: []string{"api-image"},
		Mapping:    ArtifactMapping{"api-image": {"api"}},
	}
	gen := NewTaskfileGenerator(ctx)
	gen.confirmed = true

	if err := gen.Generate(tempDir); err != nil {
		t.Fatalf("Generate failed: %v", err)
	}

	content, _ := os.ReadFile(filepath.Join(tempDir, "taskfile.yml"))
	fmt.Println("=== CREATED OUTPUT ===")
	fmt.Println(string(content))
	fmt.Println("=== END ===")
}

func TestTaskfileMergeDebugOutput(t *testing.T) {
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

	if err := gen.Generate(tempDir); err != nil {
		t.Fatalf("Generate failed: %v", err)
	}

	content, _ := os.ReadFile(taskfilePath)
	fmt.Println("=== MERGED OUTPUT ===")
	fmt.Println(string(content))
	fmt.Println("=== END ===")
}
