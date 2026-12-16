//go:build integration && linux

package integration

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Namespace wiring integration coverage: --namespace and
// --create-namespace on the plural and root deploy surfaces reach every
// per-chart helm install through NAMESPACE_ARG in a real 'task' expansion, and
// an install-charts task that predates NAMESPACE_ARG is refused rather than
// installing into the kube-context's namespace.

// namespaceArgToken is the generated tasks' namespace variable.
const namespaceArgToken = "{{.NAMESPACE_ARG}}"

// withoutNamespaceArg returns taskfile with {{.NAMESPACE_ARG}} removed from
// every 'gol <surface> chart' line: the shape of a chart task generated
// before NAMESPACE_ARG existed. It is derived from the current generator
// output so only the namespace token differs from what users get today.
func withoutNamespaceArg(t *testing.T, taskfile, surface string) string {
	t.Helper()
	lines := strings.Split(taskfile, "\n")
	stripped := 0
	for i, line := range lines {
		if !strings.Contains(line, "gol "+surface+" chart ") || !strings.Contains(line, namespaceArgToken) {
			continue
		}
		lines[i] = strings.Replace(line, " "+namespaceArgToken, "", 1)
		stripped++
	}
	if stripped == 0 {
		t.Fatalf("generated taskfile has no 'gol %s chart' line carrying %s:\n%s", surface, namespaceArgToken, taskfile)
	}
	return strings.Join(lines, "\n")
}

// helmInstalls returns the captured 'helm upgrade' invocations.
func helmInstalls(t *testing.T, logFile string) [][]string {
	t.Helper()
	data, err := os.ReadFile(logFile)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatalf("read helm stub log %s: %v", logFile, err)
	}
	var installs [][]string
	for _, line := range strings.Split(string(data), "\n") {
		if args := strings.Fields(line); len(args) > 0 && args[0] == "upgrade" {
			installs = append(installs, args)
		}
	}
	return installs
}

func runNamespaceSurface(t *testing.T, taskfile string, args []string) (string, int, [][]string) {
	t.Helper()
	fixture := profileFixture(t)
	fixture.files[taskfileRelativePath] = taskfile
	dir := fixture.scaffold(t)
	writeProfileClusterConfig(t, dir)
	helmStub, helmLog := stubToolCapture(t, helmTool)
	dockerStub, _ := stubToolCapture(t, dockerTool)

	out, exitCode := runGolemWithStubs(t, dir, []string{helmStub, dockerStub, golemShimDir(t)}, args...)
	return out, exitCode, helmInstalls(t, helmLog)
}

func TestNamespaceForwardedAcrossDeploySurfaces(t *testing.T) {
	nsFlags := []string{"--namespace", "my-ns", "--create-namespace"}
	surfaces := []struct {
		name string
		args []string
	}{
		{name: "deploy chart", args: []string{deployCmd, chartCmd, profileChartName, clusterFlag, profileClusterName}},
		{name: "deploy charts", args: []string{deployCmd, "charts", clusterFlag, profileClusterName}},
		{name: "deploy", args: []string{deployCmd, clusterFlag, profileClusterName}},
	}

	for _, s := range surfaces {
		t.Run(s.name, func(t *testing.T) {
			t.Parallel()
			out, exitCode, installs := runNamespaceSurface(t, generatedTaskfile(t), append(s.args, nsFlags...))
			if exitCode != 0 {
				t.Fatalf("golem exited %d:\n%s", exitCode, out)
			}
			if len(installs) != 1 {
				t.Fatalf("helm installs = %v, want exactly one", installs)
			}
			args := installs[0]
			i := slices.Index(args, "--namespace")
			if i < 0 || i+1 >= len(args) || args[i+1] != "my-ns" {
				t.Errorf("helm install has no --namespace my-ns: %v", args)
			}
			if !slices.Contains(args, "--create-namespace") {
				t.Errorf("helm install has no --create-namespace: %v", args)
			}
		})
	}
}

