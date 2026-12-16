package build

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/taskrunner"
)

func TestBuildProjectsCmd_Exists(t *testing.T) {
	cmd := findSubCmd(newTestCmd(), "projects")
	if cmd == nil {
		t.Error("projects sub-command should exist")
	}
}

func TestBuildProjectsCmd_RegisteredUnderBuild(t *testing.T) {
	cmd := findSubCmd(newTestCmd(), "projects")
	if cmd == nil {
		t.Error("projects should be registered under buildCmd")
	}
}

func TestBuildProjectsCmd_UseField(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "projects")
	expected := "projects [name...]"
	if cmd.Use != expected {
		t.Errorf("expected Use to be %q, got %q", expected, cmd.Use)
	}
}

func TestBuildProjectsCmd_ShortDescription(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "projects")
	if cmd.Short == "" {
		t.Error("buildProjectsCmd.Short should not be empty")
	}
}

func TestBuildProjectsCmd_LongDescription(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "projects")
	if cmd.Long == "" {
		t.Error("buildProjectsCmd.Long should not be empty")
	}
}

func TestBuildProjectsCmd_AcceptsNoArgs(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "projects")
	if cmd.Args != nil {
		if err := cmd.Args(cmd, []string{}); err != nil {
			t.Errorf("buildProjectsCmd should accept zero args, got error: %v", err)
		}
	}
}

func TestBuildProjectsCmd_AcceptsOneArg(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "projects")
	if cmd.Args != nil {
		if err := cmd.Args(cmd, []string{"api"}); err != nil {
			t.Errorf("buildProjectsCmd should accept one arg, got error: %v", err)
		}
	}
}

func TestBuildProjectsCmd_AcceptsMultipleArgs(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "projects")
	if cmd.Args != nil {
		if err := cmd.Args(cmd, []string{"api", "worker"}); err != nil {
			t.Errorf("buildProjectsCmd should accept multiple args, got error: %v", err)
		}
	}
}

func TestBuildProjectsCmd_NoSingularProjectCommand(t *testing.T) {
	for _, c := range newTestCmd().Commands() {
		if c.Use == "project [name]" {
			t.Error("singular 'build project' command should not be registered")
		}
	}
}

func TestBuildProjectsCmd_RunIsSet(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "projects")
	if cmd.RunE == nil {
		t.Error("buildProjectsCmd.RunE should be set")
	}
}

func TestBuildProjectsCmd_InheritsSkipValidation(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "projects")
	flag := cmd.InheritedFlags().Lookup("skip-validation")
	if flag == nil {
		t.Error("buildProjectsCmd should inherit --skip-validation from parent buildCmd")
	}
}

func TestBuildProjectsCmd_InheritsGenerateSBOM(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "projects")
	flag := cmd.InheritedFlags().Lookup("generate-sbom")
	if flag == nil {
		t.Error("buildProjectsCmd should inherit --generate-sbom from parent buildCmd")
	}
}

func TestBuildProjectsCmd_NoSubcommands(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "projects")
	if len(cmd.Commands()) != 0 {
		t.Errorf("projects should have no sub-commands, got %d", len(cmd.Commands()))
	}
}

func TestBuildProjectsCmd_UseFieldIsExact(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "projects")
	if cmd.Use != "projects [name...]" {
		t.Errorf("expected exact Use field 'projects [name...]', got %q", cmd.Use)
	}
}

func TestBuildProjectsCmd_ArbitraryArgsAllowsMany(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "projects")
	if cmd.Args != nil {
		many := []string{"a", "b", "c", "d", "e"}
		if err := cmd.Args(cmd, many); err != nil {
			t.Errorf("projects should accept many args, got error: %v", err)
		}
	}
}

func TestExecuteProjectsBuild(t *testing.T) {
	tests := []struct {
		name      string
		args      []string
		skipVal   bool
		runErr    error
		wantErr   string
		wantTasks []string
	}{
		{
			name:      "success-build-all",
			args:      nil,
			wantTasks: []string{"build-projects"},
		},
		{
			name:      "success-build-named",
			args:      []string{"api"},
			wantTasks: []string{"build-api"},
		},
		{
			name:      "success-build-multiple",
			args:      []string{"api", "worker"},
			wantTasks: []string{"build-api", "build-worker"},
		},
		{
			name:    "run-error-all",
			args:    nil,
			runErr:  fmt.Errorf("task failed"),
			wantErr: "task failed",
		},
		{
			name:    "run-error-named",
			args:    []string{"api"},
			runErr:  fmt.Errorf("build-api failed"),
			wantErr: "build-api failed",
		},
		{
			name:      "with-skip-validation",
			args:      nil,
			skipVal:   true,
			wantTasks: []string{"build-projects"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			initTestDeps(t)
			skipBuildValidation = tt.skipVal

			// Define the per-project and aggregate tasks in the root taskfile so
			// the eject resolver routes each step to the (captured) task runner
			// rather than the language-default built-in.
			dir, err := getwdFn()
			if err != nil {
				t.Fatalf("getwd: %v", err)
			}
			if err := os.WriteFile(filepath.Join(dir, "taskfile.yml"), []byte(
				"version: '3'\ntasks:\n"+
					"  build-projects:\n    cmds: [echo build-projects]\n"+
					"  build-api:\n    cmds: [echo build-api]\n"+
					"  build-worker:\n    cmds: [echo build-worker]\n"), 0644); err != nil {
				t.Fatalf("write taskfile: %v", err)
			}

			var capturedTasks []string
			if tt.runErr != nil {
				deps.TaskRunner = taskrunner.NewTestTaskRunner(func(string, *exec.Cmd) error { return tt.runErr })
			} else {
				deps.TaskRunner = taskrunner.NewTestTaskRunner(func(_ string, cmd *exec.Cmd) error {
					// cmd.Args = ["task", taskName, "KEY=VALUE", ...]
					task := ""
					if len(cmd.Args) > 1 {
						task = cmd.Args[1]
					}
					capturedTasks = append(capturedTasks, task)
					if tt.skipVal {
						vars := make(map[string]string)
						for _, arg := range cmd.Args[2:] {
							if k, v, ok := strings.Cut(arg, "="); ok {
								vars[k] = v
							}
						}
						if vars["SKIP_VALIDATION_ARG"] != "--skip-validation" {
							t.Errorf("expected SKIP_VALIDATION_ARG=--skip-validation when skipVal, got %v", vars)
						}
					}
					return nil
				})
			}

			err = executeProjectsBuild(tt.args)

			if tt.wantErr != "" {
				if err == nil {
					t.Fatalf("expected error containing %q, got nil", tt.wantErr)
				}
				if !strings.Contains(err.Error(), tt.wantErr) {
					t.Errorf("expected error containing %q, got %q", tt.wantErr, err.Error())
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			if tt.wantTasks != nil {
				if len(capturedTasks) != len(tt.wantTasks) {
					t.Fatalf("expected %d tasks, got %d: %v", len(tt.wantTasks), len(capturedTasks), capturedTasks)
				}
				for i, want := range tt.wantTasks {
					if capturedTasks[i] != want {
						t.Errorf("task[%d]: expected %q, got %q", i, want, capturedTasks[i])
					}
				}
			}
		})
	}
}
