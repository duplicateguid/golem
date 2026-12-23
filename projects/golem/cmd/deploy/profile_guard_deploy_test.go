package deploy

import (
	"bytes"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/builder"
	"github.com/duplicateguid/golem/projects/golem/internal/chartprofile"
	"github.com/duplicateguid/golem/projects/golem/internal/config"
	"github.com/duplicateguid/golem/projects/golem/internal/layout"
	"github.com/duplicateguid/golem/projects/golem/internal/taskrunner"
	"github.com/duplicateguid/golem/projects/golem/internal/version"
)

// guardFault is a broken override tree that --plan rejects.
type guardFault struct {
	name   string
	charts []string
	layers []overrideLayer
	// emptyDirs are profile directories created with no files in them.
	emptyDirs []string
	profile   string
}

// guardFaults are three faults — unknown profile, a profile that
// contributes nothing, and a file that belongs to no chart — plus the
// no-profile case, where the default layer alone holds the typo.
var guardFaults = []guardFault{
	{
		name:    "unknown profile",
		charts:  []string{planTestChart},
		layers:  []overrideLayer{{profile: chartprofile.DefaultProfile, chart: planTestChart, content: "a: 1\n"}},
		profile: "qa-exmaple-1",
	},
	{
		name:      "profile that contributes nothing",
		charts:    []string{planTestChart},
		layers:    []overrideLayer{{profile: chartprofile.DefaultProfile, chart: planTestChart, content: "a: 1\n"}},
		emptyDirs: []string{"empty-profile"},
		profile:   "empty-profile",
	},
	{
		name:   "mistyped override file in the profile",
		charts: []string{planTestChart, "other-chart"},
		layers: []overrideLayer{
			{profile: planTestProfile, chart: "other-chart", content: "a: 1\n"},
			{profile: planTestProfile, chart: "pki-stak-config", content: "a: 2\n"},
		},
		profile: planTestProfile,
	},
	{
		name:   "mistyped override file in the default layer, no profile named",
		charts: []string{planTestChart},
		layers: []overrideLayer{
			{profile: chartprofile.DefaultProfile, chart: planTestChart, content: "a: 1\n"},
			{profile: chartprofile.DefaultProfile, chart: "pki-stak-config", content: "a: 2\n"},
		},
	},
}

// deploySurface drives one real (non-plan) deploy surface.
type deploySurface struct {
	name string
	args []string
}

var guardSurfaces = []deploySurface{
	{name: "deploy chart", args: []string{"chart", planTestChart}},
	{name: "deploy charts", args: []string{"charts"}},
	{name: "deploy", args: nil},
}

// TestRealDeployRejectsWhatPlanRejects is the acceptance test. Each fault
// used to fail only under --plan: a real deploy checked just that the profile
// directory existed and was non-empty, so a typo'd override file deployed
// with one chart left on its own values, exit 0. Every surface that installs
// from helm-charts/ must now fail with the plan's exact error, before anything is
// built, pushed or installed.
func TestRealDeployRejectsWhatPlanRejects(t *testing.T) {
	for _, fault := range guardFaults {
		for _, surface := range guardSurfaces {
			t.Run(fault.name+"/"+surface.name, func(t *testing.T) {
				root := profileRepo(t, fault.charts, fault.layers)
				for _, dir := range fault.emptyDirs {
					mkdirOrFail(t, filepath.Join(root, chartprofile.RootDir, planTestCluster, dir))
				}

				planErr := runProfilePlanErr(t, root, "", withProfile(surface.args, fault.profile)...)
				if planErr == nil {
					t.Fatal("fixture is not a fault: deploy --plan succeeded")
				}

				ran, err := runRealDeploy(t, root, withProfile(surface.args, fault.profile))
				if err == nil {
					t.Fatalf("real %s succeeded; want the plan's error:\n%s", surface.name, planErr)
				}
				if err.Error() != planErr.Error() {
					t.Errorf("real %s error differs from --plan:\n  deploy: %s\n  plan:   %s",
						surface.name, err, planErr)
				}
				if len(ran) > 0 {
					t.Errorf("real %s ran %v before failing; validation must precede every stage", surface.name, ran)
				}
			})
		}
	}
}

// withProfile appends the target cluster and, when named, --profile.
func withProfile(args []string, profileName string) []string {
	out := append(append([]string{}, args...), "--cluster", planTestCluster)
	if profileName != "" {
		out = append(out, "--profile", profileName)
	}
	return out
}

