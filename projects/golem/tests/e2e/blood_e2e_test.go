//go:build e2e && linux

package e2e

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const (
	// The cases in CI build with the Blood the image holds, whose release its
	// Dockerfile names, so a new one is tested against the fixtures before the
	// image is published. The cases outside CI install bloodOlderVersion, which
	// no image holds any more, so that an install is told apart from the
	// image's Blood. testdata/blood/packages/package.lock is locked to it.
	bloodOlderVersion = "0.0.28"
	// bloodPinnedVersion is the older release testdata/blood/pinned pins.
	bloodPinnedVersion = "0.0.27"

	// bloodReleaseArg starts the line of bloodDockerfile naming the release.
	bloodReleaseArg = "ARG BLOOD_RELEASE="

	bloodProject  = "demo"
	bloodGreeting = "hello from app\n"
	// bloodDeadProxy refuses every connection, so a build that succeeds with
	// it downloaded nothing.
	bloodDeadProxy = "http://127.0.0.1:9"

	// What the image prints as it starts a step or a fetch.
	bloodRunsTest  = "Running blood test"
	bloodRunsLint  = "Running blood lint"
	bloodRunsBuild = "Running blood build"
	bloodFetches   = "Fetching packages"
	bloodDownloads = "Downloading blood"
	bloodUses      = "Using blood "
	bloodChecked   = "Last checked for a newer Blood release:"

	bloodBinary        = "blood"
	bloodMise          = "mise"
	bloodTestFailed    = "blood test failed"
	bloodVersionEnv    = "BLOOD_VERSION=" + bloodOlderVersion
	flagEnv            = "--env"
	flagSkipValidation = "--skip-validation"
)

var (
	// bloodDockerfile is the image's, from this package's folder.
	bloodDockerfile = filepath.Join("..", "..", "..", "..", "images", "build-blood", "Dockerfile")
	// bloodOffline makes every download of the build fail.
	bloodOffline = []string{flagEnv, "https_proxy=" + bloodDeadProxy, flagEnv, "HTTPS_PROXY=" + bloodDeadProxy}

	bloodArtifacts = filepath.Join("artifacts", "projects", bloodProject)
	bloodProgram   = filepath.Join(bloodArtifacts, bloodProject)
	bloodReport    = filepath.Join(bloodArtifacts, "test-results", "TEST-results.xml")
	// bloodSourceReport is the report in the project, which a failed build
	// leaves behind without copying it.
	bloodSourceReport = filepath.Join("projects", bloodProject, "artifacts", "test-results", "TEST-results.xml")
)

// bloodCase is one build with CI=true, where nothing of the host is mounted
// and the image's Blood is used.
type bloodCase struct {
	name    string
	fixture string
	args    []string
	fails   bool
	output  []string
	// unprinted must not appear in the output.
	unprinted []string
	files     []string
	absent    []string
	// runs is set when the built program is run.
	runs bool
}

var bloodCases = []bloodCase{
	{
		name: "executable offline", fixture: "executable",
		args:  bloodOffline,
		files: []string{bloodProgram, bloodReport}, runs: true,
	},
	{
		name: "library", fixture: "library",
		output: []string{bloodRunsTest, bloodRunsLint}, unprinted: []string{bloodRunsBuild},
		files: []string{bloodReport}, absent: []string{bloodProgram},
	},
	{
		name: "failing test", fixture: "failing", fails: true,
		output: []string{"FAILED app.greets", bloodTestFailed},
		files:  []string{bloodSourceReport}, absent: []string{bloodProgram},
	},
	{
		name: "lint finding", fixture: "lint", fails: true,
		output: []string{"unused_local", "blood lint failed"},
		absent: []string{bloodProgram},
	},
	{
		// The fixture's test fails, so a success shows it did not run.
		name: "skip validation", fixture: "failing",
		args:   []string{flagSkipValidation},
		output: []string{bloodRunsBuild}, unprinted: []string{bloodRunsTest, bloodRunsLint},
		files: []string{bloodProgram}, absent: []string{bloodReport}, runs: true,
	},
	{
		name: "workspace failing member", fixture: "workspace", fails: true,
		output: []string{"FAILED util.wrong", bloodTestFailed},
		files:  []string{bloodSourceReport},
	},
	{
		name: "workspace entry builds one member", fixture: "workspace",
		args:  []string{"--entry", "app.main", flagSkipValidation},
		files: []string{bloodProgram}, runs: true,
	},
	{
		name: "package from a lock file", fixture: "packages",
		output: []string{bloodFetches},
		files:  []string{bloodReport}, absent: []string{bloodProgram},
	},
}

