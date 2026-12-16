//go:build e2e && linux

package e2e

import (
	"os"
	"path/filepath"
	"testing"
)

// mechanisms maps each fixture directory to the build system golem should
// auto-detect for it (and the human-readable detection reason it logs), plus
// the output modes the image supports for that mechanism. Legacy requirements
// is validation-only: the image rejects wheel/onefile for it (distributables
// require a lockfile-backed uv or poetry project).
var mechanisms = []struct {
	name    string   // fixture dir under testdata/python and the detected system
	detect  string   // substring expected in golem output
	outputs []string // output cases this mechanism supports (keys in outputCases)
}{
	{name: "uv", detect: "Detected Python build system: uv", outputs: []string{"validation", "wheel", "onefile"}},
	{name: "poetry", detect: "Detected Python build system: poetry", outputs: []string{"validation", "wheel", "onefile"}},
	{name: "requirements", detect: "Detected Python build system: requirements", outputs: []string{"validation"}},
}

// outputCase describes a single --output mode: the extra golem flags it needs
// and the artifacts it should produce under the repo root.
type outputCase struct {
	extraArgs []string
	artifacts []string // exact relative paths expected under the repo root
	globs     []string // glob patterns expected under the repo root
}

// outputCases is keyed by the names referenced in mechanisms[].outputs.
var outputCases = map[string]outputCase{
	"validation": {
		artifacts: []string{
			filepath.Join("artifacts", "projects", "demo", "test-results", "junit.xml"),
			filepath.Join("artifacts", "projects", "demo", "test-results", "coverage.xml"),
		},
	},
	"wheel": {
		extraArgs: []string{"--output", "wheel"},
		globs:     []string{filepath.Join("artifacts", "projects", "demo", "demo-*.whl")},
	},
	"onefile": {
		extraArgs: []string{"--output", "onefile"},
		artifacts: []string{filepath.Join("artifacts", "projects", "demo", "demo")},
	},
}

// TestPythonE2E_Build exercises the full `gol build python` contract against
// the real hardened image for every supported (build mechanism, output) pair.
// For each it scaffolds a fresh golem repo from the committed fixture, runs the
// real binary, and asserts the expected artifacts were produced by the image
// and copied back by golem.
func TestPythonE2E_Build(t *testing.T) {
	requireImage(t, pythonImage)
	for _, mech := range mechanisms {
		for _, outName := range mech.outputs {
			out := outputCases[outName]
			t.Run(mech.name+"/"+outName, func(t *testing.T) {
				root := scaffoldRepo(t, mech.name, "demo")

				args := append([]string{
					"build", "python", "demo",
					"--build-image", pythonImage,
					"--pull", "never",
				}, out.extraArgs...)

				output, code := runGolem(t, root, args...)
				if code != 0 {
					t.Fatalf("gol build python exited %d (want 0)\noutput:\n%s", code, output)
				}
				assertContains(t, output, mech.detect)

				for _, rel := range out.artifacts {
					assertExists(t, root, rel)
				}
				for _, pattern := range out.globs {
					assertGlob(t, root, pattern)
				}
			})
		}
	}
}

// TestPythonE2E_Negatives verifies that the lockfile-strict image contract is
// surfaced as a failed gol build with the image's actionable error text.
// These exercise the policy boundaries: a lockless pyproject, an explicit
// uv/poetry build with no committed lock, a pyproject+requirements.txt combo,
// and a wheel requested on the validation-only legacy requirements path.
func TestPythonE2E_Negatives(t *testing.T) {
	requireImage(t, pythonImage)
	cases := []struct {
		name      string
		fixture   string
		extraArgs []string
		wantSub   string
	}{
		{name: "lockless auto", fixture: "lockless", wantSub: "Found pyproject.toml but no lockfile"},
		{name: "lockless explicit uv", fixture: "lockless", extraArgs: []string{"--build-system", "uv"}, wantSub: "requires a committed uv.lock"},
		{name: "poetry without lock", fixture: "poetry-nolock", wantSub: "requires a committed poetry.lock"},
		{name: "pyproject plus requirements", fixture: "mixed", wantSub: "Found both pyproject.toml and requirements.txt"},
		{name: "requirements wheel rejected", fixture: "requirements", extraArgs: []string{"--output", "wheel"}, wantSub: "supports validation only"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := scaffoldRepo(t, tc.fixture, "demo")
			args := append([]string{
				"build", "python", "demo",
				"--build-image", pythonImage, "--pull", "never",
			}, tc.extraArgs...)
			output, code := runGolem(t, root, args...)
			if code == 0 {
				t.Fatalf("gol build python exited 0 (want non-zero)\noutput:\n%s", output)
			}
			assertContains(t, output, tc.wantSub)
		})
	}
}

