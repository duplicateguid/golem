package validate

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/taskrunner"
	"github.com/duplicateguid/golem/projects/golem/internal/version"

	"github.com/spf13/cobra"
)

// mockNewTaskRunner replaces newTaskRunnerFn with a test runner that records the
// (dir, task) of every executed task, restoring the original on cleanup.
func mockNewTaskRunner(t *testing.T, record func(dir, task string) error) {
	t.Helper()
	orig := newTaskRunnerFn
	newTaskRunnerFn = func(io.Writer) *taskrunner.TaskRunner {
		return taskrunner.NewTestTaskRunnerFromRun(record)
	}
	t.Cleanup(func() { newTaskRunnerFn = orig })
}

func newEjectTestCmd() *cobra.Command {
	return NewValidateCmd(Deps{
		ResolveVersion: func(string) (*version.VersionResult, error) {
			return &version.VersionResult{VersionTag: "1.2.3"}, nil
		},
	})
}

// TestValidatePlanFlags_Registered verifies the plan flags are present on the
// validate command and its sub-commands, and the removed inline eject flags are
// gone.
func TestValidatePlanFlags_Registered(t *testing.T) {
	cmd := newTestCmd()
	targets := map[string]*cobra.Command{
		"validate": cmd,
		"charts":   mustFindSubcommand(t, cmd, "charts"),
		"security": mustFindSubcommand(t, cmd, "security"),
	}
	for cmdName, c := range targets {
		for _, flag := range []string{"plan", "dry-run"} {
			t.Run(cmdName+"/"+flag, func(t *testing.T) {
				if c.Flags().Lookup(flag) == nil {
					t.Errorf("%s missing --%s flag", cmdName, flag)
				}
			})
		}
		for _, flag := range []string{"eject", "force", "yes"} {
			t.Run(cmdName+"/no-"+flag, func(t *testing.T) {
				if c.Flags().Lookup(flag) != nil {
					t.Errorf("%s still registers removed flag --%s", cmdName, flag)
				}
			})
		}
	}
}

// TestValidatePlan_LabelsSteps: `--plan` labels each step built-in and writes
// nothing.
func TestValidatePlan_LabelsSteps(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)

	out := captureStdout(t, func() {
		cmd := newEjectTestCmd()
		silenceCmd(cmd)
		cmd.SetArgs([]string{"--plan"})
		if err := cmd.Execute(); err != nil {
			t.Fatalf("Execute() err = %v", err)
		}
	})

	for _, want := range []string{"Plan for: gol validate", "Validate charts", "Security scans", "built-in"} {
		if !strings.Contains(out, want) {
			t.Errorf("plan output missing %q in:\n%s", want, out)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "golem-validate-tasks.yaml")); err == nil {
		t.Error("plan wrote sibling file; want no changes")
	}
}

// TestValidatePlan_LabelsTaskWhenEjected verifies the plan reports "task" with
// the exact invocation once a step is defined as an overriding task.
func TestValidatePlan_LabelsTaskWhenEjected(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	// A real ejected repo: the sibling holds validate-charts and the root
	// taskfile flattens it in, so the resolver's presence probe sees it.
	writeRepoFile(t, dir, "golem-validate-tasks.yaml",
		"version: \"3\"\ntasks:\n  validate-charts:\n    cmds:\n      - echo ejected\n")
	writeRepoFile(t, dir, "taskfile.yml",
		"version: \"3\"\nincludes:\n  golem-validate:\n    taskfile: golem-validate-tasks.yaml\n    flatten: true\ntasks: {}\n")

	out := captureStdout(t, func() {
		cmd := newEjectTestCmd()
		silenceCmd(cmd)
		cmd.SetArgs([]string{"--plan"})
		if err := cmd.Execute(); err != nil {
			t.Fatalf("Execute() err = %v", err)
		}
	})

	if !strings.Contains(out, "task       → task validate-charts") {
		t.Errorf("plan did not label ejected validate-charts as a task with its invocation:\n%s", out)
	}
}

// TestValidateRun_RoutesToEjectedTasks is IT3 scoped to validate: after eject,
// `gol validate` runs the ejected tasks instead of the built-ins.
func TestValidateRun_RoutesToEjectedTasks(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	// A real ejected repo: the managed sibling holds the tasks and the root
	// taskfile flattens it in, so go-task (and therefore the resolver's
	// presence probe) sees validate-charts / validate-security.
	writeRepoFile(t, dir, "golem-validate-tasks.yaml",
		"version: \"3\"\ntasks:\n  validate-charts:\n    cmds:\n      - echo charts\n  validate-security:\n    cmds:\n      - echo security\n")
	writeRepoFile(t, dir, "taskfile.yml",
		"version: \"3\"\nincludes:\n  golem-validate:\n    taskfile: golem-validate-tasks.yaml\n    flatten: true\ntasks: {}\n")

	var ranTasks []string
	mockNewTaskRunner(t, func(_, task string) error { ranTasks = append(ranTasks, task); return nil })

	var validateCalled, securityCalled bool
	mockValidateCharts(t, func(string, string, string, string) error { validateCalled = true; return nil })
	mockScanSecurity(t, func(string, string) error { securityCalled = true; return nil })
	mockHasSubdirs(t, func(string) bool { return true })

	cmd := newEjectTestCmd()
	silenceCmd(cmd)
	cmd.SetArgs([]string{})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("Execute() err = %v", err)
	}

	if validateCalled || securityCalled {
		t.Errorf("built-ins ran despite ejected tasks (charts=%v security=%v)", validateCalled, securityCalled)
	}
	wantTasks := map[string]bool{"validate-charts": false, "validate-security": false}
	for _, task := range ranTasks {
		if _, ok := wantTasks[task]; ok {
			wantTasks[task] = true
		}
	}
	for task, ran := range wantTasks {
		if !ran {
			t.Errorf("ejected task %q was not run; ran=%v", task, ranTasks)
		}
	}
}

// --- helpers ---

func writeRepoFile(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
		t.Fatalf("writing %s: %v", name, err)
	}
}

// captureStdout runs fn while capturing os.Stdout, returning what it wrote.
func captureStdout(t *testing.T, fn func()) string {
	t.Helper()
	orig := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("pipe: %v", err)
	}
	os.Stdout = w
	done := make(chan string, 1)
	go func() {
		data, _ := io.ReadAll(r)
		done <- string(data)
	}()
	fn()
	_ = w.Close()
	os.Stdout = orig
	return <-done
}

// TestRemovedEjectFlags_ErrorCleanly asserts the inline --eject/--force/--yes
// removed flags are not silently accepted: invoking the command with any
// of them fails cleanly with an "unknown flag" error (and never runs the
// pipeline). The registration-level checks assert the flags are absent; this
// asserts the resulting behaviour on the actual command.
func TestRemovedEjectFlags_ErrorCleanly(t *testing.T) {
	for _, flag := range []string{"--eject", "--force", "--yes"} {
		t.Run(flag, func(t *testing.T) {
			cmd := newTestCmd()
			cmd.SetArgs([]string{flag})
			cmd.SilenceUsage = true
			cmd.SilenceErrors = true

			err := cmd.Execute()
			if err == nil {
				t.Fatalf("%s: expected an unknown-flag error, got nil", flag)
			}
			if !strings.Contains(err.Error(), "unknown flag") {
				t.Errorf("%s: error = %q, want it to mention \"unknown flag\"", flag, err.Error())
			}
		})
	}
}
