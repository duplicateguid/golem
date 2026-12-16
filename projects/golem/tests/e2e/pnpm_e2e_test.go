//go:build e2e && linux

package e2e

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// pnpmProject is the project name the pnpm fixtures are scaffolded under. The
// fixtures all declare "demo" so the staged coverage rewrite prefix
// (projects/demo/) is deterministic.
const pnpmProject = "demo"

// pnpmBuildArgs returns the base `gol build pnpm` invocation for the
// scaffolded project, pinned to the e2e image and --pull never (the image must
// already be present locally).
func pnpmBuildArgs(extra ...string) []string {
	return append([]string{
		"build", "pnpm", pnpmProject,
		"--build-image", pnpmImage,
		"--pull", "never",
	}, extra...)
}

// stagedCoveragePath is the lcov report location the pnpm builder stages test
// coverage to, relative to the repo root.
func stagedCoveragePath() string {
	return filepath.Join("artifacts", "projects", pnpmProject, "test-results", "lcov.info")
}

// TestPnpmE2E_Build exercises the happy path against the real hardened pnpm
// image: a frozen install, then lint -> build -> test:coverage. It asserts the
// build succeeds, the build artifact is copied back, and the coverage report is
// staged with its SF: path rewritten to be repo-root relative.
func TestPnpmE2E_Build(t *testing.T) {
	requireImage(t, pnpmImage)
	root := scaffoldPnpmRepo(t, "basic", pnpmProject)

	output, code := runGolem(t, root, pnpmBuildArgs()...)
	if code != 0 {
		t.Fatalf("gol build pnpm exited %d (want 0)\noutput:\n%s", code, output)
	}
	assertContains(t, output, "Building pnpm project "+pnpmProject)
	assertContains(t, output, "pnpm build complete")

	// The build script writes artifacts/build.txt inside the project; the
	// builder copies the project's artifacts/ back to artifacts/projects/<name>/.
	assertExists(t, root, filepath.Join("artifacts", "projects", pnpmProject, "build.txt"))

	// Coverage is staged and its SF: path is rewritten to be repo-root relative.
	staged := stagedCoveragePath()
	assertExists(t, root, staged)
	data, err := os.ReadFile(filepath.Join(root, staged))
	if err != nil {
		t.Fatalf("read staged coverage: %v", err)
	}
	if want := "SF:projects/" + pnpmProject + "/src/index.mjs"; !strings.Contains(string(data), want) {
		t.Errorf("staged lcov missing rewritten source path %q\ngot:\n%s", want, data)
	}
}

// TestPnpmE2E_LintAutoSkipped verifies that a project without a lint script
// builds cleanly: lint is auto-skipped (not an error) and the build+test steps
// still run, producing staged coverage.
func TestPnpmE2E_LintAutoSkipped(t *testing.T) {
	requireImage(t, pnpmImage)
	root := scaffoldPnpmRepo(t, "no-lint", pnpmProject)

	// --verbose lowers the log level so the builder's "skipping lint" notice is
	// observable; the primary assertion is behavioural (a clean build + staged
	// coverage despite the absent lint script).
	output, code := runGolem(t, root, pnpmBuildArgs("--verbose")...)
	if code != 0 {
		t.Fatalf("gol build pnpm (no lint script) exited %d (want 0)\noutput:\n%s", code, output)
	}
	assertExists(t, root, stagedCoveragePath())
	assertContains(t, output, "skipping lint")
}

// TestPnpmE2E_LintGate verifies the lint step gates the build: a fixture whose
// lint script exits non-zero fails the default build, and the same fixture
// builds cleanly once linting is skipped (isolating the failure to the lint
// step rather than build/test).
func TestPnpmE2E_LintGate(t *testing.T) {
	requireImage(t, pnpmImage)

	cases := []struct {
		name     string
		extra    []string
		wantCode int
	}{
		{name: "lint fails by default", extra: nil, wantCode: 1},
		{name: "skip-lint passes", extra: []string{"--skip-lint"}, wantCode: 0},
		{name: "skip-validation passes", extra: []string{"--skip-validation"}, wantCode: 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := scaffoldPnpmRepo(t, "lint-dirty", pnpmProject)
			output, code := runGolem(t, root, pnpmBuildArgs(tc.extra...)...)
			if code != tc.wantCode {
				t.Fatalf("gol build pnpm exited %d (want %d)\noutput:\n%s", code, tc.wantCode, output)
			}
		})
	}
}

// TestPnpmE2E_SkipValidation verifies that --skip-validation runs install and
// build only: the build artifact is produced but no test coverage is staged
// (the test:coverage step is skipped).
func TestPnpmE2E_SkipValidation(t *testing.T) {
	requireImage(t, pnpmImage)
	root := scaffoldPnpmRepo(t, "basic", pnpmProject)

	output, code := runGolem(t, root, pnpmBuildArgs("--skip-validation")...)
	if code != 0 {
		t.Fatalf("gol build pnpm --skip-validation exited %d (want 0)\noutput:\n%s", code, output)
	}
	assertExists(t, root, filepath.Join("artifacts", "projects", pnpmProject, "build.txt"))
	// The test step did not run, so no coverage should be staged.
	assertNoGlob(t, root, stagedCoveragePath())
}

// TestPnpmE2E_MissingLockfile verifies the frozen-install contract: a project
// with no committed pnpm-lock.yaml fails the (default) frozen build up front,
// with the actionable pre-flight error, and does not reach the image.
func TestPnpmE2E_MissingLockfile(t *testing.T) {
	requireImage(t, pnpmImage)
	root := scaffoldPnpmRepo(t, "no-lock", pnpmProject)

	output, code := runGolem(t, root, pnpmBuildArgs()...)
	if code == 0 {
		t.Fatalf("gol build pnpm (no lockfile) exited 0 (want non-zero)\noutput:\n%s", output)
	}
	assertContains(t, output, "no pnpm-lock.yaml found")
}

// TestPnpmE2E_NoFrozenLockfile verifies that --no-frozen-lockfile allows a build
// without a committed lockfile: install runs unfrozen, then build+test proceed.
func TestPnpmE2E_NoFrozenLockfile(t *testing.T) {
	requireImage(t, pnpmImage)
	root := scaffoldPnpmRepo(t, "no-lock", pnpmProject)

	output, code := runGolem(t, root, pnpmBuildArgs("--no-frozen-lockfile")...)
	if code != 0 {
		t.Fatalf("gol build pnpm --no-frozen-lockfile exited %d (want 0)\noutput:\n%s", code, output)
	}
	assertExists(t, root, stagedCoveragePath())
}
