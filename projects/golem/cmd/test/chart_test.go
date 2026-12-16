package test

import (
	"bytes"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/config"
	"github.com/duplicateguid/golem/projects/golem/internal/taskrunner"
)

// --- Structure tests ---

func TestChartCmd_Exists(t *testing.T) {
	cmd := newChartCmd()
	if cmd == nil {
		t.Fatal("newChartCmd should return a non-nil command")
	}
}

func TestChartCmd_UseField(t *testing.T) {
	cmd := newChartCmd()
	expected := "chart <name>"
	if cmd.Use != expected {
		t.Errorf("expected Use to be %q, got %q", expected, cmd.Use)
	}
}

func TestChartCmd_ExactArgs(t *testing.T) {
	tests := []struct {
		name    string
		args    []string
		wantErr bool
	}{
		{"zero args rejected", []string{}, true},
		{"one arg accepted", []string{"my-chart"}, false},
		{"two args rejected", []string{"a", "b"}, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cmd := newChartCmd()
			err := cmd.Args(cmd, tt.args)
			if tt.wantErr && err == nil {
				t.Errorf("expected error for args %v, got nil", tt.args)
			}
			if !tt.wantErr && err != nil {
				t.Errorf("unexpected error for args %v: %v", tt.args, err)
			}
		})
	}
}

func TestChartCmd_Flags(t *testing.T) {
	cmd := newChartCmd()

	timeoutFlag := cmd.Flags().Lookup("timeout")
	if timeoutFlag == nil {
		t.Fatal("should have --timeout flag")
	}
	if timeoutFlag.DefValue != "5m" {
		t.Errorf("expected --timeout default to be '5m', got %q", timeoutFlag.DefValue)
	}

	filterFlag := cmd.Flags().Lookup("filter")
	if filterFlag == nil {
		t.Fatal("should have --filter flag")
	}
	if filterFlag.Value.Type() != "stringSlice" {
		t.Errorf("expected --filter type to be stringSlice, got %q", filterFlag.Value.Type())
	}

	overridesFlag := cmd.Flags().Lookup("overrides")
	if overridesFlag != nil {
		t.Error("should not have --overrides flag")
	}
}

func TestChartCmd_HelpIncludesFilter(t *testing.T) {
	cmd := newChartCmd()
	var output bytes.Buffer
	cmd.SetOut(&output)
	cmd.SetArgs([]string{"--help"})

	if err := cmd.Execute(); err != nil {
		t.Fatalf("unexpected help error: %v", err)
	}
	if !strings.Contains(output.String(), "--filter") {
		t.Fatalf("expected help to document --filter, got: %s", output.String())
	}
}

func TestChartCmd_InheritsClusterFlag(t *testing.T) {
	cmd := newTestTestCmd()
	chartCmd := findSubcommand(cmd, "chart")
	if chartCmd == nil {
		t.Fatal("chart sub-command not found")
	}
	flag := chartCmd.InheritedFlags().Lookup("cluster")
	if flag == nil {
		t.Error("should inherit --cluster from parent")
	}
}

func TestChartCmd_Descriptions(t *testing.T) {
	cmd := newChartCmd()
	if cmd.Short == "" {
		t.Error("Short should not be empty")
	}
	if cmd.Long == "" {
		t.Error("Long should not be empty")
	}
}

// --- testHelmChart functional tests ---

func TestTestHelmChart_Success(t *testing.T) {
	tests := []struct {
		name            string
		chartName       string
		timeout         string
		clusterName     string
		wantKubeContext bool
		wantTimeout     string
	}{
		{
			name:            "with explicit cluster",
			chartName:       "my-app",
			timeout:         "5m",
			clusterName:     "staging",
			wantKubeContext: true,
			wantTimeout:     "5m",
		},
		{
			name:            "cluster resolved from active-cluster rather than typed",
			chartName:       "my-app",
			timeout:         "5m",
			clusterName:     "staging",
			wantKubeContext: true,
			wantTimeout:     "5m",
		},
		{
			name:            "custom timeout",
			chartName:       "my-app",
			timeout:         "10m",
			clusterName:     "staging",
			wantKubeContext: true,
			wantTimeout:     "10m",
		},
		{
			name:            "never delegates logs to helm --logs",
			chartName:       "my-app",
			timeout:         "5m",
			clusterName:     "staging",
			wantKubeContext: true,
			wantTimeout:     "5m",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var capturedArgs []string

			defer stubGuard(&tscOsGetwd, func() (string, error) { return "/work", nil })()
			defer stubGuard(&tscConfigGetCluster, func(string) (*config.ClusterConfig, error) {
				return &config.ClusterConfig{KubeContext: "test-ctx"}, nil
			})()
			defer stubGuard(&tscExecCommand, func(name string, args ...string) *exec.Cmd {
				capturedArgs = append([]string{name}, args...)
				return exec.Command("echo", "mock")
			})()
			deps = testDeps()
			defer stubGuard(&deps.TaskRunner, taskrunner.NewTestTaskRunner(func(_ string, _ *exec.Cmd) error {
				return nil
			}))()

			err := testHelmChart(tt.chartName, tt.timeout, tt.clusterName, "")
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			joined := strings.Join(capturedArgs, " ")

			if tt.wantKubeContext {
				if !contains(joined, "--kube-context test-ctx") {
					t.Errorf("expected --kube-context in helm args, got: %s", joined)
				}
			} else {
				if contains(joined, "--kube-context") {
					t.Errorf("did not expect --kube-context in helm args, got: %s", joined)
				}
			}

			expectedTimeout := "--timeout " + tt.wantTimeout
			if !contains(joined, expectedTimeout) {
				t.Errorf("expected %q in helm args, got: %s", expectedTimeout, joined)
			}

			if contains(joined, "--logs") {
				t.Errorf("golem collects test logs itself; did not expect --logs in helm args, got: %s", joined)
			}
		})
	}
}

