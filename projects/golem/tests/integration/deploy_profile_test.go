//go:build integration && linux

package integration

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
)

// Profile wiring integration coverage.
//
// The acceptance criterion is that the same scenario deployed through
// 'gol deploy chart', 'gol deploy charts' and 'gol deploy' yields
// identical resolved helm -f sequences.
//
// This is not a comparison of three implementations. 'gol deploy chart' is
// the only caller of chartprofile.Resolve; the plural form and the root
// pipeline both reach it by forwarding --profile into the generated
// install-charts task, which runs 'gol deploy chart' once per chart. So the
// test is a guard on that funnel: if a surface ever grows its own resolution
// path, or PROFILE_ARG is dropped from the generated task, the sequences stop
// matching here.

const (
	profileClusterName = "dev"
	profileName        = "qa-example-1"
	profileChartName   = "my-chart"
	profileKubeContext = "profile-fixture-context"

	profileDefaultOverride = "chart-overrides/" + profileClusterName + "/default/" + profileChartName + "-overrides.yaml"
	profileNamedOverride   = "chart-overrides/" + profileClusterName + "/" + profileName + "/" + profileChartName + "-overrides.yaml"
)

// profileClusterConfig declares the target cluster. A registry is required by
// config validation; the fixture pairs it with an empty containers/ directory
// so the root pipeline's push stage finds no images and completes without
// touching a registry.
const profileClusterConfig = "active-cluster: " + profileClusterName +
	"\nclusters:\n  " + profileClusterName +
	":\n    registries:\n      - localhost:5000\n    kube-context: " + profileKubeContext + "\n"

// generatedTaskfileText caches the taskfile.yml the binary under test
// generates for the fixture's chart; see generatedTaskfile.
var generatedTaskfileText struct {
	sync.Mutex
	text string
}

// generatedTaskfile returns the taskfile.yml that '$GOLEM_BIN generate
// taskfile' writes for a repo holding profileChartName. The deploy fixtures use
// it rather than a hand-written copy so the install-charts and test-charts
// tasks they run through a real 'task' expansion are the ones the generator
// emits today: a change to either template reaches these tests instead of
// drifting away from them.
func generatedTaskfile(t *testing.T) string {
	t.Helper()
	generatedTaskfileText.Lock()
	defer generatedTaskfileText.Unlock()
	if generatedTaskfileText.text != "" {
		return generatedTaskfileText.text
	}

	dir := repoFixture{
		versionYAML: versionYAMLContent,
		tag:         gitReleaseTag,
		files:       map[string]string{chartDefinitionPath: chartYAMLContent},
	}.scaffold(t)
	out, exitCode := runGolemWithExit(t, dir, "generate", "taskfile")
	if exitCode != 0 {
		t.Fatalf("gol generate taskfile exited %d:\n%s", exitCode, out)
	}
	data, err := os.ReadFile(filepath.Join(dir, taskfileRelativePath))
	if err != nil {
		t.Fatalf("read generated taskfile: %v", err)
	}
	for _, task := range []string{"install-charts:", "test-charts:"} {
		if !strings.Contains(string(data), task) {
			t.Fatalf("generated taskfile has no %s task:\n%s", task, data)
		}
	}
	generatedTaskfileText.text = string(data)
	return generatedTaskfileText.text
}

// profileFixture is a repo with one chart, a two-layer override tree and the
// generated chart tasks.
func profileFixture(t *testing.T) repoFixture {
	t.Helper()
	return repoFixture{
		versionYAML: versionYAMLContent,
		tag:         gitReleaseTag,
		// An empty containers/ directory keeps the root pipeline's push stage a
		// no-op: it is present (so the stage does not error) and holds nothing
		// to push.
		dirs: []string{"containers"},
		files: map[string]string{
			taskfileRelativePath:     generatedTaskfile(t),
			chartDefinitionPath:      chartYAMLContent,
			chartArchiveRelativePath: "",
			profileDefaultOverride:   "replicaCount: 1\n",
			profileNamedOverride:     "replicaCount: 3\n",
		},
	}
}

// writeProfileClusterConfig writes the cluster config where the CLI actually
// reads it: $GOLEM_CONFIG_DIR/config.yaml. Both runners pin that directory to
// <fixture>/.golem, ahead of the platform defaults.
func writeProfileClusterConfig(t *testing.T, dir string) {
	t.Helper()
	configDir := filepath.Join(dir, configDirectoryName)
	if err := os.MkdirAll(configDir, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", configDir, err)
	}
	writeFile(t, filepath.Join(configDir, configRelativePath), profileClusterConfig)
}

// golemShimDir returns a stub directory containing a `gol` that execs the
// binary under test. The generated install-charts task calls `gol` by name,
// so the sub-process must resolve to the same build the test is exercising
// rather than to whatever is installed on the host.
func golemShimDir(t *testing.T) string {
	t.Helper()
	return stubToolScript(t, "gol", fmt.Sprintf("exec %q \"$@\"", golemBin))
}

