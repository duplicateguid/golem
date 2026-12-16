package build

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/taskrunner"
)

// TestBuildNamedProjects_OverrideVsDefault covers `gol build projects
// <name...>`: each name is resolved independently through the build-<name>
// step. An overriding build-<name> task runs via the task runner; otherwise the
// project is built through its detected language default. TestExecuteProjectsBuild
// already covers the all-override path — this fills the per-name language-default
// fallback, the mixed case, and error propagation for both routes.
func TestBuildNamedProjects_OverrideVsDefault(t *testing.T) {
	const bothTasks = "version: '3'\ntasks:\n  build-api:\n    cmds: [echo api]\n  build-worker:\n    cmds: [echo worker]\n"
	const onlyAPI = "version: '3'\ntasks:\n  build-api:\n    cmds: [echo api]\n"
	const noTasks = "version: '3'\ntasks: {}\n"

	tests := []struct {
		name         string
		taskfile     string
		names        []string
		langErr      error
		taskErr      error
		wantTasks    []string // build-<name> routed to the task runner (override)
		wantDefaults []string // names routed to the language default
		wantErr      bool
	}{
		{
			name:      "per-name override runs each build-<name> task",
			taskfile:  bothTasks,
			names:     []string{"api", "worker"},
			wantTasks: []string{"build-api", "build-worker"},
		},
		{
			name:         "no override falls back to per-name language default",
			taskfile:     noTasks,
			names:        []string{"api", "worker"},
			wantDefaults: []string{"api", "worker"},
		},
		{
			name:         "mixed: overridden name runs task, other uses language default",
			taskfile:     onlyAPI,
			names:        []string{"api", "worker"},
			wantTasks:    []string{"build-api"},
			wantDefaults: []string{"worker"},
		},
		{
			name:         "language-default error propagates and stops",
			taskfile:     noTasks,
			names:        []string{"api", "worker"},
			langErr:      errors.New("boom"),
			wantDefaults: []string{"api"},
			wantErr:      true,
		},
		{
			name:      "override task error propagates and stops",
			taskfile:  bothTasks,
			names:     []string{"api", "worker"},
			taskErr:   errors.New("kaboom"),
			wantTasks: []string{"build-api"},
			wantErr:   true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			initTestDeps(t)
			dir, _ := getwdFn()
			if err := os.WriteFile(filepath.Join(dir, "taskfile.yml"), []byte(tt.taskfile), 0o644); err != nil {
				t.Fatalf("write taskfile: %v", err)
			}

			var ranTasks, defaulted []string
			buildProjectByLangFn = func(_, name string) error {
				defaulted = append(defaulted, name)
				return tt.langErr
			}
			runner := taskrunner.NewTestTaskRunnerFromRunWithVars(func(_, task string, _ map[string]string) error {
				ranTasks = append(ranTasks, task)
				return tt.taskErr
			})

			err := buildNamedProjects(runner, dir, tt.names)
			if tt.wantErr && err == nil {
				t.Fatal("expected error, got nil")
			}
			if !tt.wantErr && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !reflect.DeepEqual(ranTasks, tt.wantTasks) {
				t.Errorf("ran tasks = %v, want %v", ranTasks, tt.wantTasks)
			}
			if !reflect.DeepEqual(defaulted, tt.wantDefaults) {
				t.Errorf("language-default names = %v, want %v", defaulted, tt.wantDefaults)
			}
		})
	}
}
