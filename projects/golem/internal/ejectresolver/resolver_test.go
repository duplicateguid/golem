package ejectresolver

import (
	"errors"
	"testing"
)

// fakeExists returns a TaskExists that reports the given task names as present,
// asserting it is always queried against wantDir.
func fakeExists(t *testing.T, wantDir string, present ...string) TaskExists {
	t.Helper()
	set := make(map[string]bool, len(present))
	for _, name := range present {
		set[name] = true
	}
	return func(dir, taskName string) bool {
		if dir != wantDir {
			t.Fatalf("TaskExists queried dir %q, want %q", dir, wantDir)
		}
		return set[taskName]
	}
}

func TestResolve(t *testing.T) {
	dir := t.TempDir()

	tests := []struct {
		name         string
		present      []string
		step         Step
		wantDecision Decision
		wantSkipped  bool
		wantInvoke   string
	}{
		{
			name:         "override present resolves to task",
			present:      []string{"build-projects"},
			step:         Step{Name: "Build projects", Task: "build-projects"},
			wantDecision: RunTask,
			wantInvoke:   "task build-projects",
		},
		{
			name:         "override absent resolves to default",
			present:      nil,
			step:         Step{Name: "Build projects", Task: "build-projects"},
			wantDecision: RunDefault,
		},
		{
			name:         "unrelated task present still resolves to default",
			present:      []string{"some-other-task"},
			step:         Step{Name: "Build charts", Task: "build-charts"},
			wantDecision: RunDefault,
		},
		{
			name:         "override present with vars renders sorted invocation",
			present:      []string{"build-images"},
			step:         Step{Task: "build-images", Vars: map[string]string{"VERBOSE_ARG": "-v", "GENERATE_SBOM_ARG": "--generate-sbom"}},
			wantDecision: RunTask,
			wantInvoke:   "task build-images GENERATE_SBOM_ARG=--generate-sbom VERBOSE_ARG=-v",
		},
		{
			name:         "skipped step short-circuits to default and not run",
			present:      []string{"validate-charts"},
			step:         Step{Task: "validate-charts", Skip: "no helm-charts/ directory"},
			wantDecision: RunDefault,
			wantSkipped:  true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := NewWithExists(dir, fakeExists(t, dir, tt.present...))
			got := r.Resolve(tt.step)

			if got.Decision != tt.wantDecision {
				t.Errorf("Decision = %v, want %v", got.Decision, tt.wantDecision)
			}
			if got.Skipped != tt.wantSkipped {
				t.Errorf("Skipped = %v, want %v", got.Skipped, tt.wantSkipped)
			}
			if got.Invocation != tt.wantInvoke {
				t.Errorf("Invocation = %q, want %q", got.Invocation, tt.wantInvoke)
			}
		})
	}
}

func TestResolveAll_MultipleSteps(t *testing.T) {
	dir := t.TempDir()
	// build-projects is ejected; the rest fall back to their built-ins. The
	// skipped step must never resolve to a task even though a task exists.
	r := NewWithExists(dir, fakeExists(t, dir, "build-projects", "build-charts"))

	steps := []Step{
		{Name: "Validate charts", Task: "validate-charts"},
		{Name: "Build projects", Task: "build-projects"},
		{Name: "Build charts", Task: "build-charts", Skip: "no helm-charts/ directory"},
	}

	got := r.ResolveAll(steps)
	if len(got) != len(steps) {
		t.Fatalf("ResolveAll returned %d resolutions, want %d", len(got), len(steps))
	}

	want := []struct {
		decision Decision
		skipped  bool
	}{
		{RunDefault, false},
		{RunTask, false},
		{RunDefault, true},
	}
	for i, w := range want {
		if got[i].Decision != w.decision || got[i].Skipped != w.skipped {
			t.Errorf("step %d (%s): got {%v skipped=%v}, want {%v skipped=%v}",
				i, steps[i].Task, got[i].Decision, got[i].Skipped, w.decision, w.skipped)
		}
	}
}

