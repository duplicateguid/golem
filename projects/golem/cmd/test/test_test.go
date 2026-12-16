package test

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/taskrunner"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// testDeps returns a minimal Deps suitable for unit tests that only inspect
// the command tree (flags, descriptions, sub-commands).
func testDeps() Deps {
	return Deps{
		Verbose:    func() bool { return false },
		TaskRunner: taskrunner.NewTestTaskRunner(func(_ string, _ *exec.Cmd) error { return nil }),
	}
}

func newTestTestCmd() *cobra.Command {
	return NewTestCmd(testDeps())
}

// stubGuard saves and restores a package-level function variable. It returns
// a cleanup func that the caller should defer.
func stubGuard[T any](target *T, replacement T) func() {
	orig := *target
	*target = replacement
	return func() { *target = orig }
}

func contains(s, substr string) bool {
	return len(s) >= len(substr) && (s == substr || len(substr) == 0 ||
		(len(s) > 0 && len(substr) > 0 && searchSubstring(s, substr)))
}

func searchSubstring(s, substr string) bool {
	for i := 0; i <= len(s)-len(substr); i++ {
		if s[i:i+len(substr)] == substr {
			return true
		}
	}
	return false
}

// taskRunnerFromRunWithVars returns a test TaskRunner that translates
// the underlying exec.Cmd back into (dir, task, vars) arguments matching
// the original RunWithVars signature, for assertion convenience.
func taskRunnerFromRunWithVars(fn func(dir, task string, vars map[string]string) error) *taskrunner.TaskRunner {
	return taskrunner.NewTestTaskRunnerFromRunWithVars(fn)
}

// --- Structure tests ---

func TestTestCmd_Exists(t *testing.T) {
	cmd := newTestTestCmd()
	if cmd == nil {
		t.Error("NewTestCmd should return a non-nil command")
	}
}

func TestTestCmd_UseField(t *testing.T) {
	cmd := newTestTestCmd()
	if cmd.Use != "test" {
		t.Errorf("expected Use to be 'test', got %q", cmd.Use)
	}
}

func TestTestCmd_ShortDescription(t *testing.T) {
	cmd := newTestTestCmd()
	if cmd.Short == "" {
		t.Error("Short should not be empty")
	}
}

func TestTestCmd_LongDescription(t *testing.T) {
	cmd := newTestTestCmd()
	if cmd.Long == "" {
		t.Error("Long should not be empty")
	}
}

func TestTestCmd_HasClusterFlag(t *testing.T) {
	cmd := newTestTestCmd()
	flag := cmd.PersistentFlags().Lookup("cluster")
	if flag == nil {
		t.Fatal("should have a --cluster persistent flag")
	}
	if flag.DefValue != "" {
		t.Errorf("expected --cluster default to be empty, got %q", flag.DefValue)
	}
}

func TestTestCmd_ClusterFlagType(t *testing.T) {
	cmd := newTestTestCmd()
	flag := cmd.PersistentFlags().Lookup("cluster")
	if flag == nil {
		t.Fatal("--cluster flag not found")
	}
	if flag.Value.Type() != "string" {
		t.Errorf("expected --cluster to be string, got %q", flag.Value.Type())
	}
}

func TestTestCmd_PersistentPreRunEIsSet(t *testing.T) {
	cmd := newTestTestCmd()
	if cmd.PersistentPreRunE == nil {
		t.Error("PersistentPreRunE should be set")
	}
}

func TestTestCmd_RunEIsSet(t *testing.T) {
	cmd := newTestTestCmd()
	if cmd.RunE == nil {
		t.Error("RunE should be set")
	}
}

func TestTestCmd_HasChartsSubcommand(t *testing.T) {
	cmd := newTestTestCmd()
	found := false
	for _, sub := range cmd.Commands() {
		if sub.Use == "charts" {
			found = true
			break
		}
	}
	if !found {
		t.Error("test command should have a charts sub-command")
	}
}

