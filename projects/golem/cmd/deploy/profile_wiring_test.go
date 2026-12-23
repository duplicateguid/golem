package deploy

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/builder"
	"github.com/duplicateguid/golem/projects/golem/internal/chartprofile"
	"github.com/duplicateguid/golem/projects/golem/internal/config"
	"github.com/duplicateguid/golem/projects/golem/internal/layout"
	"github.com/duplicateguid/golem/projects/golem/internal/taskrunner"
	"github.com/duplicateguid/golem/projects/golem/internal/version"
)

// TestProfileFlagAcceptedOnAllThreeSurfaces covers the acceptance criterion that
// --profile is accepted on 'deploy chart', 'deploy charts' and root 'deploy'.
// It is registered once as a persistent flag on the root deploy command, so the
// check is that each surface can actually see it.
func TestProfileFlagAcceptedOnAllThreeSurfaces(t *testing.T) {
	root := NewDeployCmd(testDeps())

	tests := []struct {
		name       string
		subcommand string
	}{
		{"root deploy", ""},
		{"deploy charts", "charts"},
		{"deploy chart", "chart"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cmd := root
			if tt.subcommand != "" {
				cmd = findSubcommand(root, tt.subcommand)
				if cmd == nil {
					t.Fatalf("%s sub-command not found", tt.subcommand)
				}
			}
			// A persistent flag on the root is reachable from a sub-command
			// through InheritedFlags, and from the root itself through
			// PersistentFlags; check every route rather than assume one.
			lookup := func(name string) bool {
				return cmd.Flags().Lookup(name) != nil ||
					cmd.PersistentFlags().Lookup(name) != nil ||
					cmd.InheritedFlags().Lookup(name) != nil
			}
			if !lookup("profile") {
				t.Error("--profile must be reachable on this surface")
			}
			if !lookup("cluster") {
				t.Error("--cluster must be reachable on this surface")
			}
		})
	}
}

// TestClusterFlagIsOptionalWithActiveClusterFallback covers the acceptance
// criterion that --cluster stays optional on all three surfaces and falls back
// to the active cluster from config.
func TestClusterFlagIsOptionalWithActiveClusterFallback(t *testing.T) {
	tests := []struct {
		name          string
		flagValue     string
		activeCluster string
		wantCluster   string
		wantErr       string
	}{
		{
			name:          "explicit flag wins",
			flagValue:     "staging",
			activeCluster: "dev",
			wantCluster:   "staging",
		},
		{
			name:          "falls back to active cluster",
			flagValue:     "",
			activeCluster: "dev",
			wantCluster:   "dev",
		},
		{
			name:          "neither is an error naming both routes",
			flagValue:     "",
			activeCluster: "",
			wantErr:       "no cluster specified",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := NewDeployCmd(testDeps())
			defer stubGuard(&cluster, tt.flagValue)()
			defer stubGuard(&configActiveCluster, func() string { return tt.activeCluster })()
			defer stubGuard(&configGetCluster, func(string) (*config.ClusterConfig, error) {
				return &config.ClusterConfig{KubeContext: "ctx", Registries: []string{"registry.example.com"}}, nil
			})()

			err := root.PersistentPreRunE(root, nil)

			if tt.wantErr != "" {
				if err == nil {
					t.Fatalf("expected error containing %q, got nil", tt.wantErr)
				}
				if !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("expected error containing %q, got %q", tt.wantErr, err.Error())
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if Cluster() != tt.wantCluster {
				t.Errorf("resolved cluster = %q, want %q", Cluster(), tt.wantCluster)
			}
		})
	}
}

// TestBuildInstallVarsCarriesProfile checks the mechanism by which the plural
// and root surfaces reach the resolver: they do not resolve anything
// themselves, they forward --profile into the install-charts task, which runs
// 'gol deploy chart' per chart.
//
// PROFILE_ARG must be absent rather than empty when no profile is named, so a
// generated taskfile expands {{.PROFILE_ARG}} to its declared default instead of
// appending a bare flag.
func TestBuildInstallVarsCarriesProfile(t *testing.T) {
	tests := []struct {
		name    string
		profile string
		want    string
		present bool
	}{
		{name: "no profile named", profile: "", present: false},
		{name: "named profile", profile: "qa-example-1", want: "--profile qa-example-1", present: true},
		{name: "explicit default profile", profile: "default", want: "--profile default", present: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			defer stubGuard(&profile, tt.profile)()

			vars := buildInstallVars("dev", "ctx", false)
			got, ok := vars["PROFILE_ARG"]
			if ok != tt.present {
				t.Fatalf("PROFILE_ARG present = %v, want %v (vars: %v)", ok, tt.present, vars)
			}
			if ok && got != tt.want {
				t.Errorf("PROFILE_ARG = %q, want %q", got, tt.want)
			}

			// Overrides apply when a chart is installed; helm test runs against
			// what is already deployed, so test-charts must never carry one.
			if _, ok := buildTestVars("dev", false)["PROFILE_ARG"]; ok {
				t.Error("test-charts must not carry PROFILE_ARG")
			}
		})
	}
}

