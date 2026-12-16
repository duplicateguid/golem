package build

import (
	"errors"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/builder"
)

// captureStdout swaps os.Stdout for a pipe while fn runs and returns whatever
// fn wrote. Used to assert on --plan preview output that the commands write to
// os.Stdout directly.
func captureStdout(t *testing.T, fn func()) string {
	t.Helper()
	orig := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("os.Pipe: %v", err)
	}
	os.Stdout = w
	done := make(chan string, 1)
	go func() {
		b, _ := io.ReadAll(r)
		done <- string(b)
	}()
	fn()
	_ = w.Close()
	os.Stdout = orig
	return <-done
}

// TestBuildSubCmds_GetwdError covers the shared getwd-failure branch of the
// charts, images and projects sub-commands.
func TestBuildSubCmds_GetwdError(t *testing.T) {
	cmds := []string{"charts", "images", "projects"}
	for _, name := range cmds {
		t.Run(name, func(t *testing.T) {
			cmd := newTestCmd()
			stubFnVars(t)
			getwdFn = func() (string, error) { return "", errors.New("no cwd") }

			cmd.SetArgs([]string{name})
			cmd.SetOut(io.Discard)
			cmd.SetErr(io.Discard)
			err := cmd.Execute()
			if err == nil || !strings.Contains(err.Error(), "failed to get working directory") {
				t.Fatalf("error = %v, want getwd failure", err)
			}
		})
	}
}

// TestBuildSubCmds_EjectPlanHandled covers the eject --plan short-circuit branch
// shared by the charts, images and projects sub-commands.
func TestBuildSubCmds_EjectPlanHandled(t *testing.T) {
	cmds := []string{"charts", "images", "projects"}
	for _, name := range cmds {
		t.Run(name, func(t *testing.T) {
			cmd := newTestCmd()
			stubFnVars(t)

			buildReached := false
			buildChartsFn = func(string, string, string, string) error { buildReached = true; return nil }
			buildAllFn = func(string, string, string, string, bool, builder.ImageLabels) error {
				buildReached = true
				return nil
			}
			buildProjectByLangFn = func(string, string) error { buildReached = true; return nil }

			cmd.SetArgs([]string{name, "--plan"})
			cmd.SetOut(io.Discard)
			cmd.SetErr(io.Discard)

			var execErr error
			out := captureStdout(t, func() { execErr = cmd.Execute() })

			if execErr != nil {
				t.Fatalf("unexpected error: %v", execErr)
			}
			if !strings.Contains(out, "Plan for:") {
				t.Errorf("plan preview = %q, want a \"Plan for:\" header", out)
			}
			if buildReached {
				t.Error("--plan should short-circuit before the real build ran")
			}
		})
	}
}

// TestNewPluginCmd_RunE covers the plugin RunE closure for both success and a
// propagated build failure.
func TestNewPluginCmd_RunE(t *testing.T) {
	origPlugin := buildPluginFn
	t.Cleanup(func() { buildPluginFn = origPlugin })

	t.Run("success", func(t *testing.T) {
		cmd := newTestCmd()
		stubFnVars(t)
		var gotName string
		buildPluginFn = func(opts builder.PluginBuildOptions) error {
			gotName = opts.PluginName
			return nil
		}
		cmd.SetArgs([]string{"plugin", "repo-health"})
		cmd.SetOut(io.Discard)
		cmd.SetErr(io.Discard)
		if err := cmd.Execute(); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if gotName != "repo-health" {
			t.Errorf("plugin name = %q, want repo-health", gotName)
		}
	})

	t.Run("build-error-propagates", func(t *testing.T) {
		cmd := newTestCmd()
		stubFnVars(t)
		buildPluginFn = func(builder.PluginBuildOptions) error { return errors.New("boom") }
		cmd.SetArgs([]string{"plugin", "repo-health"})
		cmd.SetOut(io.Discard)
		cmd.SetErr(io.Discard)
		err := cmd.Execute()
		if err == nil || !strings.Contains(err.Error(), "failed to build plugin") {
			t.Fatalf("error = %v, want plugin build failure", err)
		}
	})
}

// TestExecuteProjectsBuild_ResolveWorkDirError covers the resolveWorkDir failure
// propagation in executeProjectsBuild.
func TestExecuteProjectsBuild_ResolveWorkDirError(t *testing.T) {
	initTestDeps(t)
	// Point the working directory at a bare temp dir that is not a golem repo.
	getwdFn = func() (string, error) { return t.TempDir(), nil }

	err := executeProjectsBuild(nil)
	if err == nil || !strings.Contains(err.Error(), "version.yaml") {
		t.Fatalf("error = %v, want not-a-golem-repo failure", err)
	}
}

// TestDotnetJavaCmd_BuildErrorPropagates covers the error propagation in the
// dotnet and java RunE closures.
func TestDotnetJavaCmd_BuildErrorPropagates(t *testing.T) {
	tests := []struct {
		name     string
		args     []string
		override func()
		wantMsg  string
	}{
		{
			name:     "dotnet",
			args:     []string{"dotnet", "svc"},
			override: func() { buildDotnetProjectFn = func(builder.DotnetBuildOptions) error { return errors.New("x") } },
			wantMsg:  "failed to build .NET project",
		},
		{
			name:     "java",
			args:     []string{"java", "svc"},
			override: func() { buildJavaProjectFn = func(builder.JavaBuildOptions) error { return errors.New("x") } },
			wantMsg:  "failed to build Java project",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cmd := newTestCmd()
			stubFnVars(t)
			tt.override()
			cmd.SetArgs(tt.args)
			cmd.SetOut(io.Discard)
			cmd.SetErr(io.Discard)
			err := cmd.Execute()
			if err == nil || !strings.Contains(err.Error(), tt.wantMsg) {
				t.Fatalf("error = %v, want %q", err, tt.wantMsg)
			}
		})
	}
}

// TestResolveNameAndDir_AbsError covers the filepath.Abs failure branch in
// resolvePnpmNameAndDir and resolvePythonNameAndDir by running with an
// unresolvable working directory. Non-parallel: it mutates process CWD.
func TestResolveNameAndDir_AbsError(t *testing.T) {
	tests := []struct {
		name   string
		invoke func() (string, string, error)
	}{
		{
			name: "pnpm",
			invoke: func() (string, string, error) {
				return resolvePnpmNameAndDir(nil, pnpmBuildParams{projectDir: "relative-dir"})
			},
		},
		{
			name: "python",
			invoke: func() (string, string, error) {
				return resolvePythonNameAndDir(nil, pythonBuildParams{projectDir: "relative-dir"})
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			orig, err := os.Getwd()
			if err != nil {
				t.Fatalf("getwd: %v", err)
			}
			gone := t.TempDir()
			if err := os.Chdir(gone); err != nil {
				t.Fatalf("chdir: %v", err)
			}
			t.Cleanup(func() { _ = os.Chdir(orig) })
			if err := os.RemoveAll(gone); err != nil {
				t.Fatalf("removeall: %v", err)
			}

			_, _, gotErr := tt.invoke()
			if gotErr == nil || !strings.Contains(gotErr.Error(), "resolving project directory") {
				t.Fatalf("error = %v, want filepath.Abs failure", gotErr)
			}
		})
	}
}
