package ejectcli

import (
	"errors"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/ejectresolver"
)

// withResolverTasks swaps the package resolver factory for one whose presence
// probe reports the given task names as ejected (present), for the duration of
// the test. Resolution becomes deterministic and hermetic (no `task` binary,
// no taskfile parsing).
func withResolverTasks(t *testing.T, present ...string) {
	t.Helper()
	set := make(map[string]bool, len(present))
	for _, name := range present {
		set[name] = true
	}
	prev := newResolver
	newResolver = func(repoRoot string) *ejectresolver.Resolver {
		return ejectresolver.NewWithExists(repoRoot, func(_, taskName string) bool {
			return set[taskName]
		})
	}
	t.Cleanup(func() { newResolver = prev })
}

func TestRunStep_BuiltinWhenNoOverride(t *testing.T) {
	withResolverTasks(t) // no ejected tasks → step resolves to built-in

	var ranTask, ranBuiltin bool
	err := RunStep(t.TempDir(), "validate-charts",
		func(string) error { ranTask = true; return nil },
		func() error { ranBuiltin = true; return nil },
	)
	if err != nil {
		t.Fatalf("RunStep err = %v", err)
	}
	if ranTask {
		t.Error("ran task override; want built-in")
	}
	if !ranBuiltin {
		t.Error("did not run built-in fallback")
	}
}

func TestRunStep_RunsTaskWhenEjected(t *testing.T) {
	withResolverTasks(t, "validate-charts")

	var gotTask string
	var ranBuiltin bool
	err := RunStep(t.TempDir(), "validate-charts",
		func(name string) error { gotTask = name; return nil },
		func() error { ranBuiltin = true; return nil },
	)
	if err != nil {
		t.Fatalf("RunStep err = %v", err)
	}
	if gotTask != "validate-charts" {
		t.Errorf("ran task = %q, want validate-charts", gotTask)
	}
	if ranBuiltin {
		t.Error("ran built-in; want task override")
	}
}

func TestRunStep_NilRunTaskFallsBackToBuiltin(t *testing.T) {
	withResolverTasks(t, "validate-charts")

	var ranBuiltin bool
	err := RunStep(t.TempDir(), "validate-charts", nil, func() error {
		ranBuiltin = true
		return nil
	})
	if err != nil {
		t.Fatalf("RunStep err = %v", err)
	}
	if !ranBuiltin {
		t.Error("nil runTask did not fall back to built-in")
	}
}

func TestRunStep_UnknownStepRunsBuiltin(t *testing.T) {
	withResolverTasks(t) // nothing ejected

	var ranBuiltin bool
	err := RunStep(t.TempDir(), "does-not-exist", nil, func() error {
		ranBuiltin = true
		return nil
	})
	if err != nil {
		t.Fatalf("RunStep err = %v", err)
	}
	if !ranBuiltin {
		t.Error("unknown step did not run built-in")
	}
}

func TestRunStep_TaskErrorPropagates(t *testing.T) {
	withResolverTasks(t, "validate-charts")

	wantErr := errors.New("task failed")
	err := RunStep(t.TempDir(), "validate-charts",
		func(string) error { return wantErr },
		func() error { return nil },
	)
	if !errors.Is(err, wantErr) {
		t.Errorf("RunStep err = %v, want %v", err, wantErr)
	}
}

func TestRunStepSkippable(t *testing.T) {
	tests := []struct {
		name        string
		skip        string
		present     []string
		wantTask    bool
		wantBuiltin bool
	}{
		{
			name:        "skip short-circuits before task and builtin",
			skip:        "no projects to build",
			present:     []string{"build-projects"},
			wantTask:    false,
			wantBuiltin: false,
		},
		{
			name:        "empty skip runs overriding task",
			skip:        "",
			present:     []string{"build-projects"},
			wantTask:    true,
			wantBuiltin: false,
		},
		{
			name:        "empty skip runs builtin when no override",
			skip:        "",
			present:     nil,
			wantTask:    false,
			wantBuiltin: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			withResolverTasks(t, tt.present...)

			var ranTask, ranBuiltin bool
			err := RunStepSkippable(t.TempDir(), "build-projects", tt.skip,
				func(string) error { ranTask = true; return nil },
				func() error { ranBuiltin = true; return nil },
			)
			if err != nil {
				t.Fatalf("RunStepSkippable err = %v", err)
			}
			if ranTask != tt.wantTask {
				t.Errorf("ranTask = %v, want %v", ranTask, tt.wantTask)
			}
			if ranBuiltin != tt.wantBuiltin {
				t.Errorf("ranBuiltin = %v, want %v", ranBuiltin, tt.wantBuiltin)
			}
		})
	}
}