// helmValueFiles extracts the ordered override paths from a captured helm
// invocation log, in the order helm received them.
func helmValueFiles(t *testing.T, logFile string) []string {
	t.Helper()

	data, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatalf("read helm stub log %s: %v", logFile, err)
	}

	var files []string
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(line)
		for i, f := range fields {
			if f != "--values" && f != "-f" {
				continue
			}
			if i+1 >= len(fields) {
				t.Fatalf("helm received %q with no path: %s", f, line)
			}
			files = append(files, fields[i+1])
		}
	}
	return files
}

func assertProfileKubeContext(t *testing.T, logFile string) {
	t.Helper()
	var contexts []string
	for _, line := range strings.Split(readStubLog(t, logFile), "\n") {
		args := strings.Fields(line)
		if len(args) == 0 || args[0] != "upgrade" {
			continue
		}
		i := slices.Index(args, "--kube-context")
		if i < 0 || i+1 >= len(args) {
			t.Fatalf("helm install has no kube-context: %s", line)
		}
		contexts = append(contexts, args[i+1])
	}
	if !slices.Equal(contexts, []string{profileKubeContext}) {
		t.Fatalf("helm install kube-contexts = %v, want [%s] from the fixture config", contexts, profileKubeContext)
	}
}

// runDeploySurface drives one deploy surface against stubbed helm and returns
// the ordered override paths helm received.
func runDeploySurface(t *testing.T, args []string) []string {
	t.Helper()

	dir := profileFixture(t).scaffold(t)
	writeProfileClusterConfig(t, dir)
	helmStub, helmLog := stubToolCapture(t, helmTool)
	dockerStub, _ := stubToolCapture(t, dockerTool)

	stubs := []string{helmStub, dockerStub, golemShimDir(t)}
	out, exitCode := runGolemWithStubs(t, dir, stubs, args...)
	if exitCode != 0 {
		t.Fatalf("gol %v exited %d:\n%s", args, exitCode, out)
	}

	assertProfileKubeContext(t, helmLog)
	return helmValueFiles(t, helmLog)
}

// TestProfileResolvesIdenticallyAcrossDeploySurfaces is the acceptance test for
// profiles.
func TestProfileResolvesIdenticallyAcrossDeploySurfaces(t *testing.T) {
	want := []string{profileDefaultOverride, profileNamedOverride}

	surfaces := []struct {
		name string
		args []string
	}{
		{
			name: "deploy chart",
			args: []string{deployCmd, chartCmd, profileChartName, clusterFlag, profileClusterName, "--profile", profileName},
		},
		{
			name: "deploy charts",
			args: []string{deployCmd, "charts", clusterFlag, profileClusterName, "--profile", profileName},
		},
		{
			name: "deploy",
			args: []string{deployCmd, clusterFlag, profileClusterName, "--profile", profileName},
		},
	}

	got := make(map[string][]string, len(surfaces))
	for _, s := range surfaces {
		t.Run(s.name, func(t *testing.T) {
			files := runDeploySurface(t, s.args)
			got[s.name] = files
			assertPathsEqual(t, files, want)
		})
	}

	t.Run("surfaces agree", func(t *testing.T) {
		reference := got["deploy chart"]
		if reference == nil {
			t.Fatal("the singular surface produced no helm invocation; earlier sub-tests hold the detail")
		}
		for _, s := range surfaces {
			if got[s.name] == nil {
				t.Fatalf("%q produced no helm invocation; earlier sub-tests hold the detail", s.name)
			}
			assertPathsEqual(t, got[s.name], reference)
		}
	})
}

// TestProfileLayersOnEachSurface covers the layering itself: naming no profile
// applies the default layer alone, and naming 'default' explicitly is a no-op
// rather than a duplicate.
func TestProfileLayersOnEachSurface(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want []string
	}{
		{
			name: "no profile applies the default layer only",
			args: []string{deployCmd, chartCmd, profileChartName, clusterFlag, profileClusterName},
			want: []string{profileDefaultOverride},
		},
		{
			name: "naming default is idempotent",
			args: []string{deployCmd, chartCmd, profileChartName, clusterFlag, profileClusterName, "--profile", "default"},
			want: []string{profileDefaultOverride},
		},
		{
			name: "named profile layers on top of default",
			args: []string{deployCmd, chartCmd, profileChartName, clusterFlag, profileClusterName, "--profile", profileName},
			want: []string{profileDefaultOverride, profileNamedOverride},
		},
		{
			name: "plural form layers identically",
			args: []string{deployCmd, "charts", clusterFlag, profileClusterName, "--profile", profileName},
			want: []string{profileDefaultOverride, profileNamedOverride},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			assertPathsEqual(t, runDeploySurface(t, tt.args), tt.want)
		})
	}
}

