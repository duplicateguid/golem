package generators

import (
	"strings"
	"testing"
)

// TestTaskUnionConflict pins the structural rule for reconciling a managed
// taskfile task additively: the union may only restore keys the task lost, and
// never alter one the user defined.
func TestTaskUnionConflict(t *testing.T) {
	const reference = "    # banner\n    desc: \"Build api\"\n    cmds:\n      - task: clean-project\n      - cmd: gol build go api\n"
	const depsReference = "    desc: Build all projects\n    deps:\n      - build-api\n"

	cases := []struct {
		name      string
		reference string
		actual    string
		wantErr   string
	}{
		{
			name:      "lost cmds are restored",
			reference: reference,
			actual:    "    # banner\n    desc: \"Build api\"\n",
		},
		{
			name:      "lost desc is restored beside intact cmds",
			reference: reference,
			actual:    "    cmds:\n      - task: clean-project\n      - cmd: gol build go api\n",
		},
		{
			name:      "user key survives while a lost key is restored",
			reference: reference,
			actual:    "    silent: true\n    cmds:\n      - task: clean-project\n      - cmd: gol build go api\n",
		},
		{
			name:      "empty body is restored",
			reference: reference,
			actual:    "",
		},
		{
			name:      "cmds that lost their final step are restored",
			reference: reference,
			actual:    "    # banner\n    desc: \"Build api\"\n    cmds:\n      - task: clean-project\n",
		},
		{
			name:      "deps that lost an entry are restored",
			reference: "    desc: Build all projects\n    deps:\n      - build-api\n      - build-web\n",
			actual:    "    desc: Build all projects\n    deps:\n      - build-api\n",
		},
		{
			name:      "deps that lost a non-final entry are restored",
			reference: "    desc: Build all projects\n    deps:\n      - build-api\n      - build-web\n",
			actual:    "    desc: Build all projects\n    deps:\n      - build-web\n",
		},
		{
			name:      "deps with an extra user entry are still rejected",
			reference: "    desc: Build all projects\n    deps:\n      - build-api\n      - build-web\n",
			actual:    "    desc: Build all projects\n    deps:\n      - build-web\n      - build-docs\n",
			wantErr:   `existing "deps" definition`,
		},
		{
			name:      "changed step would be appended to the user's cmds",
			reference: reference,
			actual:    "    desc: \"Build api\"\n    cmds:\n      - task: clean-project\n      - cmd: gol build go api --build-package ./cmd\n",
			wantErr:   `existing "cmds" definition`,
		},
		{
			name:      "restored deps beside the user's own cmds",
			reference: depsReference,
			actual:    "    desc: Build all projects\n    cmds:\n      - task: build-all-projects\n",
			wantErr:   `restoring the template's "deps" would run both`,
		},
		{
			name:      "appended lines fold into the wrong key beside a user deps list",
			reference: depsReference,
			actual:    "    deps:\n      - build-web\n",
			wantErr:   `define "desc" differently`,
		},
		{
			name:      "lost desc is restored beside intact deps",
			reference: depsReference,
			actual:    "    deps:\n      - build-api\n",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := taskUnionConflict(sectionUnion{
				reference: tc.reference,
				actual:    tc.actual,
				union:     unionBody(tc.reference, tc.actual),
			})
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("unexpected conflict: %v", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("want conflict containing %q, got nil", tc.wantErr)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("conflict = %q, want it to contain %q", err, tc.wantErr)
			}
		})
	}
}

// TestTaskUnionConflictRejectsUndecodableBodies covers bodies that are not a
// YAML mapping at all, which the rule cannot reason about and must not accept.
func TestTaskUnionConflictRejectsUndecodableBodies(t *testing.T) {
	const good = "    desc: ok\n"
	const bad = "    - not\n    - a mapping\n"
	cases := []struct {
		name    string
		in      sectionUnion
		wantErr string
	}{
		{"reference", sectionUnion{reference: bad, actual: good, union: good}, "template task body"},
		{"actual", sectionUnion{reference: good, actual: bad, union: good}, "on-disk task body"},
		{"union", sectionUnion{reference: good, actual: good, union: bad}, "reconciled task body"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := taskUnionConflict(tc.in)
			if err == nil {
				t.Fatal("want an error for an undecodable body, got nil")
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("error = %q, want it to contain %q", err, tc.wantErr)
			}
		})
	}
}
