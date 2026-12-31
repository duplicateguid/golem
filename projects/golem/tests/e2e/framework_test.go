//go:build e2e && linux

// Package e2e contains opt-in, real-image end-to-end tests for the
// `gol build` commands (python, pnpm and blood). Unlike the hermetic tests under
// tests/integration (which stub the `docker` binary), these tests run the
// actual hardened build images and assert that real artifacts (wheels,
// PyInstaller and Blood binaries, JUnit/coverage reports, staged lcov) are
// produced.
//
// The suite is gated behind the `e2e` build tag and additionally skips itself
// at runtime unless:
//   - GOLEM_BIN points at a built golem binary, and
//   - the docker CLI is available, and
//   - the specific build image a test needs is present locally (each test
//     invokes golem with --pull never, so the image must already exist).
//
// Image availability is checked per test via requireImage, so a runner that
// has only one language's image present runs that language's suite and cleanly
// skips the others. This lets CI split the languages into independent jobs that
// each pull a single image.
//
// Run it with: `task integration:e2e` (see tasks/integration.yml).
package e2e

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"udit.ca/golem/internal/builder"
	"udit.ca/golem/tests/harness"
)

// defaultImage is the build image used when a language's GOLEM_*_E2E_IMAGE is
// unset: the one golem itself would run, resolved the
// same way (builder.ResolveDefaultImage), so a locally built
// localhost/build-<lang> copy is exercised before the images are published,
// and docker pull, the availability check and golem' --pull never all target
// the same ref. Every run uses a config directory inside its fixture, so no
// registries.pull rewrites the reference.
func defaultImage(published string) string {
	return builder.ResolveDefaultImage(published)
}

var (
	golemBin    string
	pythonImage string
	pnpmImage   string
	bloodImage  string
)

// TestMain refuses to run a misconfigured e2e suite. See tests/harness for why
// this fails rather than skips.
//
// Two preconditions are enforced, both fail-closed:
//   - GOLEM_BIN must name a usable binary (harness.MustResolveGolemBin).
//   - At least one build image must be present locally
//     (harness.MustHaveBuildImage). Per-test image availability is still a skip
//     (requireImage), so a runner with only one image present runs that
//     language's suite and cleanly skips the others; it is only the
//     zero-image case that fails, because then every test skips and the suite
//     would otherwise print "ok" having asserted nothing.
func TestMain(m *testing.M) {
	harness.DisableToolTelemetry()
	golemBin = harness.MustResolveGolemBin("e2e")

	pythonImage = envOrDefault("GOLEM_PYTHON_E2E_IMAGE", defaultImage(builder.DefaultPythonBuildImage))
	pnpmImage = envOrDefault("GOLEM_PNPM_E2E_IMAGE", defaultImage(builder.DefaultPnpmBuildImage))

	bloodImage = envOrDefault("GOLEM_BLOOD_E2E_IMAGE", defaultImage(builder.DefaultBloodBuildImage))

	// Fail closed unless at least one build image is present. A drifted tag or a
	// failed image pull leaves no image local, and without this guard the
	// gate that validates a release cut would report success for a tier that ran
	// nothing. The per-test requireImage skip preserves the mixed-runner
	// case; this only rejects the all-absent case.
	harness.MustHaveBuildImage("e2e", []harness.BuildImage{
		{Label: "python", Ref: pythonImage, MissingReason: imageUnavailable(pythonImage)},
		{Label: "pnpm", Ref: pnpmImage, MissingReason: imageUnavailable(pnpmImage)},
		{Label: "blood", Ref: bloodImage, MissingReason: imageUnavailable(bloodImage)},
	}, harness.AllowNoImage())

	os.Exit(m.Run())
}

// envOrDefault returns the value of the named environment variable, or def when
// it is unset or empty.
func envOrDefault(name, def string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return def
}

// requireImage skips the calling test unless the docker CLI is available and the
// image is present locally. Tests invoke golem with --pull never,
// so a missing image would otherwise fail rather than skip.
func requireImage(t *testing.T, image string) {
	t.Helper()
	if reason := imageUnavailable(image); reason != "" {
		t.Skipf("skipping: %s", reason)
	}
}

func TestCommandTimeout(t *testing.T) {
	t.Parallel()

	now := time.Unix(1_000_000, 0)
	tests := []struct {
		name        string
		deadline    time.Time
		hasDeadline bool
		limit       time.Duration
		want        time.Duration
	}{
		{"no deadline uses cap", time.Time{}, false, 12 * time.Minute, 12 * time.Minute},
		{"far deadline uses cap", now.Add(time.Hour), true, 12 * time.Minute, 12 * time.Minute},
		{"near deadline keeps margin", now.Add(5 * time.Minute), true, 12 * time.Minute, 5*time.Minute - suiteDeadlineMargin},
		{"deadline inside margin floors", now.Add(10 * time.Second), true, 12 * time.Minute, minCmdTimeout},
		{"past deadline floors", now.Add(-time.Minute), true, 12 * time.Minute, minCmdTimeout},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := commandTimeout(tt.deadline, tt.hasDeadline, now, tt.limit); got != tt.want {
				t.Errorf("commandTimeout() = %v, want %v", got, tt.want)
			}
		})
	}
}

