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

// Build-if-missing integration coverage for build-if-missing: a local chart install whose
// archive does not exist builds the charts first, unless --skip-build. Every
// other deploy fixture ships the archive, so this is the only place the build
// runs through the real binary, and the only place it meets --namespace and
// --profile forwarded by a parent surface through the generated task.

// chartBuildStubScript is a docker stub that records every call and stands in
// for the helm build container: for a 'build' run it writes
// artifacts/charts/<chart>-$SEMVER.tgz for every chart in the bind-mounted
// repository, the archive name 'gol deploy chart' then installs.
const chartBuildStubScript = `echo "$@" >> %q
semver=""; src=""; last=""
for a in "$@"; do
  case "$a" in
    SEMVER=*) semver=${a#SEMVER=} ;;
    type=bind,src=*,dst=/app/repo) src=${a#type=bind,src=}; src=${src%%,dst=/app/repo} ;;
  esac
  last="$a"
done
if [ "$last" = build ] && [ -n "$semver" ] && [ -n "$src" ]; then
  mkdir -p "$src/artifacts/charts"
  for chart in "$src"/helm-charts/*/; do
    printf 'stub-chart' > "$src/artifacts/charts/$(basename "$chart")-$semver.tgz"
  done
fi
exit 0`

// chartBuilds returns the captured docker runs of the helm build container.
func chartBuilds(t *testing.T, logFile string) [][]string {
	t.Helper()
	var builds [][]string
	for _, line := range strings.Split(optionalStubLog(t, logFile), "\n") {
		args := strings.Fields(line)
		if len(args) > 0 && args[len(args)-1] == "build" && slices.Contains(args, "SEMVER=1.0.0") {
			builds = append(builds, args)
		}
	}
	return builds
}

type buildMissingCase struct {
	name        string
	args        []string
	extraFiles  map[string]string
	wantBuilds  int
	wantInstall bool
	wantOut     []string
}

func TestDeployBuildsMissingChartArchive(t *testing.T) {
	const typo = "chart-overrides/" + profileClusterName + "/" + profileName + "/my-chrt-overrides.yaml"
	scoped := []string{clusterFlag, profileClusterName, "--namespace", testNamespace, "--create-namespace", "--profile", profileName}

	tests := []buildMissingCase{
		{
			name:        "deploy charts builds once, then installs into the namespace with the profile",
			args:        append([]string{deployCmd, "charts"}, scoped...),
			wantBuilds:  1,
			wantInstall: true,
		},
		{
			name:        "deploy builds once, then installs into the namespace with the profile",
			args:        append([]string{deployCmd}, scoped...),
			wantBuilds:  1,
			wantInstall: true,
		},
		{
			name:    "deploy chart --skip-build refuses without building",
			args:    []string{deployCmd, chartCmd, profileChartName, clusterFlag, profileClusterName, "--skip-build"},
			wantOut: []string{"--skip-build is set"},
		},
	}
	for _, surface := range [][]string{{deployCmd, "charts"}, {deployCmd, chartCmd, profileChartName}} {
		tests = append(tests, buildMissingCase{
			name:       strings.Join(surface, " ") + " with a mistyped override file fails before any build",
			args:       append(slices.Clone(surface), scoped...),
			extraFiles: map[string]string{typo: "replicaCount: 5\n"},
			wantOut:    []string{`override file "` + typo + `"`, "does not match any known chart"},
		})
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			runBuildMissingCase(t, tt)
		})
	}
}

func runBuildMissingCase(t *testing.T, tt buildMissingCase) {
	t.Helper()
	fixture := profileFixture(t)
	delete(fixture.files, chartArchiveRelativePath)
	for path, content := range tt.extraFiles {
		fixture.files[path] = content
	}
	dir := fixture.scaffold(t)
	writeProfileClusterConfig(t, dir)
	helmStub, helmLog := stubToolCapture(t, helmTool)
	dockerLog := filepath.Join(t.TempDir(), dockerTool+".log")
	dockerStub := stubToolScript(t, dockerTool, fmt.Sprintf(chartBuildStubScript, dockerLog))

	out, exitCode := runGolemWithStubs(t, dir, []string{helmStub, dockerStub, golemShimDir(t)}, tt.args...)
	if tt.wantInstall != (exitCode == 0) {
		t.Fatalf("gol %v exited %d:\n%s", tt.args, exitCode, out)
	}
	assertOutputContains(t, collapseWhitespace(out), tt.wantOut)
	if builds := chartBuilds(t, dockerLog); len(builds) != tt.wantBuilds {
		t.Errorf("chart builds = %v, want %d", builds, tt.wantBuilds)
	}

	installs := helmInstalls(t, helmLog)
	if !tt.wantInstall {
		if len(installs) != 0 {
			t.Errorf("helm must not install anything, got %v", installs)
		}
		return
	}
	if len(installs) != 1 {
		t.Fatalf("helm installs = %v, want exactly one", installs)
	}
	assertScopedInstall(t, installs[0])
	assertPathsEqual(t, helmValueFiles(t, helmLog), []string{profileDefaultOverride, profileNamedOverride})
	if _, err := os.Stat(filepath.Join(dir, chartArchiveRelativePath)); err != nil {
		t.Errorf("the built archive is missing: %v", err)
	}
}

// assertScopedInstall checks one 'helm upgrade' installed the built archive
// into the requested namespace.
func assertScopedInstall(t *testing.T, args []string) {
	t.Helper()
	if !slices.Contains(args, "./"+chartArchiveRelativePath) {
		t.Errorf("helm install is not of the built ./%s: %v", chartArchiveRelativePath, args)
	}
	if i := slices.Index(args, "--namespace"); i < 0 || i+1 >= len(args) || args[i+1] != testNamespace {
		t.Errorf("helm install has no --namespace %s: %v", testNamespace, args)
	}
	if !slices.Contains(args, "--create-namespace") {
		t.Errorf("helm install has no --create-namespace: %v", args)
	}
}
