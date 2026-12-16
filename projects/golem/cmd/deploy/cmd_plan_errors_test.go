package deploy

import (
	"bytes"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/builder"
	"github.com/duplicateguid/golem/projects/golem/internal/config"
	"github.com/duplicateguid/golem/projects/golem/internal/taskrunner"
	"github.com/duplicateguid/golem/projects/golem/internal/version"
)

// runPlanSubcmd executes `deploy <sub> --plan` against a fresh command tree with
// osGetwd pointed at an (empty, chart-less) temp dir and plan output captured.
// It returns the rendered plan text plus the Execute error.
func runPlanSubcmd(t *testing.T, sub string) (string, error) {
	t.Helper()
	root := newTestCmd()
	dir := t.TempDir()
	buf := &bytes.Buffer{}
	t.Cleanup(stubGuard(&osGetwd, func() (string, error) { return dir, nil }))
	var w io.Writer = buf
	t.Cleanup(stubGuard(&ejectWriter, w))
	t.Cleanup(resetEjectFlags)

	root.SetArgs([]string{sub, "--plan"})
	root.SilenceUsage = true
	root.SilenceErrors = true
	err := root.Execute()
	return buf.String(), err
}

// TestPreviewableCmds_PlanShortCircuit covers the planActive() branch in the
// RunE (and Args) of the previewable sub-commands: chart, charts, images. Each
// must render a plan instead of executing anything.
func TestPreviewableCmds_PlanShortCircuit(t *testing.T) {
	tests := []struct {
		name string
		sub  string
		want string
	}{
		{name: "chart", sub: "chart", want: "Install charts"},
		{name: "charts", sub: "charts", want: "Test charts"},
		{name: "images", sub: "images", want: "Push images"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out, err := runPlanSubcmd(t, tt.sub)
			if err != nil {
				t.Fatalf("plan for %q returned error: %v", tt.sub, err)
			}
			if !strings.Contains(out, "Plan for: gol deploy") {
				t.Errorf("plan output for %q missing header:\n%s", tt.sub, out)
			}
			if !strings.Contains(out, tt.want) {
				t.Errorf("plan output for %q should list %q:\n%s", tt.sub, tt.want, out)
			}
		})
	}
}

// stubClusterResolution makes the deploy PersistentPreRunE cluster check pass by
// pointing the shared configGetCluster seam at a valid cluster config.
func stubClusterResolution(t *testing.T) {
	t.Helper()
	t.Cleanup(stubGuard(&configGetCluster, func(string) (*config.ClusterConfig, error) {
		return &config.ClusterConfig{KubeContext: "ctx"}, nil
	}))
}

// TestDeployCmd_PlanShortCircuit covers deploy.go:153-155 — the root deploy RunE
// renders the whole-pipeline plan instead of executing when --plan is set.
func TestDeployCmd_PlanShortCircuit(t *testing.T) {
	root := newTestCmd()
	dir := t.TempDir()
	buf := &bytes.Buffer{}
	t.Cleanup(stubGuard(&osGetwd, func() (string, error) { return dir, nil }))
	var w io.Writer = buf
	t.Cleanup(stubGuard(&ejectWriter, w))
	t.Cleanup(resetEjectFlags)

	root.SetArgs([]string{"--plan"})
	root.SilenceUsage = true
	root.SilenceErrors = true
	if err := root.Execute(); err != nil {
		t.Fatalf("deploy --plan returned error: %v", err)
	}
	out := buf.String()
	if !strings.Contains(out, "Plan for: gol deploy") {
		t.Errorf("plan output missing header:\n%s", out)
	}
	if !strings.Contains(out, "Push images") {
		t.Errorf("whole-pipeline plan should list Push images:\n%s", out)
	}
}

