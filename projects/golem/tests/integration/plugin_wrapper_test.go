//go:build integration && linux

package integration

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The two taskfile-backed plugin wrappers live at projects/golem-<name>/bin/,
// outside the directory mounted into the build container, so the unit suite
// cannot reach them. They are covered here instead.
//
// What they guarantee, and why each part is asserted:
//
//   - an unknown flag is rejected rather than forwarded to `task`, which
//     discards it. Before this, a typo'd flag produced a successful-looking run
//     in which the flag did nothing, and 15 of 22 plugin nodes exited 0.
//   - The four observable outcomes are distinguishable. go-task collapses every
//     failing command to 201 and reserves 200 for "task not found", so without
//     translation a failing check and a mistyped check are both merely
//     "not zero". A caller that cannot tell "your repo has problems" from "you
//     typed the command wrong" can act on neither.
//
// Every case below asserts the *specific* exit code, never merely non-zero. A
// non-zero assertion would pass against every wrong arrangement of these four
// states, including the arrangement being fixed.

const (
	wrapperExitOK               = 0
	wrapperExitCheckFailed      = 1
	wrapperExitBadFlag          = 2
	wrapperExitUnknownSubcmd    = 3
	goTaskExitCommandFailed     = 201
	goTaskExitTaskNotFound      = 200
	stubInvocationLogEnvVarName = "WRAPPER_STUB_LOG"
)

// repoRootForWrappers returns the repository root that holds the plugin
// projects. Like repoRootForGuards, it FAILS rather than skips: a test that
// silently skips itself cannot protect anything.
func repoRootForWrappers(t *testing.T) string {
	t.Helper()

	candidates := []string{os.Getenv("GOLEM_REPO_ROOT")}
	if fallback, err := filepath.Abs(filepath.Join("..", "..", "..", "..")); err == nil {
		candidates = append(candidates, fallback)
	}

	for _, candidate := range candidates {
		if candidate == "" {
			continue
		}
		probe := filepath.Join(candidate, "projects", "golem-repo-health", "bin", "golem-repo-health")
		if _, err := os.Stat(probe); err == nil {
			return candidate
		}
	}

	t.Fatalf("cannot locate a repository root containing projects/golem-repo-health/bin " +
		"(set GOLEM_REPO_ROOT). This test fails instead of skipping on purpose.")
	return ""
}

// stubTask writes a fake `task` that records every invocation and exits with
// exitCode, and returns the directory to prepend to PATH plus the log path.
//
// The stub logs unconditionally. Its silence therefore means "never invoked"
// rather than "invoked and had nothing to say" — without that, the bad-flag
// case, whose whole assertion is that `task` was not reached, would pass just
// as readily against a stub that was never wired up at all.
func stubTask(t *testing.T, exitCode int) (binDir, logPath string) {
	t.Helper()

	binDir = t.TempDir()
	logPath = filepath.Join(binDir, "task-invocations.log")
	script := fmt.Sprintf("#!/bin/sh\necho \"task $*\" >> %q\nexit %d\n", logPath, exitCode)

	if err := os.WriteFile(filepath.Join(binDir, "task"), []byte(script), 0o755); err != nil {
		t.Fatalf("writing task stub: %v", err)
	}
	return binDir, logPath
}

// runWrapper invokes a plugin wrapper with the stubbed task on PATH and
// returns its exit code and combined output.
func runWrapper(t *testing.T, wrapper string, args []string, stubDir string) (int, string) {
	t.Helper()

	cmd := exec.Command(wrapper, args...)
	cmd.Dir = t.TempDir()
	cmd.Env = append(os.Environ(), "PATH="+stubDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	out, err := cmd.CombinedOutput()
	if err == nil {
		return 0, string(out)
	}

	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return exitErr.ExitCode(), string(out)
	}
	t.Fatalf("running %s: %v", wrapper, err)
	return -1, ""
}

// wrapperPaths returns the two wrappers under test, keyed by plugin name.
func wrapperPaths(t *testing.T) map[string]string {
	t.Helper()

	root := repoRootForWrappers(t)
	return map[string]string{
		"repo-health": filepath.Join(root, "projects", "golem-repo-health", "bin", "golem-repo-health"),
		"setup-dev":   filepath.Join(root, "projects", "golem-setup-dev", "bin", "golem-setup-dev"),
	}
}

