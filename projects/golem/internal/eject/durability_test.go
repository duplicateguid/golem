package eject

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/generators"
)

// This file is the end-to-end durability guard that an ejected unit must
// survive `gol update workspace`. It exercises the real seam — generate,
// eject, update — for both the unit-level path (`eject task`, which moves one
// task out of a taskfile that still carries other managed tasks) and the
// whole-file path (`eject workflow`, guarded so generalising unit ownership
// cannot regress it).

const durabilityVersion = "5.0.0"

// buildEjectRepo materialises a minimal detected repo under t.TempDir() with the
// given project directories and returns its root. Every write lands inside the
// temp dir so the suite is safe on a read-only CI filesystem.
func buildEjectRepo(t *testing.T, projects ...string) string {
	t.Helper()
	root := t.TempDir()
	for _, p := range projects {
		dir := filepath.Join(root, "projects", p)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", dir, err)
		}
		if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module "+p+"\n\ngo 1.24\n"), 0o644); err != nil {
			t.Fatalf("writing go.mod for %s: %v", p, err)
		}
	}
	return root
}

// generateTaskfile runs the taskfile generator against root exactly as
// `gol generate` does, so the fixture starts from real generated output.
func generateTaskfile(t *testing.T, root string) {
	t.Helper()
	ctx := generators.NewWizardContext(root)
	ctx.MajorVersion = generators.ParseMajorVersion(durabilityVersion)
	gen := generators.NewTaskfileGenerator(ctx)
	gen.SetConfirmed(true)
	if err := gen.Generate(root); err != nil {
		t.Fatalf("generating taskfile: %v", err)
	}
}

// ejectTask ejects one taskfile unit through the same render-plan-driven path
// the `gol eject task` command uses.
func ejectTask(t *testing.T, root, name string) *Result {
	t.Helper()
	ctx := generators.NewWizardContext(root)
	ctx.MajorVersion = generators.ParseMajorVersion(durabilityVersion)
	plan, err := generators.RenderPlan(ctx)
	if err != nil {
		t.Fatalf("RenderPlan: %v", err)
	}
	seed, ok := generators.SeedUnit(plan, generators.KindTaskfile, name)
	if !ok {
		t.Fatalf("unit %q not found in render plan", name)
	}
	res, err := EjectUnit(UnitOptions{
		RepoRoot:   root,
		Name:       name,
		Seed:       seed,
		SourceFile: "taskfile.yml",
	})
	if err != nil {
		t.Fatalf("EjectUnit(%s): %v", name, err)
	}
	return res
}

// updateWorkspace runs the non-interactive `gol update workspace --yes` flow.
func updateWorkspace(t *testing.T, root string) generators.UpdateWorkspaceResult {
	t.Helper()
	res, err := generators.UpdateWorkspace(root, durabilityVersion, generators.UpdateWorkspaceOptions{
		AssumeYes: true,
		Out:       io.Discard,
	})
	if err != nil {
		t.Fatalf("UpdateWorkspace: %v", err)
	}
	return res
}

// definesTask reports whether the taskfile at <root>/<name> defines taskName as
// a top-level key of its tasks mapping.
func definesTask(t *testing.T, root, file, taskName string) bool {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, file))
	if err != nil {
		if os.IsNotExist(err) {
			return false
		}
		t.Fatalf("reading %s: %v", file, err)
	}
	for _, line := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(line, "  "+taskName+":") {
			return true
		}
	}
	return false
}

// TestEjectTaskSurvivesUpdateWorkspace is the regression test: after ejecting a
// task, `update workspace` must not re-seed it into the root taskfile. A
// re-seeded task is defined in both the root and the flatten-included sibling —
// the StateCollision eject itself refuses to create.
func TestEjectTaskSurvivesUpdateWorkspace(t *testing.T) {
	tests := []struct {
		name    string
		task    string
		updates int
	}{
		{name: "single update", task: "build-api", updates: 1},
		{name: "idempotent across repeated updates", task: "build-api", updates: 3},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := buildEjectRepo(t, "api", "worker")
			generateTaskfile(t, root)
			ejectTask(t, root, tt.task)

			if definesTask(t, root, "taskfile.yml", tt.task) {
				t.Fatalf("precondition: %s still defined in root taskfile after eject", tt.task)
			}
			if !definesTask(t, root, DefaultSiblingFile, tt.task) {
				t.Fatalf("precondition: %s missing from sibling after eject", tt.task)
			}

			for i := 0; i < tt.updates; i++ {
				updateWorkspace(t, root)
			}

			if definesTask(t, root, "taskfile.yml", tt.task) {
				t.Errorf("%s was re-seeded into the root taskfile by update workspace", tt.task)
			}
			if !definesTask(t, root, DefaultSiblingFile, tt.task) {
				t.Errorf("%s disappeared from the sibling after update workspace", tt.task)
			}
		})
	}
}

// TestEjectTaskRemainsCleanNoOpAfterUpdate asserts the ejected task can be
// re-ejected as a clean no-op (StateMigrated / ActionSkipped) after an update —
// i.e. the repo never reaches StateCollision.
func TestEjectTaskRemainsCleanNoOpAfterUpdate(t *testing.T) {
	root := buildEjectRepo(t, "api")
	generateTaskfile(t, root)
	ejectTask(t, root, "build-api")
	updateWorkspace(t, root)

	res := ejectTask(t, root, "build-api")
	if len(res.Tasks) != 1 {
		t.Fatalf("re-eject returned %d task results, want 1", len(res.Tasks))
	}
	if got := res.Tasks[0].State; got != StateMigrated {
		t.Errorf("re-eject state = %v, want %v", got, StateMigrated)
	}
	if got := res.Tasks[0].Action; got != ActionSkipped {
		t.Errorf("re-eject action = %v, want %v", got, ActionSkipped)
	}
}

// TestEjectWorkflowSurvivesUpdateWorkspace guards the whole-file ownership path:
// a workflow ejected via the file-level golem:keep marker must stay untouched
// across `update workspace`.
func TestEjectWorkflowSurvivesUpdateWorkspace(t *testing.T) {
	const rel = ".github/workflows/documentation.yaml"
	root := buildEjectRepo(t, "api")
	generateTaskfile(t, root)

	custom := "name: docs\non: [push]\n# user customization\n"
	if _, err := EjectWorkflow(WorkflowOptions{
		RepoRoot: root,
		Name:     "documentation.yaml",
		Path:     rel,
		Content:  []byte(custom),
	}); err != nil {
		t.Fatalf("EjectWorkflow: %v", err)
	}

	abs := filepath.Join(root, rel)
	before, err := os.ReadFile(abs)
	if err != nil {
		t.Fatalf("reading ejected workflow: %v", err)
	}

	updateWorkspace(t, root)

	after, err := os.ReadFile(abs)
	if err != nil {
		t.Fatalf("reading workflow after update: %v", err)
	}
	if string(before) != string(after) {
		t.Errorf("update workspace rewrote an ejected workflow:\nbefore=%q\nafter=%q", before, after)
	}
	if !generators.HasKeepMarker(abs) {
		t.Errorf("ejected workflow lost its golem:keep marker across update workspace")
	}
}
