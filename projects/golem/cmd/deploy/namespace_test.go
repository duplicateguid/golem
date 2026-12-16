package deploy

import (
	"os"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/cmdutil"
)

func TestNamespaceArgs(t *testing.T) {
	tests := []struct {
		name            string
		namespace       string
		createNamespace bool
		wantInstall     string
		wantTest        string
	}{
		{name: "neither flag", wantInstall: "", wantTest: ""},
		{name: "namespace only", namespace: "my-ns", wantInstall: "--namespace my-ns", wantTest: "--namespace my-ns"},
		{name: "namespace and create", namespace: "my-ns", createNamespace: true,
			wantInstall: "--namespace my-ns --create-namespace", wantTest: "--namespace my-ns"},
		{name: "create only", createNamespace: true, wantInstall: "--create-namespace", wantTest: ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			defer stubGuard(&namespace, tt.namespace)()
			defer stubGuard(&createNamespace, tt.createNamespace)()

			if got := installNamespaceArg(); got != tt.wantInstall {
				t.Errorf("installNamespaceArg() = %q, want %q", got, tt.wantInstall)
			}
			if got := testNamespaceArg(); got != tt.wantTest {
				t.Errorf("testNamespaceArg() = %q, want %q", got, tt.wantTest)
			}
			assertVar(t, "install-charts", buildInstallVars("dev", "ctx", false), "NAMESPACE_ARG", tt.wantInstall)
			assertVar(t, "test-charts", buildTestVars("dev", false), "NAMESPACE_ARG", tt.wantTest)
		})
	}
}

// assertVar checks a task variable: an empty want means the variable must be
// left unset so the generated task falls back to its declared empty default.
func assertVar(t *testing.T, task string, vars map[string]string, key, want string) {
	t.Helper()
	got, ok := vars[key]
	if want == "" {
		if ok {
			t.Errorf("%s: %s = %q, want it unset", task, key, got)
		}
		return
	}
	if got != want {
		t.Errorf("%s: %s = %q, want %q", task, key, got, want)
	}
}

// TestNamespaceFlagsOnEveryChartInstallSurface pins --namespace/-n and
// --create-namespace to all three surfaces that install charts.
func TestNamespaceFlagsOnEveryChartInstallSurface(t *testing.T) {
	root := NewDeployCmd(testDeps())

	tests := []struct {
		name string
		path []string
	}{
		{name: "deploy", path: nil},
		{name: "deploy charts", path: []string{"charts"}},
		{name: "deploy chart", path: []string{"chart"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cmd, _, err := root.Find(tt.path)
			if err != nil {
				t.Fatalf("Find(%v): %v", tt.path, err)
			}
			ns := cmd.Flags().Lookup("namespace")
			if ns == nil {
				t.Fatal("--namespace flag missing")
			}
			if ns.Shorthand != "n" {
				t.Errorf("--namespace shorthand = %q, want %q", ns.Shorthand, "n")
			}
			if cmd.Flags().Lookup("create-namespace") == nil {
				t.Error("--create-namespace flag missing")
			}
		})
	}
}

// TestPluralAndRootSurfacesForwardNamespace drives 'deploy charts' and the root
// 'deploy' and checks the namespace reaches install-charts as NAMESPACE_ARG.
func TestPluralAndRootSurfacesForwardNamespace(t *testing.T) {
	workDir := t.TempDir()
	defer stubGuard(&namespace, "my-ns")()
	defer stubGuard(&createNamespace, true)()

	surfaces := []struct {
		name  string
		drive func(d Deps) error
	}{
		{name: "deploy charts", drive: func(Deps) error { return deployAllCharts("dev", false) }},
		{name: "deploy", drive: func(d Deps) error { return runFullDeploy(d, "dev", true, false) }},
	}

	for _, s := range surfaces {
		t.Run(s.name, func(t *testing.T) {
			vars := chartInstallVarsFor(t, workDir, s.drive)
			if got, want := vars["NAMESPACE_ARG"], "--namespace my-ns --create-namespace"; got != want {
				t.Errorf("NAMESPACE_ARG = %q, want %q", got, want)
			}
		})
	}
}

