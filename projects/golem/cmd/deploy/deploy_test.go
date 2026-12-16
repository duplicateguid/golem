package deploy

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/builder"
	"github.com/duplicateguid/golem/projects/golem/internal/config"
	"github.com/duplicateguid/golem/projects/golem/internal/pipeline"
	"github.com/duplicateguid/golem/projects/golem/internal/taskrunner"
	"github.com/duplicateguid/golem/projects/golem/internal/version"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// testDeps returns a minimal Deps suitable for unit tests that only inspect
// the command tree (flags, descriptions, sub-commands). None of the injected
// functions will be called during these tests.
func testDeps() Deps {
	return Deps{
		RunFullBuild:      func(*taskrunner.TaskRunner, bool, bool) (string, error) { return "", nil },
		ResolveVersion:    func(string) (*version.VersionResult, error) { return nil, nil },
		GetPrereleaseName: func() string { return "" },
		Verbose:           func() bool { return false },
		GenerateSBOM:      func() bool { return false },
		ContainerDir:      func() string { return "./containers" },
		TaskRunner:        taskrunner.NewTestTaskRunner(func(_ string, _ *exec.Cmd) error { return nil }),
	}
}

func newTestCmd() *cobra.Command {
	return NewDeployCmd(testDeps())
}

func TestDeployCmd_Exists(t *testing.T) {
	cmd := newTestCmd()
	if cmd == nil {
		t.Error("NewDeployCmd should return a non-nil command")
	}
}

func TestDeployCmd_UseField(t *testing.T) {
	cmd := newTestCmd()
	if cmd.Use != "deploy" {
		t.Errorf("expected Use to be 'deploy', got %q", cmd.Use)
	}
}

func TestDeployCmd_ShortDescription(t *testing.T) {
	cmd := newTestCmd()
	if cmd.Short == "" {
		t.Error("Short should not be empty")
	}
}

func TestDeployCmd_LongDescription(t *testing.T) {
	cmd := newTestCmd()
	if cmd.Long == "" {
		t.Error("Long should not be empty")
	}
}

func TestDeployCmd_HasClusterFlag(t *testing.T) {
	cmd := newTestCmd()
	flag := cmd.PersistentFlags().Lookup("cluster")
	if flag == nil {
		t.Fatal("should have a --cluster persistent flag")
	}
	if flag.DefValue != "" {
		t.Errorf("expected --cluster default to be empty, got %q", flag.DefValue)
	}
}

func TestDeployCmd_ClusterFlagType(t *testing.T) {
	cmd := newTestCmd()
	flag := cmd.PersistentFlags().Lookup("cluster")
	if flag == nil {
		t.Fatal("--cluster flag not found")
	}
	if flag.Value.Type() != "string" {
		t.Errorf("expected --cluster to be string, got %q", flag.Value.Type())
	}
}

func TestDeployCmd_HasSkipValidationFlag(t *testing.T) {
	cmd := newTestCmd()
	flag := cmd.Flags().Lookup("skip-validation")
	if flag == nil {
		t.Fatal("should have a --skip-validation flag")
	}
	if flag.DefValue != "false" {
		t.Errorf("expected --skip-validation default to be 'false', got %q", flag.DefValue)
	}
}

func TestDeployCmd_SkipValidationFlagType(t *testing.T) {
	cmd := newTestCmd()
	flag := cmd.Flags().Lookup("skip-validation")
	if flag == nil {
		t.Fatal("--skip-validation flag not found")
	}
	if flag.Value.Type() != "bool" {
		t.Errorf("expected --skip-validation to be bool, got %q", flag.Value.Type())
	}
}

func TestDeployCmd_PersistentPreRunIsSet(t *testing.T) {
	cmd := newTestCmd()
	if cmd.PersistentPreRunE == nil {
		t.Error("PersistentPreRunE should be set")
	}
}

func TestDeployCmd_RunIsSet(t *testing.T) {
	cmd := newTestCmd()
	if cmd.RunE == nil {
		t.Error("RunE should be set")
	}
}

// stubGuard saves and restores a package-level function variable. It returns
// a cleanup func that the caller should defer.
func stubGuard[T any](target *T, replacement T) func() {
	orig := *target
	*target = replacement
	return func() { *target = orig }
}

// taskRunnerFromRunWithVars creates a test TaskRunner from a high-level stub
// that receives (dir, taskName, vars). Replaces the old taskrunnerRunWithVars
// package-level variable in tests.
func taskRunnerFromRunWithVars(fn func(dir, task string, vars map[string]string) error) *taskrunner.TaskRunner {
	return taskrunner.NewTestTaskRunnerFromRunWithVars(fn)
}

// taskRunnerFromRun creates a test TaskRunner from a stub that receives
// (dir, taskName). Replaces the old taskrunnerRun variable in tests.
func taskRunnerFromRun(fn func(dir, task string) error) *taskrunner.TaskRunner {
	return taskrunner.NewTestTaskRunnerFromRun(fn)
}

