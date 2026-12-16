package ejectresolver

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// These tests pin the structural boundaries of the include walk that backs
// unit-level ownership: which root taskfile is chosen, what a malformed or
// absent graph yields, and that the walk terminates on a graph that refers back
// to itself. The schema-interpretation boundaries (flatten spelling, taskfile vs
// dir) are pinned separately in included_task_names_test.go.
//
// The walk is documented to FAIL CLOSED: anything it cannot read yields "not
// owned", which downstream reads as "golem still manages this". That is the safe
// direction — it can cause a redundant re-render, never a silently skipped one —
// so every malformed case below asserts an empty set rather than an error.

// btWriteFile writes content to dir/name, creating parent directories so a test
// can lay out a nested include graph in one call.
func btWriteFile(t *testing.T, dir, name, content string) {
	t.Helper()
	full := filepath.Join(dir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatalf("mkdir for %s: %v", name, err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
}

// btSibling defines a single task, used as the include target throughout.
const btSibling = "version: \"3\"\ntasks:\n  build-api:\n    cmds:\n      - echo sibling\n"

// TestIncludedTaskNames_MalformedGraphsFailClosed pins the fail-closed contract.
// None of these inputs may panic, and each must yield an empty set rather than a
// partially-populated one, since a half-resolved ownership set would let the
// generator re-seed some units and not others.
func TestIncludedTaskNames_MalformedGraphsFailClosed(t *testing.T) {
	tests := []struct {
		name  string
		files map[string]string
	}{
		{
			name:  "no taskfile at all",
			files: nil,
		},
		{
			name:  "root taskfile is not valid YAML",
			files: map[string]string{"taskfile.yml": "version: \"3\"\n\tincludes: [\n"},
		},
		{
			name:  "root document is a sequence, not a mapping",
			files: map[string]string{"taskfile.yml": "- one\n- two\n"},
		},
		{
			name:  "root document is empty",
			files: map[string]string{"taskfile.yml": ""},
		},
		{
			name:  "no includes key",
			files: map[string]string{"taskfile.yml": "version: \"3\"\ntasks:\n  lint:\n    cmds: [echo lint]\n"},
		},
		{
			name:  "includes is a sequence, not a mapping",
			files: map[string]string{"taskfile.yml": "version: \"3\"\nincludes:\n  - a.yaml\n"},
		},
		{
			name:  "include target does not exist",
			files: map[string]string{"taskfile.yml": "version: \"3\"\nincludes:\n  gone: missing.yaml\n"},
		},
		{
			name: "include target is malformed",
			files: map[string]string{
				"taskfile.yml": "version: \"3\"\nincludes:\n  bad: bad.yaml\n",
				"bad.yaml":     "\tnot: [valid\n",
			},
		},
		{
			name: "include entry is a sequence",
			files: map[string]string{
				"taskfile.yml": "version: \"3\"\nincludes:\n  weird:\n    - a.yaml\n",
			},
		},
		{
			name: "include entry names neither taskfile nor dir",
			files: map[string]string{
				"taskfile.yml": "version: \"3\"\nincludes:\n  weird:\n    optional: true\n",
			},
		},
		{
			name: "included file has no tasks block",
			files: map[string]string{
				"taskfile.yml": "version: \"3\"\nincludes:\n  sib: sib.yaml\n",
				"sib.yaml":     "version: \"3\"\n",
			},
		},
		{
			name: "included tasks block is a sequence",
			files: map[string]string{
				"taskfile.yml": "version: \"3\"\nincludes:\n  sib: sib.yaml\n",
				"sib.yaml":     "version: \"3\"\ntasks:\n  - build\n",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			for name, content := range tt.files {
				btWriteFile(t, dir, name, content)
			}

			got := IncludedTaskNames(dir)

			if got == nil {
				t.Fatal("IncludedTaskNames() = nil, want a non-nil empty set")
			}
			if len(got) != 0 {
				t.Errorf("IncludedTaskNames() = %v, want an empty set", got)
			}
		})
	}
}

// TestIncludedTaskNames_RootTaskfileCandidatePreference pins which file is read
// as the root. go-task recognises four spellings; the walk must accept each, and
// must prefer them in the documented order when more than one is present, or it
// would resolve ownership from a file the real `task` run ignores.
func TestIncludedTaskNames_RootTaskfileCandidatePreference(t *testing.T) {
	const includesSib = "version: \"3\"\nincludes:\n  sib:\n    taskfile: sib.yaml\n    flatten: true\n"
	const emptyRoot = "version: \"3\"\ntasks: {}\n"

	tests := []struct {
		name    string
		present map[string]string
		wantHit bool
	}{
		{
			name:    "taskfile.yml is read",
			present: map[string]string{"taskfile.yml": includesSib},
			wantHit: true,
		},
		{
			name:    "Taskfile.yml is read",
			present: map[string]string{"Taskfile.yml": includesSib},
			wantHit: true,
		},
		{
			name:    "taskfile.yaml is read",
			present: map[string]string{"taskfile.yaml": includesSib},
			wantHit: true,
		},
		{
			name:    "Taskfile.yaml is read",
			present: map[string]string{"Taskfile.yaml": includesSib},
			wantHit: true,
		},
		{
			name: "taskfile.yml wins over Taskfile.yaml",
			present: map[string]string{
				"taskfile.yml":  emptyRoot,
				"Taskfile.yaml": includesSib,
			},
			wantHit: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			for name, content := range tt.present {
				btWriteFile(t, dir, name, content)
			}
			btWriteFile(t, dir, "sib.yaml", btSibling)

			got := IncludedTaskNames(dir)

			if got["build-api"] != tt.wantHit {
				t.Errorf("IncludedTaskNames()[\"build-api\"] = %v, want %v (got %v)",
					got["build-api"], tt.wantHit, got)
			}
		})
	}
}

// TestIncludedTaskNames_OnlyDirectIncludesAreWalked pins the depth contract, and
// with it the reason a cyclic graph is harmless. Only the root's own `includes:`
// are followed, so a sibling's includes are not, and a graph that points back at
// the root terminates instead of recursing.
func TestIncludedTaskNames_OnlyDirectIncludesAreWalked(t *testing.T) {
	tests := []struct {
		name      string
		files     map[string]string
		wantNames []string
		denyNames []string
	}{
		{
			name: "a transitive include is not followed",
			files: map[string]string{
				"taskfile.yml": "version: \"3\"\nincludes:\n  mid:\n    taskfile: mid.yaml\n    flatten: true\n",
				"mid.yaml":     "version: \"3\"\nincludes:\n  deep:\n    taskfile: deep.yaml\n    flatten: true\ntasks:\n  mid-task:\n    cmds: [echo mid]\n",
				"deep.yaml":    "version: \"3\"\ntasks:\n  deep-task:\n    cmds: [echo deep]\n",
			},
			wantNames: []string{"mid-task"},
			denyNames: []string{"deep-task"},
		},
		{
			name: "a sibling that includes the root terminates",
			files: map[string]string{
				"taskfile.yml": "version: \"3\"\nincludes:\n  sib:\n    taskfile: sib.yaml\n    flatten: true\ntasks:\n  root-task:\n    cmds: [echo root]\n",
				"sib.yaml":     "version: \"3\"\nincludes:\n  back:\n    taskfile: taskfile.yml\n    flatten: true\ntasks:\n  sib-task:\n    cmds: [echo sib]\n",
			},
			wantNames: []string{"sib-task"},
			denyNames: []string{"root-task"},
		},
		{
			// go-task rejects a self-referential include outright, so the exact
			// membership here is not a contract worth pinning -- asserting one
			// would bless an outcome a real `task` run never produces. The
			// property that matters is that the walk TERMINATES rather than
			// recursing, which reaching the assertions below demonstrates.
			name: "a root that includes itself terminates",
			files: map[string]string{
				"taskfile.yml": "version: \"3\"\nincludes:\n  self:\n    taskfile: taskfile.yml\n    flatten: true\ntasks:\n  root-task:\n    cmds: [echo root]\n",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			for name, content := range tt.files {
				btWriteFile(t, dir, name, content)
			}

			got := IncludedTaskNames(dir)

			for _, want := range tt.wantNames {
				if !got[want] {
					t.Errorf("IncludedTaskNames() missing %q; got %v", want, got)
				}
			}
			for _, deny := range tt.denyNames {
				if got[deny] {
					t.Errorf("IncludedTaskNames() unexpectedly contains %q; got %v", deny, got)
				}
			}
		})
	}
}

// TestIncludedTaskNames_IncludePathPointingAtDirectory pins directory resolution
// for an explicit `taskfile:` that names a directory rather than a file, which
// go-task resolves by looking for a recognised taskfile inside it.
func TestIncludedTaskNames_IncludePathPointingAtDirectory(t *testing.T) {
	tests := []struct {
		name     string
		sibPath  string
		wantName string
	}{
		{name: "directory containing taskfile.yml", sibPath: "sub/taskfile.yml", wantName: "sub:build-api"},
		{name: "directory containing Taskfile.yaml", sibPath: "sub/Taskfile.yaml", wantName: "sub:build-api"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			btWriteFile(t, dir, "taskfile.yml", "version: \"3\"\nincludes:\n  sub:\n    taskfile: ./sub\n")
			btWriteFile(t, dir, tt.sibPath, btSibling)

			got := IncludedTaskNames(dir)

			if !got[tt.wantName] {
				t.Errorf("IncludedTaskNames() missing %q; got %v", tt.wantName, got)
			}
		})
	}
}