// TestBloodE2E_Build runs `gol build blood` against the real image as CI does.
// The image must be built from this checkout's Dockerfile, whose Blood release
// every case must use, without downloading it.
func TestBloodE2E_Build(t *testing.T) {
	requireImage(t, bloodImage)
	baked := bakedBloodVersion(t)
	for _, tc := range bloodCases {
		t.Run(tc.name, func(t *testing.T) {
			root := scaffoldBloodRepo(t, tc.fixture)

			output, code := runGolemEnv(t, root, []string{"CI=true"}, bloodArgs(tc.args...)...)
			requireBloodOutcome(t, tc, output, code)
			requireUsed(t, output, baked)
			for _, rel := range tc.files {
				assertExists(t, root, rel)
			}
			for _, rel := range tc.absent {
				assertNoGlob(t, root, rel)
			}
			if tc.runs {
				requireGreeting(t, filepath.Join(root, bloodProgram))
			}
		})
	}
}

func requireBloodOutcome(t *testing.T, tc bloodCase, output string, code int) {
	t.Helper()
	if (code != 0) != tc.fails {
		t.Fatalf("gol build blood exited %d, want failure: %v\noutput:\n%s", code, tc.fails, output)
	}
	for _, want := range tc.output {
		assertContains(t, output, want)
	}
	for _, unwanted := range tc.unprinted {
		if strings.Contains(output, unwanted) {
			t.Errorf("expected output without %q\ngot:\n%s", unwanted, output)
		}
	}
}

// TestBloodE2E_LocalInstall builds outside CI with a home folder of its own:
// one build installs Blood and fetches a package there, and the next, with no
// way to download, uses both. Later ones use that install as the developer's
// own, and as one of mise, without BLOOD_VERSION. None of them sees the host's
// Blood.
func TestBloodE2E_LocalInstall(t *testing.T) {
	requireImage(t, bloodImage)
	local := newBloodLocalHome(t)
	fixed := []string{flagEnv, bloodVersionEnv}
	offlineFixed := append(append([]string{}, fixed...), bloodOffline...)

	// With nothing installed yet, the proxy must stop the build, or it would
	// prove nothing about the builds below.
	if output, code := local.build(t, "packages", offlineFixed...); code == 0 {
		t.Fatalf("a first build with no way to download succeeded\noutput:\n%s", output)
	}

	output := local.mustBuild(t, "packages", fixed...)
	assertContains(t, output, bloodDownloads)
	toolchain := filepath.Join(local.home, ".blood", "toolchains", "v"+bloodOlderVersion)
	assertExists(t, toolchain, bloodBinary)
	assertGlob(t, local.cache, filepath.Join(bloodBinary, "v1", "pkgs", "*"))

	output = local.mustBuild(t, "packages", offlineFixed...)
	requireReuse(t, output)

	// The same install with an empty package folder cannot build offline, so
	// the second build's package came from the first.
	empty := local
	empty.cache = t.TempDir()
	output, code := empty.build(t, "packages", offlineFixed...)
	if code == 0 {
		t.Fatalf("a build with an empty package folder succeeded offline\noutput:\n%s", output)
	}
	assertContains(t, output, "blood pkg fetch failed")

	// An installed Blood, checked just now: golem finds it, and the build uses
	// it, not the image's, without looking for a newer release.
	local.seedInstall(t)
	output = local.mustBuild(t, "packages", bloodOffline...)
	requireReuse(t, output)
	assertContains(t, output, bloodChecked)

	t.Run("mise shim", func(t *testing.T) { requireMiseShimBuild(t, toolchain) })

	// A project's pin wins over that install. BLOOD_VERSION would override it.
	output = local.mustBuild(t, "pinned")
	requireUsed(t, output, bloodPinnedVersion)
}

