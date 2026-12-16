package eject

import (
	"strings"
	"testing"
)

func TestRenderResult(t *testing.T) {
	tests := []struct {
		name        string
		res         *Result
		wantContain []string
		wantAbsent  []string
	}{
		{
			name: "seeded eject wires include and prints hint",
			res: &Result{
				Command:      "validate",
				SiblingFile:  "golem-validate-tasks.yaml",
				IncludeAdded: true,
				Tasks: []TaskResult{
					{TaskName: "validate-charts", State: StateAbsent, Action: ActionSeeded},
					{TaskName: "validate-security", State: StateAbsent, Action: ActionSeeded},
				},
			},
			wantContain: []string{
				"Ejected validate → golem-validate-tasks.yaml",
				"validate-charts    seeded",
				"validate-security  seeded",
				"wired into the root taskfile",
				"Edit golem-validate-tasks.yaml to customize, then run `gol validate`.",
			},
		},
		{
			name: "dry-run uses would-eject verb and omits hint",
			res: &Result{
				Command:      "validate",
				SiblingFile:  "golem-validate-tasks.yaml",
				IncludeAdded: true,
				DryRun:       true,
				Tasks: []TaskResult{
					{TaskName: "validate-security", State: StateAbsent, Action: ActionSeeded},
				},
			},
			wantContain: []string{
				"[dry-run] would eject validate → golem-validate-tasks.yaml",
				"validate-security  seeded",
			},
			wantAbsent: []string{"Edit golem-validate-tasks.yaml to customize"},
		},
		{
			name: "migrated task reports moved",
			res: &Result{
				Command:     "validate",
				SiblingFile: "golem-validate-tasks.yaml",
				Tasks: []TaskResult{
					{TaskName: "validate-charts", State: StateRootOnly, Action: ActionMigrated},
				},
			},
			wantContain: []string{"validate-charts  moved"},
		},
		{
			name: "nothing in scope",
			res: &Result{
				Command:     "validate",
				SiblingFile: "golem-validate-tasks.yaml",
			},
			wantContain: []string{"Ejected validate: nothing to eject"},
			wantAbsent:  []string{"→"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := RenderResult(tt.res)
			for _, want := range tt.wantContain {
				if !strings.Contains(got, want) {
					t.Errorf("RenderResult missing %q in:\n%s", want, got)
				}
			}
			for _, absent := range tt.wantAbsent {
				if strings.Contains(got, absent) {
					t.Errorf("RenderResult unexpectedly contains %q in:\n%s", absent, got)
				}
			}
		})
	}
}