func TestExportNamespaceHandoff(t *testing.T) {
	tests := []struct {
		name      string
		namespace string
		inherited string
		hadPrev   bool
		wantDur   string
		wantSet   bool
	}{
		{name: "namespace exported", namespace: "my-ns", wantDur: "--namespace my-ns", wantSet: true},
		{name: "no namespace leaves it unset", wantSet: false},
		{name: "no namespace clears an inherited value", inherited: "--namespace outer", hadPrev: true, wantSet: false},
		{name: "namespace replaces an inherited value", namespace: "my-ns", inherited: "--namespace outer", hadPrev: true,
			wantDur: "--namespace my-ns", wantSet: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv(namespaceHandoffEnv, tt.inherited)
			if !tt.hadPrev {
				_ = os.Unsetenv(namespaceHandoffEnv)
			}
			defer stubGuard(&namespace, tt.namespace)()
			defer stubGuard(&createNamespace, false)()

			t.Setenv(cmdutil.TestNamespaceHandoffEnv, "")
			cleanup := exportNamespaceHandoff()
			if got := os.Getenv(cmdutil.TestNamespaceHandoffEnv); got != tt.namespace {
				t.Errorf("during install: %s = %q, want %q", cmdutil.TestNamespaceHandoffEnv, got, tt.namespace)
			}
			got, set := os.LookupEnv(namespaceHandoffEnv)
			if set != tt.wantSet || got != tt.wantDur {
				t.Errorf("during install: %s = %q (set=%v), want %q (set=%v)", namespaceHandoffEnv, got, set, tt.wantDur, tt.wantSet)
			}

			cleanup()
			got, set = os.LookupEnv(namespaceHandoffEnv)
			if set != tt.hadPrev || got != tt.inherited {
				t.Errorf("after cleanup: %s = %q (set=%v), want %q (set=%v)", namespaceHandoffEnv, got, set, tt.inherited, tt.hadPrev)
			}
		})
	}
}

func TestCheckNamespaceHandoff(t *testing.T) {
	tests := []struct {
		name            string
		handoff         string
		namespace       string
		createNamespace bool
		wantErr         bool
	}{
		{name: "no parent handoff", namespace: "anything"},
		{name: "forwarded namespace matches", handoff: "--namespace my-ns", namespace: "my-ns"},
		{name: "forwarded namespace and create match", handoff: "--namespace my-ns --create-namespace",
			namespace: "my-ns", createNamespace: true},
		{name: "old task dropped the namespace", handoff: "--namespace my-ns", wantErr: true},
		{name: "old task dropped create-namespace", handoff: "--namespace my-ns --create-namespace",
			namespace: "my-ns", wantErr: true},
		{name: "task hardcodes a different namespace", handoff: "--namespace my-ns", namespace: "other", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv(namespaceHandoffEnv, tt.handoff)
			defer stubGuard(&namespace, tt.namespace)()
			defer stubGuard(&createNamespace, tt.createNamespace)()

			err := checkNamespaceHandoff("my-chart")
			if !tt.wantErr {
				if err != nil {
					t.Fatalf("checkNamespaceHandoff() error = %v", err)
				}
				return
			}
			if err == nil {
				t.Fatal("checkNamespaceHandoff() error = nil, want a refusal")
			}
			for _, want := range []string{"my-chart", tt.handoff, "{{.NAMESPACE_ARG}}"} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error %q does not mention %q", err, want)
				}
			}
		})
	}
}

// TestInvalidNamespaceRejectedBeforeAnyTask checks every deploy surface that
// accepts --namespace rejects a value that is not a Kubernetes namespace before
// it can reach NAMESPACE_ARG, which the generated tasks expand unquoted into a
// shell command line.
func TestInvalidNamespaceRejectedBeforeAnyTask(t *testing.T) {
	tests := []struct {
		name string
		args []string
	}{
		{name: "deploy", args: []string{"--cluster", "dev"}},
		{name: "deploy charts", args: []string{"charts", "--cluster", "dev"}},
		{name: "deploy chart", args: []string{"chart", "my-chart", "--cluster", "dev"}},
		{name: "deploy charts --plan", args: []string{"charts", "--plan"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ran := false
			d := testDeps()
			d.TaskRunner = taskRunnerFromRunWithVars(func(string, string, map[string]string) error {
				ran = true
				return nil
			})
			root := NewDeployCmd(d)
			t.Cleanup(resetEjectFlags)
			t.Cleanup(resetNamespaceFlags)
			root.SetArgs(append(tt.args, "--namespace", "bad; touch pwned"))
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