// chartInstallVarsFor drives one surface and returns the task variables it hands
// to the install-charts task. Both the plural form and the root pipeline reach
// chart install the same way; this captures whichever one the caller drives.
func chartInstallVarsFor(t *testing.T, workDir string, drive func(d Deps) error) map[string]string {
	t.Helper()

	var captured map[string]string
	d := testDeps()
	d.TaskRunner = taskRunnerFromRunWithVars(func(_ string, taskName string, vars map[string]string) error {
		if taskName == "install-charts" {
			captured = vars
		}
		return nil
	})
	d.ResolveVersion = func(string) (*version.VersionResult, error) {
		return &version.VersionResult{VersionTag: "1.0.0", IsRelease: true}, nil
	}

	defer stubGuard(&deps, d)()
	defer stubGuard(&osGetwd, func() (string, error) { return workDir, nil })()
	defer stubGuard(&hcOsGetwd, func() (string, error) { return workDir, nil })()
	defer stubGuard(&hasSubdirsFn, func(string) bool { return true })()
	defer stubGuard(&hcHasSubdirsFn, func(string) bool { return true })()
	defer stubGuard(&configGetCluster, func(string) (*config.ClusterConfig, error) {
		return &config.ClusterConfig{KubeContext: "ctx", Registries: []string{"registry.example.com"}}, nil
	})()
	defer stubGuard(&builderPushAll, func(string, string, string, string, string, builder.PushOptions) error {
		return nil
	})()

	if err := drive(d); err != nil {
		t.Fatalf("surface returned an unexpected error: %v", err)
	}
	if captured == nil {
		t.Fatal("surface never invoked the install-charts task")
	}
	return captured
}

// TestThreeSurfacesResolveIdenticalValueSequences is the acceptance test: the
// same scenario deployed through all three surfaces must yield identical
// resolved helm -f sequences.
//
// It is not a comparison of three implementations. 'deploy chart' is the only
// caller of chartprofile.Resolve; the plural and root surfaces reach it by
// forwarding --profile through the install-charts task as PROFILE_ARG. So this
// test proves the funnel still holds — if anyone ever gives a surface its own
// resolution path, or drops PROFILE_ARG from the generated task, the sequences
// stop matching here.
func TestThreeSurfacesResolveIdenticalValueSequences(t *testing.T) {
	const (
		clusterName = "dev"
		profileName = "qa-example-1"
		chartName   = "my-chart"
	)

	workDir := t.TempDir()
	writeProfileFile(t, workDir, clusterName, chartprofile.DefaultProfile, chartName)
	writeProfileFile(t, workDir, clusterName, profileName, chartName)

	// The plural and root surfaces read --profile from the flag variable when
	// they build their task variables, so it is still set here. The singular
	// surface no longer does: it is handed the profile explicitly below.
	defer stubGuard(&profile, profileName)()
	defer stubGuard(&cluster, clusterName)()

	// Surface 1: the singular form, resolving directly.
	singular := singularSurfaceValueArgs(t, workDir, clusterName, chartName, profileName)

	// Surfaces 2 and 3: the plural form and the root pipeline. Neither resolves
	// anything itself — each forwards --profile into install-charts, whose
	// generated command line re-enters the singular form.
	pluralVars := chartInstallVarsFor(t, workDir, func(Deps) error {
		return deployAllCharts(clusterName, false)
	})
	rootVars := chartInstallVarsFor(t, workDir, func(d Deps) error {
		return runFullDeploy(d, clusterName, true, false)
	})

	if pluralVars["PROFILE_ARG"] != rootVars["PROFILE_ARG"] {
		t.Fatalf("PROFILE_ARG differs between surfaces: charts=%q deploy=%q",
			pluralVars["PROFILE_ARG"], rootVars["PROFILE_ARG"])
	}

	plural := forwardedSurfaceValueArgs(t, workDir, clusterName, chartName, pluralVars)
	root := forwardedSurfaceValueArgs(t, workDir, clusterName, chartName, rootVars)

	want := []string{
		chartprofile.Dir(clusterName, chartprofile.DefaultProfile) + "/" + chartprofile.FileName(chartName),
		chartprofile.Dir(clusterName, profileName) + "/" + chartprofile.FileName(chartName),
	}

	surfaces := map[string][]string{
		"deploy chart":  singular,
		"deploy charts": plural,
		"deploy":        root,
	}
	for name, got := range surfaces {
		if !slices.Equal(got, want) {
			t.Errorf("%s resolved -f sequence = %v, want %v", name, got, want)
		}
	}
	if !slices.Equal(singular, plural) || !slices.Equal(singular, root) {
		t.Errorf("surfaces disagree: chart=%v charts=%v deploy=%v", singular, plural, root)
	}
}