// imageUnavailable returns a non-empty reason string when the docker CLI is
// missing or the build image is not present locally. An empty
// return means the suite can run.
func imageUnavailable(image string) string {
	if _, err := exec.LookPath("docker"); err != nil {
		return "docker CLI not found on PATH"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "docker", "image", "inspect", image)
	if err := cmd.Run(); err != nil {
		return fmt.Sprintf("build image %q not present locally; pull or build it first", image)
	}
	return ""
}

// scaffoldRepo builds a temporary golem repository containing the named
// python fixture copied to projects/<projectName>, a version.yaml, and a tagged
// git commit (so version resolution yields a clean semver). It returns the repo
// root.
func scaffoldRepo(t *testing.T, fixture, projectName string) string {
	t.Helper()
	return scaffoldRepoVersion(t, fixture, projectName, "0.1.0")
}

// scaffoldRepoVersion is scaffoldRepo with an explicit semver, used to exercise
// the version-bump path (the image must stamp the requested version into the
// produced artifacts rather than the fixture's static pyproject version).
func scaffoldRepoVersion(t *testing.T, fixture, projectName, semver string) string {
	t.Helper()
	return scaffoldRepoFrom(t, pythonFixtureDir(fixture), projectName, semver)
}

// scaffoldPnpmRepo builds a temporary golem repository from the named pnpm
// fixture (under testdata/pnpm), mirroring scaffoldRepo for the pnpm suite.
func scaffoldPnpmRepo(t *testing.T, fixture, projectName string) string {
	t.Helper()
	return scaffoldRepoFrom(t, pnpmFixtureDir(fixture), projectName, "0.1.0")
}

// scaffoldRepoFrom copies the fixture directory tree at fixturePath into
// projects/<projectName> of a fresh temp repo, writes version.yaml from semver,
// and creates a tagged git commit. It returns the repo root.
func scaffoldRepoFrom(t *testing.T, fixturePath, projectName, semver string) string {
	t.Helper()
	root := t.TempDir()

	major, minor, patch := splitSemver(t, semver)
	// version.yaml drives the --version golem passes to the build image.
	writeFile(t, filepath.Join(root, "version.yaml"),
		fmt.Sprintf("major: %s\nminor: %s\npatch: %s\n", major, minor, patch))

	dst := filepath.Join(root, "projects", projectName)
	if err := copyTree(fixturePath, dst); err != nil {
		t.Fatalf("copy fixture %s: %v", fixturePath, err)
	}

	for _, args := range [][]string{
		{"init"},
		{"add", "."},
		{"-c", "user.email=test@test.com", "-c", "user.name=test", "-c", "commit.gpgSign=false", "commit", "-m", "init"},
		{"-c", "tag.gpgSign=false", "tag", "v" + semver},
	} {
		cmd := exec.Command("git", args...)
		cmd.Dir = root
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	return root
}

// splitSemver splits a "major.minor.patch" string into its three parts.
func splitSemver(t *testing.T, semver string) (string, string, string) {
	t.Helper()
	parts := strings.Split(semver, ".")
	if len(parts) != 3 {
		t.Fatalf("invalid semver %q: want major.minor.patch", semver)
	}
	return parts[0], parts[1], parts[2]
}

func pythonFixtureDir(mechanism string) string {
	return filepath.Join("testdata", "python", mechanism)
}

func pnpmFixtureDir(mechanism string) string {
	return filepath.Join("testdata", "pnpm", mechanism)
}

// copyTree recursively copies the directory tree at src to dst, preserving file
// permissions. Symlinks are not expected in the fixtures and are not handled.
func copyTree(src, dst string) error {
	return filepath.Walk(src, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if info.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		return copyFile(path, target, info.Mode())
	})
}