func TestTestCmd_HasChartSubcommand(t *testing.T) {
	cmd := newTestTestCmd()
	chartCmd := findSubcommand(cmd, "chart")
	if chartCmd == nil {
		t.Fatal("test command should have a chart sub-command")
	}
	if chartCmd.Use != "chart <name>" {
		t.Errorf("expected Use to be %q, got %q", "chart <name>", chartCmd.Use)
	}
}

func TestTestCmd_SubcommandCount(t *testing.T) {
	cmd := newTestTestCmd()
	// Filter out built-in commands (completion, help)
	count := 0
	for _, sub := range cmd.Commands() {
		switch sub.Name() {
		case "help", "completion":
			continue
		default:
			count++
		}
	}
	if count != 2 {
		t.Errorf("expected 2 custom sub-commands, got %d", count)
	}
}

func TestTestCmd_NoExtraLocalFlags(t *testing.T) {
	cmd := newTestTestCmd()
	localFlags := 0
	cmd.Flags().VisitAll(func(*pflag.Flag) { localFlags++ })
	// Only --namespace, which is forwarded to test-charts as NAMESPACE_ARG.
	if localFlags != 1 || cmd.Flags().Lookup("namespace") == nil {
		t.Errorf("expected exactly the --namespace local flag on test command, got %d local flags", localFlags)
	}
}

// --- runTestCharts functional tests ---

func TestRunTestCharts_Success(t *testing.T) {
	deps = testDeps()
	tmp := t.TempDir()
	if err := os.WriteFile(filepath.Join(tmp, "version.yaml"), []byte("major: 0\nminor: 0\npatch: 0\n"), 0644); err != nil {
		t.Fatal(err)
	}
	defer stubGuard(&osGetwd, func() (string, error) {
		return tmp, nil
	})()

	var capturedTask string
	var capturedVars map[string]string
	defer stubGuard(&deps.TaskRunner, taskRunnerFromRunWithVars(func(_, task string, vars map[string]string) error {
		capturedTask = task
		capturedVars = vars
		return nil
	}))()

	if err := runTestCharts("dev"); err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if capturedTask != "test-charts" {
		t.Errorf("expected task 'test-charts', got %q", capturedTask)
	}
	if capturedVars["CLUSTER_ARG"] != "--cluster dev" {
		t.Errorf("expected CLUSTER_ARG='--cluster dev', got %q", capturedVars["CLUSTER_ARG"])
	}
}

func TestRunTestCharts_GetwdError(t *testing.T) {
	deps = testDeps()
	defer stubGuard(&osGetwd, func() (string, error) {
		return "", fmt.Errorf("getwd failure")
	})()

	err := runTestCharts("dev")
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if !contains(err.Error(), "failed to get working directory") {
		t.Errorf("expected working directory error, got %q", err.Error())
	}
}

func TestRunTestCharts_TaskrunnerError(t *testing.T) {
	deps = testDeps()
	tmp := t.TempDir()
	if err := os.WriteFile(filepath.Join(tmp, "version.yaml"), []byte("major: 0\nminor: 0\npatch: 0\n"), 0644); err != nil {
		t.Fatal(err)
	}
	defer stubGuard(&osGetwd, func() (string, error) {
		return tmp, nil
	})()
	defer stubGuard(&deps.TaskRunner, taskRunnerFromRunWithVars(func(string, string, map[string]string) error {
		return fmt.Errorf("task failed")
	}))()

	err := runTestCharts("dev")
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if !contains(err.Error(), "failed to test charts") {
		t.Errorf("expected 'failed to test charts' error, got %q", err.Error())
	}
}

