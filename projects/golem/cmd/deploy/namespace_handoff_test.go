package deploy

import (
	"errors"
	"maps"
	"os"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/builder"
	"github.com/duplicateguid/golem/projects/golem/internal/cmdutil"
	"github.com/duplicateguid/golem/projects/golem/internal/config"
	"github.com/duplicateguid/golem/projects/golem/internal/pipeline"
	"github.com/duplicateguid/golem/projects/golem/internal/version"
)

// handoffEnv is a snapshot of the two namespace handoff variables a parent
// deploy publishes to the child 'gol deploy chart' and 'gol test chart'
// processes its chart tasks run.
type handoffEnv struct {
	install string
	test    string
}

func readHandoffEnv() handoffEnv {
	return handoffEnv{
		install: os.Getenv(namespaceHandoffEnv),
		test:    os.Getenv(cmdutil.TestNamespaceHandoffEnv),
	}
}

// errTimelineReached stops the timeline path once it has started, so the test
// observes the environment the pipeline would run under without driving the
// TUI.
var errTimelineReached = errors.New("timeline pipeline reached")

// runFullDeployRecordingHandoff runs the root deploy with -n my-ns
// --create-namespace --run-helm-tests and returns the handoff environment seen
// at each point a child could read it: every chart task on the plain path,
// and the start of the pipeline on the timeline path.
func runFullDeployRecordingHandoff(t *testing.T, timeline bool) map[string]handoffEnv {
	t.Helper()
	workDir := t.TempDir()
	seen := map[string]handoffEnv{}

	d := testDeps()
	d.ResolveVersion = func(string) (*version.VersionResult, error) {
		return &version.VersionResult{VersionTag: "1.0.0", IsRelease: true}, nil
	}
	d.TaskRunner = taskRunnerFromRunWithVars(func(_, task string, _ map[string]string) error {
		seen[task] = readHandoffEnv()
		return nil
	})
	t.Cleanup(stubGuard(&deps, d))
	t.Cleanup(stubGuard(&namespace, "my-ns"))
	t.Cleanup(stubGuard(&createNamespace, true))
	t.Cleanup(stubGuard(&profile, ""))
	t.Cleanup(stubGuard(&showTimeline, timeline))
	t.Cleanup(stubGuard(&deployIsTTYFn, func() bool { return timeline }))
	t.Cleanup(stubGuard(&osGetwd, func() (string, error) { return workDir, nil }))
	t.Cleanup(stubGuard(&hasSubdirsFn, func(string) bool { return true }))
	t.Cleanup(stubGuard(&configGetCluster, func(string) (*config.ClusterConfig, error) {
		return &config.ClusterConfig{KubeContext: "ctx", Registries: []string{"registry.example.com"}}, nil
	}))
	t.Cleanup(stubGuard(&builderPushAll, func(string, string, string, string, string, builder.PushOptions) error {
		return nil
	}))
	t.Cleanup(stubGuard(&genericDeployPipelineFn, func(Deps, string, *config.ClusterConfig, bool, bool) (*pipeline.Pipeline, error) {
		seen["timeline pipeline"] = readHandoffEnv()
		return nil, errTimelineReached
	}))

	err := runFullDeploy(d, "dev", true, true)
	switch {
	case timeline && !errors.Is(err, errTimelineReached):
		t.Fatalf("runFullDeploy() error = %v, want the timeline path to be taken", err)
	case !timeline && err != nil:
		t.Fatalf("runFullDeploy() error = %v", err)
	}
	return seen
}

// TestRunFullDeployExportsNamespaceHandoff pins the stale-task guard of the
// root 'gol deploy'. Without the export, an install-charts or
// test-charts task generated before NAMESPACE_ARG drops -n and its child
// installs or tests in the kube-context's namespace, exit 0: the children only
// refuse when the parent told them what they should have received.
func TestRunFullDeployExportsNamespaceHandoff(t *testing.T) {
	want := handoffEnv{install: "--namespace my-ns --create-namespace", test: "my-ns"}
	inherited := handoffEnv{install: "--namespace outer", test: "outer"}

	tests := []struct {
		name     string
		timeline bool
		points   []string
	}{
		{name: "sequential", points: []string{"install-charts", "test-charts"}},
		{name: "timeline", timeline: true, points: []string{"timeline pipeline"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv(namespaceHandoffEnv, inherited.install)
			t.Setenv(cmdutil.TestNamespaceHandoffEnv, inherited.test)

			seen := runFullDeployRecordingHandoff(t, tt.timeline)

			wantSeen := map[string]handoffEnv{}
			for _, point := range tt.points {
				wantSeen[point] = want
			}
			if !maps.Equal(seen, wantSeen) {
				t.Errorf("handoff seen = %+v, want %+v", seen, wantSeen)
			}
			if got := readHandoffEnv(); got != inherited {
				t.Errorf("handoff after the deploy = %+v, want the inherited %+v restored", got, inherited)
			}
		})
	}
}

// TestShellMetacharacterProfileRejectedBeforeAnyTask covers PROFILE_ARG
// injection. --profile reaches the generated task as PROFILE_ARG, which the
// task shell expands unquoted. Unlike --namespace it has no charset check:
// only the override-tree validation stands between a value like '$(id)' and
// that shell, so every surface must reject it before anything runs.
func TestShellMetacharacterProfileRejectedBeforeAnyTask(t *testing.T) {
	const injected = "$(touch pwned)"

	for _, surface := range guardSurfaces {
		t.Run(surface.name, func(t *testing.T) {
			root := profileRepo(t, []string{planTestChart}, []overrideLayer{
				{profile: planTestProfile, chart: planTestChart, content: "a: 1\n"},
			})

			ran, err := runRealDeploy(t, root, withProfile(surface.args, injected))
			if err == nil {
				t.Fatalf("real %s accepted --profile %q", surface.name, injected)
			}
			if !strings.Contains(err.Error(), injected) {
				t.Errorf("error %q does not name the rejected profile %q", err, injected)
			}
			if len(ran) > 0 {
				t.Errorf("real %s ran %v with --profile %q; it must be rejected first", surface.name, ran, injected)
			}
		})
	}
}

// TestChartCmdSkipBuildReachesInstall pins the --skip-build flag to the
// install it controls, through the real command. Checking only the
// flag's registration let 'skipBuild: false' be wired in its place, so
// --skip-build would silently start a docker chart build.
func TestChartCmdSkipBuildReachesInstall(t *testing.T) {
	tests := []struct {
		name    string
		flags   []string
		wantRan []string
		wantErr string
	}{
		{name: "missing archive is built, then installed", wantRan: []string{"build charts", "helm"}},
		{name: "skip-build refuses a missing archive without building", flags: []string{"--skip-build"},
			wantErr: "--skip-build is set"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := profileRepo(t, []string{planTestChart}, nil)
			args := append([]string{"chart", planTestChart, "--cluster", planTestCluster}, tt.flags...)

			ran, err := runRealDeploy(t, root, args)
			if tt.wantErr == "" && err != nil {
				t.Fatalf("deploy chart: %v", err)
			}
			if tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)) {
				t.Fatalf("deploy chart error = %v, want one containing %q", err, tt.wantErr)
			}
			if strings.Join(ran, ",") != strings.Join(tt.wantRan, ",") {
				t.Errorf("ran %v, want %v", ran, tt.wantRan)
			}
		})
	}
}
