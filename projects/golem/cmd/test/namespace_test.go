package test

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/cmdutil"
	"github.com/duplicateguid/golem/projects/golem/internal/taskrunner"
)

func TestTestChartsVars_Namespace(t *testing.T) {
	tests := []struct {
		name      string
		namespace string
		want      map[string]string
	}{
		{name: "no namespace", want: map[string]string{"CLUSTER_ARG": "--cluster dev"}},
		{name: "namespace forwarded", namespace: "my-ns",
			want: map[string]string{"CLUSTER_ARG": "--cluster dev", "NAMESPACE_ARG": "--namespace my-ns"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			origDeps := deps
			t.Cleanup(func() { deps = origDeps })
			deps = testDeps()
			t.Cleanup(stubGuard(&namespace, tt.namespace))

			if got := testChartsVars("dev"); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("testChartsVars() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestNamespaceFlagOnChartTestSurfaces(t *testing.T) {
	root := newTestTestCmd()
	for _, path := range [][]string{nil, {"charts"}, {"chart"}} {
		cmd, _, err := root.Find(path)
		if err != nil {
			t.Fatalf("Find(%v): %v", path, err)
		}
		flag := cmd.Flags().Lookup("namespace")
		if flag == nil {
			t.Fatalf("%q has no --namespace flag", cmd.CommandPath())
		}
		if flag.Shorthand != "n" {
			t.Errorf("%q --namespace shorthand = %q, want n", cmd.CommandPath(), flag.Shorthand)
		}
	}
}

// TestTestHelmChart_Namespace checks a release installed into a namespace is
// tested, and its hook pods found, in that namespace — while a hook that names
// its own namespace keeps it.
func TestTestHelmChart_Namespace(t *testing.T) {
	const ownNamespaceHook = `---
apiVersion: v1
kind: Pod
metadata:
  name: smoke
  namespace: tests
  annotations:
    helm.sh/hook: test
`
	tests := []struct {
		name          string
		hooks         string
		wantHooksCall []string
		wantRuns      []runRecord
	}{
		{
			name:          "job hook inherits the release namespace",
			hooks:         shardedJobHooks,
			wantHooksCall: []string{"helm", "get", "hooks", "my-app", "--kube-context", "test-ctx", "--namespace", "my-ns"},
			wantRuns: []runRecord{
				{label: "helm test my-app", args: []string{"helm", "test", "my-app", "--timeout", "5m", "--kube-context", "test-ctx", "--namespace", "my-ns"}},
				{label: "kubectl logs e2e-0-abcde", args: []string{"kubectl", "logs", "e2e-0-abcde", "--all-containers", "--context", "test-ctx", "-n", "my-ns"}},
			},
		},
		{
			name:          "hook namespace wins",
			hooks:         ownNamespaceHook,
			wantHooksCall: []string{"helm", "get", "hooks", "my-app", "--kube-context", "test-ctx", "--namespace", "my-ns"},
			wantRuns: []runRecord{
				{label: "helm test my-app", args: []string{"helm", "test", "my-app", "--timeout", "5m", "--kube-context", "test-ctx", "--namespace", "my-ns"}},
				{label: "kubectl logs smoke", args: []string{"kubectl", "logs", "smoke", "--all-containers", "--context", "test-ctx", "-n", "tests"}},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var outputCalls [][]string
			runs := stubChartLogRun(t, nil, func(name string, args ...string) ([]byte, error) {
				outputCalls = append(outputCalls, append([]string{name}, args...))
				if name == "helm" {
					return []byte(tt.hooks), nil
				}
				return []byte("e2e-0-abcde"), nil
			})

			var err error
			_ = captureStdout(t, func() { err = testHelmChart("my-app", "5m", "staging", "my-ns") })
			if err != nil {
				t.Fatalf("testHelmChart() error = %v", err)
			}
			if len(outputCalls) == 0 || !reflect.DeepEqual(outputCalls[0], tt.wantHooksCall) {
				t.Fatalf("hook discovery call = %v, want %v", outputCalls, tt.wantHooksCall)
			}
			if !reflect.DeepEqual(*runs, tt.wantRuns) {
				t.Fatalf("runs = %+v, want %+v", *runs, tt.wantRuns)
			}
		})
	}
}

// TestTestChartsExportsNamespaceHandoff checks both task-running surfaces hand
// --namespace to the child 'gol test chart' processes while test-charts
// runs, and restore the environment afterwards.
func TestTestChartsExportsNamespaceHandoff(t *testing.T) {
	surfaces := []struct {
		name string
		run  func(string) error
	}{
		{name: "gol test", run: runTestCharts},
		{name: "gol test charts", run: testAllCharts},
	}
	for _, s := range surfaces {
		t.Run(s.name, func(t *testing.T) {
			tmp := t.TempDir()
			if err := os.WriteFile(filepath.Join(tmp, "version.yaml"), []byte("major: 0\nminor: 0\npatch: 0\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(stubGuard(&osGetwd, func() (string, error) { return tmp, nil }))
			t.Cleanup(stubGuard(&tcOsGetwd, func() (string, error) { return tmp, nil }))
			t.Cleanup(stubGuard(&namespace, "my-ns"))
			t.Setenv(cmdutil.TestNamespaceHandoffEnv, "outer")

			var during string
			origDeps := deps
			t.Cleanup(func() { deps = origDeps })
			deps = testDeps()
			deps.TaskRunner = taskrunner.NewTestTaskRunnerFromRunWithVars(func(_, _ string, _ map[string]string) error {
				during = os.Getenv(cmdutil.TestNamespaceHandoffEnv)
				return nil
			})

			if err := s.run("dev"); err != nil {
				t.Fatalf("run: %v", err)
			}
			if during != "my-ns" {
				t.Errorf("handoff during test-charts = %q, want %q", during, "my-ns")
			}
			if got := os.Getenv(cmdutil.TestNamespaceHandoffEnv); got != "outer" {
				t.Errorf("handoff after run = %q, want the inherited %q restored", got, "outer")
			}
		})
	}
}

// TestInvalidNamespaceRejectedBeforeAnyTest checks every test surface rejects
// a value that is not a Kubernetes namespace before it can reach NAMESPACE_ARG
// or a helm invocation.
func TestInvalidNamespaceRejectedBeforeAnyTest(t *testing.T) {
	tests := []struct {
		name string
		args []string
	}{
		{name: "test", args: []string{"--cluster", "dev"}},
		{name: "test charts", args: []string{"charts", "--cluster", "dev"}},
		{name: "test chart", args: []string{"chart", "my-chart", "--cluster", "dev"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ran := false
			d := testDeps()
			d.TaskRunner = taskrunner.NewTestTaskRunnerFromRunWithVars(func(string, string, map[string]string) error {
				ran = true
				return nil
			})
			root := NewTestCmd(d)
			t.Cleanup(stubGuard(&namespace, ""))
			root.SetArgs(append(tt.args, "--namespace", "$(id)"))
			root.SilenceUsage = true
			root.SilenceErrors = true

			err := root.Execute()
			if err == nil {
				t.Fatal("expected an invalid-namespace error")
			}
			if !strings.Contains(err.Error(), "invalid --namespace") {
				t.Errorf("error = %v, want an invalid --namespace error", err)
			}
			if ran {
				t.Error("no task may run with an invalid namespace")
			}
		})
	}
}