// TestIncludedTaskNames_ExcludesRootOwnTasks pins the difference between
// IncludedTaskNames and collectTaskSources. Ownership evidence must count only
// tasks reached THROUGH an include: a task the root still defines itself has not
// been ejected, and treating it as owned would stop golem managing a task it
// still owns.
func TestIncludedTaskNames_ExcludesRootOwnTasks(t *testing.T) {
	dir := t.TempDir()
	btWriteFile(t, dir, "taskfile.yml",
		"version: \"3\"\n"+
			"includes:\n"+
			"  sib:\n"+
			"    taskfile: sib.yaml\n"+
			"    flatten: true\n"+
			"tasks:\n"+
			"  root-only:\n"+
			"    cmds: [echo root]\n")
	btWriteFile(t, dir, "sib.yaml", btSibling)

	got := IncludedTaskNames(dir)

	if got["root-only"] {
		t.Errorf("IncludedTaskNames() claimed root-defined task %q as included; got %v", "root-only", got)
	}
	if !got["build-api"] {
		t.Errorf("IncludedTaskNames() missing included task %q; got %v", "build-api", got)
	}

	// collectTaskSources is the union view and must still see both, which is
	// what makes the two functions answer genuinely different questions.
	all := collectTaskSources(dir)
	for _, name := range []string{"root-only", "build-api"} {
		if len(all[name]) == 0 {
			t.Errorf("collectTaskSources() missing %q; got %v", name, all)
		}
	}
}