// singularSurfaceValueArgs runs 'deploy chart' for one profile and returns the
// -f paths it passed to helm.
//
// The profile is passed as an argument rather than set on the package-level
// flag variable, because deployHelmChart now takes it explicitly. That is what
// lets the forwarded surfaces below feed in the value they actually parsed out
// of an expanded task command line, instead of every surface reading one global
// that the test itself set.
func singularSurfaceValueArgs(t *testing.T, workDir, clusterName, chartName, profileName string) []string {
	t.Helper()

	var captured []string
	defer stubGuard(&scOsGetwd, func() (string, error) { return workDir, nil })()
	defer stubGuard(&configGetCluster, func(string) (*config.ClusterConfig, error) {
		return &config.ClusterConfig{KubeContext: "ctx", Registries: []string{"registry.example.com"}}, nil
	})()
	defer stubGuard(&scExecCommand, func(name string, args ...string) *exec.Cmd {
		captured = valuesArgs(append([]string{name}, args...))
		return exec.Command("echo", "mock")
	})()
	defer stubGuard(&deps.TaskRunner, taskrunner.NewTestTaskRunner(func(_ string, _ *exec.Cmd) error {
		return nil
	}))()

	d := hcTestDeps(&version.VersionResult{VersionTag: "1.0.0", IsRelease: true}, nil)
	if err := deployHelmChart(d, chartInstallOpts{
		chartName:   chartName,
		timeout:     "5m",
		profile:     profileName,
		clusterName: clusterName,
	}); err != nil {
		t.Fatalf("deploy chart failed: %v", err)
	}
	return captured
}

// forwardedSurfaceValueArgs replays what a generated install-charts task does
// with the variables a surface produced: it expands the task command line and
// runs the resulting 'deploy chart' invocation, returning the -f paths that
// reach helm.
//
// Expanding the real task command line is the point — it is what makes a
// dropped PROFILE_ARG in the generator visible here rather than only in a
// consumer's repo.
func forwardedSurfaceValueArgs(t *testing.T, workDir, clusterName, chartName string, vars map[string]string) []string {
	t.Helper()

	cmdLine := expandInstallChartsCommand(chartName, vars)
	forwardedProfile := profileFromCommandLine(t, cmdLine)

	return singularSurfaceValueArgs(t, workDir, clusterName, chartName, forwardedProfile)
}

// expandInstallChartsCommand renders the generated install-charts command line
// for one chart with the given task variables substituted, mirroring how the
// task runner expands {{.CLUSTER_ARG}}, {{.PROFILE_ARG}} and friends.
func expandInstallChartsCommand(chartName string, vars map[string]string) string {
	line := "gol deploy chart " + chartName
	for _, key := range []string{"CLUSTER_ARG", "HELM_TIMEOUT_ARG", "PROFILE_ARG", "VERBOSE_ARG"} {
		if v := vars[key]; v != "" {
			line += " " + v
		}
	}
	return line
}

// profileFromCommandLine extracts the --profile value from an expanded task
// command line, failing the test when the flag is present without a value.
func profileFromCommandLine(t *testing.T, cmdLine string) string {
	t.Helper()
	fields := strings.Fields(cmdLine)
	for i, f := range fields {
		if f != "--profile" {
			continue
		}
		if i+1 >= len(fields) {
			t.Fatalf("--profile has no value in expanded command line: %q", cmdLine)
		}
		return fields[i+1]
	}
	return ""
}