func TestTestHelmChart_Errors(t *testing.T) {
	tests := []struct {
		name       string
		getwdErr   error
		clusterErr error
		runErr     error
		wantErr    string
	}{
		{
			name:     "getwd error",
			getwdErr: fmt.Errorf("getwd failure"),
			wantErr:  "failed to get working directory",
		},
		{
			name:       "cluster config error",
			clusterErr: fmt.Errorf("cluster not found"),
			wantErr:    "cluster configuration error",
		},
		{
			name:    "helm execution error",
			runErr:  fmt.Errorf("helm test failed"),
			wantErr: "helm test failed",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			defer stubGuard(&tscOsGetwd, func() (string, error) {
				if tt.getwdErr != nil {
					return "", tt.getwdErr
				}
				return "/work", nil
			})()
			defer stubGuard(&tscConfigGetCluster, func(string) (*config.ClusterConfig, error) {
				if tt.clusterErr != nil {
					return nil, tt.clusterErr
				}
				return &config.ClusterConfig{KubeContext: "ctx"}, nil
			})()
			defer stubGuard(&tscExecCommand, func(name string, args ...string) *exec.Cmd {
				return exec.Command("echo", "mock")
			})()
			deps = testDeps()
			defer stubGuard(&deps.TaskRunner, taskrunner.NewTestTaskRunner(func(_ string, _ *exec.Cmd) error {
				return tt.runErr
			}))()

			err := testHelmChart("my-app", "5m", "test", "")
			if err == nil {
				t.Fatalf("expected error containing %q, got nil", tt.wantErr)
			}
			if !contains(err.Error(), tt.wantErr) {
				t.Fatalf("expected error containing %q, got %q", tt.wantErr, err.Error())
			}
		})
	}
}

// --- newChartCmd execute tests (covers RunE / WrapRunE closure) ---

