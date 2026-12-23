package build

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/ejectresolver"
	"github.com/duplicateguid/golem/projects/golem/internal/taskrunner"
)

// This file covers a defect where `gol build --plan --skip-validation` printed
// `task build-projects`, while the run invoked
// `task build-projects SKIP_VALIDATION_ARG=--skip-validation`.

// overridingTaskfile defines an overriding task for every build step the test
// exercises, so each one resolves to "task" in both the plan and the run.
const overridingTaskfile = `version: "3"
tasks:
  build-projects:
    cmds: [echo projects]
  build-member:
    cmds: [echo member]
  generate-sbom:
    cmds: [echo sbom]
  build-charts:
    cmds: [echo charts]
  build-images:
    cmds: [echo images]
  stage-artifacts:
    cmds: [echo stage]
`

// errBuiltinRan fails a step whose built-in ran even though an overriding task
// is defined. It keeps a broken fixture from passing the test by accident.
var errBuiltinRan = errors.New("built-in ran; expected the overriding task")

func builtinMustNotRun() error { return errBuiltinRan }

// TestBuildPlanInvocationMatchesRun asserts, for every build step that runs an
// overriding task, that the plan row's invocation is the one rendered from the
// arguments the run actually passes to RunWithVars.
func TestBuildPlanInvocationMatchesRun(t *testing.T) {
	steps := []struct {
		label string
		task  string
		run   func(r *taskrunner.TaskRunner, root string, skipValidation, genSBOM bool) error
	}{
		{"Build projects", taskBuildProjects, func(r *taskrunner.TaskRunner, root string, skip, _ bool) error {
			return runBuildProjects(r, root, skip)
		}},
		{"Build member", "build-member", func(r *taskrunner.TaskRunner, root string, _, _ bool) error {
			return buildNamedProjects(r, root, []string{"member"})
		}},
		{"Generate SBOM", generateSBOMName, func(r *taskrunner.TaskRunner, root string, _, _ bool) error {
			return runStepOrBuiltin(r, root, generateSBOMName, builtinMustNotRun)
		}},
		{"Build charts", taskBuildCharts, func(r *taskrunner.TaskRunner, root string, _, _ bool) error {
			return runStepOrBuiltin(r, root, taskBuildCharts, builtinMustNotRun)
		}},
		{"Build images", taskBuildImages, func(r *taskrunner.TaskRunner, root string, _, genSBOM bool) error {
			return runBuildImagesStep(r, root, "1.0.0", "1.0.0", "", genSBOM, true)
		}},
	}
	flags := []struct {
		name           string
		skipValidation bool
		genSBOM        bool
	}{
		{"no flags", false, false},
		{"--skip-validation", true, false},
		{"--generate-sbom", false, true},
		{"--skip-validation --generate-sbom", true, true},
	}

	for _, f := range flags {
		t.Run(f.name, func(t *testing.T) {
			root := planRepo(t, "helm-charts", "projects", "images")
			if err := os.WriteFile(filepath.Join(root, "taskfile.yml"), []byte(overridingTaskfile), 0o644); err != nil {
				t.Fatalf("write taskfile: %v", err)
			}
			stubGetwd(t, root)
			origSkip := skipBuildValidation
			t.Cleanup(func() { skipBuildValidation = origSkip })
			skipBuildValidation = f.skipValidation

			plan := renderPlanFor(t, root, f.skipValidation, f.genSBOM)
			for _, s := range steps {
				row := planRowFor(t, plan, s.label)
				if strings.Contains(row, "skipped") {
					continue
				}
				task, vars := captureRunVars(t, func(r *taskrunner.TaskRunner) error {
					return s.run(r, root, f.skipValidation, f.genSBOM)
				})
				if task != s.task {
					t.Fatalf("%s: run invoked task %q, want %q", s.label, task, s.task)
				}
				want := "→ " + ejectresolver.Invocation(task, vars) + "  (from taskfile.yml)"
				if !strings.HasSuffix(row, want) {
					t.Errorf("%s: plan row %q does not end with the run's invocation %q", s.label, row, want)
				}
			}
		})
	}
}

// TestBuildPlanRendersFlagVars pins the positive control for the agreement test
// above: with both flags set, the plan rows really do carry VAR= arguments, so
// the agreement is not the trivial agreement of two bare `task <name>` lines.
func TestBuildPlanRendersFlagVars(t *testing.T) {
	root := planRepo(t, "helm-charts", "projects", "images")
	if err := os.WriteFile(filepath.Join(root, "taskfile.yml"), []byte(overridingTaskfile), 0o644); err != nil {
		t.Fatalf("write taskfile: %v", err)
	}
	plan := renderPlanFor(t, root, true, true)

	tests := []struct {
		label string
		want  string
	}{
		{"Build projects", "task build-projects SKIP_VALIDATION_ARG=--skip-validation"},
		{"Build images", "task build-images GENERATE_SBOM_ARG=--generate-sbom SKIP_VALIDATION_ARG=--skip-validation"},
		{"Stage artifacts", "task stage-artifacts  (from taskfile.yml)"},
	}
	for _, tt := range tests {
		t.Run(tt.label, func(t *testing.T) {
			if row := planRowFor(t, plan, tt.label); !strings.Contains(row, tt.want) {
				t.Errorf("plan row %q does not contain %q", row, tt.want)
			}
		})
	}
}

// captureRunVars runs fn with a task runner that records, instead of executing,
// the single task invocation fn makes.
func captureRunVars(t *testing.T, fn func(*taskrunner.TaskRunner) error) (string, map[string]string) {
	t.Helper()
	var calls int
	var gotTask string
	var gotVars map[string]string
	r := taskrunner.NewTestTaskRunnerFromRunWithVars(func(_, task string, vars map[string]string) error {
		calls++
		gotTask, gotVars = task, vars
		return nil
	})
	if err := fn(r); err != nil {
		t.Fatalf("run: %v", err)
	}
	if calls != 1 {
		t.Fatalf("run made %d task invocations, want 1", calls)
	}
	return gotTask, gotVars
}
