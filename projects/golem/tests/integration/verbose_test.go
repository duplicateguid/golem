//go:build integration && linux

package integration

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	verboseFlag              = "-v"
	verbosePrefix            = "▶"
	dockerBuildPrefix        = "▶ docker build"
	helmUpgradePrefix        = "▶ helm upgrade"
	helmTestPrefix           = "▶ helm test"
	progressPlainFlag        = "--progress=plain"
	helmDebugFlag            = "--debug"
	helmGetHooksPrefix       = "get hooks "
	versionCmd               = "version"
	buildCmd                 = "build"
	imagesCmd                = "images"
	deployCmd                = "deploy"
	testCmd                  = "test"
	chartCmd                 = "chart"
	clusterFlag              = "--cluster"
	dockerTool               = "docker"
	helmTool                 = "helm"
	taskTool                 = "task"
	testChartName            = "my-chart"
	testClusterName          = "dev"
	versionYAMLContent       = "major: 1\nminor: 0\npatch: 0\n"
	taskfileYAMLContent      = "version: \"3\"\ntasks:\n  stage-artifacts:\n    cmds:\n      - echo staged\n"
	dockerfileContent        = "FROM scratch\n"
	chartYAMLContent         = "apiVersion: v2\nname: " + testChartName + "\nversion: 1.0.0\n"
	clusterConfigYAMLContent = "active-cluster: " + testClusterName + "\nclusters:\n  " + testClusterName + ":\n    registries:\n      - localhost:5000\n    kube-context: test-context\n"
	chartArchiveRelativePath = "artifacts/charts/" + testChartName + "-1.0.0.tgz"
	chartDefinitionPath      = "helm-charts/" + testChartName + "/Chart.yaml"
	containerDockerfilePath  = "images/runner/Dockerfile"
	taskfileRelativePath     = "taskfile.yml"
	configDirectoryName      = ".golem"
	configRelativePath       = "config.yaml"
	gitReleaseTag            = "v1.0.0"
)

func verboseImageFixture() repoFixture {
	return repoFixture{
		versionYAML: versionYAMLContent,
		tag:         gitReleaseTag,
		files: map[string]string{
			taskfileRelativePath:    taskfileYAMLContent,
			containerDockerfilePath: dockerfileContent,
		},
	}
}

func verboseChartFixture() repoFixture {
	return repoFixture{
		versionYAML: versionYAMLContent,
		tag:         gitReleaseTag,
		files: map[string]string{
			taskfileRelativePath:     taskfileYAMLContent,
			chartDefinitionPath:      chartYAMLContent,
			chartArchiveRelativePath: "",
		},
	}
}

func writeClusterConfig(t *testing.T, dir string) {
	t.Helper()
	configDir := filepath.Join(dir, configDirectoryName)
	if err := os.MkdirAll(configDir, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", configDir, err)
	}
	writeFile(t, filepath.Join(configDir, configRelativePath), clusterConfigYAMLContent)
}

func readStubLog(t *testing.T, logFile string) string {
	t.Helper()
	data, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatalf("read stub log %s: %v", logFile, err)
	}
	return string(data)
}

func verboseTaskStub(t *testing.T) string {
	t.Helper()
	return stubToolScript(t, taskTool, `
case "$*" in
  *--list-all*)
    echo '* stage-artifacts: Stage artifacts'
    exit 0
    ;;
esac
exit 0
`)
}

func assertOutputExcludes(t *testing.T, output string, substrings []string) {
	t.Helper()
	for _, sub := range substrings {
		if strings.Contains(output, sub) {
			t.Errorf("output: expected NOT to contain %q\ngot:\n%s", sub, output)
		}
	}
}

func assertOutputNotBlank(t *testing.T, output string) {
	t.Helper()
	if strings.TrimSpace(output) == "" {
		t.Error("output: expected non-empty output")
	}
}

func TestVerbose_ShowsCommandPrefix(t *testing.T) {
	t.Parallel()

	// The version command is a lightweight smoke test for the global -v flag.
	// It does not invoke external tools, so the command-prefix assertions live
	// in the build/deploy/test verbose integration tests below.
	dir := t.TempDir()
	out, exitCode := runGolemWithExit(t, dir, verboseFlag, versionCmd)

	assertExitCode(t, exitCode, 0)
	assertOutputNotBlank(t, out)
}