func copyFile(src, dst string, mode os.FileMode) error {
	in, err := os.Open(src) //nolint:gosec // fixture paths are test-controlled
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir parent of %s: %v", path, err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

const (
	// golemCmdTimeout caps a single golem invocation. The first real-image
	// build in a job has taken up to ~9 minutes on a cold runner (slow first
	// container start) while later builds take seconds, so the cap must clear
	// that outlier; commandTimeout still keeps it inside the suite deadline.
	golemCmdTimeout = 12 * time.Minute
	// suiteDeadlineMargin is reserved before the `go test -timeout` deadline so
	// a hung command fails with its captured output rather than as a bare
	// suite-level panic that discards it.
	suiteDeadlineMargin = 30 * time.Second
	// golemKillWaitDelay bounds how long Wait lingers on output pipes held by
	// orphaned grandchildren after the process group is killed.
	golemKillWaitDelay = 5 * time.Second
	minCmdTimeout      = time.Second
)

// commandTimeout returns the budget for one golem invocation: cap, reduced so
// the command expires suiteDeadlineMargin before the suite deadline (when one
// is set). It never returns less than minCmdTimeout.
func commandTimeout(deadline time.Time, hasDeadline bool, now time.Time, limit time.Duration) time.Duration {
	if !hasDeadline {
		return limit
	}
	remaining := deadline.Sub(now) - suiteDeadlineMargin
	return max(min(limit, remaining), minCmdTimeout)
}

// runGolem executes the golem binary from dir with a generous timeout (real
// image builds create a venv and run PyInstaller, which is slow). On timeout
// the whole process group is killed and the test fails with the captured
// output. It returns combined output and the process exit code.
func runGolem(t *testing.T, dir string, args ...string) (string, int) {
	t.Helper()
	return runGolemEnv(t, dir, nil, args...)
}

// runGolemEnv is runGolem with "KEY=VALUE" entries appended to the command's
// environment, where they win over the ambient and default ones.
func runGolemEnv(t *testing.T, dir string, env []string, args ...string) (string, int) {
	t.Helper()
	deadline, hasDeadline := t.Deadline()
	ctx, cancel := context.WithTimeout(context.Background(),
		commandTimeout(deadline, hasDeadline, time.Now(), golemCmdTimeout))
	defer cancel()
	cmd := exec.CommandContext(ctx, golemBin, args...)
	cmd.Dir = dir
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGKILL}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = golemKillWaitDelay
	// Pin the config dir into the fixture: otherwise a run reads and writes
	// ambient configuration.
	configDir := filepath.Join(dir, ".config", "golem")
	// No semver plugin is installed where this suite runs; the builds resolve
	// the version through a stand-in.
	if err := harness.EnsureSemverStub(configDir); err != nil {
		t.Fatalf("install semver stub: %v", err)
	}
	cmd.Env = append(os.Environ(), "NO_COLOR=1", "HOME="+dir,
		"GOLEM_CONFIG_DIR="+configDir)
	cmd.Env = append(cmd.Env, env...)
	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	runErr := cmd.Run()
	if ctx.Err() != nil {
		t.Fatalf("golem timed out: args=%v\noutput:\n%s", args, buf.String())
	}
	return buf.String(), exitCodeOf(t, runErr, buf.String())
}

// exitCodeOf maps a command error to an exit code, failing the test for errors
// that are not a plain non-zero exit (e.g. the binary could not start).
func exitCodeOf(t *testing.T, runErr error, output string) int {
	t.Helper()
	if runErr == nil {
		return 0
	}
	var exitErr *exec.ExitError
	if !errors.As(runErr, &exitErr) {
		t.Fatalf("run golem: %v\noutput:\n%s", runErr, output)
	}
	return exitErr.ExitCode()
}

// assertExists fails the test when no file matching the glob pattern (relative
// to root) exists, returning the first match otherwise.
func assertGlob(t *testing.T, root, pattern string) string {
	t.Helper()
	matches, err := filepath.Glob(filepath.Join(root, pattern))
	if err != nil {
		t.Fatalf("glob %s: %v", pattern, err)
	}
	if len(matches) == 0 {
		t.Fatalf("expected a file matching %q under %s, found none", pattern, root)
	}
	return matches[0]
}

func assertExists(t *testing.T, root, rel string) {
	t.Helper()
	if _, err := os.Stat(filepath.Join(root, rel)); err != nil {
		t.Fatalf("expected %s to exist: %v", rel, err)
	}
}

// assertContains fails the test when output does not contain substr.
func assertContains(t *testing.T, output, substr string) {
	t.Helper()
	if !strings.Contains(output, substr) {
		t.Errorf("expected output to contain %q\ngot:\n%s", substr, output)
	}
}

// assertNoGlob fails the test when any file matches the pattern under root.
func assertNoGlob(t *testing.T, root, pattern string) {
	t.Helper()
	matches, err := filepath.Glob(filepath.Join(root, pattern))
	if err != nil {
		t.Fatalf("glob %s: %v", pattern, err)
	}
	if len(matches) > 0 {
		t.Fatalf("expected no file matching %q under %s, found %v", pattern, root, matches)
	}
}
