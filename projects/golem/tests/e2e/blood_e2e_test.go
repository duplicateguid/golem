//go:build e2e && linux

package e2e

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const (
	// bloodVersion is the release every case builds with, so that a bad Blood
	// release cannot block golem's own pull requests; the image's smoke test
	// covers the latest one. testdata/blood/packages/package.lock is locked to
	// it, so move both together.
	bloodVersion = "0.0.28"
	// bloodPinnedVersion is the older release testdata/blood/pinned pins.
	bloodPinnedVersion = "0.0.27"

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
	bloodTestFailed    = "blood test failed"
	bloodVersionEnv    = "BLOOD_VERSION=" + bloodVersion
	flagEnv            = "--env"
	flagSkipValidation = "--skip-validation"
)

var (
	bloodArtifacts = filepath.Join("artifacts", "projects", bloodProject)
	bloodProgram   = filepath.Join(bloodArtifacts, bloodProject)
	bloodReport    = filepath.Join(bloodArtifacts, "test-results", "TEST-results.xml")
	// bloodSourceReport is the report in the project, which a failed build
	// leaves behind without copying it.
	bloodSourceReport = filepath.Join("projects", bloodProject, "artifacts", "test-results", "TEST-results.xml")
)

// bloodCase is one build with CI=true, where nothing of the host is mounted.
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
		name: "executable", fixture: "executable",
		output: []string{bloodUses + bloodVersion},
		files:  []string{bloodProgram, bloodReport}, runs: true,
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
func TestBloodE2E_Build(t *testing.T) {
	requireImage(t, bloodImage)
	for _, tc := range bloodCases {
		t.Run(tc.name, func(t *testing.T) {
			root := scaffoldBloodRepo(t, tc.fixture)
			args := bloodArgs(append([]string{flagEnv, bloodVersionEnv}, tc.args...)...)

			output, code := runGolemEnv(t, root, []string{"CI=true"}, args...)
			requireBloodOutcome(t, tc, output, code)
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
// own, without BLOOD_VERSION. None of them sees the host's Blood.
func TestBloodE2E_LocalInstall(t *testing.T) {
	requireImage(t, bloodImage)
	local := bloodLocalHome{home: t.TempDir()}
	local.cache = filepath.Join(local.home, ".cache")
	offline := []string{flagEnv, "https_proxy=" + bloodDeadProxy, flagEnv, "HTTPS_PROXY=" + bloodDeadProxy}
	fixed := []string{flagEnv, bloodVersionEnv}
	offlineFixed := append(append([]string{}, fixed...), offline...)

	// With nothing installed yet, the proxy must stop the build, or it would
	// prove nothing about the builds below.
	if output, code := local.build(t, "packages", offlineFixed...); code == 0 {
		t.Fatalf("a first build with no way to download succeeded\noutput:\n%s", output)
	}

	output := local.mustBuild(t, "packages", fixed...)
	assertContains(t, output, bloodDownloads)
	assertExists(t, local.home, filepath.Join(".blood", "toolchains", "v"+bloodVersion, bloodBinary))
	assertGlob(t, local.cache, filepath.Join(bloodBinary, "v1", "pkgs", "*"))

	output = local.mustBuild(t, "packages", offlineFixed...)
	requireReuse(t, output)

	// The same install with an empty package folder cannot build offline, so
	// the second build's package came from the first.
	empty := bloodLocalHome{home: local.home, cache: t.TempDir()}
	output, code := empty.build(t, "packages", offlineFixed...)
	if code == 0 {
		t.Fatalf("a build with an empty package folder succeeded offline\noutput:\n%s", output)
	}
	assertContains(t, output, "blood pkg fetch failed")

	// An installed Blood, checked just now: golem finds it, and the build uses
	// it without looking for a newer release.
	local.seedInstall(t)
	output = local.mustBuild(t, "packages", offline...)
	requireReuse(t, output)
	assertContains(t, output, bloodChecked)

	// A project's pin wins over that install. BLOOD_VERSION would override it.
	output = local.mustBuild(t, "pinned")
	assertContains(t, output, bloodUses+bloodPinnedVersion)
}

// bloodLocalHome is the home and cache folders of a build outside CI.
type bloodLocalHome struct{ home, cache string }

// build runs one build of the fixture, in a new repository.
func (l bloodLocalHome) build(t *testing.T, fixture string, extra ...string) (string, int) {
	t.Helper()
	return runGolemEnv(t, scaffoldBloodRepo(t, fixture), bloodLocalEnv(l.home, l.cache), bloodArgs(extra...)...)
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
	target := filepath.Join("toolchains", "v"+bloodVersion)
	if err := os.Symlink(target, filepath.Join(l.home, ".blood", "default")); err != nil {
		t.Fatalf("set the default toolchain: %v", err)
	}
	writeFile(t, filepath.Join(l.cache, "golem", "blood-check", "last-check"), "")
}

// requireReuse fails unless the build used the installed Blood as it was.
func requireReuse(t *testing.T, output string) {
	t.Helper()
	assertContains(t, output, bloodUses+bloodVersion)
	assertContains(t, output, bloodFetches)
	if strings.Contains(output, bloodDownloads) {
		t.Errorf("the build downloaded Blood again\noutput:\n%s", output)
	}
}

// bloodLocalEnv is the environment of a build outside CI that reaches nothing
// of the user's: no Blood on PATH, and the home and cache folders given.
func bloodLocalEnv(home, cache string) []string {
	return []string{
		"CI=",
		"HOME=" + home,
		"XDG_CACHE_HOME=" + cache,
		"BLOOD_PKG_CACHE=",
		"BLOOD_CACHE_DIR=",
		"PATH=" + pathWithoutBlood(os.Getenv("PATH")),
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
