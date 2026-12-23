package ejectresolver

import "testing"

// The tests in resolver_test.go and taskfile_test.go cover Resolve against an
// injected presence stub and defaultExists against the on-disk taskfile
// separately. These consolidate the two seams: they drive the full production
// path New → defaultExists → Resolve, so the flatten-include wiring that makes a
// task count as "ejected" is asserted together with the invocation the resolver
// renders — the cross-cut that --plan and the pipeline depend on.

const (
	// rootFlattenInclude flattens a managed sibling in (the shape `gol eject`
	// materializes) and also defines one root-level task.
	rootFlattenInclude = "version: \"3\"\n" +
		"includes:\n" +
		"  golem-build:\n" +
		"    taskfile: golem-build-tasks.yaml\n" +
		"    flatten: true\n" +
		"tasks:\n" +
		"  build-projects:\n" +
		"    cmds:\n" +
		"      - echo root\n"
	// rootNamespacedInclude pulls a sibling in under a namespace (flatten off),
	// so its tasks are reachable only as "<key>:<task>".
	rootNamespacedInclude = "version: \"3\"\n" +
		"includes:\n" +
		"  extra: extra-tasks.yaml\n" +
		"tasks: {}\n"
	flattenSibling = "version: \"3\"\ntasks:\n  build-charts:\n    cmds:\n      - echo sibling\n"
	namespacedFile = "version: \"3\"\ntasks:\n  lint:\n    cmds:\n      - echo lint\n"
)

// TestResolve_RealProbeIncludeWiring drives Resolve through the production
// hermetic probe (New): a step is ejected only when a task with its
// ownership-set name is reachable in the root taskfile or a flattened include,
// and it then carries the exact `task <name> …` invocation.
func TestResolve_RealProbeIncludeWiring(t *testing.T) {
	tests := []struct {
		name         string
		files        map[string]string
		step         Step
		wantDecision Decision
		wantInvoke   string
	}{
		{
			name:         "root task is ejected and renders sorted vars",
			files:        map[string]string{"taskfile.yml": rootFlattenInclude, "golem-build-tasks.yaml": flattenSibling},
			step:         Step{Name: "Build projects", Task: "build-projects", Vars: map[string]string{"VERBOSE_ARG": "-v", "SKIP_VALIDATION_ARG": "--skip-validation"}},
			wantDecision: RunTask,
			wantInvoke:   "task build-projects SKIP_VALIDATION_ARG=--skip-validation VERBOSE_ARG=-v",
		},
		{
			name:         "flattened include task is ejected un-namespaced",
			files:        map[string]string{"taskfile.yml": rootFlattenInclude, "golem-build-tasks.yaml": flattenSibling},
			step:         Step{Name: "Build charts", Task: "build-charts"},
			wantDecision: RunTask,
			wantInvoke:   "task build-charts",
		},
		{
			name:         "task absent from root and include resolves to default",
			files:        map[string]string{"taskfile.yml": rootFlattenInclude, "golem-build-tasks.yaml": flattenSibling},
			step:         Step{Name: "Build images", Task: "build-images"},
			wantDecision: RunDefault,
		},
		{
			name:         "namespaced include is not ejected under its bare name",
			files:        map[string]string{"taskfile.yml": rootNamespacedInclude, "extra-tasks.yaml": namespacedFile},
			step:         Step{Name: "Lint", Task: "lint"},
			wantDecision: RunDefault,
		},
		{
			name:         "namespaced include is ejected under its namespaced name",
			files:        map[string]string{"taskfile.yml": rootNamespacedInclude, "extra-tasks.yaml": namespacedFile},
			step:         Step{Name: "Lint", Task: "extra:lint"},
			wantDecision: RunTask,
			wantInvoke:   "task extra:lint",
		},
		{
			name:         "absent taskfile fails closed to default",
			files:        nil,
			step:         Step{Name: "Build projects", Task: "build-projects"},
			wantDecision: RunDefault,
		},
		{
			name:         "skip short-circuits even when the task is present",
			files:        map[string]string{"taskfile.yml": rootFlattenInclude, "golem-build-tasks.yaml": flattenSibling},
			step:         Step{Name: "Build charts", Task: "build-charts", Skip: "no helm-charts/ directory"},
			wantDecision: RunDefault,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			for name, content := range tt.files {
				writeFile(t, dir, name, content)
			}

			got := New(dir).Resolve(tt.step)

			if got.Decision != tt.wantDecision {
				t.Fatalf("Decision = %v, want %v", got.Decision, tt.wantDecision)
			}
			if got.Invocation != tt.wantInvoke {
				t.Errorf("Invocation = %q, want %q", got.Invocation, tt.wantInvoke)
			}
			if wantSkipped := tt.step.Skip != ""; got.Skipped != wantSkipped {
				t.Errorf("Skipped = %v, want %v", got.Skipped, wantSkipped)
			}
		})
	}
}

// TestResolveAll_RealProbeMixedPipeline resolves a whole pipeline through the
// production probe in one pass: root and flattened-include overrides become
// tasks, everything else falls back to its built-in, and a skipped step never
// resolves to a task even though its override exists on disk. Order is
// preserved.
func TestResolveAll_RealProbeMixedPipeline(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "taskfile.yml", rootFlattenInclude)       // defines build-projects, flattens sibling
	writeFile(t, dir, "golem-build-tasks.yaml", flattenSibling) // defines build-charts

	steps := []Step{
		{Name: "Build projects", Task: "build-projects"},
		{Name: "Generate SBOM", Task: "generate-sbom"},
		{Name: "Build charts", Task: "build-charts"},
		{Name: "Build images", Task: "build-images", Skip: "no images/ directory"},
	}

	got := New(dir).ResolveAll(steps)
	if len(got) != len(steps) {
		t.Fatalf("ResolveAll returned %d resolutions, want %d", len(got), len(steps))
	}

	want := []struct {
		decision Decision
		skipped  bool
		invoke   string
	}{
		{RunTask, false, "task build-projects"},
		{RunDefault, false, ""},
		{RunTask, false, "task build-charts"},
		{RunDefault, true, ""},
	}
	for i, w := range want {
		if got[i].Decision != w.decision || got[i].Skipped != w.skipped || got[i].Invocation != w.invoke {
			t.Errorf("step %d (%s): got {%v skipped=%v invoke=%q}, want {%v skipped=%v invoke=%q}",
				i, steps[i].Task, got[i].Decision, got[i].Skipped, got[i].Invocation, w.decision, w.skipped, w.invoke)
		}
	}
}