// requireMiseShimBuild builds on a host whose only "blood" on PATH is mise's
// shim, a link to mise itself, with the toolchain installed as a mise tool. The
// build must take the install that "mise which" names, so golem does not need
// the image's Blood or a download.
func requireMiseShimBuild(t *testing.T, toolchain string) {
	t.Helper()
	local := newBloodLocalHome(t)
	install := filepath.Join(t.TempDir(), "installs", bloodBinary)
	copyToolchain(t, toolchain, install)

	shims := t.TempDir()
	mise := writeMise(t, fmt.Sprintf("[ \"$1 $2\" = \"which %s\" ] && printf '%%s\\n' %q",
		bloodBinary, filepath.Join(install, bloodBinary)))
	if err := os.Symlink(filepath.Join(mise, bloodMise), filepath.Join(shims, bloodBinary)); err != nil {
		t.Fatalf("make the shim: %v", err)
	}
	local.path = []string{shims, mise}

	output := local.mustBuild(t, "executable", bloodOffline...)
	requireUsed(t, output, bloodOlderVersion)
}

// copyToolchain copies a toolchain folder with its permissions and links.
func copyToolchain(t *testing.T, from, to string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		t.Fatalf("make %s: %v", filepath.Dir(to), err)
	}
	if out, err := exec.Command("cp", "-a", from, to).CombinedOutput(); err != nil { //nolint:gosec // test folders
		t.Fatalf("copy %s: %v\n%s", from, err, out)
	}
}

// writeMise writes a "mise" running the shell command in a folder of its own,
// and returns the folder.
func writeMise(t *testing.T, command string) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, bloodMise)
	writeFile(t, path, "#!/bin/sh\n"+command+"\n")
	if err := os.Chmod(path, 0o755); err != nil { //nolint:gosec // an executable stub
		t.Fatalf("make %s executable: %v", path, err)
	}
	return dir
}

// bloodLocalHome is the home and cache folders of a build outside CI, and the
// folders that come first on its PATH.
type bloodLocalHome struct {
	home, cache string
	path        []string
}

// newBloodLocalHome has empty folders and a mise that names no Blood, so that
// golem is not answered by the developer's.
func newBloodLocalHome(t *testing.T) bloodLocalHome {
	t.Helper()
	home := t.TempDir()
	return bloodLocalHome{home: home, cache: filepath.Join(home, ".cache"), path: []string{writeMise(t, "exit 1")}}
}

// build runs one build of the fixture, in a new repository.
func (l bloodLocalHome) build(t *testing.T, fixture string, extra ...string) (string, int) {
	t.Helper()
	return runGolemEnv(t, scaffoldBloodRepo(t, fixture), bloodLocalEnv(l), bloodArgs(extra...)...)
}

func (l bloodLocalHome) mustBuild(t *testing.T, fixture string, extra ...string) string {
	t.Helper()
	output, code := l.build(t, fixture, extra...)
	if code != 0 {
		t.Fatalf("gol build blood %v of %s exited %d (want 0)\noutput:\n%s", extra, fixture, code, output)
	}
	return output
}