// TestRealDeployRejectsMistypedOverrideFile is the acceptance test at
// the binary level. A one-character typo in an override file name used to fail
// only under --plan: a real deploy installed my-chart without the profile's
// values and exited 0. Every surface must now fail with the plan's error and
// never reach helm.
func TestRealDeployRejectsMistypedOverrideFile(t *testing.T) {
	const typo = "chart-overrides/" + profileClusterName + "/" + profileName + "/my-chrt-overrides.yaml"

	surfaces := []struct {
		name string
		args []string
	}{
		{"deploy chart", []string{deployCmd, chartCmd, profileChartName, clusterFlag, profileClusterName, "--profile", profileName}},
		{"deploy charts", []string{deployCmd, "charts", clusterFlag, profileClusterName, "--profile", profileName}},
		{"deploy", []string{deployCmd, clusterFlag, profileClusterName, "--profile", profileName}},
	}

	for _, s := range surfaces {
		t.Run(s.name, func(t *testing.T) {
			t.Parallel()
			fixture := profileFixture(t)
			fixture.files[typo] = "replicaCount: 5\n"
			dir := fixture.scaffold(t)
			writeProfileClusterConfig(t, dir)
			helmStub, helmLog := stubToolCapture(t, helmTool)
			dockerStub, _ := stubToolCapture(t, dockerTool)

			out, exitCode := runGolemWithStubs(t, dir, []string{helmStub, dockerStub, golemShimDir(t)}, s.args...)
			if exitCode == 0 {
				t.Fatalf("a mistyped override file must fail the deploy; got exit 0:\n%s", out)
			}
			// The error renderer wraps long lines, so assert the pieces.
			assertOutputContains(t, out, []string{
				`override file "` + typo + `"`, "does not match any known chart", `"my-chart"?)`,
			})
			if data, err := os.ReadFile(helmLog); err == nil && strings.Contains(string(data), "upgrade") {
				t.Fatalf("helm was invoked before the override tree was validated:\n%s", data)
			}
		})
	}
}

// TestShellMetacharacterProfileNeverReachesTheTaskShell covers PROFILE_ARG
// injection. The generated install-charts task expands PROFILE_ARG unquoted in
// its shell, and --profile has no charset check the way --namespace does: the
// override-tree validation is all that keeps a command substitution out of
// that shell. Every surface must refuse the value before 'task' runs.
func TestShellMetacharacterProfileNeverReachesTheTaskShell(t *testing.T) {
	const marker = "pwned"
	injected := "$(touch " + marker + ")"

	surfaces := []struct {
		name string
		args []string
	}{
		{"deploy chart", []string{deployCmd, chartCmd, profileChartName}},
		{"deploy charts", []string{deployCmd, "charts"}},
		{"deploy", []string{deployCmd}},
	}
	for _, s := range surfaces {
		t.Run(s.name, func(t *testing.T) {
			t.Parallel()
			dir := profileFixture(t).scaffold(t)
			writeProfileClusterConfig(t, dir)
			helmStub, helmLog := stubToolCapture(t, helmTool)
			dockerStub, _ := stubToolCapture(t, dockerTool)

			args := append(slices.Clone(s.args), clusterFlag, profileClusterName, "--profile", injected)
			out, exitCode := runGolemWithStubs(t, dir, []string{helmStub, dockerStub, golemShimDir(t)}, args...)
			if exitCode == 0 {
				t.Fatalf("--profile %q must be refused; got exit 0:\n%s", injected, out)
			}
			assertFilesAbsent(t, dir, []string{marker})
			if installs := helmInstalls(t, helmLog); len(installs) != 0 {
				t.Errorf("helm must not install anything, got %v", installs)
			}
		})
	}
}

// TestRemovedOverridesFlagExplainsItself covers the acceptance criterion that a
// a removed flag names its replacement instead of failing as an unknown
// flag.
func TestRemovedOverridesFlagExplainsItself(t *testing.T) {
	tests := []struct {
		name string
		args []string
	}{
		{"deploy chart", []string{deployCmd, chartCmd, profileChartName, "--overrides", "custom.yaml"}},
		{"deploy charts", []string{deployCmd, "charts", "--overrides", "custom.yaml"}},
		{"deploy", []string{deployCmd, "--overrides", "custom.yaml"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := profileFixture(t).scaffold(t)
			writeProfileClusterConfig(t, dir)

			out, exitCode := runGolemWithExit(t, dir, tt.args...)
			if exitCode == 0 {
				t.Fatalf("a removed flag must fail; got exit 0:\n%s", out)
			}
			assertOutputContains(t, out, []string{"--overrides", "removed", "--profile"})
			assertOutputExcludes(t, out, []string{"unknown flag"})
		})
	}
}

// assertPathsEqual compares two ordered path lists. Paths are normalised to
// forward slashes so the assertion describes the helm argument sequence rather
// than the host's separator.
func assertPathsEqual(t *testing.T, got, want []string) {
	t.Helper()

	norm := func(paths []string) []string {
		out := make([]string, len(paths))
		for i, p := range paths {
			out[i] = filepath.ToSlash(p)
		}
		return out
	}
	gotN, wantN := norm(got), norm(want)

	if len(gotN) != len(wantN) {
		t.Fatalf("helm -f sequence = %v, want %v", gotN, wantN)
	}
	for i := range wantN {
		if gotN[i] != wantN[i] {
			t.Fatalf("helm -f sequence = %v, want %v (differs at %d)", gotN, wantN, i)
		}
	}
}
