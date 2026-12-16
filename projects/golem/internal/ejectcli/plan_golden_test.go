package ejectcli

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/eject"
)

// TestRenderPlan_GoldenOutput locks the exact `--plan` rendering: the header,
// the per-step numbering and column alignment, the built-in vs task label, and
// the exact `task <name>` invocation for an override. The fragment-based
// TestHandle_Plan/TestValidatePlan tests assert individual labels; this asserts
// the whole block so a formatting regression (alignment, arrow, label width) is
// caught. RenderPlan resolves through the injected presence probe, so nothing is
// executed and no files are written.
func TestRenderPlan_GoldenOutput(t *testing.T) {
	dir := t.TempDir()
	cmd, err := eject.CommandFor("validate", dir)
	if err != nil {
		t.Fatalf("CommandFor(validate): %v", err)
	}

	tests := []struct {
		name    string
		present []string
		scope   []string
		title   string
		want    string
	}{
		{
			name:  "no overrides labels every step built-in",
			title: "gol validate",
			want: "Plan for: gol validate\n" +
				"  1. Validate charts  built-in   → gol validate charts\n" +
				"  2. Security scans   built-in   → gol validate security\n",
		},
		{
			name:    "override labels the step task with its exact invocation",
			present: []string{"validate-charts"},
			title:   "gol validate",
			want: "Plan for: gol validate\n" +
				"  1. Validate charts  task       → task validate-charts\n" +
				"  2. Security scans   built-in   → gol validate security\n",
		},
		{
			name:  "scoped preview renders only the in-scope step",
			scope: []string{"validate-security"},
			title: "gol validate (validate-security)",
			want: "Plan for: gol validate (validate-security)\n" +
				"  1. Security scans  built-in   → gol validate security\n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			withResolverTasks(t, tt.present...)
			var buf bytes.Buffer
			RenderPlan(&buf, dir, tt.title, cmd, tt.scope)
			if got := buf.String(); got != tt.want {
				t.Errorf("plan output mismatch:\n got:\n%s\nwant:\n%s", got, tt.want)
			}
		})
	}
}

// TestRenderPlan_NoteColumn locks the trailing-note rendering: notes are a
// caller-supplied annotation (eject.Step.Note), aligned into a common column so
// they read as a column rather than as ragged suffixes.
//
// The un-annotated case is the important one. Notes were added for the deploy
// surface's profile stage labelling, and every other command renders plans with
// no notes at all — so a plan without notes must be byte-for-byte what it was
// before the field existed, with no trailing whitespace introduced on any row.
func TestRenderPlan_NoteColumn(t *testing.T) {
	dir := t.TempDir()
	cmd, err := eject.CommandFor("validate", dir)
	if err != nil {
		t.Fatalf("CommandFor(validate): %v", err)
	}

	tests := []struct {
		name  string
		notes map[string]string
		want  string
	}{
		{
			name: "no notes leaves every row exactly as it was",
			want: "Plan for: gol validate\n" +
				"  1. Validate charts  built-in   → gol validate charts\n" +
				"  2. Security scans   built-in   → gol validate security\n",
		},
		{
			name:  "notes align to a common column past the widest annotated body",
			notes: map[string]string{"validate-charts": "(note: a)", "validate-security": "(note: b)"},
			want: "Plan for: gol validate\n" +
				"  1. Validate charts  built-in   → gol validate charts    (note: a)\n" +
				"  2. Security scans   built-in   → gol validate security  (note: b)\n",
		},
		{
			name:  "an un-annotated row among annotated ones gains no trailing padding",
			notes: map[string]string{"validate-security": "(note: b)"},
			want: "Plan for: gol validate\n" +
				"  1. Validate charts  built-in   → gol validate charts\n" +
				"  2. Security scans   built-in   → gol validate security  (note: b)\n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			withResolverTasks(t)
			annotated := cmd
			annotated.Steps = append([]eject.Step(nil), cmd.Steps...)
			for i := range annotated.Steps {
				annotated.Steps[i].Note = tt.notes[annotated.Steps[i].TaskName]
			}

			var buf bytes.Buffer
			RenderPlan(&buf, dir, "gol validate", annotated, nil)
			if got := buf.String(); got != tt.want {
				t.Errorf("plan output mismatch:\n got:\n%s\nwant:\n%s", got, tt.want)
			}
		})
	}
}

// TestRenderPlan_VarsAndSource locks these fields of a task row: the
// caller-annotated vars (eject.Step.Vars) are rendered sorted and shell-quoted,
// and the taskfile that defines the override follows the invocation. It uses
// the real resolver against a real taskfile, since sources come from disk.
func TestRenderPlan_VarsAndSource(t *testing.T) {
	const include = "includes:\n  golem-tasks:\n    taskfile: golem-tasks.yaml\n    flatten: true\n"
	const sibling = "version: \"3\"\ntasks:\n  validate-charts:\n    cmds: [echo sibling]\n"
	tests := []struct {
		name     string
		rootBody string
		vars     map[string]string
		want     string
	}{
		{
			name:     "sibling override with vars",
			rootBody: include,
			vars:     map[string]string{"SKIP_VALIDATION_ARG": "--skip-validation", "REGISTRY_ARG": "--registry r.io"},
			want: "Plan for: gol validate\n" +
				"  1. Validate charts  task       → task validate-charts REGISTRY_ARG='--registry r.io' " +
				"SKIP_VALIDATION_ARG=--skip-validation  (from golem-tasks.yaml)\n",
		},
		{
			name:     "root override without vars",
			rootBody: "tasks:\n  validate-charts:\n    cmds: [echo root]\n",
			want: "Plan for: gol validate\n" +
				"  1. Validate charts  task       → task validate-charts  (from taskfile.yml)\n",
		},
		{
			name:     "root-vs-sibling collision names both files",
			rootBody: include + "tasks:\n  validate-charts:\n    cmds: [echo root]\n",
			want: "Plan for: gol validate\n" +
				"  1. Validate charts  task       → task validate-charts  " +
				"(from taskfile.yml, golem-tasks.yaml — conflicting definitions)\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			writePlanFile(t, dir, "taskfile.yml", "version: \"3\"\n"+tt.rootBody)
			writePlanFile(t, dir, "golem-tasks.yaml", sibling)
			cmd, err := eject.CommandFor("validate", dir)
			if err != nil {
				t.Fatalf("CommandFor(validate): %v", err)
			}
			for i := range cmd.Steps {
				cmd.Steps[i].Vars = tt.vars
			}
			var buf bytes.Buffer
			RenderPlan(&buf, dir, "gol validate", cmd, []string{"validate-charts"})
			if got := buf.String(); got != tt.want {
				t.Errorf("plan output mismatch:\n got:\n%s\nwant:\n%s", got, tt.want)
			}
		})
	}
}

func writePlanFile(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
}