// TestNamespaceRefusedByPreNamespaceTask covers the upgrade path: a task
// generated before NAMESPACE_ARG drops the flags, and the child install
// refuses instead of silently targeting the kube-context's namespace. The root
// 'gol deploy' is a surface of its own: it exports the handoff separately
// from 'deploy charts', and losing that export passed every other test.
func TestNamespaceRefusedByPreNamespaceTask(t *testing.T) {
	surfaces := []struct {
		name string
		args []string
	}{
		{name: "deploy charts", args: []string{deployCmd, "charts", clusterFlag, profileClusterName, "--namespace", "my-ns"}},
		{name: "deploy", args: []string{deployCmd, clusterFlag, profileClusterName, "--namespace", "my-ns"}},
	}
	for _, s := range surfaces {
		t.Run(s.name, func(t *testing.T) {
			t.Parallel()
			taskfile := withoutNamespaceArg(t, generatedTaskfile(t), deployCmd)
			out, exitCode, installs := runNamespaceSurface(t, taskfile, s.args)
			if exitCode == 0 {
				t.Fatalf("expected a non-zero exit, got 0:\n%s", out)
			}
			if !strings.Contains(out, namespaceArgToken) {
				t.Errorf("output should tell the user to add %s:\n%s", namespaceArgToken, out)
			}
			if len(installs) != 0 {
				t.Errorf("helm must not install anything, got %v", installs)
			}
		})
	}
}

// helmTests returns the captured 'helm test' invocations.
func helmTests(t *testing.T, logFile string) [][]string {
	t.Helper()
	data, err := os.ReadFile(logFile)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatalf("read helm stub log %s: %v", logFile, err)
	}
	var tests [][]string
	for _, line := range strings.Split(string(data), "\n") {
		if args := strings.Fields(line); len(args) > 0 && args[0] == "test" {
			tests = append(tests, args)
		}
	}
	return tests
}

// shardedTestHook is what the helm stub prints for 'helm get hooks': one
// Job-based test hook, the shape of a sharded e2e suite whose pods
// 'helm test --logs' cannot fetch, so golem lists and streams them itself.
const shardedTestHook = `---
apiVersion: batch/v1
kind: Job
metadata:
  name: ` + shardedHookJob + `
  annotations:
    helm.sh/hook: test
`

const (
	shardedHookJob = profileChartName + "-e2e"
	shardPod0      = shardedHookJob + "-0-aaaaa"
	shardPod1      = shardedHookJob + "-1-bbbbb"
	testNamespace  = "my-ns"
)

// helmTestRun is the outcome of one surface run against the sharded-test stubs.
type helmTestRun struct {
	out        string
	exitCode   int
	helmLog    string
	kubectlLog string
}

// shardedTestStubs returns helm and kubectl stubs that record every call.
// helm reports shardedTestHook; kubectl lists two shard pods (out of order, as
// the API may) and prints a line of logs for each.
func shardedTestStubs(t *testing.T) (helmDir, helmLog, kubectlDir, kubectlLog string) {
	t.Helper()
	helmLog = filepath.Join(t.TempDir(), helmTool+".log")
	helmDir = stubToolScript(t, helmTool, fmt.Sprintf(`echo "$@" >> %q
if [ "$1" = get ] && [ "$2" = hooks ]; then
  cat <<'HOOKS'
%sHOOKS
fi
exit 0`, helmLog, shardedTestHook))

	kubectlLog = filepath.Join(t.TempDir(), "kubectl.log")
	kubectlDir = stubToolScript(t, "kubectl", fmt.Sprintf(`echo "$@" >> %q
case "$1" in
  get) printf '%%s %%s' %q %q ;;
  logs) echo "log line from $2" ;;
esac
exit 0`, kubectlLog, shardPod1, shardPod0))
	return helmDir, helmLog, kubectlDir, kubectlLog
}

func runHelmTestSurface(t *testing.T, taskfile string, args []string) helmTestRun {
	t.Helper()
	fixture := profileFixture(t)
	fixture.files[taskfileRelativePath] = taskfile
	dir := fixture.scaffold(t)
	writeProfileClusterConfig(t, dir)
	helmDir, helmLog, kubectlDir, kubectlLog := shardedTestStubs(t)
	dockerStub, _ := stubToolCapture(t, dockerTool)

	out, exitCode := runGolemWithStubs(t, dir, []string{helmDir, kubectlDir, dockerStub, golemShimDir(t)}, args...)
	return helmTestRun{out: out, exitCode: exitCode, helmLog: helmLog, kubectlLog: kubectlLog}
}