// TestPluginWrapperExitCodeContract asserts that the four outcomes are four
// distinct codes, for both wrappers.
func TestPluginWrapperExitCodeContract(t *testing.T) {
	tests := []struct {
		name string
		args []string
		// taskExit is the code the stubbed go-task returns.
		taskExit int
		wantExit int
		// wantTaskInvoked distinguishes "rejected before dispatch" from
		// "dispatched and the check failed".
		wantTaskInvoked bool
		wantOutput      string
	}{
		{
			name:            "clean check exits 0",
			args:            []string{"all"},
			taskExit:        wrapperExitOK,
			wantExit:        wrapperExitOK,
			wantTaskInvoked: true,
		},
		{
			// go-task rewrites a failing command's status to 201. Untranslated,
			// a caller sees neither 1 nor anything meaningful.
			name:            "a failing check exits 1, not go-task's 201",
			args:            []string{"all"},
			taskExit:        goTaskExitCommandFailed,
			wantExit:        wrapperExitCheckFailed,
			wantTaskInvoked: true,
		},
		{
			name:            "an unknown subcommand exits 3, not go-task's 200",
			args:            []string{"no-such-check"},
			taskExit:        goTaskExitTaskNotFound,
			wantExit:        wrapperExitUnknownSubcmd,
			wantTaskInvoked: true,
		},
		{
			// this used to exit 0 with the flag silently discarded.
			name:            "an unknown flag exits 2 and never reaches task",
			args:            []string{"all", "--definitely-not-a-real-flag"},
			taskExit:        wrapperExitOK,
			wantExit:        wrapperExitBadFlag,
			wantTaskInvoked: false,
			wantOutput:      "--definitely-not-a-real-flag",
		},
		{
			name:            "an unknown shorthand flag exits 2",
			args:            []string{"all", "-x"},
			taskExit:        wrapperExitOK,
			wantExit:        wrapperExitBadFlag,
			wantTaskInvoked: false,
			wantOutput:      "-x",
		},
		{
			name:            "an unknown flag on the default subcommand exits 2",
			args:            []string{"--definitely-not-a-real-flag"},
			taskExit:        wrapperExitOK,
			wantExit:        wrapperExitBadFlag,
			wantTaskInvoked: false,
			wantOutput:      "--definitely-not-a-real-flag",
		},
		{
			// After `--` the argument is a literal for the task, not a flag
			// aimed at the wrapper.
			name:            "arguments after -- are passed through, not rejected",
			args:            []string{"all", "--", "--not-a-flag-here"},
			taskExit:        wrapperExitOK,
			wantExit:        wrapperExitOK,
			wantTaskInvoked: true,
		},
		{
			// An exit code go-task does not produce must survive untouched
			// rather than be folded into one of the translated ones.
			name:            "an untranslated exit code passes through",
			args:            []string{"all"},
			taskExit:        42,
			wantExit:        42,
			wantTaskInvoked: true,
		},
	}

	for name, wrapper := range wrapperPaths(t) {
		t.Run(name, func(t *testing.T) {
			for _, tc := range tests {
				t.Run(tc.name, func(t *testing.T) {
					stubDir, logPath := stubTask(t, tc.taskExit)
					exitCode, output := runWrapper(t, wrapper, tc.args, stubDir)

					if exitCode != tc.wantExit {
						t.Errorf("exit code = %d, want %d\noutput:\n%s", exitCode, tc.wantExit, output)
					}
					assertTaskInvocation(t, logPath, tc.wantTaskInvoked)
					if tc.wantOutput != "" && !strings.Contains(output, tc.wantOutput) {
						t.Errorf("output does not name %q:\n%s", tc.wantOutput, output)
					}
				})
			}
		})
	}
}

// assertTaskInvocation checks whether the stubbed task ran.
func assertTaskInvocation(t *testing.T, logPath string, want bool) {
	t.Helper()

	logged, err := os.ReadFile(logPath)
	invoked := err == nil && strings.TrimSpace(string(logged)) != ""

	switch {
	case want && !invoked:
		t.Error("task was never invoked, but this case should have dispatched to it")
	case !want && invoked:
		t.Errorf("task was invoked despite the argument being rejected: %s", logged)
	}
}

// TestPluginWrapperRejectsUnknownFlagWithADiagnosis checks that the rejection
// tells the user what to do, rather than only failing.
func TestPluginWrapperRejectsUnknownFlagWithADiagnosis(t *testing.T) {
	for name, wrapper := range wrapperPaths(t) {
		t.Run(name, func(t *testing.T) {
			stubDir, _ := stubTask(t, wrapperExitOK)
			_, output := runWrapper(t, wrapper, []string{"all", "--bogus"}, stubDir)

			for _, want := range []string{"unknown flag", "--bogus", "gol help"} {
				if !strings.Contains(output, want) {
					t.Errorf("rejection output does not contain %q:\n%s", want, output)
				}
			}
		})
	}
}