func TestRun_Dispatch(t *testing.T) {
	dir := t.TempDir()
	errTask := errors.New("task boom")
	errBuiltin := errors.New("builtin boom")

	tests := []struct {
		name        string
		present     []string
		step        Step
		nilRunTask  bool
		taskErr     error
		builtinErr  error
		wantRanTask bool
		wantRanBI   bool
		wantErr     error
	}{
		{
			name:        "override runs task with its vars",
			present:     []string{"build-images"},
			step:        Step{Task: "build-images", Vars: map[string]string{"GENERATE_SBOM_ARG": "--generate-sbom"}},
			wantRanTask: true,
		},
		{
			name:      "no override runs builtin",
			present:   nil,
			step:      Step{Task: "build-projects"},
			wantRanBI: true,
		},
		{
			name:       "skipped step runs neither",
			present:    []string{"validate-charts"},
			step:       Step{Task: "validate-charts", Skip: "no helm-charts/ directory"},
			wantRanBI:  false,
			nilRunTask: false,
		},
		{
			name:       "override but nil runTask falls back to builtin",
			present:    []string{"build-projects"},
			step:       Step{Task: "build-projects"},
			nilRunTask: true,
			wantRanBI:  true,
		},
		{
			name:        "task error propagates",
			present:     []string{"build-projects"},
			step:        Step{Task: "build-projects"},
			taskErr:     errTask,
			wantRanTask: true,
			wantErr:     errTask,
		},
		{
			name:       "builtin error propagates",
			present:    nil,
			step:       Step{Task: "build-projects"},
			builtinErr: errBuiltin,
			wantRanBI:  true,
			wantErr:    errBuiltin,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := NewWithExists(dir, fakeExists(t, dir, tt.present...))

			var ranTask, ranBI bool
			var gotTask string
			var gotVars map[string]string
			var runTask func(string, map[string]string) error
			if !tt.nilRunTask {
				runTask = func(task string, vars map[string]string) error {
					ranTask = true
					gotTask = task
					gotVars = vars
					return tt.taskErr
				}
			}
			builtin := func() error {
				ranBI = true
				return tt.builtinErr
			}

			err := r.Run(tt.step, runTask, builtin)

			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("Run err = %v, want %v", err, tt.wantErr)
			}
			if ranTask != tt.wantRanTask {
				t.Errorf("ranTask = %v, want %v", ranTask, tt.wantRanTask)
			}
			if ranBI != tt.wantRanBI {
				t.Errorf("ranBuiltin = %v, want %v", ranBI, tt.wantRanBI)
			}
			if tt.wantRanTask {
				if gotTask != tt.step.Task {
					t.Errorf("ran task %q, want %q", gotTask, tt.step.Task)
				}
				if len(tt.step.Vars) > 0 && gotVars == nil {
					t.Errorf("task vars not forwarded; want %v", tt.step.Vars)
				}
			}
		})
	}
}

// TestInvocation exercises the `VAR=value` rendering of a step's task
// invocation, which `--plan` prints and which the run path passes to the
// overriding task.
//
// Production reaches the variable path through ejectcli, which forwards
// eject.Step.Vars (filled in by the build, deploy and publish packages) into
// ejectresolver.Step. RunStepSkippable builds a Step without Vars, so for it
// Invocation returns early and renders a bare `task <name>`. The subtests
// below cover both shapes; do not drop the vars cases on the grounds that one
// caller never sets them.
func TestInvocation(t *testing.T) {
	tests := []struct {
		name string
		task string
		vars map[string]string
		want string
	}{
		{name: "no vars", task: "build-projects", want: "task build-projects"},
		{name: "empty vars map", task: "build-projects", vars: map[string]string{}, want: "task build-projects"},
		{
			name: "single var",
			task: "publish-images",
			vars: map[string]string{"REGISTRY_ARG": "--registry ghcr.io"},
			want: "task publish-images REGISTRY_ARG='--registry ghcr.io'",
		},
		{
			name: "empty value is quoted so the argument survives",
			task: "build-images",
			vars: map[string]string{"GENERATE_SBOM_ARG": ""},
			want: "task build-images GENERATE_SBOM_ARG=''",
		},
		{
			name: "embedded single quote is escaped",
			task: "install-charts",
			vars: map[string]string{"CLUSTER": "it's"},
			want: `task install-charts CLUSTER='it'\''s'`,
		},
		{
			name: "multiple vars sorted by key",
			task: "build-images",
			vars: map[string]string{"VERBOSE_ARG": "-v", "GENERATE_SBOM_ARG": "--generate-sbom"},
			want: "task build-images GENERATE_SBOM_ARG=--generate-sbom VERBOSE_ARG=-v",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Invocation(tt.task, tt.vars); got != tt.want {
				t.Errorf("Invocation = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestDecisionString(t *testing.T) {
	tests := []struct {
		d    Decision
		want string
	}{
		{RunDefault, "built-in"},
		{RunTask, "task"},
		{Decision(99), "unknown"},
	}
	for _, tt := range tests {
		if got := tt.d.String(); got != tt.want {
			t.Errorf("Decision(%d).String() = %q, want %q", tt.d, got, tt.want)
		}
	}
}

func TestNewWithExists_NilFallsBackToDefault(t *testing.T) {
	r := NewWithExists(t.TempDir(), nil)
	if r.exists == nil {
		t.Fatal("NewWithExists(nil) left a nil presence probe")
	}
}