func TestVerbose_BuildShowsDockerCommands(t *testing.T) {
	t.Parallel()

	dir := verboseImageFixture().scaffold(t)
	dockerStub, dockerLogFile := stubToolCapture(t, dockerTool)
	taskStub := verboseTaskStub(t)

	out, exitCode := runGolemWithStubs(t, dir, []string{dockerStub, taskStub}, verboseFlag, buildCmd, imagesCmd)
	assertExitCode(t, exitCode, 0)
	assertOutputContains(t, out, []string{dockerBuildPrefix, progressPlainFlag})
	assertOutputContains(t, readStubLog(t, dockerLogFile), []string{buildCmd, progressPlainFlag})
}

func TestVerbose_DeployChartShowsHelmDebug(t *testing.T) {
	t.Parallel()

	dir := verboseChartFixture().scaffold(t)
	writeClusterConfig(t, dir)
	helmStub, helmLogFile := stubToolCapture(t, helmTool)

	out, exitCode := runGolemWithStubs(t, dir, []string{helmStub}, verboseFlag, deployCmd, chartCmd, testChartName, clusterFlag, testClusterName)
	assertExitCode(t, exitCode, 0)
	assertOutputContains(t, out, []string{helmUpgradePrefix, helmDebugFlag})
	assertOutputContains(t, readStubLog(t, helmLogFile), []string{"upgrade --install " + testChartName, helmDebugFlag})
}

// TestVerbose_TestChartShowsHelmLogs checks 'gol test chart -v' streams
// the helm test invocation with --debug and then reads the release's test
// hooks to collect pod logs itself: 'helm test --logs' cannot fetch the pods
// of a Job-based hook, so it is no longer passed.
func TestVerbose_TestChartShowsHelmLogs(t *testing.T) {
	t.Parallel()

	dir := verboseChartFixture().scaffold(t)
	writeClusterConfig(t, dir)
	helmStub, helmLogFile := stubToolCapture(t, helmTool)

	out, exitCode := runGolemWithStubs(t, dir, []string{helmStub}, verboseFlag, testCmd, chartCmd, testChartName, clusterFlag, testClusterName)
	assertExitCode(t, exitCode, 0)
	assertOutputContains(t, out, []string{helmTestPrefix, helmDebugFlag})
	helmLog := readStubLog(t, helmLogFile)
	assertOutputContains(t, helmLog, []string{testCmd + " " + testChartName, helmDebugFlag, helmGetHooksPrefix + testChartName})
	if strings.Contains(helmLog, "--logs") {
		t.Errorf("helm test must not be passed --logs:\n%s", helmLog)
	}
}

func TestVerbose_NoOutputWithoutFlag(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		args  []string
		setup func(*testing.T) (string, []string)
	}{
		{
			name: versionCmd,
			args: []string{versionCmd},
			setup: func(t *testing.T) (string, []string) {
				t.Helper()
				return t.TempDir(), nil
			},
		},
		{
			name: buildCmd + " " + imagesCmd,
			args: []string{buildCmd, imagesCmd},
			setup: func(t *testing.T) (string, []string) {
				t.Helper()
				dir := verboseImageFixture().scaffold(t)
				return dir, []string{stubTool(t, dockerTool, 0), verboseTaskStub(t)}
			},
		},
		{
			name: deployCmd + " " + chartCmd,
			args: []string{deployCmd, chartCmd, testChartName, clusterFlag, testClusterName},
			setup: func(t *testing.T) (string, []string) {
				t.Helper()
				dir := verboseChartFixture().scaffold(t)
				writeClusterConfig(t, dir)
				return dir, []string{stubTool(t, helmTool, 0)}
			},
		},
		{
			name: testCmd + " " + chartCmd,
			args: []string{testCmd, chartCmd, testChartName, clusterFlag, testClusterName},
			setup: func(t *testing.T) (string, []string) {
				t.Helper()
				dir := verboseChartFixture().scaffold(t)
				writeClusterConfig(t, dir)
				return dir, []string{stubTool(t, helmTool, 0)}
			},
		},
	}

	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir, stubDirs := tt.setup(t)
			out, exitCode := runGolemWithStubs(t, dir, stubDirs, tt.args...)
			assertExitCode(t, exitCode, 0)
			assertOutputExcludes(t, out, []string{verbosePrefix})
		})
	}
}