// TestImagesCmd_DispatchPush covers images.go:68 — the RunE dispatch to
// deployContainerImages via the command surface (skip-build push path).
func TestImagesCmd_DispatchPush(t *testing.T) {
	root := newTestCmd()
	stubClusterResolution(t)
	origDeps := deps
	t.Cleanup(func() { deps = origDeps })
	deps = ciTestDeps(&version.VersionResult{VersionTag: "1.0.0", IsRelease: true}, nil)

	var pushedTo []string
	t.Cleanup(stubGuard(&configGetCluster, func(string) (*config.ClusterConfig, error) {
		return &config.ClusterConfig{Registries: []string{"reg.example.com"}, KubeContext: "ctx"}, nil
	}))
	t.Cleanup(stubGuard(&ciOsGetwd, func() (string, error) { return t.TempDir(), nil }))
	t.Cleanup(stubGuard(&builderPushOne, func(_, _, _, _, _, registry string, _ builder.PushOptions) error {
		pushedTo = append(pushedTo, registry)
		return nil
	}))

	root.SetArgs([]string{"images", "my-app", "--cluster", "dev", "--skip-build"})
	root.SilenceUsage = true
	root.SilenceErrors = true
	if err := root.Execute(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(pushedTo) != 1 || pushedTo[0] != "reg.example.com" {
		t.Errorf("expected a single push to reg.example.com, got: %v", pushedTo)
	}
}

// explicitly empty --version is rejected before any dispatch.
func TestChartCmd_RepoEmptyVersion(t *testing.T) {
	root := newTestCmd()
	stubClusterResolution(t)
	root.SetArgs([]string{"chart", "my-app", "--cluster", "dev", "--repo", "artifactory", "--version", ""})
	root.SilenceUsage = true
	root.SilenceErrors = true

	err := root.Execute()
	if err == nil {
		t.Fatal("expected error for empty --version with --repo, got nil")
	}
	if !contains(err.Error(), "--version cannot be empty when --repo is used") {
		t.Errorf("error = %q, want it to mention empty --version", err.Error())
	}
}

// TestChartCmd_DispatchFromRepo covers the RunE dispatch to
// deployHelmChartFromRepo (chart.go:93) via the command surface.
func TestChartCmd_DispatchFromRepo(t *testing.T) {
	root := newTestCmd()
	stubClusterResolution(t)
	tmpDir := t.TempDir()
	var capturedArgs []string

	t.Cleanup(stubGuard(&scOsGetwd, func() (string, error) { return tmpDir, nil }))
	t.Cleanup(stubGuard(&configGetCluster, func(string) (*config.ClusterConfig, error) {
		return &config.ClusterConfig{KubeContext: "ctx"}, nil
	}))
	t.Cleanup(stubGuard(&scExecCommand, func(name string, args ...string) *exec.Cmd {
		if len(args) > 0 && args[0] == "upgrade" {
			capturedArgs = append([]string{name}, args...)
		}
		return exec.Command("echo", "mock")
	}))
	t.Cleanup(stubGuard(&scConfigGetDockerRemote, func(string) (*config.DockerRemoteConfig, error) {
		return nil, fmt.Errorf("no docker remote")
	}))
	t.Cleanup(stubGuard(&scConfigGetHelmRemote, func(string) (*config.HelmRemoteConfig, error) {
		return nil, fmt.Errorf("no helm remote")
	}))

	root.SetArgs([]string{"chart", "my-app", "--cluster", "dev", "--repo", "artifactory", "--version", "1.2.3"})
	root.SilenceUsage = true
	root.SilenceErrors = true
	if err := root.Execute(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	joined := strings.Join(capturedArgs, " ")
	if !contains(joined, "artifactory/my-app") {
		t.Errorf("expected chart ref artifactory/my-app in helm args, got: %s", joined)
	}
	if !contains(joined, "--version 1.2.3") {
		t.Errorf("expected --version 1.2.3 in helm args, got: %s", joined)
	}
}

// TestChartCmd_DispatchLocal covers the RunE dispatch to deployHelmChart
// (chart.go:95) via the command surface.
func TestChartCmd_DispatchLocal(t *testing.T) {
	root := newTestCmd()
	stubClusterResolution(t)
	origDeps := deps
	t.Cleanup(func() { deps = origDeps })
	deps = hcTestDeps(&version.VersionResult{VersionTag: "9.9.9", IsRelease: true}, nil)

	tmpDir := t.TempDir()
	var capturedArgs []string

	t.Cleanup(stubGuard(&scOsGetwd, func() (string, error) { return tmpDir, nil }))
	t.Cleanup(stubGuard(&configGetCluster, func(string) (*config.ClusterConfig, error) {
		return &config.ClusterConfig{KubeContext: "ctx"}, nil
	}))
	t.Cleanup(stubGuard(&scExecCommand, func(name string, args ...string) *exec.Cmd {
		if len(args) > 0 && args[0] == "upgrade" {
			capturedArgs = append([]string{name}, args...)
		}
		return exec.Command("echo", "mock")
	}))

	root.SetArgs([]string{"chart", "my-app", "--cluster", "dev"})
	root.SilenceUsage = true
	root.SilenceErrors = true
	if err := root.Execute(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	joined := strings.Join(capturedArgs, " ")
	if !contains(joined, "artifacts/charts/my-app-9.9.9.tgz") {
		t.Errorf("expected local chart path in helm args, got: %s", joined)
	}
}

// TestDeployHelmChart_GetwdError covers chart.go:160-162.
func TestDeployHelmChart_GetwdError(t *testing.T) {
	defer stubGuard(&scOsGetwd, func() (string, error) { return "", fmt.Errorf("boom-getwd") })()

	d := hcTestDeps(&version.VersionResult{VersionTag: "1.0.0"}, nil)
	err := deployHelmChart(d, chartInstallOpts{chartName: "my-app", timeout: "5m"})
	if err == nil {
		t.Fatal("expected getwd error, got nil")
	}
	if !contains(err.Error(), "failed to get working directory") || !contains(err.Error(), "boom-getwd") {
		t.Errorf("error = %q, want getwd wrap around boom-getwd", err.Error())
	}
}

// TestDeployHelmChartFromRepo_GetwdError covers chart.go:207-209.
func TestDeployHelmChartFromRepo_GetwdError(t *testing.T) {
	defer stubGuard(&scOsGetwd, func() (string, error) { return "", fmt.Errorf("boom-repo-getwd") })()

	err := deployHelmChartFromRepo(repoChartInstallOpts{
		chartInstallOpts: chartInstallOpts{
			chartName:   "my-app",
			timeout:     "5m",
			clusterName: "dev",
		},
		repo:    "artifactory",
		version: "1.0.0",
	})
	if err == nil {
		t.Fatal("expected getwd error, got nil")
	}
	if !contains(err.Error(), "failed to get working directory") || !contains(err.Error(), "boom-repo-getwd") {
		t.Errorf("error = %q, want getwd wrap around boom-repo-getwd", err.Error())
	}
}

// TestDeployHelmChartFromRepo_VerboseAddsDebug covers chart.go:226-228 — the
// verbose branch appends --debug to the repo install helm args.
func TestDeployHelmChartFromRepo_VerboseAddsDebug(t *testing.T) {
	origVerbose := taskrunner.IsVerbose()
	t.Cleanup(func() { taskrunner.SetVerbose(origVerbose) })
	taskrunner.SetVerbose(true)

	tmpDir := t.TempDir()
	var installArgs []string

	defer stubGuard(&scOsGetwd, func() (string, error) { return tmpDir, nil })()
	defer stubGuard(&scExecCommand, func(name string, args ...string) *exec.Cmd {
		if len(args) > 0 && args[0] == "upgrade" {
			installArgs = append([]string{name}, args...)
		}
		return exec.Command("echo", "mock")
	})()
	defer stubGuard(&scConfigGetDockerRemote, func(string) (*config.DockerRemoteConfig, error) {
		return nil, fmt.Errorf("no docker remote")
	})()
	defer stubGuard(&scConfigGetHelmRemote, func(string) (*config.HelmRemoteConfig, error) {
		return nil, fmt.Errorf("no helm remote")
	})()
	// A resolved cluster now pins the kube-context, so the lookup has to answer
	// rather than being skipped because --cluster was not typed.
	defer stubGuard(&configGetCluster, func(name string) (*config.ClusterConfig, error) {
		return &config.ClusterConfig{Registries: []string{"reg:5000"}, KubeContext: name + "-ctx"}, nil
	})()
	defer stubGuard(&deps.TaskRunner, taskrunner.NewTestTaskRunner(func(_ string, _ *exec.Cmd) error { return nil }))()

	err := deployHelmChartFromRepo(repoChartInstallOpts{
		chartInstallOpts: chartInstallOpts{
			chartName:   "my-app",
			timeout:     "5m",
			clusterName: "dev",
		},
		repo:    "artifactory",
		version: "1.0.0",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if joined := strings.Join(installArgs, " "); !contains(joined, "--debug") {
		t.Fatalf("expected --debug in repo install helm args, got: %s", joined)
	}
}

// TestDeployAllCharts_TestChartsFailure covers charts.go:87-89 — a test-charts
// task failure surfaces as "failed to test charts".
func TestDeployAllCharts_TestChartsFailure(t *testing.T) {
	origDeps := deps
	t.Cleanup(func() { deps = origDeps })
	deps = hcTestDeps(nil, nil)

	tmpDir := t.TempDir()
	defer stubGuard(&configGetCluster, func(string) (*config.ClusterConfig, error) {
		return &config.ClusterConfig{KubeContext: "ctx"}, nil
	})()
	defer stubGuard(&hcOsGetwd, func() (string, error) { return tmpDir, nil })()
	defer stubGuard(&hcHasSubdirsFn, func(string) bool { return true })()
	defer stubGuard(&deps.TaskRunner, taskRunnerFromRunWithVars(func(_, task string, _ map[string]string) error {
		if task == "test-charts" {
			return fmt.Errorf("helm test exploded")
		}
		return nil
	}))()

	err := deployAllCharts("dev", true)
	if err == nil {
		t.Fatal("expected test-charts failure, got nil")
	}
	if !contains(err.Error(), "failed to test charts") || !contains(err.Error(), "helm test exploded") {
		t.Errorf("error = %q, want test-charts wrap", err.Error())
	}
}

// TestBuildNamedImage_StageTaskFailureTolerated covers images.go:159-161 — a
// failing stage-artifacts task is logged and tolerated; the build still succeeds.
func TestBuildNamedImage_StageTaskFailureTolerated(t *testing.T) {
	origDeps := deps
	t.Cleanup(func() { deps = origDeps })
	deps = ciTestDeps(nil, nil)

	var stageAttempted bool
	defer stubGuard(&builderFindOne, func(_, name string) (*builder.DockerImage, error) {
		return &builder.DockerImage{Name: name}, nil
	})()
	defer stubGuard(&deps.TaskRunner, taskRunnerFromRun(func(_, task string) error {
		if strings.HasPrefix(task, "stage-artifacts") {
			stageAttempted = true
			return fmt.Errorf("stage failed")
		}
		return nil
	}))()
	defer stubGuard(&ciBuildImageLabelsFn, func(string, string) builder.ImageLabels { return builder.ImageLabels{} })()
	defer stubGuard(&builderBuildOne, func(_, _, _, _, _ string, _ bool, _ builder.ImageLabels) error { return nil })()

	err := buildNamedImage("/w", "./containers", "my-app", "1.0.0", "1.0.0", "")
	if err != nil {
		t.Fatalf("expected tolerated stage failure, got error: %v", err)
	}
	if !stageAttempted {
		t.Error("expected the stage-artifacts task to be attempted")
	}
}

// TestBuildAndStageAll_StageTaskFailureTolerated covers images.go:214-216 — a
// failing stage-artifacts task is logged and tolerated in the bulk path.
func TestBuildAndStageAll_StageTaskFailureTolerated(t *testing.T) {
	origDeps := deps
	t.Cleanup(func() { deps = origDeps })
	deps = ciTestDeps(nil, nil)

	var stageAttempted bool
	defer stubGuard(&builderDiscoverDockerfiles, func(string) ([]builder.DockerImage, error) {
		return []builder.DockerImage{{Name: "app1"}}, nil
	})()
	defer stubGuard(&deps.TaskRunner, taskRunnerFromRun(func(_, task string) error {
		if task == "stage-artifacts" {
			stageAttempted = true
			return fmt.Errorf("stage failed")
		}
		return nil
	}))()
	defer stubGuard(&ciBuildImageLabelsFn, func(string, string) builder.ImageLabels { return builder.ImageLabels{} })()
	defer stubGuard(&builderBuildAll, func(_, _, _, _ string, _ bool, _ builder.ImageLabels) error { return nil })()

	err := buildAndStageAll("/w", "./containers", "1.0.0", "1.0.0", "")
	if err != nil {
		t.Fatalf("expected tolerated stage failure, got error: %v", err)
	}
	if !stageAttempted {
		t.Error("expected the stage-artifacts task to be attempted")
	}
}

// TestHandleEjectOrPlan_GetwdError covers eject.go:52-54.
func TestHandleEjectOrPlan_GetwdError(t *testing.T) {
	defer stubGuard(&osGetwd, func() (string, error) { return "", fmt.Errorf("no-cwd") })()

	err := handleEjectOrPlan([]string{"install-charts"}, false)
	if err == nil {
		t.Fatal("expected getwd error, got nil")
	}
	if !contains(err.Error(), "failed to get working directory") || !contains(err.Error(), "no-cwd") {
		t.Errorf("error = %q, want getwd wrap around no-cwd", err.Error())
	}
}

// TestS3AssetsCmd_RunEDispatch drives the RunE closure via the command surface:
// the missing --source-dir is rejected.
func TestS3AssetsCmd_RunEDispatch(t *testing.T) {
	root := newTestCmd()
	defer stubGuard(&configGetCluster, func(string) (*config.ClusterConfig, error) {
		return &config.ClusterConfig{}, nil
	})()
	defer stubGuard(&s3SourceDir, "")()

	root.SetArgs([]string{"s3-assets", "--cluster", "dev"})
	root.SilenceUsage = true
	root.SilenceErrors = true
	err := root.Execute()
	if err == nil {
		t.Fatal("expected generic-flag validation error, got nil")
	}
	if !contains(err.Error(), "--source-dir is required") {
		t.Errorf("error = %q, want source-dir requirement", err.Error())
	}
}