// TestResolveReportsTaskSources pins the source file the `--plan` preview
// renders for an overriding task. A root-vs-include collision must list
// both files, so the preview can show the collision instead of hiding it.
func TestResolveReportsTaskSources(t *testing.T) {
	const include = "includes:\n  sib:\n    taskfile: sib.yaml\n    flatten: true\n"
	tests := []struct {
		name     string
		rootBody string
		task     string
		want     []string
	}{
		{
			name:     "task defined only in the root taskfile",
			rootBody: "tasks:\n  root-only:\n    cmds: [echo root]\n",
			task:     "root-only",
			want:     []string{"taskfile.yml"},
		},
		{
			name:     "task defined only in a flattened include",
			rootBody: include,
			task:     "build-api",
			want:     []string{"sib.yaml"},
		},
		{
			name:     "root-vs-include collision lists both",
			rootBody: include + "tasks:\n  build-api:\n    cmds: [echo root]\n",
			task:     "build-api",
			want:     []string{"taskfile.yml", "sib.yaml"},
		},
		{
			name:     "built-in step has no sources",
			rootBody: include,
			task:     "absent",
			want:     nil,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			btWriteFile(t, dir, "taskfile.yml", "version: \"3\"\n"+tt.rootBody)
			btWriteFile(t, dir, "sib.yaml", btSibling)

			got := New(dir).Resolve(Step{Task: tt.task}).Sources
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("Sources = %v, want %v", got, tt.want)
			}
		})
	}
}