func TestRunTestCharts_ClusterArgPropagated(t *testing.T) {
	deps = testDeps()
	tmp := t.TempDir()
	if err := os.WriteFile(filepath.Join(tmp, "version.yaml"), []byte("major: 0\nminor: 0\npatch: 0\n"), 0644); err != nil {
		t.Fatal(err)
	}
	defer stubGuard(&osGetwd, func() (string, error) {
		return tmp, nil
	})()

	var capturedVars map[string]string
	defer stubGuard(&deps.TaskRunner, taskRunnerFromRunWithVars(func(_, _ string, vars map[string]string) error {
		capturedVars = vars
		return nil
	}))()

	if err := runTestCharts("prod"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if capturedVars["CLUSTER_ARG"] != "--cluster prod" {
		t.Errorf("expected CLUSTER_ARG='--cluster prod', got %q", capturedVars["CLUSTER_ARG"])
	}
}

func TestRunTestCharts_CheckGolemRepoGuard(t *testing.T) {
	deps = testDeps()
	tmp := t.TempDir()
	// No version.yaml — CheckGolemRepo should fail.
	defer stubGuard(&osGetwd, func() (string, error) {
		return tmp, nil
	})()

	err := runTestCharts("dev")
	if err == nil {
		t.Fatal("expected error when version.yaml is missing, got nil")
	}
	if !contains(err.Error(), "version.yaml not found") {
		t.Errorf("expected version.yaml error, got %q", err.Error())
	}
}

func TestRunTestCharts_VerbosePropagated(t *testing.T) {
	deps = testDeps()
	deps.Verbose = func() bool { return true }

	tmp := t.TempDir()
	if err := os.WriteFile(filepath.Join(tmp, "version.yaml"), []byte("major: 0\nminor: 0\npatch: 0\n"), 0644); err != nil {
		t.Fatal(err)
	}
	defer stubGuard(&osGetwd, func() (string, error) {
		return tmp, nil
	})()

	var capturedVars map[string]string
	defer stubGuard(&deps.TaskRunner, taskRunnerFromRunWithVars(func(_, _ string, vars map[string]string) error {
		capturedVars = vars
		return nil
	}))()

	if err := runTestCharts("dev"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if capturedVars["VERBOSE_ARG"] != "-v" {
		t.Errorf("expected VERBOSE_ARG='-v', got %q", capturedVars["VERBOSE_ARG"])
	}
}

// --- NewTestCmd execute tests (covers PersistentPreRun + RunE closures) ---

func TestNewTestCmd_ExecuteRunE(t *testing.T) {
	tests := []struct {
		name    string
		verbose bool
	}{
		{"verbose off sets fatal level", false},
		{"verbose on sets debug level", true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tmp := golemTmpDir(t)
			d := Deps{
				Verbose:    func() bool { return tt.verbose },
				TaskRunner: taskrunner.NewTestTaskRunner(func(_ string, _ *exec.Cmd) error { return nil }),
			}

			cmd := NewTestCmd(d)
			cmd.SilenceUsage = true
			cmd.SilenceErrors = true

			defer stubGuard(&osGetwd, func() (string, error) { return tmp, nil })()
			defer stubGuard(&newTaskRunnerForCmd, func(_ io.Writer) *taskrunner.TaskRunner {
				return taskrunner.NewTestTaskRunner(func(_ string, _ *exec.Cmd) error { return nil })
			})()

			cmd.SetArgs([]string{"--cluster", "dev"})
			if err := cmd.Execute(); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

func TestRunTestCharts_VerboseNotSetWhenFalse(t *testing.T) {
	deps = testDeps() // Verbose returns false

	tmp := t.TempDir()
	if err := os.WriteFile(filepath.Join(tmp, "version.yaml"), []byte("major: 0\nminor: 0\npatch: 0\n"), 0644); err != nil {
		t.Fatal(err)
	}
	defer stubGuard(&osGetwd, func() (string, error) {
		return tmp, nil
	})()

	var capturedVars map[string]string
	defer stubGuard(&deps.TaskRunner, taskRunnerFromRunWithVars(func(_, _ string, vars map[string]string) error {
		capturedVars = vars
		return nil
	}))()

	if err := runTestCharts("dev"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if _, ok := capturedVars["VERBOSE_ARG"]; ok {
		t.Error("VERBOSE_ARG should not be set when verbose is false")
	}
}