// optionalStubLog reads a stub log that is absent when the tool never ran.
func optionalStubLog(t *testing.T, logFile string) string {
	t.Helper()
	data, err := os.ReadFile(logFile)
	if os.IsNotExist(err) {
		return ""
	}
	if err != nil {
		t.Fatalf("read stub log %s: %v", logFile, err)
	}
	return string(data)
}

// assertShardedTestsInNamespace checks that helm test, hook discovery, pod
// listing and every shard's log collection all targeted the namespace.
func assertShardedTestsInNamespace(t *testing.T, run helmTestRun) {
	t.Helper()
	runs := helmTests(t, run.helmLog)
	if len(runs) != 1 {
		t.Fatalf("helm test runs = %v, want exactly one", runs)
	}
	if i := slices.Index(runs[0], "--namespace"); i < 0 || i+1 >= len(runs[0]) || runs[0][i+1] != testNamespace {
		t.Errorf("helm test has no --namespace %s: %v", testNamespace, runs[0])
	}
	target := "--context " + profileKubeContext + " -n " + testNamespace
	assertOutputContains(t, readStubLog(t, run.helmLog), []string{
		"get hooks " + profileChartName + " --kube-context " + profileKubeContext + " --namespace " + testNamespace,
	})
	assertOutputContains(t, readStubLog(t, run.kubectlLog), []string{
		"get pods -l job-name=" + shardedHookJob + " -o jsonpath={.items[*].metadata.name} " + target,
		"logs " + shardPod0 + " --all-containers " + target,
		"logs " + shardPod1 + " --all-containers " + target,
	})
	assertOutputContains(t, run.out, []string{"POD LOGS: " + shardPod0, "POD LOGS: " + shardPod1})
}

// TestNamespaceReachesHelmTests covers every surface that runs test-charts:
// the namespace reaches 'helm test', hook discovery and the log collection of
// every pod of a sharded Job hook through NAMESPACE_ARG, and a test-charts
// task that predates NAMESPACE_ARG is refused instead of testing a same-named
// release in the kube-context's namespace.
func TestNamespaceReachesHelmTests(t *testing.T) {
	nsFlags := []string{clusterFlag, profileClusterName, "--namespace", testNamespace}
	surfaces := []struct {
		name         string
		args         []string
		wantInstalls int
	}{
		{name: "deploy charts --run-helm-tests", args: []string{deployCmd, "charts", "--run-helm-tests"}, wantInstalls: 1},
		{name: "deploy --run-helm-tests", args: []string{deployCmd, "--run-helm-tests"}, wantInstalls: 1},
		{name: "test", args: []string{testCmd}},
		{name: "test charts", args: []string{testCmd, "charts"}},
	}
	for _, s := range surfaces {
		args := append(append([]string{}, s.args...), nsFlags...)
		t.Run(s.name+"/forwarded", func(t *testing.T) {
			t.Parallel()
			run := runHelmTestSurface(t, generatedTaskfile(t), args)
			if run.exitCode != 0 {
				t.Fatalf("golem exited %d:\n%s", run.exitCode, run.out)
			}
			if installs := helmInstalls(t, run.helmLog); len(installs) != s.wantInstalls {
				t.Errorf("helm installs = %v, want %d", installs, s.wantInstalls)
			}
			assertShardedTestsInNamespace(t, run)
		})
		t.Run(s.name+"/pre-namespace task refused", func(t *testing.T) {
			t.Parallel()
			assertHelmTestsRefused(t, runHelmTestSurface(t, withoutNamespaceArg(t, generatedTaskfile(t), testCmd), args))
		})
	}
}

// assertHelmTestsRefused checks a test-charts task that dropped the namespace
// was refused before helm test or any log collection ran.
func assertHelmTestsRefused(t *testing.T, run helmTestRun) {
	t.Helper()
	if run.exitCode == 0 {
		t.Fatalf("expected a non-zero exit, got 0:\n%s", run.out)
	}
	if !strings.Contains(run.out, namespaceArgToken) {
		t.Errorf("output should tell the user to add %s:\n%s", namespaceArgToken, run.out)
	}
	if runs := helmTests(t, run.helmLog); len(runs) != 0 {
		t.Errorf("helm test must not run, got %v", runs)
	}
	// golem itself lists kube-contexts through kubectl; only the log
	// collection must not have run.
	assertOutputExcludes(t, optionalStubLog(t, run.kubectlLog), []string{"get pods", "logs "})
}