// TestPythonE2E_PytestMarker verifies the --pytest-marker passthrough: a marker
// that matches runs only the marked tests (and still succeeds), while a marker
// that matches nothing stays lenient (the image treats "no tests collected" as
// success). The uv fixture registers a `smoke` marker and a smoke-marked test.
func TestPythonE2E_PytestMarker(t *testing.T) {
	requireImage(t, pythonImage)
	t.Run("match selects marked tests", func(t *testing.T) {
		root := scaffoldRepo(t, "uv", "demo")
		output, code := runGolem(t, root,
			"build", "python", "demo",
			"--build-image", pythonImage, "--pull", "never",
			"--pytest-marker", "smoke", "--skip-lint",
		)
		if code != 0 {
			t.Fatalf("gol build python --pytest-marker smoke exited %d (want 0)\noutput:\n%s", code, output)
		}
		assertExists(t, root, filepath.Join("artifacts", "projects", "demo", "test-results", "junit.xml"))
	})

	t.Run("no match stays lenient", func(t *testing.T) {
		root := scaffoldRepo(t, "uv", "demo")
		output, code := runGolem(t, root,
			"build", "python", "demo",
			"--build-image", pythonImage, "--pull", "never",
			"--pytest-marker", "missingmarker", "--skip-lint",
		)
		if code != 0 {
			t.Fatalf("gol build python with an unmatched marker exited %d (want 0, lenient)\noutput:\n%s", code, output)
		}
		assertExists(t, root, filepath.Join("artifacts", "projects", "demo", "test-results", "junit.xml"))
	})
}

// TestPythonE2E_VersionBump verifies that golem's resolved version (from
// version.yaml, not the fixture's static pyproject version) is stamped into the
// produced wheel by the image's version-pinning step.
func TestPythonE2E_VersionBump(t *testing.T) {
	requireImage(t, pythonImage)
	root := scaffoldRepoVersion(t, "uv", "demo", "9.9.9")
	output, code := runGolem(t, root,
		"build", "python", "demo",
		"--build-image", pythonImage, "--pull", "never",
		"--output", "wheel", "--skip-lint",
	)
	if code != 0 {
		t.Fatalf("gol build python exited %d (want 0)\noutput:\n%s", code, output)
	}
	assertGlob(t, root, filepath.Join("artifacts", "projects", "demo", "demo-9.9.9*.whl"))
	assertNoGlob(t, root, filepath.Join("artifacts", "projects", "demo", "demo-0.1.0*.whl"))
}

// TestPythonE2E_OnefileBinary verifies the PyInstaller artifact is a non-empty
// executable file (it is not run on the host, which may differ from the image
// libc).
func TestPythonE2E_OnefileBinary(t *testing.T) {
	requireImage(t, pythonImage)
	root := scaffoldRepo(t, "uv", "demo")
	output, code := runGolem(t, root,
		"build", "python", "demo",
		"--build-image", pythonImage, "--pull", "never",
		"--output", "onefile", "--skip-lint",
	)
	if code != 0 {
		t.Fatalf("gol build python exited %d (want 0)\noutput:\n%s", code, output)
	}
	bin := filepath.Join(root, "artifacts", "projects", "demo", "demo")
	info, err := os.Stat(bin)
	if err != nil {
		t.Fatalf("onefile binary missing: %v", err)
	}
	if info.Size() == 0 {
		t.Fatal("onefile binary is empty")
	}
	if info.Mode().Perm()&0o111 == 0 {
		t.Errorf("onefile binary is not executable: mode %v", info.Mode())
	}
}

// TestPythonE2E_ExplicitBuildSystem verifies that an explicit --build-system
// flag bypasses auto-detection and still completes a validation build.
func TestPythonE2E_ExplicitBuildSystem(t *testing.T) {
	requireImage(t, pythonImage)
	root := scaffoldRepo(t, "uv", "demo")
	output, code := runGolem(t, root,
		"build", "python", "demo",
		"--build-image", pythonImage, "--pull", "never",
		"--build-system", "uv",
	)
	if code != 0 {
		t.Fatalf("gol build python exited %d (want 0)\noutput:\n%s", code, output)
	}
	assertExists(t, root, filepath.Join("artifacts", "projects", "demo", "test-results", "junit.xml"))
}

// TestPythonE2E_LinterPylint verifies the --linter passthrough reaches the
// image: the legacy pylint + black path still passes on a lint-clean fixture.
func TestPythonE2E_LinterPylint(t *testing.T) {
	requireImage(t, pythonImage)
	root := scaffoldRepo(t, "requirements", "demo")
	output, code := runGolem(t, root,
		"build", "python", "demo",
		"--build-image", pythonImage, "--pull", "never",
		"--linter", "pylint",
	)
	if code != 0 {
		t.Fatalf("gol build python --linter pylint exited %d (want 0)\noutput:\n%s", code, output)
	}
	assertExists(t, root, filepath.Join("artifacts", "projects", "demo", "test-results", "junit.xml"))
}

// TestPythonE2E_LintGate verifies the lint step fails the build on a fixture
// with a real linter violation (an unused import: ruff F401 / pylint W0611)
// under both the default (ruff) and explicit pylint linters, and that the same
// fixture builds cleanly once linting is skipped (isolating the failure to the
// lint step rather than the test step).
func TestPythonE2E_LintGate(t *testing.T) {
	requireImage(t, pythonImage)
	cases := []struct {
		name      string
		extraArgs []string
		wantCode  int
	}{
		{name: "ruff default fails", extraArgs: nil, wantCode: 1},
		{name: "pylint fails", extraArgs: []string{"--linter", "pylint"}, wantCode: 1},
		{name: "skip-lint passes", extraArgs: []string{"--skip-lint"}, wantCode: 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := scaffoldRepo(t, "lint-dirty", "demo")
			args := append([]string{
				"build", "python", "demo",
				"--build-image", pythonImage, "--pull", "never",
			}, tc.extraArgs...)
			output, code := runGolem(t, root, args...)
			if code != tc.wantCode {
				t.Fatalf("gol build python exited %d (want %d)\noutput:\n%s", code, tc.wantCode, output)
			}
		})
	}
}
