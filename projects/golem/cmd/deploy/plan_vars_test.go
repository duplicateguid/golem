package deploy

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/config"
	"github.com/duplicateguid/golem/projects/golem/internal/ejectresolver"
	"github.com/duplicateguid/golem/projects/golem/internal/layout"
)

// chartTasksTaskfile defines the two chart tasks the deploy run invokes.
const chartTasksTaskfile = `version: "3"
tasks:
  install-charts:
    cmds: [echo install]
  test-charts:
    cmds: [echo test]
`

// chartPlanRepo scaffolds a repo with one chart and the chart tasks.
func chartPlanRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, layout.DefaultHelmCharts, "app"), 0o755); err != nil {
		t.Fatalf("mkdir charts: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "taskfile.yml"), []byte(chartTasksTaskfile), 0o644); err != nil {
		t.Fatalf("write taskfile: %v", err)
	}
	return dir
}

// stubPlanGlobals sets the deploy flag globals the plan and the run both read,
// restoring them on cleanup.
func stubPlanGlobals(t *testing.T, clusterName, timeout string, verbose bool) {
	t.Helper()
	t.Cleanup(stubGuard(&cluster, clusterName))
	t.Cleanup(stubGuard(&helmTimeout, timeout))
	t.Cleanup(stubGuard(&profile, ""))
	d := hcTestDeps(nil, nil)
	d.Verbose = func() bool { return verbose }
	t.Cleanup(stubGuard(&deps, d))
}

// renderDeployPlan renders `gol deploy --plan --run-helm-tests` for dir.
func renderDeployPlan(t *testing.T, dir string) string {
	t.Helper()
	var buf bytes.Buffer
	t.Cleanup(stubGuard[io.Writer](&ejectWriter, &buf))
	if err := runDeployPlan(dir, nil, true, nil); err != nil {
		t.Fatalf("runDeployPlan: %v", err)
	}
	return buf.String()
}

// planRunCase is one row of TestDeployPlanInvocationMatchesRun.
type planRunCase struct {
	name            string
	timeout         string
	verbose         bool
	namespace       string
	createNamespace bool
	profile         string
	// wantVar is a flag-derived var the plan must forward, so the agreement
	// check cannot pass by both sides dropping it.
	wantVar string
}

// TestDeployPlanInvocationMatchesRun covers plan/run agreement for deploy: the chart rows of
// the plan must carry exactly the vars the run passes to install-charts and
// test-charts. Before the fix the plan printed a bare `task install-charts`.
func TestDeployPlanInvocationMatchesRun(t *testing.T) {
	tests := []planRunCase{
		{name: "cluster only"},
		{name: "cluster, --timeout and -v", timeout: "10m", verbose: true},
		{name: "--namespace and --create-namespace", namespace: "my-ns", createNamespace: true,
			wantVar: "NAMESPACE_ARG='--namespace my-ns --create-namespace'"},
		{name: "--profile", profile: "qa-example-1", wantVar: "PROFILE_ARG='--profile qa-example-1'"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			plan, ran := planAndRunCharts(t, tt)
			assertPlanCarriesRun(t, plan, ran)
			if tt.wantVar != "" && !strings.Contains(plan, tt.wantVar) {
				t.Errorf("plan does not forward %s; the agreement check would be vacuous:\n%s", tt.wantVar, plan)
			}
		})
	}
}

// assertPlanCarriesRun checks the plan has a row for each chart task the run
// invoked, carrying exactly the vars the run passed.
func assertPlanCarriesRun(t *testing.T, plan string, ran map[string]map[string]string) {
	t.Helper()
	if len(ran) != 2 {
		t.Fatalf("run invoked %d chart tasks, want 2: %v", len(ran), ran)
	}
	for task, vars := range ran {
		want := "→ " + ejectresolver.Invocation(task, vars) + "  (from taskfile.yml)"
		if !planHasRow(plan, want) {
			t.Errorf("plan has no row ending %q; plan:\n%s", want, plan)
		}
		if !strings.Contains(want, "CLUSTER=dev") {
			t.Errorf("run invocation %q lacks CLUSTER=dev; the agreement check would be vacuous", want)
		}
	}
}

// planAndRunCharts renders `deploy --plan --run-helm-tests` for one row, then
// runs `deploy charts --run-helm-tests` with the same flags and returns the
// plan and the vars each chart task was run with.
func planAndRunCharts(t *testing.T, tt planRunCase) (string, map[string]map[string]string) {
	t.Helper()
	dir := chartPlanRepo(t)
	stubPlanGlobals(t, "dev", tt.timeout, tt.verbose)
	t.Cleanup(stubGuard(&namespace, tt.namespace))
	t.Cleanup(stubGuard(&createNamespace, tt.createNamespace))
	if tt.profile != "" {
		t.Cleanup(stubGuard(&profile, tt.profile))
		writeProfileFile(t, dir, "dev", tt.profile, "app")
	}
	getCluster := func(string) (*config.ClusterConfig, error) {
		return &config.ClusterConfig{KubeContext: "kctx"}, nil
	}
	t.Cleanup(stubGuard(&configGetCluster, getCluster))
	t.Cleanup(stubGuard(&hcOsGetwd, func() (string, error) { return dir, nil }))

	plan := renderDeployPlan(t, dir)

	ran := map[string]map[string]string{}
	t.Cleanup(stubGuard(&deps.TaskRunner, taskRunnerFromRunWithVars(func(_, task string, vars map[string]string) error {
		ran[task] = vars
		return nil
	})))
	if err := deployAllCharts("dev", true); err != nil {
		t.Fatalf("deployAllCharts: %v", err)
	}
	return plan, ran
}

// TestDeployPlanWithoutClusterShowsPlaceholder pins the no-cluster plan: a run
// would be rejected, so the plan marks where the cluster goes rather than
// rendering a bare invocation or inventing a cluster.
func TestDeployPlanWithoutClusterShowsPlaceholder(t *testing.T) {
	dir := chartPlanRepo(t)
	stubPlanGlobals(t, "", "", false)

	plan := renderDeployPlan(t, dir)

	want := "task install-charts CLUSTER='<cluster>' CLUSTER_ARG='--cluster <cluster>'  (from taskfile.yml)"
	if !strings.Contains(plan, want) {
		t.Errorf("plan missing %q:\n%s", want, plan)
	}
}

// planHasRow reports whether a plan line carries want as its invocation: want
// is followed only by the end of the line or by the row's profile annotation,
// so a row with extra vars does not match.
func planHasRow(plan, want string) bool {
	for _, line := range strings.Split(plan, "\n") {
		_, rest, ok := strings.Cut(line, want)
		if !ok {
			continue
		}
		if rest = strings.TrimSpace(rest); rest == "" || strings.HasPrefix(rest, "(profile:") {
			return true
		}
	}
	return false
}