// seedInstall makes the toolchain of the earlier builds the default, as Blood's
// installer does for a developer, and records an update check as done now.
func (l bloodLocalHome) seedInstall(t *testing.T) {
	t.Helper()
	target := filepath.Join("toolchains", "v"+bloodOlderVersion)
	if err := os.Symlink(target, filepath.Join(l.home, ".blood", "default")); err != nil {
		t.Fatalf("set the default toolchain: %v", err)
	}
	writeFile(t, filepath.Join(l.cache, "golem", "blood-check", "last-check"), "")
}

// requireUsed fails unless the build used that Blood and downloaded none.
func requireUsed(t *testing.T, output, version string) {
	t.Helper()
	assertContains(t, output, bloodUses+version+" ")
	if strings.Contains(output, bloodDownloads) {
		t.Errorf("the build downloaded Blood\noutput:\n%s", output)
	}
}

// requireReuse fails unless the build used the installed Blood as it was.
func requireReuse(t *testing.T, output string) {
	t.Helper()
	requireUsed(t, output, bloodOlderVersion)
	assertContains(t, output, bloodFetches)
}

// bakedBloodVersion is the release the image's Dockerfile puts in it.
func bakedBloodVersion(t *testing.T) string {
	t.Helper()
	raw, err := os.ReadFile(bloodDockerfile)
	if err != nil {
		t.Fatalf("read the Blood image's Dockerfile: %v", err)
	}
	for _, line := range strings.Split(string(raw), "\n") {
		if version, ok := strings.CutPrefix(line, bloodReleaseArg); ok {
			return version
		}
	}
	t.Fatalf("%s has no line starting %q", bloodDockerfile, bloodReleaseArg)
	return ""
}

// bloodLocalEnv is the environment of a build outside CI that reaches nothing
// of the user's: no Blood on PATH and no mise of theirs, and the home and cache
// folders given.
func bloodLocalEnv(l bloodLocalHome) []string {
	path := append(append([]string{}, l.path...), pathWithoutBlood(os.Getenv("PATH")))
	return []string{
		"CI=",
		"HOME=" + l.home,
		"XDG_CACHE_HOME=" + l.cache,
		"BLOOD_PKG_CACHE=",
		"BLOOD_CACHE_DIR=",
		"PATH=" + strings.Join(path, string(os.PathListSeparator)),
		// A podman CLI finds its images under HOME unless told otherwise.
		"XDG_DATA_HOME=" + userDataHome(),
	}
}

// pathWithoutBlood drops the PATH folders that hold a "blood", which golem
// would mount, writable, as the install to use.
func pathWithoutBlood(pathList string) string {
	var kept []string
	for _, dir := range filepath.SplitList(pathList) {
		if _, err := os.Stat(filepath.Join(dir, bloodBinary)); err != nil {
			kept = append(kept, dir)
		}
	}
	return strings.Join(kept, string(os.PathListSeparator))
}

// userDataHome is the user's data folder before HOME is replaced.
func userDataHome() string {
	return envOrDefault("XDG_DATA_HOME", filepath.Join(os.Getenv("HOME"), ".local", "share"))
}

func bloodArgs(extra ...string) []string {
	return append([]string{
		"build", bloodBinary, bloodProject,
		"--build-image", bloodImage, "--pull", "never",
	}, extra...)
}

// scaffoldBloodRepo builds a temporary golem repository holding the named
// fixture as projects/demo.
func scaffoldBloodRepo(t *testing.T, fixture string) string {
	t.Helper()
	return scaffoldRepoFrom(t, filepath.Join("testdata", bloodBinary, fixture), bloodProject, "0.1.0")
}

// requireGreeting runs the built program on the host.
func requireGreeting(t *testing.T, program string) {
	t.Helper()
	out, err := exec.Command(program).Output() //nolint:gosec // built by this test
	if err != nil {
		t.Fatalf("run %s: %v", program, err)
	}
	if string(out) != bloodGreeting {
		t.Errorf("%s printed %q, want %q", program, out, bloodGreeting)
	}
}