// runRealDeploy executes `deploy <args...>` without --plan against root, with
// every external effect stubbed and recorded. It returns the effects that ran,
// in order, and the command's error.
func runRealDeploy(t *testing.T, root string, args []string) ([]string, error) {
	t.Helper()

	var ran []string
	record := func(name string) { ran = append(ran, name) }

	d := hcTestDeps(&version.VersionResult{VersionTag: "1.0.0", IsRelease: true}, nil)
	d.RunFullBuild = func(*taskrunner.TaskRunner, bool, bool) (string, error) {
		record("build")
		return "1.0.0", nil
	}
	stubPlanClusterLookup(t)
	getwd := func() (string, error) { return root, nil }
	t.Cleanup(stubGuard(&osGetwd, getwd))
	t.Cleanup(stubGuard(&hcOsGetwd, getwd))
	t.Cleanup(stubGuard(&scOsGetwd, getwd))
	t.Cleanup(stubGuard(&configActiveCluster, func() string { return "" }))
	t.Cleanup(stubGuard(&newTaskRunnerForCmd, func(_ io.Writer) *taskrunner.TaskRunner {
		// Tasks are recorded here; a direct command such as the helm install
		// is recorded by the scExecCommand stub below.
		return taskrunner.NewTestTaskRunner(func(_ string, cmd *exec.Cmd) error {
			if len(cmd.Args) > 1 && cmd.Args[0] == "task" {
				record("task " + cmd.Args[1])
			}
			return nil
		})
	}))
	t.Cleanup(stubGuard(&builderPushAll, func(string, string, string, string, string, builder.PushOptions) error {
		record("push")
		return nil
	}))
	t.Cleanup(stubGuard(&scExecCommand, func(name string, args ...string) *exec.Cmd {
		record(name)
		return exec.Command("true")
	}))
	// TestMain makes the archive check a no-op; the real one runs here. No
	// fixture ships a chart archive, so a 'deploy chart' that reaches the
	// build-if-missing step records it below. That keeps "validate before
	// build" observable with a cluster set, and keeps a reordering from
	// starting the real docker helm build from a unit test.
	t.Cleanup(stubGuard(&scEnsureChartArchiveFn, ensureChartArchive))
	t.Cleanup(stubGuard(&scBuildChartsFn, func(repoRoot, semver, _, _ string) error {
		record("build charts")
		for _, chart := range chartNames(repoRoot) {
			writeChartArchive(t, repoRoot, fmt.Sprintf("artifacts/charts/%s-%s.tgz", chart, semver))
		}
		return nil
	}))

	cmd := NewDeployCmd(d)
	cmd.SetArgs(args)
	cmd.SetOut(&bytes.Buffer{})
	cmd.SetErr(&bytes.Buffer{})
	cmd.SilenceUsage = true
	cmd.SilenceErrors = true
	err := cmd.Execute()
	return ran, err
}

// TestRepoChartOverrideIsNotJudgedAgainstCharts pins the one deliberate
// exception: a chart installed with --repo is not in helm-charts/, so its override
// file must not be rejected as belonging to no chart. The same file on a local
// install is an orphan, and is rejected.
func TestRepoChartOverrideIsNotJudgedAgainstCharts(t *testing.T) {
	const repoChart = "collab-api"

	tests := []struct {
		name     string
		fromRepo bool
		wantErr  bool
	}{
		{name: "repo install applies the override", fromRepo: true},
		{name: "local install rejects it as an orphan", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			mkdirOrFail(t, filepath.Join(root, layout.DefaultHelmCharts, "local-chart"))
			rel := writeRepoChartOverride(t, root, planTestCluster, planTestProfile, repoChart)
			t.Cleanup(stubGuard(&configGetCluster, func(string) (*config.ClusterConfig, error) {
				return &config.ClusterConfig{KubeContext: "ctx"}, nil
			}))

			args, err := appendCommonHelmArgs(nil, helmCommonOpts{
				chartName:   repoChart,
				repoRoot:    root,
				profile:     planTestProfile,
				clusterName: planTestCluster,
				fromRepo:    tt.fromRepo,
			})
			if tt.wantErr {
				if err == nil {
					t.Fatalf("local install accepted an override for a chart not in helm-charts/: %v", args)
				}
				return
			}
			if err != nil {
				t.Fatalf("repo install failed: %v", err)
			}
			if got := valuesArgs(args); len(got) != 1 || got[0] != rel {
				t.Errorf("-f args = %v, want [%s]", got, rel)
			}
		})
	}
}