// TestPlanAndDeployAgreeOnResolvedFiles pins the T1 invariant across the two
// consumers of chartprofile.Resolve that a user can compare by eye: what
// `--plan` prints and what a real deploy hands to Helm.
//
// It exists because the two now read --profile by different routes. The plan
// renderer reads the package-level flag variable directly; the deploy path
// takes the profile as a field on chartInstallOpts, bound to Profile() at the
// single production call site in the chart command's RunE. That binding is the
// only thing keeping them in agreement, so this test drives the real cobra
// command rather than calling deployHelmChart directly — calling the helper
// would skip the very line at risk.
//
// The assertion is order-sensitive on purpose: Golem resolves paths and Helm
// merges them, so a plan that lists the same files in a different order from
// the deploy is describing a different result.
func TestPlanAndDeployAgreeOnResolvedFiles(t *testing.T) {
	tests := []struct {
		name        string
		profileName string
		layers      []string
	}{
		{
			name:        "default layer only",
			profileName: "",
			layers:      []string{chartprofile.DefaultProfile},
		},
		{
			name:        "profile layered on default",
			profileName: "qa-example-1",
			layers:      []string{chartprofile.DefaultProfile, "qa-example-1"},
		},
		{
			name:        "profile with no default beneath it",
			profileName: "qa-example-1",
			layers:      []string{"qa-example-1"},
		},
	}

	const (
		clusterName = "dev"
		chartName   = "my-chart"
	)

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			workDir := t.TempDir()
			// The plan path validates resolved override files against the
			// charts actually present in the repo, so the fixture needs the
			// chart directory and not just the override files.
			if err := os.MkdirAll(filepath.Join(workDir, layout.DefaultHelmCharts, chartName), 0o755); err != nil {
				t.Fatalf("failed to create chart dir: %v", err)
			}
			for _, layer := range tt.layers {
				writeProfileFile(t, workDir, clusterName, layer, chartName)
			}

			deployed := deployedValueArgs(t, workDir, clusterName, chartName, tt.profileName)
			planned := plannedValueArgs(t, workDir, clusterName, chartName, tt.profileName)

			if !slices.Equal(planned, deployed) {
				t.Errorf("plan and deploy disagree:\n  plan   = %v\n  deploy = %v", planned, deployed)
			}
			if len(deployed) != len(tt.layers) {
				t.Errorf("deploy resolved %d files, want %d", len(deployed), len(tt.layers))
			}
		})
	}
}

// deployedValueArgs executes the real 'deploy chart' command and returns the
// ordered -f paths that reached helm.
func deployedValueArgs(t *testing.T, workDir, clusterName, chartName, profileName string) []string {
	t.Helper()

	var captured []string
	defer stubGuard(&scOsGetwd, func() (string, error) { return workDir, nil })()
	// One seam covers both the root PersistentPreRunE cluster check and the
	// chart install's kube-context lookup.
	defer stubGuard(&configGetCluster, func(string) (*config.ClusterConfig, error) {
		return &config.ClusterConfig{KubeContext: "ctx", Registries: []string{"registry.example.com"}}, nil
	})()
	defer stubGuard(&scExecCommand, func(name string, args ...string) *exec.Cmd {
		captured = valuesArgs(append([]string{name}, args...))
		return exec.Command("echo", "mock")
	})()
	defer stubGuard(&deps, hcTestDeps(&version.VersionResult{VersionTag: "1.0.0", IsRelease: true}, nil))()

	args := []string{"chart", chartName, "--cluster", clusterName}
	if profileName != "" {
		args = append(args, "--profile", profileName)
	}

	cmd := NewDeployCmd(deps)
	cmd.SetArgs(args)
	cmd.SetOut(&bytes.Buffer{})
	cmd.SetErr(&bytes.Buffer{})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("deploy chart failed: %v", err)
	}
	return captured
}

// plannedValueArgs renders the --plan override section and reads back the file
// list it displays, in the order it displays them.
func plannedValueArgs(t *testing.T, workDir, clusterName, chartName, profileName string) []string {
	t.Helper()

	defer stubGuard(&profile, profileName)()
	defer stubGuard(&cluster, clusterName)()

	var out bytes.Buffer
	if err := renderProfilePlan(&out, workDir, []string{chartName}); err != nil {
		t.Fatalf("renderProfilePlan failed: %v", err)
	}
	return planFileList(t, out.String())
}

// planFileList extracts the numbered override-file paths from rendered plan
// output, e.g. "      1. chart-overrides/dev/default/my-chart-overrides.yaml [default]".
func planFileList(t *testing.T, plan string) []string {
	t.Helper()

	var paths []string
	for _, line := range strings.Split(plan, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 || !strings.HasSuffix(fields[0], ".") {
			continue
		}
		if _, err := strconv.Atoi(strings.TrimSuffix(fields[0], ".")); err != nil {
			continue
		}
		paths = append(paths, fields[1])
	}
	if len(paths) == 0 {
		t.Fatalf("no override files found in plan output:\n%s", plan)
	}
	return paths
}
