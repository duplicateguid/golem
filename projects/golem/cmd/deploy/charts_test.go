package deploy

import (
	"fmt"
	"io"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/config"
	"github.com/duplicateguid/golem/projects/golem/internal/taskrunner"
	"github.com/duplicateguid/golem/projects/golem/internal/version"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// findSubcommand returns the sub-command whose Use field starts with the
// given name, or nil if not found. Shared by all test files in this package.
func findSubcommand(parent *cobra.Command, name string) *cobra.Command {
	for _, sub := range parent.Commands() {
		if len(sub.Use) >= len(name) && sub.Use[:len(name)] == name {
			return sub
		}
	}
	return nil
}

func TestChartsCmd_Exists(t *testing.T) {
	cmd := newTestCmd()
	hcCmd := findSubcommand(cmd, "charts")
	if hcCmd == nil {
		t.Fatal("charts sub-command should exist")
	}
}

func TestChartsCmd_UseField(t *testing.T) {
	cmd := newTestCmd()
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
	cmd := newTestCmd()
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
	cmd := newTestCmd()
	hcCmd := findSubcommand(cmd, "charts")
	if hcCmd == nil {
		t.Fatal("charts sub-command not found")
	}
	tests := []struct {
		name string
		args []string
		ok   bool
	}{
		{"zero args", []string{}, true},
		{"one arg", []string{"my-chart"}, false},
		{"multiple args", []string{"chart-a", "chart-b"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := hcCmd.Args(hcCmd, tt.args)
			if tt.ok && err != nil {
				t.Errorf("should accept %s, got error: %v", tt.name, err)
			}
			if !tt.ok && err == nil {
				t.Errorf("should reject %s, got nil error", tt.name)
			}
		})
	}
}

func TestChartsCmd_InheritsClusterFlag(t *testing.T) {
	cmd := newTestCmd()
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
	cmd := newTestCmd()
	hcCmd := findSubcommand(cmd, "charts")
	if hcCmd == nil {
		t.Fatal("charts sub-command not found")
	}
	if hcCmd.RunE == nil {
		t.Error("RunE should be set")
	}
}

func TestChartsCmd_NoSubcommands(t *testing.T) {
	cmd := newTestCmd()
	hcCmd := findSubcommand(cmd, "charts")
	if hcCmd == nil {
		t.Fatal("charts sub-command not found")
	}
	if len(hcCmd.Commands()) != 0 {
		t.Errorf("charts should have no sub-commands, got %d", len(hcCmd.Commands()))
	}
}

func TestChartsCmd_NoExtraFlags(t *testing.T) {
	cmd := newTestCmd()
	hcCmd := findSubcommand(cmd, "charts")
	if hcCmd == nil {
		t.Fatal("charts sub-command not found")
	}
	localFlags := 0
	hcCmd.Flags().VisitAll(func(_ *pflag.Flag) {
		localFlags++
	})
	// --run-helm-tests, --namespace, --create-namespace plus the shared plan
	// flags (--plan, --dry-run).
	if localFlags != 5 {
		t.Errorf("charts should have 5 local flags (--run-helm-tests + namespace flags + plan flags), got %d", localFlags)
	}
}

// hcTestDeps returns Deps wired for helm-charts tests.
func hcTestDeps(vr *version.VersionResult, verErr error) Deps {
	return Deps{
		RunFullBuild: func(*taskrunner.TaskRunner, bool, bool) (string, error) { return "", nil },
		ResolveVersion: func(string) (*version.VersionResult, error) {
			return vr, verErr
		},
		Verbose:      func() bool { return false },
		GenerateSBOM: func() bool { return false },
		ContainerDir: func() string { return "./containers" },
	}
}

func TestDeployAllCharts_BulkInstall(t *testing.T) {
	origDeps := deps
	defer func() { deps = origDeps }()
	deps = hcTestDeps(nil, nil)

	tests := []struct {
		name       string
		runVarsErr error
		wantErr    string
	}{
		{name: "success"},
		{name: "runner error", runVarsErr: fmt.Errorf("task failed"), wantErr: "failed to install charts"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			defer stubGuard(&configGetCluster, func(string) (*config.ClusterConfig, error) {
				return &config.ClusterConfig{Registries: []string{"r"}, KubeContext: "ctx"}, nil
			})()
			defer stubGuard(&hcOsGetwd, func() (string, error) { return "/w", nil })()
			defer stubGuard(&deps.TaskRunner, taskRunnerFromRunWithVars(func(_, _ string, _ map[string]string) error {
				return tt.runVarsErr
			}))()
			defer stubGuard(&hcHasSubdirsFn, func(string) bool { return true })()
			err := deployAllCharts("test", false)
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

func TestDeployAllCharts_ClusterConfigError(t *testing.T) {

	defer stubGuard(&configGetCluster, func(string) (*config.ClusterConfig, error) {
		return nil, fmt.Errorf("cluster not found")
	})()

	err := deployAllCharts("bad", false)
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if !contains(err.Error(), "cluster configuration error") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestDeployAllCharts_GetwdError(t *testing.T) {

	defer stubGuard(&configGetCluster, func(string) (*config.ClusterConfig, error) {
		return &config.ClusterConfig{Registries: []string{"r"}, KubeContext: "ctx"}, nil
	})()
	defer stubGuard(&hcOsGetwd, func() (string, error) { return "", fmt.Errorf("no cwd") })()

	err := deployAllCharts("test", false)
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if !contains(err.Error(), "failed to get working directory") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestDeployAllCharts_DropInVarsPropagated(t *testing.T) {
	var capturedVars map[string]string

	origDeps := deps
	defer func() { deps = origDeps }()
	deps = hcTestDeps(nil, nil)

	defer stubGuard(&configGetCluster, func(string) (*config.ClusterConfig, error) {
		return &config.ClusterConfig{Registries: []string{"r"}, KubeContext: "my-ctx"}, nil
	})()
	defer stubGuard(&hcOsGetwd, func() (string, error) { return "/w", nil })()
	defer stubGuard(&deps.TaskRunner, taskRunnerFromRunWithVars(func(_ string, task string, vars map[string]string) error {
		if task == "install-charts" {
			capturedVars = vars
		}
		return nil
	}))()
	defer stubGuard(&hcHasSubdirsFn, func(string) bool { return true })()

	if err := deployAllCharts("my-cluster", false); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if capturedVars["CLUSTER_ARG"] != "--cluster my-cluster" {
		t.Errorf("expected CLUSTER_ARG=%q, got %q", "--cluster my-cluster", capturedVars["CLUSTER_ARG"])
	}
	if capturedVars["CLUSTER"] != "my-cluster" {
		t.Errorf("expected CLUSTER=%q, got %q", "my-cluster", capturedVars["CLUSTER"])
	}
	if capturedVars["KUBE_CONTEXT_ARG"] != "--kube-context my-ctx" {
		t.Errorf("expected KUBE_CONTEXT_ARG=%q, got %q", "--kube-context my-ctx", capturedVars["KUBE_CONTEXT_ARG"])
	}
}

func TestChartsCmd_RunE_CallsDeployAllCharts(t *testing.T) {
	d := hcTestDeps(nil, nil)
	cmd := NewDeployCmd(d)
	hcCmd := findSubcommand(cmd, "charts")
	if hcCmd == nil {
		t.Fatal("charts sub-command not found")
	}

	defer stubGuard(&configGetCluster, func(string) (*config.ClusterConfig, error) {
		return &config.ClusterConfig{Registries: []string{"r"}, KubeContext: "ctx"}, nil
	})()
	defer stubGuard(&hcOsGetwd, func() (string, error) { return "/w", nil })()
	defer stubGuard(&newTaskRunnerForCmd, func(_ io.Writer) *taskrunner.TaskRunner {
		return taskRunnerFromRunWithVars(func(_, _ string, _ map[string]string) error { return nil })
	})()
	defer stubGuard(&hcHasSubdirsFn, func(string) bool { return true })()
	// RunE is driven directly, so the root PersistentPreRunE that defaults
	// --cluster never runs; set the value it would have resolved.
	defer stubGuard(&cluster, "test")()

	err := hcCmd.RunE(hcCmd, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestDeployAllCharts_RunTests(t *testing.T) {
	testChartsCalled := false
	var capturedTestVars map[string]string

	origDeps := deps
	defer func() { deps = origDeps }()
	deps = hcTestDeps(nil, nil)

	defer stubGuard(&configGetCluster, func(string) (*config.ClusterConfig, error) {
		return &config.ClusterConfig{Registries: []string{"r"}, KubeContext: "ctx"}, nil
	})()
	defer stubGuard(&hcOsGetwd, func() (string, error) { return "/w", nil })()
	defer stubGuard(&deps.TaskRunner, taskRunnerFromRunWithVars(func(_, task string, vars map[string]string) error {
		if task == "test-charts" {
			testChartsCalled = true
			capturedTestVars = vars
		}
		return nil
	}))()
	defer stubGuard(&hcHasSubdirsFn, func(string) bool { return true })()

	if err := deployAllCharts("test", true); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !testChartsCalled {
		t.Error("expected test-charts to run when runTests=true")
	}
	if capturedTestVars["CLUSTER_ARG"] != "--cluster test" {
		t.Errorf("expected CLUSTER_ARG='--cluster test', got %q", capturedTestVars["CLUSTER_ARG"])
	}
	if capturedTestVars["CLUSTER"] != "test" {
		t.Errorf("expected CLUSTER='test', got %q", capturedTestVars["CLUSTER"])
	}
}

func TestDeployAllCharts_NoRunTests(t *testing.T) {
	testChartsCalled := false

	origDeps := deps
	defer func() { deps = origDeps }()
	deps = hcTestDeps(nil, nil)

	defer stubGuard(&configGetCluster, func(string) (*config.ClusterConfig, error) {
		return &config.ClusterConfig{Registries: []string{"r"}, KubeContext: "ctx"}, nil
	})()
	defer stubGuard(&hcOsGetwd, func() (string, error) { return "/w", nil })()
	defer stubGuard(&deps.TaskRunner, taskRunnerFromRunWithVars(func(_, task string, _ map[string]string) error {
		if task == "test-charts" {
			testChartsCalled = true
		}
		return nil
	}))()
	defer stubGuard(&hcHasSubdirsFn, func(string) bool { return true })()

	if err := deployAllCharts("test", false); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if testChartsCalled {
		t.Error("expected test-charts to be skipped when runTests=false")
	}
}

func TestDeployAllCharts_VerbosePropagated(t *testing.T) {
	var capturedCalls []struct {
		task string
		vars map[string]string
	}

	origDeps := deps
	defer func() { deps = origDeps }()
	deps = hcTestDeps(nil, nil)
	deps.Verbose = func() bool { return true }

	defer stubGuard(&configGetCluster, func(string) (*config.ClusterConfig, error) {
		return &config.ClusterConfig{Registries: []string{"r"}, KubeContext: "ctx"}, nil
	})()
	defer stubGuard(&hcOsGetwd, func() (string, error) { return "/w", nil })()
	defer stubGuard(&deps.TaskRunner, taskRunnerFromRunWithVars(func(_ string, task string, vars map[string]string) error {
		capturedCalls = append(capturedCalls, struct {
			task string
			vars map[string]string
		}{task, vars})
		return nil
	}))()
	defer stubGuard(&hcHasSubdirsFn, func(string) bool { return true })()

	if err := deployAllCharts("test", true); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(capturedCalls) < 2 {
		t.Fatalf("expected at least 2 taskrunner calls, got %d", len(capturedCalls))
	}
	if capturedCalls[0].vars["VERBOSE_ARG"] != "-v" {
		t.Errorf("expected VERBOSE_ARG='-v' on install-charts, got %q", capturedCalls[0].vars["VERBOSE_ARG"])
	}
	if capturedCalls[1].vars["VERBOSE_ARG"] != "-v" {
		t.Errorf("expected VERBOSE_ARG='-v' on test-charts, got %q", capturedCalls[1].vars["VERBOSE_ARG"])
	}
}

func TestDeployAllCharts_NoVerboseOmitsVariable(t *testing.T) {
	var capturedVars map[string]string

	origDeps := deps
	defer func() { deps = origDeps }()
	deps = hcTestDeps(nil, nil)
	deps.Verbose = func() bool { return false }

	defer stubGuard(&configGetCluster, func(string) (*config.ClusterConfig, error) {
		return &config.ClusterConfig{Registries: []string{"r"}, KubeContext: "ctx"}, nil
	})()
	defer stubGuard(&hcOsGetwd, func() (string, error) { return "/w", nil })()
	defer stubGuard(&deps.TaskRunner, taskRunnerFromRunWithVars(func(_ string, _ string, vars map[string]string) error {
		capturedVars = vars
		return nil
	}))()
	defer stubGuard(&hcHasSubdirsFn, func(string) bool { return true })()

	if err := deployAllCharts("test", false); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if _, exists := capturedVars["VERBOSE_ARG"]; exists {
		t.Errorf("expected VERBOSE_ARG to be absent when verbose is false, but got %q", capturedVars["VERBOSE_ARG"])
	}
}

func TestChartsCmd_HasRunHelmTestsFlag(t *testing.T) {
	cmd := newTestCmd()
	hcCmd := findSubcommand(cmd, "charts")
	if hcCmd == nil {
		t.Fatal("charts sub-command not found")
	}
	f := hcCmd.Flags().Lookup("run-helm-tests")
	if f == nil {
		t.Fatal("should have --run-helm-tests flag")
	}
	if f.DefValue != "false" {
		t.Errorf("expected --run-helm-tests default to be 'false', got %q", f.DefValue)
	}
}

// ---------- No-charts skip tests ----------

func TestDeployAllCharts_SkipsWhenNoCharts(t *testing.T) {
	chartsCalled := false

	defer stubGuard(&configGetCluster, func(string) (*config.ClusterConfig, error) {
		return &config.ClusterConfig{Registries: []string{"r"}, KubeContext: "ctx"}, nil
	})()
	defer stubGuard(&hcOsGetwd, func() (string, error) { return "/w", nil })()
	defer stubGuard(&deps.TaskRunner, taskRunnerFromRunWithVars(func(_, _ string, _ map[string]string) error {
		chartsCalled = true
		return nil
	}))()
	defer stubGuard(&hcHasSubdirsFn, func(string) bool { return false })()

	if err := deployAllCharts("test", true); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if chartsCalled {
		t.Error("expected chart tasks to be skipped when no charts exist")
	}
}