func TestRunFullDeploy(t *testing.T) {

	makeDeps := func(buildErr error, semver string, vr *version.VersionResult, verErr error) Deps {
		return Deps{
			RunFullBuild: func(_ *taskrunner.TaskRunner, skipVal, sbom bool) (string, error) {
				return semver, buildErr
			},
			ResolveVersion: func(string) (*version.VersionResult, error) {
				return vr, verErr
			},
			GetPrereleaseName: func() string { return "" },
			Verbose:           func() bool { return false },
			GenerateSBOM:      func() bool { return false },
			ContainerDir:      func() string { return "./containers" },
		}
	}

	tests := []struct {
		name        string
		clusterName string
		skipVal     bool
		deps        Deps
		getCfg      func(string) (*config.ClusterConfig, error)
		getwd       func() (string, error)
		pushAll     func(string, string, string, string, string, builder.PushOptions) error
		runVars     func(string, string, map[string]string) error
		wantErr     string
	}{
		{
			name:        "happy path release",
			clusterName: "prod",
			deps: makeDeps(nil, "1.0.0", &version.VersionResult{
				VersionTag: "1.0.0", IsRelease: true,
			}, nil),
			getCfg: func(string) (*config.ClusterConfig, error) {
				return &config.ClusterConfig{
					Registries:  []string{"reg1.example.com"},
					KubeContext: "prod-ctx",
				}, nil
			},
			getwd:   func() (string, error) { return "/work", nil },
			pushAll: func(_, _, _, _, _ string, _ builder.PushOptions) error { return nil },
			runVars: func(_, _ string, _ map[string]string) error { return nil },
		},
		{
			name:        "happy path prerelease",
			clusterName: "staging",
			deps: makeDeps(nil, "1.0.0-beta.1", &version.VersionResult{
				VersionTag: "1.0.0-beta.1", IsRelease: false,
			}, nil),
			getCfg: func(string) (*config.ClusterConfig, error) {
				return &config.ClusterConfig{
					Registries:  []string{"reg.staging.com"},
					KubeContext: "staging-ctx",
				}, nil
			},
			getwd:   func() (string, error) { return "/work", nil },
			pushAll: func(_, _, _, _, _ string, _ builder.PushOptions) error { return nil },
			runVars: func(_, _ string, _ map[string]string) error { return nil },
		},
		{
			name:        "cluster config error",
			clusterName: "unknown",
			deps:        makeDeps(nil, "", nil, nil),
			getCfg: func(string) (*config.ClusterConfig, error) {
				return nil, fmt.Errorf("cluster not found")
			},
			getwd:   func() (string, error) { return "/work", nil },
			pushAll: func(_, _, _, _, _ string, _ builder.PushOptions) error { return nil },
			runVars: func(_, _ string, _ map[string]string) error { return nil },
			wantErr: "cluster configuration error",
		},
		{
			name:        "build error",
			clusterName: "prod",
			deps:        makeDeps(fmt.Errorf("compile failed"), "", nil, nil),
			getCfg: func(string) (*config.ClusterConfig, error) {
				return &config.ClusterConfig{
					Registries:  []string{"reg1.example.com"},
					KubeContext: "prod-ctx",
				}, nil
			},
			getwd:   func() (string, error) { return "/work", nil },
			pushAll: func(_, _, _, _, _ string, _ builder.PushOptions) error { return nil },
			runVars: func(_, _ string, _ map[string]string) error { return nil },
			wantErr: "build failed",
		},
		{
			name:        "getwd error",
			clusterName: "prod",
			deps: makeDeps(nil, "1.0.0", &version.VersionResult{
				VersionTag: "1.0.0", IsRelease: true,
			}, nil),
			getCfg: func(string) (*config.ClusterConfig, error) {
				return &config.ClusterConfig{
					Registries:  []string{"reg1.example.com"},
					KubeContext: "prod-ctx",
				}, nil
			},
			getwd:   func() (string, error) { return "", fmt.Errorf("no cwd") },
			pushAll: func(_, _, _, _, _ string, _ builder.PushOptions) error { return nil },
			runVars: func(_, _ string, _ map[string]string) error { return nil },
			wantErr: "failed to get working directory",
		},
		{
			name:        "version resolve error",
			clusterName: "prod",
			deps:        makeDeps(nil, "1.0.0", nil, fmt.Errorf("git error")),
			getCfg: func(string) (*config.ClusterConfig, error) {
				return &config.ClusterConfig{
					Registries:  []string{"reg1.example.com"},
					KubeContext: "prod-ctx",
				}, nil
			},
			getwd:   func() (string, error) { return "/work", nil },
			pushAll: func(_, _, _, _, _ string, _ builder.PushOptions) error { return nil },
			runVars: func(_, _ string, _ map[string]string) error { return nil },
			wantErr: "failed to compute version",
		},
		{
			name:        "push error",
			clusterName: "prod",
			deps: makeDeps(nil, "1.0.0", &version.VersionResult{
				VersionTag: "1.0.0", IsRelease: true,
			}, nil),
			getCfg: func(string) (*config.ClusterConfig, error) {
				return &config.ClusterConfig{
					Registries:  []string{"reg1.example.com"},
					KubeContext: "prod-ctx",
				}, nil
			},
			getwd:   func() (string, error) { return "/work", nil },
			pushAll: func(_, _, _, _, _ string, _ builder.PushOptions) error { return fmt.Errorf("push timeout") },
			runVars: func(_, _ string, _ map[string]string) error { return nil },
			wantErr: "failed to push images",
		},
		{
			name:        "install charts error",
			clusterName: "prod",
			deps: makeDeps(nil, "1.0.0", &version.VersionResult{
				VersionTag: "1.0.0", IsRelease: true,
			}, nil),
			getCfg: func(string) (*config.ClusterConfig, error) {
				return &config.ClusterConfig{
					Registries:  []string{"reg1.example.com"},
					KubeContext: "prod-ctx",
				}, nil
			},
			getwd:   func() (string, error) { return "/work", nil },
			pushAll: func(_, _, _, _, _ string, _ builder.PushOptions) error { return nil },
			runVars: func(_, _ string, _ map[string]string) error { return fmt.Errorf("helm failed") },
			wantErr: "failed to install charts",
		},
		{
			name:        "multi-registry push",
			clusterName: "dev",
			deps: makeDeps(nil, "2.0.0", &version.VersionResult{
				VersionTag: "2.0.0", IsRelease: true,
			}, nil),
			getCfg: func(string) (*config.ClusterConfig, error) {
				return &config.ClusterConfig{
					Registries:  []string{"reg1.example.com", "reg2.example.com", "reg3.example.com"},
					KubeContext: "dev-ctx",
				}, nil
			},
			getwd:   func() (string, error) { return "/work", nil },
			pushAll: func(_, _, _, _, _ string, _ builder.PushOptions) error { return nil },
			runVars: func(_, _ string, _ map[string]string) error { return nil },
		},
		{
			name:        "multi-registry push fails on second",
			clusterName: "dev",
			deps: makeDeps(nil, "2.0.0", &version.VersionResult{
				VersionTag: "2.0.0", IsRelease: true,
			}, nil),
			getCfg: func(string) (*config.ClusterConfig, error) {
				return &config.ClusterConfig{
					Registries:  []string{"reg1.example.com", "reg2.example.com"},
					KubeContext: "dev-ctx",
				}, nil
			},
			getwd: func() (string, error) { return "/work", nil },
			pushAll: func() func(string, string, string, string, string, builder.PushOptions) error {
				calls := 0
				return func(_, _, _, _, _ string, _ builder.PushOptions) error {
					calls++
					if calls == 2 {
						return fmt.Errorf("reg2 unreachable")
					}
					return nil
				}
			}(),
			runVars: func(_, _ string, _ map[string]string) error { return nil },
			wantErr: "failed to push images",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			defer stubGuard(&configGetCluster, tt.getCfg)()
			defer stubGuard(&osGetwd, tt.getwd)()
			defer stubGuard(&builderPushAll, tt.pushAll)()
			defer stubGuard(&deps.TaskRunner, taskRunnerFromRunWithVars(tt.runVars))()
			defer stubGuard(&hasSubdirsFn, func(string) bool { return true })()

			err := runFullDeploy(tt.deps, tt.clusterName, tt.skipVal, false)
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

func TestRunFullDeploy_SkipValidationPropagated(t *testing.T) {
	var capturedSkipVal bool
	d := Deps{
		RunFullBuild: func(_ *taskrunner.TaskRunner, skipVal, _ bool) (string, error) {
			capturedSkipVal = skipVal
			return "1.0.0", nil
		},
		ResolveVersion: func(string) (*version.VersionResult, error) {
			return &version.VersionResult{VersionTag: "1.0.0", IsRelease: true}, nil
		},
		GetPrereleaseName: func() string { return "" },
		Verbose:           func() bool { return false },
		GenerateSBOM:      func() bool { return false },
		ContainerDir:      func() string { return "./containers" },
	}

	defer stubGuard(&configGetCluster, func(string) (*config.ClusterConfig, error) {
		return &config.ClusterConfig{Registries: []string{"r"}, KubeContext: "ctx"}, nil
	})()
	defer stubGuard(&osGetwd, func() (string, error) { return "/w", nil })()
	defer stubGuard(&builderPushAll, func(_, _, _, _, _ string, _ builder.PushOptions) error { return nil })()
	defer stubGuard(&deps.TaskRunner, taskRunnerFromRunWithVars(func(_, _ string, _ map[string]string) error { return nil }))()
	defer stubGuard(&hasSubdirsFn, func(string) bool { return true })()

	if err := runFullDeploy(d, "test", true, false); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !capturedSkipVal {
		t.Error("expected skipValidation=true to be propagated to RunFullBuild")
	}
}

func TestRunFullDeploy_ReleaseTagSelection(t *testing.T) {
	tests := []struct {
		name      string
		isRelease bool
		wantTag   string
	}{
		{"release gets empty", true, ""},
		{"prerelease gets latest-dev", false, "latest-dev"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var capturedTag string
			d := Deps{
				RunFullBuild: func(_ *taskrunner.TaskRunner, _, _ bool) (string, error) { return "1.0.0", nil },
				ResolveVersion: func(string) (*version.VersionResult, error) {
					return &version.VersionResult{VersionTag: "1.0.0", IsRelease: tt.isRelease}, nil
				},
				GetPrereleaseName: func() string { return "" },
				Verbose:           func() bool { return false },
				GenerateSBOM:      func() bool { return false },
				ContainerDir:      func() string { return "./containers" },
			}
			defer stubGuard(&configGetCluster, func(string) (*config.ClusterConfig, error) {
				return &config.ClusterConfig{Registries: []string{"r"}, KubeContext: "ctx"}, nil
			})()
			defer stubGuard(&osGetwd, func() (string, error) { return "/w", nil })()
			defer stubGuard(&builderPushAll, func(_, _, _, tag, _ string, _ builder.PushOptions) error {
				capturedTag = tag
				return nil
			})()
			defer stubGuard(&deps.TaskRunner, taskRunnerFromRunWithVars(func(_, _ string, _ map[string]string) error { return nil }))()
			defer stubGuard(&hasSubdirsFn, func(string) bool { return true })()

			if err := runFullDeploy(d, "test", false, false); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if capturedTag != tt.wantTag {
				t.Errorf("expected release tag %q, got %q", tt.wantTag, capturedTag)
			}
		})
	}
}

func TestRunFullDeploy_KubeContextPassedToInstall(t *testing.T) {
	var capturedVars map[string]string
	d := Deps{
		RunFullBuild: func(_ *taskrunner.TaskRunner, _, _ bool) (string, error) { return "1.0.0", nil },
		ResolveVersion: func(string) (*version.VersionResult, error) {
			return &version.VersionResult{VersionTag: "1.0.0", IsRelease: true}, nil
		},
		GetPrereleaseName: func() string { return "" },
		Verbose:           func() bool { return false },
		GenerateSBOM:      func() bool { return false },
		ContainerDir:      func() string { return "./containers" },
	}

	defer stubGuard(&configGetCluster, func(string) (*config.ClusterConfig, error) {
		return &config.ClusterConfig{Registries: []string{"r"}, KubeContext: "my-special-ctx"}, nil
	})()
	defer stubGuard(&osGetwd, func() (string, error) { return "/w", nil })()
	defer stubGuard(&builderPushAll, func(_, _, _, _, _ string, _ builder.PushOptions) error { return nil })()
	defer stubGuard(&deps.TaskRunner, taskRunnerFromRunWithVars(func(_ string, _ string, vars map[string]string) error {
		capturedVars = vars
		return nil
	}))()
	defer stubGuard(&hasSubdirsFn, func(string) bool { return true })()

	if err := runFullDeploy(d, "test", false, false); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if capturedVars["KUBE_CONTEXT_ARG"] != "--kube-context my-special-ctx" {
		t.Errorf("expected KUBE_CONTEXT_ARG='--kube-context my-special-ctx', got %q", capturedVars["KUBE_CONTEXT_ARG"])
	}
	if capturedVars["CLUSTER"] != "test" {
		t.Errorf("expected CLUSTER='test', got %q", capturedVars["CLUSTER"])
	}
}

func TestDeployCmd_HasTimeoutFlag(t *testing.T) {
	cmd := newTestCmd()
	flag := cmd.Flags().Lookup("timeout")
	if flag == nil {
		t.Fatal("should have a --timeout flag")
	}
	if flag.DefValue != "" {
		t.Errorf("expected --timeout default to be empty, got %q", flag.DefValue)
	}
}

func TestRunFullDeploy_TimeoutPassedToInstallCharts(t *testing.T) {
	var capturedCalls []struct {
		task string
		vars map[string]string
	}
	d := Deps{
		RunFullBuild: func(_ *taskrunner.TaskRunner, _, _ bool) (string, error) { return "1.0.0", nil },
		ResolveVersion: func(string) (*version.VersionResult, error) {
			return &version.VersionResult{VersionTag: "1.0.0", IsRelease: true}, nil
		},
		GetPrereleaseName: func() string { return "" },
		Verbose:           func() bool { return false },
		GenerateSBOM:      func() bool { return false },
		ContainerDir:      func() string { return "./containers" },
	}

	defer stubGuard(&configGetCluster, func(string) (*config.ClusterConfig, error) {
		return &config.ClusterConfig{Registries: []string{"r"}, KubeContext: "ctx"}, nil
	})()
	defer stubGuard(&osGetwd, func() (string, error) { return "/w", nil })()
	defer stubGuard(&builderPushAll, func(_, _, _, _, _ string, _ builder.PushOptions) error { return nil })()
	defer stubGuard(&deps.TaskRunner, taskRunnerFromRunWithVars(func(_ string, task string, vars map[string]string) error {
		capturedCalls = append(capturedCalls, struct {
			task string
			vars map[string]string
		}{task, vars})
		return nil
	}))()
	defer stubGuard(&hasSubdirsFn, func(string) bool { return true })()

	// Set helmTimeout to simulate --timeout flag
	origTimeout := helmTimeout
	helmTimeout = "30m"
	defer func() { helmTimeout = origTimeout }()

	if err := runFullDeploy(d, "test", false, true); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(capturedCalls) < 2 {
		t.Fatalf("expected at least 2 taskrunner calls, got %d", len(capturedCalls))
	}
	// install-charts should have HELM_TIMEOUT_ARG
	if capturedCalls[0].vars["HELM_TIMEOUT_ARG"] != "--timeout 30m" {
		t.Errorf("expected HELM_TIMEOUT_ARG='--timeout 30m' on install-charts, got %q", capturedCalls[0].vars["HELM_TIMEOUT_ARG"])
	}
	// test-charts should have HELM_TIMEOUT_ARG
	if capturedCalls[1].vars["HELM_TIMEOUT_ARG"] != "--timeout 30m" {
		t.Errorf("expected HELM_TIMEOUT_ARG='--timeout 30m' on test-charts, got %q", capturedCalls[1].vars["HELM_TIMEOUT_ARG"])
	}
}

func TestRunFullDeploy_NoTimeoutOmitsVariable(t *testing.T) {
	var capturedVars map[string]string
	d := Deps{
		RunFullBuild: func(_ *taskrunner.TaskRunner, _, _ bool) (string, error) { return "1.0.0", nil },
		ResolveVersion: func(string) (*version.VersionResult, error) {
			return &version.VersionResult{VersionTag: "1.0.0", IsRelease: true}, nil
		},
		GetPrereleaseName: func() string { return "" },
		Verbose:           func() bool { return false },
		GenerateSBOM:      func() bool { return false },
		ContainerDir:      func() string { return "./containers" },
	}

	defer stubGuard(&configGetCluster, func(string) (*config.ClusterConfig, error) {
		return &config.ClusterConfig{Registries: []string{"r"}, KubeContext: "ctx"}, nil
	})()
	defer stubGuard(&osGetwd, func() (string, error) { return "/w", nil })()
	defer stubGuard(&builderPushAll, func(_, _, _, _, _ string, _ builder.PushOptions) error { return nil })()
	defer stubGuard(&deps.TaskRunner, taskRunnerFromRunWithVars(func(_ string, _ string, vars map[string]string) error {
		capturedVars = vars
		return nil
	}))()
	defer stubGuard(&hasSubdirsFn, func(string) bool { return true })()

	// Ensure helmTimeout is empty
	origTimeout := helmTimeout
	helmTimeout = ""
	defer func() { helmTimeout = origTimeout }()

	if err := runFullDeploy(d, "test", false, false); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if _, exists := capturedVars["HELM_TIMEOUT_ARG"]; exists {
		t.Errorf("expected HELM_TIMEOUT_ARG to be absent when no --timeout flag set, but got %q", capturedVars["HELM_TIMEOUT_ARG"])
	}
}

// contains is a helper to avoid importing strings just for one check.
func contains(s, substr string) bool {
	return len(s) >= len(substr) && searchSubstring(s, substr)
}

func searchSubstring(s, sub string) bool {
	for i := 0; i <= len(s)-len(sub); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

func TestDeployCmd_HasExpectedSubcommands(t *testing.T) {
	cmd := newTestCmd()
	expected := map[string]bool{
		"images":    false,
		"charts":    false,
		"s3-assets": false,
	}

	for _, sub := range cmd.Commands() {
		for name := range expected {
			if len(sub.Use) >= len(name) && sub.Use[:len(name)] == name {
				expected[name] = true
			}
		}
	}

	for name, found := range expected {
		if !found {
			t.Errorf("should have sub-command %q", name)
		}
	}
}

func TestDeployCmd_SubcommandCount(t *testing.T) {
	cmd := newTestCmd()
	subs := cmd.Commands()
	if len(subs) == 0 {
		t.Error("should have at least one sub-command")
	}
}

func TestDeployCmd_ClusterDefaultValue(t *testing.T) {
	_ = newTestCmd()
	if Cluster() != "" {
		t.Errorf("expected Cluster() to be empty, got %q", Cluster())
	}
}

func TestDeployCmd_ClusterAccessor(t *testing.T) {
	cmd := newTestCmd()
	flag := cmd.PersistentFlags().Lookup("cluster")
	if flag == nil {
		t.Fatal("--cluster flag not found")
	}
	if err := flag.Value.Set("staging"); err != nil {
		t.Fatalf("failed to set --cluster: %v", err)
	}
	if Cluster() != "staging" {
		t.Errorf("expected Cluster() to be 'staging', got %q", Cluster())
	}
}

func TestDeployCmd_SkipValidationDefault(t *testing.T) {
	cmd := newTestCmd()
	flag := cmd.Flags().Lookup("skip-validation")
	if flag == nil {
		t.Fatal("--skip-validation flag not found")
	}
	if flag.DefValue != "false" {
		t.Errorf("expected --skip-validation default to be 'false', got %q", flag.DefValue)
	}
}

func TestDeployCmd_FlagCombinations(t *testing.T) {
	tests := []struct {
		name     string
		flagName string
		flagType string
	}{
		{"cluster is string", "cluster", "string"},
		{"skip-validation is bool", "skip-validation", "bool"},
		{"run-helm-tests is bool", "run-helm-tests", "bool"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cmd := newTestCmd()
			var flag *pflag.Flag
			if tt.flagName == "cluster" {
				flag = cmd.PersistentFlags().Lookup(tt.flagName)
			} else {
				flag = cmd.Flags().Lookup(tt.flagName)
			}
			if flag == nil {
				t.Fatalf("--%s flag not found", tt.flagName)
			}
			if flag.Value.Type() != tt.flagType {
				t.Errorf("expected --%s type to be %q, got %q", tt.flagName, tt.flagType, flag.Value.Type())
			}
		})
	}
}

func TestDeployCmd_SubcommandsInheritCluster(t *testing.T) {
	cmd := newTestCmd()
	for _, sub := range cmd.Commands() {
		flag := sub.InheritedFlags().Lookup("cluster")
		if flag == nil {
			t.Errorf("sub-command %q should inherit --cluster", sub.Use)
		}
	}
}

func TestDeployCmd_PersistentPreRun(t *testing.T) {
	tests := []struct {
		name    string
		verbose bool
	}{
		{"verbose", true},
		{"non-verbose", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := testDeps()
			d.Verbose = func() bool { return tt.verbose }
			cmd := NewDeployCmd(d)
			defer stubGuard(&configGetCluster, func(string) (*config.ClusterConfig, error) {
				return &config.ClusterConfig{KubeContext: "ctx"}, nil
			})()
			if err := cmd.PersistentFlags().Set("cluster", "test"); err != nil {
				t.Fatalf("failed to set cluster flag: %v", err)
			}
			// The deploy pre-run wires verbosity and resolves/validates the
			// cluster; the central preflight now runs from the root command.
			if err := cmd.PersistentPreRunE(cmd, nil); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

func TestDeployCmd_PersistentPreRunE_ClusterValidation(t *testing.T) {
	tests := []struct {
		name       string
		setCluster bool
		clusterVal string
		getCfg     func(string) (*config.ClusterConfig, error)
		wantErr    string
	}{
		{
			name:       "explicit valid cluster passes",
			setCluster: true,
			clusterVal: "staging",
			getCfg: func(string) (*config.ClusterConfig, error) {
				return &config.ClusterConfig{KubeContext: "ctx"}, nil
			},
		},
		{
			name:       "explicit invalid cluster fails fast",
			setCluster: true,
			clusterVal: "nonexistent",
			getCfg: func(string) (*config.ClusterConfig, error) {
				return nil, fmt.Errorf("cluster not found")
			},
			wantErr: "cluster configuration error",
		},
		{
			name:       "no explicit cluster and no active cluster fails",
			setCluster: false,
			getCfg: func(string) (*config.ClusterConfig, error) {
				return nil, fmt.Errorf("should not be called")
			},
			wantErr: "no cluster specified",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := testDeps()
			defer stubGuard(&configGetCluster, tt.getCfg)()

			cmd := NewDeployCmd(d)
			if tt.setCluster {
				if err := cmd.PersistentFlags().Set("cluster", tt.clusterVal); err != nil {
					t.Fatalf("failed to set cluster flag: %v", err)
				}
			}

			err := cmd.PersistentPreRunE(cmd, nil)
			if tt.wantErr != "" {
				if err == nil {
					t.Fatalf("expected error containing %q, got nil", tt.wantErr)
				}
				if !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("expected error containing %q, got %q", tt.wantErr, err.Error())
				}
			} else {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
			}
		})
	}
}

func TestDeployCmd_RunE_CallsRunFullDeploy(t *testing.T) {
	d := testDeps()
	d.RunFullBuild = func(*taskrunner.TaskRunner, bool, bool) (string, error) { return "1.0.0", nil }
	d.ResolveVersion = func(string) (*version.VersionResult, error) {
		return &version.VersionResult{VersionTag: "1.0.0", IsRelease: true}, nil
	}
	cmd := NewDeployCmd(d)

	defer stubGuard(&configGetCluster, func(string) (*config.ClusterConfig, error) {
		return &config.ClusterConfig{Registries: []string{"r"}, KubeContext: "ctx"}, nil
	})()
	defer stubGuard(&osGetwd, func() (string, error) { return "/w", nil })()
	defer stubGuard(&builderPushAll, func(_, _, _, _, _ string, _ builder.PushOptions) error { return nil })()
	defer stubGuard(&newTaskRunnerForCmd, func(_ io.Writer) *taskrunner.TaskRunner {
		return taskRunnerFromRunWithVars(func(_, _ string, _ map[string]string) error { return nil })
	})()
	defer stubGuard(&hasSubdirsFn, func(string) bool { return true })()
	// RunE is driven directly, so the root PersistentPreRunE that defaults
	// --cluster never runs; set the value it would have resolved.
	defer stubGuard(&cluster, "test")()

	err := cmd.RunE(cmd, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestDeployCmd_NoExtraSubcommands(t *testing.T) {
	cmd := newTestCmd()
	allowed := map[string]bool{
		"images":    true,
		"charts":    true,
		"chart":     true,
		"s3-assets": true,
		"profiles":  true,
	}
	for _, sub := range cmd.Commands() {
		found := false
		for name := range allowed {
			if len(sub.Use) >= len(name) && sub.Use[:len(name)] == name {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("unexpected sub-command %q", sub.Use)
		}
	}
}

// ---------------------------------------------------------------------------
// Full deploy pipeline
// ---------------------------------------------------------------------------

func TestRunFullDeploy_ClusterWithoutRegistriesFailsBeforeBuild(t *testing.T) {
	d := testDeps()
	d.RunFullBuild = func(*taskrunner.TaskRunner, bool, bool) (string, error) {
		t.Fatal("must fail before building")
		return "", nil
	}

	defer stubGuard(&configGetCluster, func(string) (*config.ClusterConfig, error) {
		return &config.ClusterConfig{KubeContext: "mine-ctx"}, nil
	})()

	err := runFullDeploy(d, "mine", false, false)
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if !strings.Contains(err.Error(), "has no registries configured") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestRunFullDeploy_GenericClusterPathUnchanged(t *testing.T) {
	d := testDeps()
	d.RunFullBuild = func(*taskrunner.TaskRunner, bool, bool) (string, error) { return "1.0.0", nil }
	installCalled := false

	defer stubGuard(&configGetCluster, func(string) (*config.ClusterConfig, error) {
		return &config.ClusterConfig{
			Registries:  []string{"reg.example.com"},
			KubeContext: "ctx",
		}, nil
	})()
	defer stubGuard(&osGetwd, func() (string, error) { return "/w", nil })()
	defer stubGuard(&builderPushAll, func(_, _, _, _, _ string, _ builder.PushOptions) error { return nil })()
	defer stubGuard(&deps.TaskRunner, taskRunnerFromRunWithVars(func(_, _ string, _ map[string]string) error {
		installCalled = true
		return nil
	}))()
	defer stubGuard(&hasSubdirsFn, func(string) bool { return true })()

	d.ResolveVersion = func(string) (*version.VersionResult, error) {
		return &version.VersionResult{VersionTag: "1.0.0", IsRelease: true}, nil
	}

	if err := runFullDeploy(d, "generic-cluster", false, false); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !installCalled {
		t.Error("expected taskrunnerRunWithVars to be called for generic deploy")
	}
}

func TestRunFullDeploy_RunTestsRunsStep4(t *testing.T) {
	testChartsCalled := false
	var capturedTestVars map[string]string
	d := testDeps()
	d.RunFullBuild = func(*taskrunner.TaskRunner, bool, bool) (string, error) { return "1.0.0", nil }
	d.ResolveVersion = func(string) (*version.VersionResult, error) {
		return &version.VersionResult{VersionTag: "1.0.0", IsRelease: true}, nil
	}

	defer stubGuard(&configGetCluster, func(string) (*config.ClusterConfig, error) {
		return &config.ClusterConfig{Registries: []string{"r"}, KubeContext: "ctx"}, nil
	})()
	defer stubGuard(&osGetwd, func() (string, error) { return "/w", nil })()
	defer stubGuard(&builderPushAll, func(_, _, _, _, _ string, _ builder.PushOptions) error { return nil })()
	defer stubGuard(&deps.TaskRunner, taskRunnerFromRunWithVars(func(_ string, task string, vars map[string]string) error {
		if task == "test-charts" {
			testChartsCalled = true
			capturedTestVars = vars
		}
		return nil
	}))()
	defer stubGuard(&hasSubdirsFn, func(string) bool { return true })()

	if err := runFullDeploy(d, "test", false, true); err != nil {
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

func TestRunFullDeploy_NoRunTestsSkipsStep4(t *testing.T) {
	testChartsCalled := false
	d := testDeps()
	d.RunFullBuild = func(*taskrunner.TaskRunner, bool, bool) (string, error) { return "1.0.0", nil }
	d.ResolveVersion = func(string) (*version.VersionResult, error) {
		return &version.VersionResult{VersionTag: "1.0.0", IsRelease: true}, nil
	}

	defer stubGuard(&configGetCluster, func(string) (*config.ClusterConfig, error) {
		return &config.ClusterConfig{Registries: []string{"r"}, KubeContext: "ctx"}, nil
	})()
	defer stubGuard(&osGetwd, func() (string, error) { return "/w", nil })()
	defer stubGuard(&builderPushAll, func(_, _, _, _, _ string, _ builder.PushOptions) error { return nil })()
	defer stubGuard(&deps.TaskRunner, taskRunnerFromRunWithVars(func(_ string, task string, _ map[string]string) error {
		if task == "test-charts" {
			testChartsCalled = true
		}
		return nil
	}))()
	defer stubGuard(&hasSubdirsFn, func(string) bool { return true })()

	if err := runFullDeploy(d, "test", false, false); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if testChartsCalled {
		t.Error("expected test-charts to be skipped when runTests=false")
	}
}

func TestRunFullDeploy_VerbosePropagated(t *testing.T) {
	var capturedCalls []struct {
		task string
		vars map[string]string
	}
	d := testDeps()
	d.RunFullBuild = func(*taskrunner.TaskRunner, bool, bool) (string, error) { return "1.0.0", nil }
	d.ResolveVersion = func(string) (*version.VersionResult, error) {
		return &version.VersionResult{VersionTag: "1.0.0", IsRelease: true}, nil
	}
	d.Verbose = func() bool { return true }

	defer stubGuard(&configGetCluster, func(string) (*config.ClusterConfig, error) {
		return &config.ClusterConfig{Registries: []string{"r"}, KubeContext: "ctx"}, nil
	})()
	defer stubGuard(&osGetwd, func() (string, error) { return "/w", nil })()
	defer stubGuard(&builderPushAll, func(_, _, _, _, _ string, _ builder.PushOptions) error { return nil })()
	defer stubGuard(&deps.TaskRunner, taskRunnerFromRunWithVars(func(_ string, task string, vars map[string]string) error {
		capturedCalls = append(capturedCalls, struct {
			task string
			vars map[string]string
		}{task, vars})
		return nil
	}))()
	defer stubGuard(&hasSubdirsFn, func(string) bool { return true })()

	if err := runFullDeploy(d, "test", false, true); err != nil {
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

func TestRunFullDeploy_NoVerboseOmitsVariable(t *testing.T) {
	var capturedVars map[string]string
	d := testDeps()
	d.RunFullBuild = func(*taskrunner.TaskRunner, bool, bool) (string, error) { return "1.0.0", nil }
	d.ResolveVersion = func(string) (*version.VersionResult, error) {
		return &version.VersionResult{VersionTag: "1.0.0", IsRelease: true}, nil
	}
	d.Verbose = func() bool { return false }

	defer stubGuard(&configGetCluster, func(string) (*config.ClusterConfig, error) {
		return &config.ClusterConfig{Registries: []string{"r"}, KubeContext: "ctx"}, nil
	})()
	defer stubGuard(&osGetwd, func() (string, error) { return "/w", nil })()
	defer stubGuard(&builderPushAll, func(_, _, _, _, _ string, _ builder.PushOptions) error { return nil })()
	defer stubGuard(&deps.TaskRunner, taskRunnerFromRunWithVars(func(_ string, _ string, vars map[string]string) error {
		capturedVars = vars
		return nil
	}))()
	defer stubGuard(&hasSubdirsFn, func(string) bool { return true })()

	if err := runFullDeploy(d, "test", false, false); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if _, exists := capturedVars["VERBOSE_ARG"]; exists {
		t.Errorf("expected VERBOSE_ARG to be absent when verbose is false, but got %q", capturedVars["VERBOSE_ARG"])
	}
}

func TestDeployCmd_HasRunHelmTestsFlag(t *testing.T) {
	cmd := newTestCmd()
	f := cmd.Flags().Lookup("run-helm-tests")
	if f == nil {
		t.Fatal("should have --run-helm-tests flag")
	}
	if f.DefValue != "false" {
		t.Errorf("expected --run-helm-tests default to be 'false', got %q", f.DefValue)
	}
}

func TestGenericDeployPipeline_StepCount(t *testing.T) {
	d := testDeps()
	cfg := &config.ClusterConfig{
		Registries:  []string{"registry.example.com"},
		KubeContext: "test-ctx",
	}

	defer stubGuard(&osGetwd, func() (string, error) { return "/tmp", nil })()
	defer stubGuard(&builderPushAll, func(_, _, _, _, _ string, _ builder.PushOptions) error { return nil })()
	defer stubGuard(&deps.TaskRunner, taskRunnerFromRunWithVars(func(_ string, _ string, _ map[string]string) error { return nil }))()
	defer stubGuard(&hasSubdirsFn, func(string) bool { return true })()

	p, err := genericDeployPipeline(d, "test", cfg, false, false)
	if err != nil {
		t.Fatal(err)
	}

	if got := len(p.Steps); got != 4 {
		t.Errorf("expected 4 steps, got %d", got)
	}
}

func TestGenericDeployPipeline_StepNames(t *testing.T) {
	d := testDeps()
	cfg := &config.ClusterConfig{
		Registries:  []string{"registry.example.com"},
		KubeContext: "test-ctx",
	}

	defer stubGuard(&osGetwd, func() (string, error) { return "/tmp", nil })()
	defer stubGuard(&builderPushAll, func(_, _, _, _, _ string, _ builder.PushOptions) error { return nil })()
	defer stubGuard(&deps.TaskRunner, taskRunnerFromRunWithVars(func(_ string, _ string, _ map[string]string) error { return nil }))()
	defer stubGuard(&hasSubdirsFn, func(string) bool { return true })()

	p, err := genericDeployPipeline(d, "test", cfg, false, false)
	if err != nil {
		t.Fatal(err)
	}

	want := []string{
		"Build",
		"Push container images",
		"Install Helm charts",
		"Test Helm charts",
	}
	for i, step := range p.Steps {
		if step.Name != want[i] {
			t.Errorf("step %d: got name %q, want %q", i, step.Name, want[i])
		}
	}
}

func TestGenericDeployPipeline_TestCondition(t *testing.T) {
	d := testDeps()
	cfg := &config.ClusterConfig{
		Registries:  []string{"registry.example.com"},
		KubeContext: "test-ctx",
	}

	defer stubGuard(&osGetwd, func() (string, error) { return "/tmp", nil })()
	defer stubGuard(&builderPushAll, func(_, _, _, _, _ string, _ builder.PushOptions) error { return nil })()
	defer stubGuard(&deps.TaskRunner, taskRunnerFromRunWithVars(func(_ string, _ string, _ map[string]string) error { return nil }))()
	defer stubGuard(&hasSubdirsFn, func(string) bool { return true })()

	tests := []struct {
		name   string
		runTst bool
		want   bool
	}{
		{"tests enabled", true, true},
		{"tests disabled", false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p, err := genericDeployPipeline(d, "test", cfg, false, tt.runTst)
			if err != nil {
				t.Fatal(err)
			}
			// Last step (index 3) is "Test Helm charts"
			got := p.Steps[3].Condition != nil && p.Steps[3].Condition()
			if got != tt.want {
				t.Errorf("Test Helm charts condition = %v, want %v", got, tt.want)
			}
		})
	}
}

// ---------- genericDeployPipeline step execution ----------

func TestGenericDeployPipeline_BuildStepRun(t *testing.T) {
	d := testDeps()
	cfg := &config.ClusterConfig{
		Registries:  []string{"registry.example.com"},
		KubeContext: "test-ctx",
	}

	defer stubGuard(&osGetwd, func() (string, error) { return "/tmp", nil })()
	defer stubGuard(&builderPushAll, func(_, _, _, _, _ string, _ builder.PushOptions) error { return nil })()
	defer stubGuard(&deps.TaskRunner, taskRunnerFromRunWithVars(func(_ string, _ string, _ map[string]string) error { return nil }))()
	defer stubGuard(&hasSubdirsFn, func(string) bool { return true })()

	p, err := genericDeployPipeline(d, "test", cfg, false, false)
	if err != nil {
		t.Fatal(err)
	}

	err = p.Steps[0].Run(context.Background(), io.Discard)
	if err != nil {
		t.Errorf("Build step: unexpected error: %v", err)
	}
}

func TestGenericDeployPipeline_PushStepRun(t *testing.T) {
	d := testDeps()
	d.ResolveVersion = func(string) (*version.VersionResult, error) {
		return &version.VersionResult{VersionTag: "1.0.0", IsRelease: true}, nil
	}
	cfg := &config.ClusterConfig{
		Registries:  []string{"registry1.example.com", "registry2.example.com"},
		KubeContext: "test-ctx",
	}

	defer stubGuard(&osGetwd, func() (string, error) { return "/tmp", nil })()
	var pushed []string
	defer stubGuard(&builderPushAll, func(_, _, _, _, reg string, _ builder.PushOptions) error {
		pushed = append(pushed, reg)
		return nil
	})()
	defer stubGuard(&deps.TaskRunner, taskRunnerFromRunWithVars(func(_ string, _ string, _ map[string]string) error { return nil }))()
	defer stubGuard(&hasSubdirsFn, func(string) bool { return true })()

	p, err := genericDeployPipeline(d, "test", cfg, false, false)
	if err != nil {
		t.Fatal(err)
	}

	err = p.Steps[1].Run(context.Background(), io.Discard)
	if err != nil {
		t.Errorf("Push step: unexpected error: %v", err)
	}
	if len(pushed) != 2 {
		t.Errorf("expected 2 push calls, got %d", len(pushed))
	}
}

func TestGenericDeployPipeline_PushStepGetwdError(t *testing.T) {
	d := testDeps()
	cfg := &config.ClusterConfig{
		Registries:  []string{"registry.example.com"},
		KubeContext: "test-ctx",
	}

	defer stubGuard(&osGetwd, func() (string, error) { return "", fmt.Errorf("getwd error") })()
	defer stubGuard(&builderPushAll, func(_, _, _, _, _ string, _ builder.PushOptions) error { return nil })()
	defer stubGuard(&deps.TaskRunner, taskRunnerFromRunWithVars(func(_ string, _ string, _ map[string]string) error { return nil }))()
	defer stubGuard(&hasSubdirsFn, func(string) bool { return true })()

	p, err := genericDeployPipeline(d, "test", cfg, false, false)
	if err != nil {
		// The getwd error is now caught at pipeline construction time.
		if !strings.Contains(err.Error(), "getwd error") {
			t.Fatalf("unexpected error: %v", err)
		}
		return
	}

	err = p.Steps[1].Run(context.Background(), io.Discard)
	if err == nil {
		t.Fatal("expected error from getwd")
	}
}

func TestGenericDeployPipeline_InstallStepRun(t *testing.T) {
	d := testDeps()
	cfg := &config.ClusterConfig{
		Registries:  []string{"registry.example.com"},
		KubeContext: "test-ctx",
	}

	defer stubGuard(&osGetwd, func() (string, error) { return "/tmp", nil })()
	defer stubGuard(&builderPushAll, func(_, _, _, _, _ string, _ builder.PushOptions) error { return nil })()
	var capturedVars map[string]string
	defer stubGuard(&deps.TaskRunner, taskRunnerFromRunWithVars(func(_ string, task string, vars map[string]string) error {
		if task == "install-charts" {
			capturedVars = vars
		}
		return nil
	}))()
	defer stubGuard(&hasSubdirsFn, func(string) bool { return true })()

	p, err := genericDeployPipeline(d, "test", cfg, false, false)
	if err != nil {
		t.Fatal(err)
	}

	err = p.Steps[2].Run(context.Background(), io.Discard)
	if err != nil {
		t.Errorf("Install step: unexpected error: %v", err)
	}
	if capturedVars == nil {
		t.Fatal("install-charts was not called")
	}
	if !strings.Contains(capturedVars["CLUSTER_ARG"], "test") {
		t.Errorf("CLUSTER_ARG = %q, want to contain 'test'", capturedVars["CLUSTER_ARG"])
	}
	if capturedVars["CLUSTER"] != "test" {
		t.Errorf("CLUSTER = %q, want %q", capturedVars["CLUSTER"], "test")
	}
}

func TestGenericDeployPipeline_TestStepRun(t *testing.T) {
	d := testDeps()
	cfg := &config.ClusterConfig{
		Registries:  []string{"registry.example.com"},
		KubeContext: "test-ctx",
	}

	defer stubGuard(&osGetwd, func() (string, error) { return "/tmp", nil })()
	defer stubGuard(&builderPushAll, func(_, _, _, _, _ string, _ builder.PushOptions) error { return nil })()
	defer stubGuard(&deps.TaskRunner, taskRunnerFromRunWithVars(func(_ string, _ string, _ map[string]string) error { return nil }))()
	defer stubGuard(&hasSubdirsFn, func(string) bool { return true })()

	p, err := genericDeployPipeline(d, "test", cfg, false, true)
	if err != nil {
		t.Fatal(err)
	}

	err = p.Steps[3].Run(context.Background(), io.Discard)
	if err != nil {
		t.Errorf("Test step: unexpected error: %v", err)
	}
}

// ---------- runDeployTimeline ----------

func TestRunDeployTimeline_Generic(t *testing.T) {
	d := testDeps()
	cfg := &config.ClusterConfig{
		Registries:  []string{"registry.example.com"},
		KubeContext: "test-ctx",
	}

	defer stubGuard(&deps.TaskRunner, taskRunnerFromRunWithVars(func(_, _ string, _ map[string]string) error { return nil }))()

	called := false
	defer stubGuard(&genericDeployPipelineFn, func(_ Deps, _ string, _ *config.ClusterConfig, _, _ bool) (*pipeline.Pipeline, error) {
		called = true
		p := &pipeline.Pipeline{Title: "test"}
		return p, nil
	})()

	_ = runDeployTimeline(d, "test", cfg, false, false)
	if !called {
		t.Fatal("genericDeployPipelineFn should have been called")
	}
}

func TestRunDeployTimeline_PipelineError(t *testing.T) {
	d := testDeps()
	cfg := &config.ClusterConfig{
		Registries:  []string{"registry.example.com"},
		KubeContext: "test-ctx",
	}

	defer stubGuard(&genericDeployPipelineFn, func(_ Deps, _ string, _ *config.ClusterConfig, _, _ bool) (*pipeline.Pipeline, error) {
		return nil, fmt.Errorf("pipeline build error")
	})()

	err := runDeployTimeline(d, "test", cfg, false, false)
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "pipeline build error") {
		t.Errorf("err = %v, want to contain 'pipeline build error'", err)
	}
}

// ---------- buildInstallVars / buildTestVars / addHelmVars ----------

func TestBuildInstallVars(t *testing.T) {
	tests := []struct {
		name        string
		clusterName string
		kubeContext string
		wantCtxArg  string
	}{
		{name: "simple name", clusterName: "hub", kubeContext: "test-ctx", wantCtxArg: "--kube-context test-ctx"},
		{name: "hyphenated name", clusterName: "my-cluster", kubeContext: "ctx", wantCtxArg: "--kube-context ctx"},
		{name: "complex name", clusterName: "staging-us-east-1", kubeContext: "ctx", wantCtxArg: "--kube-context ctx"},
		{name: "empty kube-context", clusterName: "test-cluster", kubeContext: "", wantCtxArg: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			vars := buildInstallVars(tt.clusterName, tt.kubeContext, false)
			if vars["CLUSTER"] != tt.clusterName {
				t.Errorf("CLUSTER = %q, want %q", vars["CLUSTER"], tt.clusterName)
			}
			if vars["CLUSTER_ARG"] != "--cluster "+tt.clusterName {
				t.Errorf("CLUSTER_ARG = %q", vars["CLUSTER_ARG"])
			}
			if tt.wantCtxArg != "" {
				if vars["KUBE_CONTEXT_ARG"] != tt.wantCtxArg {
					t.Errorf("KUBE_CONTEXT_ARG = %q, want %q", vars["KUBE_CONTEXT_ARG"], tt.wantCtxArg)
				}
			} else {
				if _, ok := vars["KUBE_CONTEXT_ARG"]; ok {
					t.Errorf("KUBE_CONTEXT_ARG should not be set when kubeContext is empty, got %q", vars["KUBE_CONTEXT_ARG"])
				}
			}
			if _, ok := vars["VERBOSE_ARG"]; ok {
				t.Error("VERBOSE_ARG should not be set when verbose=false")
			}
		})
	}
}

func TestBuildInstallVars_Verbose(t *testing.T) {
	vars := buildInstallVars("test-cluster", "test-ctx", true)
	if vars["VERBOSE_ARG"] != "-v" {
		t.Errorf("VERBOSE_ARG = %q, want '-v'", vars["VERBOSE_ARG"])
	}
}

func TestBuildInstallVars_EmptyKubeContext(t *testing.T) {
	vars := buildInstallVars("test-cluster", "", false)
	if _, ok := vars["KUBE_CONTEXT_ARG"]; ok {
		t.Error("KUBE_CONTEXT_ARG should not be set when kubeContext is empty")
	}
}

func TestSetPrereleaseEnv(t *testing.T) {
	t.Run("sets and cleans up env var", func(t *testing.T) {
		t.Setenv("GOLEM_DEPLOY_PRERELEASE", "") // ensure clean state
		cleanup := setPrereleaseEnv("dev-deploy-123")
		if got := os.Getenv("GOLEM_DEPLOY_PRERELEASE"); got != "dev-deploy-123" {
			t.Errorf("env var = %q, want %q", got, "dev-deploy-123")
		}
		cleanup()
		if got := os.Getenv("GOLEM_DEPLOY_PRERELEASE"); got != "" {
			t.Errorf("env var after cleanup = %q, want empty", got)
		}
	})

	t.Run("empty name does not set env var", func(t *testing.T) {
		t.Setenv("GOLEM_DEPLOY_PRERELEASE", "") // ensure clean state
		cleanup := setPrereleaseEnv("")
		defer cleanup()
		if got := os.Getenv("GOLEM_DEPLOY_PRERELEASE"); got != "" {
			t.Errorf("env var should not be set for empty name, got %q", got)
		}
	})

	t.Run("restores pre-existing value on cleanup", func(t *testing.T) {
		t.Setenv("GOLEM_DEPLOY_PRERELEASE", "prior-value")
		cleanup := setPrereleaseEnv("new-value")
		if got := os.Getenv("GOLEM_DEPLOY_PRERELEASE"); got != "new-value" {
			t.Errorf("env var = %q, want %q", got, "new-value")
		}
		cleanup()
		if got := os.Getenv("GOLEM_DEPLOY_PRERELEASE"); got != "prior-value" {
			t.Errorf("env var after cleanup = %q, want %q", got, "prior-value")
		}
	})
}

func TestBuildTestVars(t *testing.T) {
	tests := []struct {
		name        string
		clusterName string
	}{
		{name: "simple name", clusterName: "hub"},
		{name: "hyphenated name", clusterName: "my-cluster"},
		{name: "complex name", clusterName: "staging-us-east-1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			vars := buildTestVars(tt.clusterName, false)
			if vars["CLUSTER"] != tt.clusterName {
				t.Errorf("CLUSTER = %q, want %q", vars["CLUSTER"], tt.clusterName)
			}
			if vars["CLUSTER_ARG"] != "--cluster "+tt.clusterName {
				t.Errorf("CLUSTER_ARG = %q", vars["CLUSTER_ARG"])
			}
		})
	}
}

func TestAddHelmVars_WithTimeout(t *testing.T) {
	origTimeout := helmTimeout
	helmTimeout = "10m"
	t.Cleanup(func() { helmTimeout = origTimeout })

	vars := map[string]string{}
	addHelmVars(vars, false)
	if vars["HELM_TIMEOUT_ARG"] != "--timeout 10m" {
		t.Errorf("HELM_TIMEOUT_ARG = %q", vars["HELM_TIMEOUT_ARG"])
	}
}

// ---------- No-charts skip tests ----------

func TestRunFullDeploy_SkipsChartsWhenNoneExist(t *testing.T) {
	chartsCalled := false
	d := testDeps()
	d.RunFullBuild = func(*taskrunner.TaskRunner, bool, bool) (string, error) { return "1.0.0", nil }
	d.ResolveVersion = func(string) (*version.VersionResult, error) {
		return &version.VersionResult{VersionTag: "1.0.0", IsRelease: true}, nil
	}

	defer stubGuard(&configGetCluster, func(string) (*config.ClusterConfig, error) {
		return &config.ClusterConfig{Registries: []string{"r"}, KubeContext: "ctx"}, nil
	})()
	defer stubGuard(&osGetwd, func() (string, error) { return "/w", nil })()
	defer stubGuard(&builderPushAll, func(_, _, _, _, _ string, _ builder.PushOptions) error { return nil })()
	defer stubGuard(&deps.TaskRunner, taskRunnerFromRunWithVars(func(_, task string, _ map[string]string) error {
		if task == "install-charts" || task == "test-charts" {
			chartsCalled = true
		}
		return nil
	}))()
	defer stubGuard(&hasSubdirsFn, func(string) bool { return false })()

	if err := runFullDeploy(d, "test", false, true); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if chartsCalled {
		t.Error("expected chart tasks to be skipped when no charts exist")
	}
}

func TestGenericDeployPipeline_NoChartsConditions(t *testing.T) {
	d := testDeps()
	cfg := &config.ClusterConfig{
		Registries:  []string{"registry.example.com"},
		KubeContext: "test-ctx",
	}

	defer stubGuard(&osGetwd, func() (string, error) { return "/tmp", nil })()
	defer stubGuard(&hasSubdirsFn, func(string) bool { return false })()

	p, err := genericDeployPipeline(d, "test", cfg, false, true)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// "Install Helm charts" is step index 2
	if p.Steps[2].Condition == nil {
		t.Fatal("Install Helm charts step should have a Condition")
	}
	if p.Steps[2].Condition() {
		t.Error("Install Helm charts condition should be false when no charts")
	}

	// "Test Helm charts" is step index 3
	if p.Steps[3].Condition == nil {
		t.Fatal("Test Helm charts step should have a Condition")
	}
	if p.Steps[3].Condition() {
		t.Error("Test Helm charts condition should be false when no charts (even with runTst=true)")
	}
}
