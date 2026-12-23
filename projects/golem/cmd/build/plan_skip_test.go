package build

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/eject"
	"github.com/duplicateguid/golem/projects/golem/internal/ejectcli"
)

// This file covers a defect where `gol build --plan` previewed every pipeline step as
// if it would run, in repositories where the build that followed skipped several
// of them and said so.

// planRepo scaffolds a repository containing exactly the given top-level
// directories, each with one subdirectory so taskrunner.HasSubdirs sees it.
func planRepo(t *testing.T, dirs ...string) string {
	t.Helper()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "version.yaml"), []byte("major: 1\nminor: 0\npatch: 0\n"), 0o644); err != nil {
		t.Fatalf("write version.yaml: %v", err)
	}
	for _, d := range dirs {
		if err := os.MkdirAll(filepath.Join(root, d, "member"), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", d, err)
		}
	}
	return root
}

// stubGetwd points getwdFn at dir for the duration of the test, so the command
// code under test resolves the fixture rather than the test process's cwd.
func stubGetwd(t *testing.T, dir string) {
	t.Helper()
	orig := getwdFn
	t.Cleanup(func() { getwdFn = orig })
	getwdFn = func() (string, error) { return dir, nil }
}

// renderPlanFor renders the whole-pipeline plan for a repository under the given
// flag state, the way `gol build --plan` does.
func renderPlanFor(t *testing.T, root string, skipValidation, genSBOM bool) string {
	t.Helper()
	cmd, err := eject.CommandFor("build", root)
	if err != nil {
		t.Fatalf("resolving build command: %v", err)
	}
	applicabilityFor(root, skipValidation, genSBOM).annotate(&cmd)
	var buf bytes.Buffer
	ejectcli.RenderPlan(&buf, root, "gol build", cmd, nil)
	return buf.String()
}

// planRowFor returns the rendered plan row whose label starts with name.
func planRowFor(t *testing.T, plan, name string) string {
	t.Helper()
	for _, line := range strings.Split(plan, "\n") {
		trimmed := strings.TrimSpace(line)
		if idx := strings.Index(trimmed, ". "); idx > 0 {
			trimmed = trimmed[idx+2:]
		}
		if strings.HasPrefix(trimmed, name+" ") || trimmed == name {
			return trimmed
		}
	}
	t.Fatalf("no plan row named %q in:\n%s", name, plan)
	return ""
}

// TestBuildPlanMarksUnrunnableSteps is the direct case: in a repository
// that makes a step impossible, the plan must say so, and say why.
func TestBuildPlanMarksUnrunnableSteps(t *testing.T) {
	tests := []struct {
		name           string
		dirs           []string
		skipValidation bool
		genSBOM        bool
		// wantSkipped maps a plan row label to the exact reason it must carry.
		wantSkipped map[string]string
		// wantRunnable lists rows that must NOT be marked skipped — the
		// positive control that stops the fix from labelling everything.
		wantRunnable []string
	}{
		{
			name: "empty repo skips every gated step",
			dirs: nil,
			wantSkipped: map[string]string{
				"Validate charts": emptyDirReason("helm-charts"),
				"Build projects":  emptyDirReason("projects"),
				"Generate SBOM":   skipNoSBOMFlag,
				"Build charts":    emptyDirReason("helm-charts"),
				"Stage artifacts": emptyDirReason("images"),
				"Build images":    emptyDirReason("images"),
			},
		},
		{
			name: "charts only: the issue's first reproduction",
			dirs: []string{"helm-charts"},
			wantSkipped: map[string]string{
				"Build projects":  emptyDirReason("projects"),
				"Generate SBOM":   skipNoSBOMFlag,
				"Stage artifacts": emptyDirReason("images"),
				"Build images":    emptyDirReason("images"),
			},
			wantRunnable: []string{"Validate charts", "Build charts"},
		},
		{
			name: "projects only: the issue's second reproduction",
			dirs: []string{"projects"},
			wantSkipped: map[string]string{
				"Validate charts": emptyDirReason("helm-charts"),
				"Build charts":    emptyDirReason("helm-charts"),
				"Stage artifacts": emptyDirReason("images"),
				"Build images":    emptyDirReason("images"),
				"Generate SBOM":   skipNoSBOMFlag,
			},
			wantRunnable: []string{"Build projects"},
		},
		{
			name: "containers only",
			dirs: []string{"images"},
			wantSkipped: map[string]string{
				"Validate charts": emptyDirReason("helm-charts"),
				"Build projects":  emptyDirReason("projects"),
				"Build charts":    emptyDirReason("helm-charts"),
				"Generate SBOM":   skipNoSBOMFlag,
			},
			wantRunnable: []string{"Stage artifacts", "Build images"},
		},
		{
			name:           "--skip-validation retires the validation step only",
			dirs:           []string{"helm-charts"},
			skipValidation: true,
			wantSkipped: map[string]string{
				"Validate charts": skipValidationSet,
			},
			wantRunnable: []string{"Build charts"},
		},
		{
			name:        "--generate-sbom makes the SBOM step runnable",
			dirs:        []string{"helm-charts"},
			genSBOM:     true,
			wantSkipped: map[string]string{"Build projects": emptyDirReason("projects")},
			wantRunnable: []string{
				"Validate charts", "Build charts", "Generate SBOM",
			},
		},
		{
			// The positive control. Every gate open: nothing may be skipped.
			// Without this, "mark everything skipped" would pass the suite.
			name:        "fully populated repo skips nothing",
			dirs:        []string{"helm-charts", "projects", "images"},
			genSBOM:     true,
			wantSkipped: map[string]string{},
			wantRunnable: []string{
				"Validate charts", "Build projects", "Generate SBOM",
				"Build charts", "Stage artifacts", "Build images",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root := planRepo(t, tt.dirs...)
			plan := renderPlanFor(t, root, tt.skipValidation, tt.genSBOM)

			for label, reason := range tt.wantSkipped {
				row := planRowFor(t, plan, label)
				want := "skipped    (" + reason + ")"
				if !strings.Contains(row, want) {
					t.Errorf("row %q = %q, want it to contain %q", label, row, want)
				}
			}
			for _, label := range tt.wantRunnable {
				if row := planRowFor(t, plan, label); strings.Contains(row, "skipped") {
					t.Errorf("row %q = %q, want it not to be skipped", label, row)
				}
			}
		})
	}
}

