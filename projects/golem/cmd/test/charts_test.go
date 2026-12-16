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

// findSubcommand returns the sub-command whose Use field starts with the
// given name, or nil if not found.
func findSubcommand(parent *cobra.Command, name string) *cobra.Command {
	for _, sub := range parent.Commands() {
		if len(sub.Use) >= len(name) && sub.Use[:len(name)] == name {
			return sub
		}
	}
	return nil
}

// golemTmpDir creates a temp dir containing version.yaml for CheckGolemRepo.
func golemTmpDir(t *testing.T) string {
	t.Helper()
	tmp := t.TempDir()
	if err := os.WriteFile(filepath.Join(tmp, "version.yaml"), []byte("major: 0\nminor: 0\npatch: 0\n"), 0644); err != nil {
		t.Fatal(err)
	}
	return tmp
}

// --- Structure tests ---

func TestChartsCmd_Exists(t *testing.T) {
	cmd := newTestTestCmd()
	hcCmd := findSubcommand(cmd, "charts")
	if hcCmd == nil {
		t.Fatal("charts sub-command should exist")
	}
}

func TestChartsCmd_UseField(t *testing.T) {
	cmd := newTestTestCmd()
	hcCmd := findSubcommand(cmd, "charts")
	if hcCmd == nil {
		t.Fatal("charts sub-command not found")
	}
	expected := "charts"
	if hcCmd.Use != expected {
		t.Errorf("expected Use to be %q, got %q", expected, hcCmd.Use)
	}
}

func TestChartsCmd_Descriptions(t *testing.T) {
	cmd := newTestTestCmd()
	hcCmd := findSubcommand(cmd, "charts")
	if hcCmd == nil {
		t.Fatal("charts sub-command not found")
	}
	if hcCmd.Short == "" {
		t.Error("Short should not be empty")
	}
	if hcCmd.Long == "" {
		t.Error("Long should not be empty")
	}
}

func TestChartsCmd_RejectsArgs(t *testing.T) {
	cmd := newTestTestCmd()
	hcCmd := findSubcommand(cmd, "charts")
	if hcCmd == nil {
		t.Fatal("charts sub-command not found")
	}

	if err := hcCmd.Args(hcCmd, []string{}); err != nil {
		t.Errorf("should accept zero args, got error: %v", err)
	}

	tests := []struct {
		name string
		args []string
	}{
		{"one arg", []string{"my-chart"}},
		{"multiple args", []string{"chart-a", "chart-b"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := hcCmd.Args(hcCmd, tt.args); err == nil {
				t.Errorf("should reject %s, but got no error", tt.name)
			}
		})
	}
}

func TestChartsCmd_InheritsClusterFlag(t *testing.T) {
	cmd := newTestTestCmd()
	hcCmd := findSubcommand(cmd, "charts")
	if hcCmd == nil {
		t.Fatal("charts sub-command not found")
	}
	flag := hcCmd.InheritedFlags().Lookup("cluster")
	if flag == nil {
		t.Error("should inherit --cluster from parent")
	}
}

func TestChartsCmd_RunEIsSet(t *testing.T) {
	cmd := newTestTestCmd()
	hcCmd := findSubcommand(cmd, "charts")
	if hcCmd == nil {
		t.Fatal("charts sub-command not found")
	}
	if hcCmd.RunE == nil {
		t.Error("RunE should be set")
	}
}

func TestChartsCmd_NoSubcommands(t *testing.T) {
	cmd := newTestTestCmd()
	hcCmd := findSubcommand(cmd, "charts")
	if hcCmd == nil {
		t.Fatal("charts sub-command not found")
	}
	if len(hcCmd.Commands()) != 0 {
		t.Errorf("charts should have no sub-commands, got %d", len(hcCmd.Commands()))
	}
}

func TestChartsCmd_NoExtraFlags(t *testing.T) {
	cmd := newTestTestCmd()
	hcCmd := findSubcommand(cmd, "charts")
	if hcCmd == nil {
		t.Fatal("charts sub-command not found")
	}
	localFlags := 0
	hcCmd.Flags().VisitAll(func(_ *pflag.Flag) {
		localFlags++
	})
	// Only --namespace, which is forwarded to test-charts as NAMESPACE_ARG.
	if localFlags != 1 || hcCmd.Flags().Lookup("namespace") == nil {
		t.Errorf("charts should have exactly the --namespace local flag, got %d local flags", localFlags)
	}
}