func TestChartCmd_ExecuteRunE(t *testing.T) {
	tests := []struct {
		name string
		args []string
	}{
		{"default cluster", []string{"chart", "my-app", "--cluster", "dev"}},
		{"explicit cluster", []string{"chart", "my-app", "--cluster", "staging"}},
		{"custom timeout", []string{"chart", "my-app", "--cluster", "dev", "--timeout", "10m"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := Deps{
				Verbose:    func() bool { return false },
				TaskRunner: taskrunner.NewTestTaskRunner(func(_ string, _ *exec.Cmd) error { return nil }),
			}

			cmd := NewTestCmd(d)
			cmd.SilenceUsage = true
			cmd.SilenceErrors = true

			defer stubGuard(&tscOsGetwd, func() (string, error) { return "/work", nil })()
			defer stubGuard(&tscConfigGetCluster, func(string) (*config.ClusterConfig, error) {
				return &config.ClusterConfig{KubeContext: "test-ctx"}, nil
			})()
			defer stubGuard(&tscExecCommand, func(name string, args ...string) *exec.Cmd {
				return exec.Command("echo", "mock")
			})()
			defer stubGuard(&newTaskRunnerForCmd, func(_ io.Writer) *taskrunner.TaskRunner {
				return taskrunner.NewTestTaskRunner(func(_ string, _ *exec.Cmd) error { return nil })
			})()

			cmd.SetArgs(tt.args)
			if err := cmd.Execute(); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

// TestTestHelmChartRefusesClusterWithNoKubeContext covers the guard that keeps
// `helm test` from running against the ambient kubeconfig context.
//
// This matters more here than on the install path, not less. `helm test` runs a
// release's test pods and golem then streams their logs, so a run against
// the wrong cluster produces plausible, well-formed passing output. It does not
// look like a failure; it looks like a pass. Refusing before helm is invoked is
// the only outcome that cannot be misread.
func TestTestHelmChartRefusesClusterWithNoKubeContext(t *testing.T) {
	var helmInvoked bool

	defer stubGuard(&tscOsGetwd, func() (string, error) { return "/work", nil })()
	defer stubGuard(&tscConfigGetCluster, func(string) (*config.ClusterConfig, error) {
		// Defined, with registries, and carrying no kube-context.
		return &config.ClusterConfig{Registries: []string{"reg:5000"}}, nil
	})()
	defer stubGuard(&tscExecCommand, func(name string, args ...string) *exec.Cmd {
		helmInvoked = true
		return exec.Command("echo", "mock")
	})()
	deps = testDeps()
	defer stubGuard(&deps.TaskRunner, taskrunner.NewTestTaskRunner(func(_ string, _ *exec.Cmd) error {
		return nil
	}))()

	err := testHelmChart("my-app", "5m", "headless", "")
	if err == nil {
		t.Fatal("expected a cluster with no kube-context to be refused, got success")
	}
	if !contains(err.Error(), `cluster "headless" has no kube-context configured`) {
		t.Fatalf("error = %q, want it to name the missing kube-context", err.Error())
	}
	if !contains(err.Error(), "my-app") {
		t.Errorf("error should name the chart it refused to test, got: %q", err.Error())
	}
	if helmInvoked {
		t.Error("helm must not be invoked when the target cannot be determined")
	}
}

func TestTestHelmChart_KubeContextPropagated(t *testing.T) {
	var capturedArgs []string

	defer stubGuard(&tscOsGetwd, func() (string, error) { return "/work", nil })()
	defer stubGuard(&tscConfigGetCluster, func(string) (*config.ClusterConfig, error) {
		return &config.ClusterConfig{KubeContext: "prod-context"}, nil
	})()
	defer stubGuard(&tscExecCommand, func(name string, args ...string) *exec.Cmd {
		capturedArgs = append([]string{name}, args...)
		return exec.Command("echo", "mock")
	})()
	deps = testDeps()
	defer stubGuard(&deps.TaskRunner, taskrunner.NewTestTaskRunner(func(_ string, _ *exec.Cmd) error {
		return nil
	}))()

	if err := testHelmChart("my-app", "5m", "prod", ""); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	joined := strings.Join(capturedArgs, " ")
	if !contains(joined, "--kube-context prod-context") {
		t.Errorf("expected --kube-context prod-context in helm args, got: %s", joined)
	}
}

func TestTestHelmChart_FiltersPropagated(t *testing.T) {
	var capturedArgs []string

	defer stubGuard(&tscOsGetwd, func() (string, error) { return "/work", nil })()
	defer stubGuard(&tscExecCommand, func(name string, args ...string) *exec.Cmd {
		capturedArgs = append([]string{name}, args...)
		return exec.Command("echo", "mock")
	})()
	deps = testDeps()
	defer stubGuard(&deps.TaskRunner, taskrunner.NewTestTaskRunner(func(_ string, _ *exec.Cmd) error {
		return nil
	}))()

	if err := testHelmChart("my-app", "5m", "", "",
		"name=smoke-tests", "name=regression-tests"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	joined := strings.Join(capturedArgs, " ")
	for _, filter := range []string{"name=smoke-tests", "name=regression-tests"} {
		if !contains(joined, "--filter "+filter) {
			t.Fatalf("expected %q in helm args, got: %s", filter, joined)
		}
	}
}

func TestTestHelmChart_VerboseAddsDebugFlag(t *testing.T) {
	origVerbose := taskrunner.IsVerbose()
	t.Cleanup(func() { taskrunner.SetVerbose(origVerbose) })
	taskrunner.SetVerbose(true)

	var capturedArgs []string
	workDir := t.TempDir()

	defer stubGuard(&tscOsGetwd, func() (string, error) { return workDir, nil })()
	defer stubGuard(&tscExecCommand, func(name string, args ...string) *exec.Cmd {
		capturedArgs = append([]string{name}, args...)
		return exec.Command("echo", "mock")
	})()
	deps = testDeps()
	defer stubGuard(&deps.TaskRunner, taskrunner.NewTestTaskRunner(func(_ string, _ *exec.Cmd) error {
		return nil
	}))()

	if err := testHelmChart("my-app", "5m", "", ""); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if joined := strings.Join(capturedArgs, " "); !contains(joined, "--debug") {
		t.Fatalf("expected helm args to contain --debug, got: %s", joined)
	}
}
