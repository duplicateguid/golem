package test

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"reflect"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/config"
	"github.com/duplicateguid/golem/projects/golem/internal/taskrunner"
)

// shardedJobHooks is `helm get hooks` output for a release whose test hook is
// an indexed Job, alongside a non-test hook that must be ignored.
const shardedJobHooks = `---
# Source: my-app/templates/pre-install.yaml
apiVersion: batch/v1
kind: Job
metadata:
  name: migrate
  annotations:
    helm.sh/hook: pre-install
---
# Source: my-app/templates/tests/e2e.yaml
apiVersion: batch/v1
kind: Job
metadata:
  name: e2e
  annotations:
    helm.sh/hook: test
spec:
  completionMode: Indexed
  completions: 2
  parallelism: 2
`

func TestParseTestHooks(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		want    []testHook
		wantErr bool
	}{
		{name: "empty output", input: "", want: nil},
		{name: "comment-only documents", input: "---\n# Source: c/templates/none.yaml\n---\n", want: nil},
		{
			name: "pod hook",
			input: `---
# Source: c/templates/tests/smoke.yaml
apiVersion: v1
kind: Pod
metadata:
  name: smoke
  namespace: apps
  annotations:
    "helm.sh/hook": test
`,
			want: []testHook{{Kind: "Pod", Name: "smoke", Namespace: "apps"}},
		},
		{
			name:  "job hook with non-test hook ignored",
			input: shardedJobHooks,
			want:  []testHook{{Kind: "Job", Name: "e2e"}},
		},
		{
			name: "legacy test-success and comma-separated hook list",
			input: `apiVersion: v1
kind: Pod
metadata:
  name: legacy
  annotations:
    helm.sh/hook: test-success
---
apiVersion: batch/v1
kind: Job
metadata:
  name: multi
  annotations:
    helm.sh/hook: post-install, test
---
apiVersion: v1
kind: ConfigMap
metadata:
  name: no-annotations
`,
			want: []testHook{{Kind: "Pod", Name: "legacy"}, {Kind: "Job", Name: "multi"}},
		},
		{
			name: "stable order by hook weight",
			input: `kind: Pod
metadata:
  name: late
  annotations: {helm.sh/hook: test, helm.sh/hook-weight: "5"}
---
kind: Pod
metadata:
  name: first-default
  annotations: {helm.sh/hook: test}
---
kind: Pod
metadata:
  name: early
  annotations: {helm.sh/hook: test, helm.sh/hook-weight: "-1"}
---
kind: Pod
metadata:
  name: second-default
  annotations: {helm.sh/hook: test, helm.sh/hook-weight: "bogus"}
`,
			want: []testHook{
				{Kind: "Pod", Name: "early", Weight: -1},
				{Kind: "Pod", Name: "first-default"},
				{Kind: "Pod", Name: "second-default"},
				{Kind: "Pod", Name: "late", Weight: 5},
			},
		},
		{name: "malformed yaml", input: "kind: [unterminated\n", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseTestHooks([]byte(tt.input))
			if tt.wantErr {
				if err == nil {
					t.Fatal("expected a parse error, got nil")
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("parseTestHooks() = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestFilterHooks(t *testing.T) {
	hooks := []testHook{{Kind: "Pod", Name: "a"}, {Kind: "Job", Name: "b"}, {Kind: "Pod", Name: "c"}}

	tests := []struct {
		name    string
		filters []string
		want    []string
	}{
		{name: "no filters keeps all", filters: nil, want: []string{"a", "b", "c"}},
		{name: "include", filters: []string{"name=b"}, want: []string{"b"}},
		{name: "repeated include", filters: []string{"name=a", "name=c"}, want: []string{"a", "c"}},
		{name: "comma-joined include", filters: []string{"name=a,name=b"}, want: []string{"a", "b"}},
		{name: "exclude", filters: []string{"!name=b"}, want: []string{"a", "c"}},
		{name: "include and exclude", filters: []string{"name=a,name=b", "!name=a"}, want: []string{"b"}},
		{name: "unknown and malformed filters ignored", filters: []string{"kind=Pod", "garbage"}, want: []string{"a", "b", "c"}},
		{name: "include matching nothing", filters: []string{"name=zzz"}, want: nil},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got []string
			for _, h := range filterHooks(hooks, tt.filters) {
				got = append(got, h.Name)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("filterHooks(%v) = %v, want %v", tt.filters, got, tt.want)
			}
		})
	}
}

func TestPodsForHook(t *testing.T) {
	tests := []struct {
		name        string
		hook        testHook
		kubeContext string
		kubectlOut  string
		kubectlErr  error
		want        []string
		wantArgs    []string
		wantErr     error
		wantErrText string
	}{
		{
			name: "pod hook is its own pod",
			hook: testHook{Kind: "Pod", Name: "smoke"},
			want: []string{"smoke"},
		},
		{
			name:        "job hook lists every shard",
			hook:        testHook{Kind: "Job", Name: "e2e", Namespace: "apps"},
			kubeContext: "ctx",
			kubectlOut:  "e2e-1-fghij e2e-0-abcde",
			want:        []string{"e2e-0-abcde", "e2e-1-fghij"},
			wantArgs: []string{"kubectl", "get", "pods", "-l", "job-name=e2e", "-o",
				"jsonpath={.items[*].metadata.name}", "--context", "ctx", "-n", "apps"},
		},
		{
			name:       "job hook without context or namespace",
			hook:       testHook{Kind: "Job", Name: "e2e"},
			kubectlOut: "e2e-0-abcde\n",
			want:       []string{"e2e-0-abcde"},
			wantArgs: []string{"kubectl", "get", "pods", "-l", "job-name=e2e", "-o",
				"jsonpath={.items[*].metadata.name}"},
		},
		{
			name:    "job hook with no pods left",
			hook:    testHook{Kind: "Job", Name: "e2e"},
			wantErr: errNoJobPods,
		},
		{
			name:        "kubectl failure",
			hook:        testHook{Kind: "Job", Name: "e2e"},
			kubectlErr:  errors.New("connection refused"),
			wantErrText: "connection refused",
		},
		{
			name: "other kinds are skipped",
			hook: testHook{Kind: "ConfigMap", Name: "fixtures"},
			want: nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var gotArgs []string
			defer stubGuard(&tscCommandOutputFn, func(name string, args ...string) ([]byte, error) {
				gotArgs = append([]string{name}, args...)
				return []byte(tt.kubectlOut), tt.kubectlErr
			})()

			got, err := podsForHook(tt.hook, tt.kubeContext)
			if tt.wantErr != nil || tt.wantErrText != "" {
				if err == nil {
					t.Fatal("expected an error, got nil")
				}
				if tt.wantErr != nil && !errors.Is(err, tt.wantErr) {
					t.Fatalf("error = %v, want %v", err, tt.wantErr)
				}
				if !strings.Contains(err.Error(), tt.wantErrText) {
					t.Fatalf("error = %q, want it to contain %q", err, tt.wantErrText)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("podsForHook() = %v, want %v", got, tt.want)
			}
			if tt.wantArgs != nil && !reflect.DeepEqual(gotArgs, tt.wantArgs) {
				t.Fatalf("kubectl args = %v, want %v", gotArgs, tt.wantArgs)
			}
		})
	}
}

func TestCommandOutput(t *testing.T) {
	tests := []struct {
		name        string
		script      string
		wantOut     string
		wantErrText string
	}{
		{name: "stdout captured", script: "echo hello", wantOut: "hello\n"},
		{name: "stderr folded into error", script: "echo boom >&2; exit 3", wantErrText: "boom"},
		{name: "failure without stderr", script: "exit 4", wantErrText: "exit status 4"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out, err := commandOutput("sh", "-c", tt.script)
			if tt.wantErrText != "" {
				if err == nil {
					t.Fatal("expected an error, got nil")
				}
				if !strings.Contains(err.Error(), tt.wantErrText) {
					t.Fatalf("error = %q, want it to contain %q", err, tt.wantErrText)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if string(out) != tt.wantOut {
				t.Fatalf("output = %q, want %q", out, tt.wantOut)
			}
		})
	}
}

// captureStdout returns everything fn printed to os.Stdout (where cmdlog
// writes).
func captureStdout(t *testing.T, fn func()) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("os.Pipe: %v", err)
	}
	orig := os.Stdout
	os.Stdout = w
	done := make(chan string)
	go func() {
		b, _ := io.ReadAll(r)
		done <- string(b)
	}()
	defer func() { os.Stdout = orig }()
	fn()
	_ = w.Close()
	out := <-done
	_ = r.Close()
	return out
}

// runRecord is one command run through the stubbed task runner.
type runRecord struct {
	label string
	args  []string
}

// stubChartLogRun wires the seams testHelmChart uses and records every
// command run through the task runner. helmErr is returned for `helm test`.
func stubChartLogRun(t *testing.T, helmErr error, outputFn func(string, ...string) ([]byte, error)) *[]runRecord {
	t.Helper()
	var runs []runRecord
	t.Cleanup(stubGuard(&tscOsGetwd, func() (string, error) { return t.TempDir(), nil }))
	t.Cleanup(stubGuard(&tscConfigGetCluster, func(string) (*config.ClusterConfig, error) {
		return &config.ClusterConfig{KubeContext: "test-ctx"}, nil
	}))
	t.Cleanup(stubGuard(&tscCommandOutputFn, outputFn))
	origDeps := deps
	t.Cleanup(func() { deps = origDeps })
	deps = testDeps()
	deps.TaskRunner = taskrunner.NewTestTaskRunner(func(label string, cmd *exec.Cmd) error {
		runs = append(runs, runRecord{label: label, args: cmd.Args})
		if cmd.Args[0] == "helm" {
			return helmErr
		}
		return nil
	})
	return &runs
}

// TestTestHelmChart_CollectsShardedJobLogsOnFailure is a regression test: a
// failing test hook that is an indexed Job still has the logs of every shard
// printed, and the helm test error is what the command returns.
func TestTestHelmChart_CollectsShardedJobLogsOnFailure(t *testing.T) {
	helmErr := errors.New("1 test(s) failed")
	var outputCalls [][]string
	runs := stubChartLogRun(t, helmErr, func(name string, args ...string) ([]byte, error) {
		outputCalls = append(outputCalls, append([]string{name}, args...))
		if name == "helm" {
			return []byte(shardedJobHooks), nil
		}
		return []byte("e2e-0-abcde e2e-1-fghij"), nil
	})

	var err error
	out := captureStdout(t, func() { err = testHelmChart("my-app", "5m", "staging", "") })

	if !errors.Is(err, helmErr) {
		t.Fatalf("testHelmChart() error = %v, want the helm test error %v", err, helmErr)
	}

	wantHooksCall := []string{"helm", "get", "hooks", "my-app", "--kube-context", "test-ctx"}
	if len(outputCalls) == 0 || !reflect.DeepEqual(outputCalls[0], wantHooksCall) {
		t.Fatalf("hook discovery call = %v, want %v", outputCalls, wantHooksCall)
	}

	wantRuns := []runRecord{
		{label: "helm test my-app", args: []string{"helm", "test", "my-app", "--timeout", "5m", "--kube-context", "test-ctx"}},
		{label: "kubectl logs e2e-0-abcde", args: []string{"kubectl", "logs", "e2e-0-abcde", "--all-containers", "--context", "test-ctx"}},
		{label: "kubectl logs e2e-1-fghij", args: []string{"kubectl", "logs", "e2e-1-fghij", "--all-containers", "--context", "test-ctx"}},
	}
	if !reflect.DeepEqual(*runs, wantRuns) {
		t.Fatalf("runs = %+v, want %+v", *runs, wantRuns)
	}

	for _, header := range []string{"POD LOGS: e2e-0-abcde", "POD LOGS: e2e-1-fghij"} {
		if !strings.Contains(out, header) {
			t.Errorf("expected %q in output, got: %s", header, out)
		}
	}
}

func TestTestHelmChart_LogCollectionFailuresAreWarnings(t *testing.T) {
	tests := []struct {
		name     string
		outputFn func(string, ...string) ([]byte, error)
		wantWarn string
	}{
		{
			name: "hook discovery fails",
			outputFn: func(string, ...string) ([]byte, error) {
				return nil, errors.New("release: not found")
			},
			wantWarn: "warning: could not discover test hooks for release my-app",
		},
		{
			name: "job pods already deleted",
			outputFn: func(name string, _ ...string) ([]byte, error) {
				if name == "helm" {
					return []byte(shardedJobHooks), nil
				}
				return nil, nil
			},
			wantWarn: "warning: could not collect logs for test hook Job/e2e: no pods found",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			runs := stubChartLogRun(t, nil, tt.outputFn)

			var err error
			out := captureStdout(t, func() { err = testHelmChart("my-app", "5m", "staging", "") })

			if err != nil {
				t.Fatalf("a passing helm test must return nil despite log collection failing, got: %v", err)
			}
			if !strings.Contains(out, tt.wantWarn) {
				t.Errorf("expected warning %q in output, got: %s", tt.wantWarn, out)
			}
			if len(*runs) != 1 {
				t.Errorf("expected only helm test to run, got: %+v", *runs)
			}
		})
	}
}

func TestTestHelmChart_PodLogFailureIsWarning(t *testing.T) {
	stubChartLogRun(t, nil, func(string, ...string) ([]byte, error) {
		return []byte("kind: Pod\nmetadata:\n  name: smoke\n  namespace: apps\n  annotations:\n    helm.sh/hook: test\n"), nil
	})
	var kubectlArgs []string
	deps.TaskRunner = taskrunner.NewTestTaskRunner(func(_ string, cmd *exec.Cmd) error {
		if cmd.Args[0] == "kubectl" {
			kubectlArgs = cmd.Args
			return errors.New("container not found")
		}
		return nil
	})

	var err error
	out := captureStdout(t, func() { err = testHelmChart("my-app", "5m", "staging", "", "name=smoke") })

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	wantArgs := []string{"kubectl", "logs", "smoke", "--all-containers", "--context", "test-ctx", "-n", "apps"}
	if !reflect.DeepEqual(kubectlArgs, wantArgs) {
		t.Fatalf("kubectl args = %v, want %v", kubectlArgs, wantArgs)
	}
	if !strings.Contains(out, "warning: could not collect logs for pod smoke of test hook Pod/smoke: container not found") {
		t.Errorf("expected pod log warning in output, got: %s", out)
	}
}