// --- testAllCharts functional tests ---

func TestTestCharts_BulkTest(t *testing.T) {
	tests := []struct {
		name       string
		runVarsErr error
		wantErr    string
	}{
		{
			name: "success",
		},
		{
			name:       "runner error",
			runVarsErr: fmt.Errorf("task failed"),
			wantErr:    "failed to test charts",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			deps = testDeps()
			tmp := golemTmpDir(t)
			defer stubGuard(&tcOsGetwd, func() (string, error) { return tmp, nil })()
			defer stubGuard(&deps.TaskRunner, taskRunnerFromRunWithVars(func(_, _ string, _ map[string]string) error {
				return tt.runVarsErr
			}))()

			err := testAllCharts("test")
			if tt.wantErr != "" {
				if err == nil {
					t.Fatalf("expected error containing %q, got nil", tt.wantErr)
				}
				if !contains(err.Error(), tt.wantErr) {
					t.Fatalf("expected error containing %q, got %q", tt.wantErr, err.Error())
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

func TestTestCharts_GetwdError(t *testing.T) {
	deps = testDeps()
	defer stubGuard(&tcOsGetwd, func() (string, error) {
		return "", fmt.Errorf("getwd failure")
	})()

	err := testAllCharts("dev")
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if !contains(err.Error(), "failed to get working directory") {
		t.Errorf("expected getwd error, got %q", err.Error())
	}
}

func TestTestCharts_ClusterArgPropagated(t *testing.T) {
	deps = testDeps()
	tmp := golemTmpDir(t)
	defer stubGuard(&tcOsGetwd, func() (string, error) { return tmp, nil })()

	var capturedVars map[string]string
	defer stubGuard(&deps.TaskRunner, taskRunnerFromRunWithVars(func(_, _ string, vars map[string]string) error {
		capturedVars = vars
		return nil
	}))()

	if err := testAllCharts("prod"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if capturedVars["CLUSTER_ARG"] != "--cluster prod" {
		t.Errorf("expected CLUSTER_ARG='--cluster prod', got %q", capturedVars["CLUSTER_ARG"])
	}
}

func TestTestCharts_CheckGolemRepoGuard(t *testing.T) {
	deps = testDeps()
	tmp := t.TempDir()
	// No version.yaml — CheckGolemRepo should fail.
	defer stubGuard(&tcOsGetwd, func() (string, error) { return tmp, nil })()

	err := testAllCharts("dev")
	if err == nil {
		t.Fatal("expected error when version.yaml is missing, got nil")
	}
	if !contains(err.Error(), "version.yaml not found") {
		t.Errorf("expected version.yaml error, got %q", err.Error())
	}
}

// --- newChartsCmd execute tests (covers RunE / WrapRunE closure) ---

func TestChartsCmd_ExecuteRunE(t *testing.T) {
	tmp := golemTmpDir(t)
	d := Deps{
		Verbose:    func() bool { return false },
		TaskRunner: taskrunner.NewTestTaskRunner(func(_ string, _ *exec.Cmd) error { return nil }),
	}

	cmd := NewTestCmd(d)
	cmd.SilenceUsage = true
	cmd.SilenceErrors = true

	defer stubGuard(&tcOsGetwd, func() (string, error) { return tmp, nil })()
	defer stubGuard(&newTaskRunnerForCmd, func(_ io.Writer) *taskrunner.TaskRunner {
		return taskRunnerFromRunWithVars(func(_, _ string, _ map[string]string) error { return nil })
	})()

	cmd.SetArgs([]string{"charts", "--cluster", "dev"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestTestCharts_VerbosePropagated(t *testing.T) {
	deps = testDeps()
	deps.Verbose = func() bool { return true }

	tmp := golemTmpDir(t)
	defer stubGuard(&tcOsGetwd, func() (string, error) { return tmp, nil })()

	var capturedVars map[string]string
	defer stubGuard(&deps.TaskRunner, taskRunnerFromRunWithVars(func(_, _ string, vars map[string]string) error {
		capturedVars = vars
		return nil
	}))()

	if err := testAllCharts("dev"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if capturedVars["VERBOSE_ARG"] != "-v" {
		t.Errorf("expected VERBOSE_ARG='-v', got %q", capturedVars["VERBOSE_ARG"])
	}
}