// TestBuildPlanAgreesWithPipeline states the underlying property directly:
// for every gated step, the plan's verdict and the pipeline's own run condition
// must be the same verdict, in every repository shape.
//
// The issue's sharpest sentence is that the plan and the execution "disagree by
// construction" — the run computed the truth after the preview had been printed.
// Asserting the agreement rather than the six individual reasons is what stops
// the two drifting apart again when a step is added.
func TestBuildPlanAgreesWithPipeline(t *testing.T) {
	// pipelineStepTasks maps the pipeline's step names onto the ownership-set
	// task names the plan renders, in pipeline order.
	pipelineStepTasks := map[string]string{
		"Validate Helm charts":   taskValidateCharts,
		"Build projects":         taskBuildProjects,
		"Generate SBOM":          generateSBOMName,
		"Build Helm charts":      taskBuildCharts,
		"Build container images": taskBuildImages,
	}

	shapes := []struct {
		name           string
		dirs           []string
		skipValidation bool
		genSBOM        bool
	}{
		// A repository with none of the three is refused outright by
		// checkRepoReady, so the pipeline has no verdict to compare against;
		// its plan is covered by TestBuildPlanMarksUnrunnableSteps instead.
		{name: "charts only", dirs: []string{"helm-charts"}},
		{name: "projects only", dirs: []string{"projects"}},
		{name: "containers only", dirs: []string{"images"}},
		{name: "charts and projects", dirs: []string{"helm-charts", "projects"}},
		{name: "everything", dirs: []string{"helm-charts", "projects", "images"}, genSBOM: true},
		{name: "everything with validation skipped", dirs: []string{"helm-charts", "projects", "images"}, skipValidation: true, genSBOM: true},
	}

	for _, sh := range shapes {
		t.Run(sh.name, func(t *testing.T) {
			initTestDeps(t)
			root := planRepo(t, sh.dirs...)
			stubGetwd(t, root)

			p := mustBuildPipeline(t, sh.skipValidation, sh.genSBOM)
			app := applicabilityFor(root, sh.skipValidation, sh.genSBOM)

			for _, step := range p.Steps {
				task, ok := pipelineStepTasks[step.Name]
				if !ok {
					t.Fatalf("pipeline step %q has no plan task mapping; the plan cannot describe it", step.Name)
				}
				willRun := step.Condition == nil || step.Condition()
				previewedAsRunnable := app.skipReasonFor(task) == ""
				if willRun != previewedAsRunnable {
					t.Errorf("step %q: pipeline runs it = %v, plan previews it as runnable = %v",
						step.Name, willRun, previewedAsRunnable)
				}
			}
		})
	}
}
