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

// What "gol build go" does with the pass-through flags before and around the
// compile: failing fast on unvalidatable platforms, and --env reaching every
// local step. The shared helpers are in passthrough_test.go.

// ---------------------------------------------------------------------------
// 8. Container builds fail fast when --platforms cannot validate.
// ---------------------------------------------------------------------------

// wantNoValidatingPlatformErr is the verbatim user-facing message emitted
// when a container build's --platforms list contains no linux/amd64 and
// validation was not skipped. Duplicated here (rather than imported from
// internal/builder) precisely so the integration suite pins the message the
// user actually sees.
const wantNoValidatingPlatformErr = `cannot run tests for platforms [windows/amd64, darwin/arm64]: ` +
	`the Go build image only executes linux/amd64 binaries; ` +
	`re-run with --skip-validation to build without validating, or include "linux/amd64" in --platforms`

// TestBuildGoPlatforms_NoValidatingTargetFailsFast proves that a container
// build whose --platforms list omits linux/amd64 is rejected *before* any
// container starts: the docker stub log must be completely empty. Without
// the fail-fast the first target would run the image's "test" command under
// a cross GOOS/GOARCH and die with an opaque "exec format error".
func TestBuildGoPlatforms_NoValidatingTargetFailsFast(t *testing.T) {
	dir := goExecFixture("api").scaffold(t)
	dockerStub, dockerLog := stubToolCapture(t, "docker")
	taskStub := taskListAllStubDir(t)

	out, exitCode := runGolemWithStubs(t, dir, []string{dockerStub, taskStub},
		"build", "go", "api", "--platforms", "windows/amd64,darwin/arm64",
	)
	assertExitCode(t, exitCode, 1)
	// Compared with whitespace collapsed on both sides. The renderer word-wraps
	// long messages to the terminal width, so the line breaks are a property of
	// the presentation, not of the message. This assertion previously matched an
	// unwrapped copy that existed only because every error was printed two to
	// three times; with the duplicates removed, the wrapped rendering is
	// the only one, and pinning exact line breaks would pin the window width.
	if !strings.Contains(collapseWhitespace(out), collapseWhitespace(wantNoValidatingPlatformErr)) {
		t.Errorf("expected error containing:\n%s\ngot:\n%s", wantNoValidatingPlatformErr, out)
	}
	if got := readFileOrEmpty(t, dockerLog); got != "" {
		t.Errorf("expected no docker invocation at all (fail-fast), got:\n%s", got)
	}
}

// TestBuildGoPlatforms_ValidatingTargetSelection proves which docker
// invocation runs the image's build.sh entrypoint: linux/amd64 wins
// from any position in the list, and with --skip-validation no target runs
// it at all.
func TestBuildGoPlatforms_ValidatingTargetSelection(t *testing.T) {
	tests := []struct {
		name       string
		platforms  string
		extraFlags []string
		wantCalls  int
		// wantTestIdx is the invocation index running the container "test"
		// command, or -1 when no invocation may run it.
		wantTestIdx int
	}{
		{name: "linux-amd64-first", platforms: "linux/amd64,windows/amd64", wantCalls: 2, wantTestIdx: 0},
		{name: "linux-amd64-last-still-wins", platforms: "windows/amd64,darwin/arm64,linux/amd64", wantCalls: 3, wantTestIdx: 2},
		{
			name:        "cross-only-with-skip-validation",
			platforms:   "windows/amd64,darwin/arm64",
			extraFlags:  []string{"--skip-validation"},
			wantCalls:   2,
			wantTestIdx: -1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := goExecFixture("api").scaffold(t)
			dockerStub, dockerLog := stubDockerCaptureExact(t)
			taskStub := taskListAllStubDir(t)

			args := append([]string{"build", "go", "api", "--platforms", tt.platforms}, tt.extraFlags...)
			_, exitCode := runGolemWithStubs(t, dir, []string{dockerStub, taskStub}, args...)
			assertExitCode(t, exitCode, 0)

			invocations := readDockerInvocations(t, dockerLog)
			if len(invocations) != tt.wantCalls {
				t.Fatalf("expected %d docker invocations, got %d", tt.wantCalls, len(invocations))
			}
			for i, tokens := range invocations {
				hasTest := indexOfToken(tokens, ciCommandTestToken) >= 0
				if wantTest := i == tt.wantTestIdx; hasTest != wantTest {
					t.Errorf("invocation %d: container %q command present=%v, want %v:\n%v",
						i, ciCommandTestToken, hasTest, wantTest, tokens)
				}
			}
		})
	}
}

// ---------------------------------------------------------------------------
// 9. --local --env reaches "go test" and "go vet", not just "go build".
// ---------------------------------------------------------------------------

// ciCommandTestToken is the build image's build.sh entrypoint command.
const ciCommandTestToken = "test"

// localEnvProbeKey is the variable whose presence in each local "go"
// subprocess proves --env was threaded through.
const localEnvProbeKey = "GOLEM_IT_LOCAL_ENV"

// goLibFixture scaffolds a minimal Go *library* project (no package main)
// named name under projects/<name>, so golem takes the go vet + test path.
func goLibFixture(name string) repoFixture {
	return repoFixture{
		versionYAML: "major: 1\nminor: 0\npatch: 0\n",
		dirs:        []string{filepath.Join("projects", name)},
		files: map[string]string{
			filepath.Join("projects", name, "go.mod"): fmt.Sprintf("module example.com/%s\n\ngo 1.25.3\n", name),
			filepath.Join("projects", name, name+".go"): fmt.Sprintf(
				"package %s\n\n// Version is a placeholder export.\nconst Version = \"1.0.0\"\n", name),
		},
	}
}

// stubGoSubcommandEnvProbe creates a `go` stub that records
// "<subcommand>=<value|UNSET>" for localEnvProbeKey on every invocation,
// so a test can assert which of "go build" / "go test" / "go vet" received
// the caller-supplied environment.
func stubGoSubcommandEnvProbe(t *testing.T) (stubDir, logFile string) {
	t.Helper()
	logDir := t.TempDir()
	logFile = filepath.Join(logDir, "go-subcommand-env.log")
	script := fmt.Sprintf(`if [ "${%s+x}" = "x" ]; then
  echo "$1=${%s}" >> %q
else
  echo "$1=UNSET" >> %q
fi
exit 0`, localEnvProbeKey, localEnvProbeKey, logFile, logFile)
	stubDir = stubToolScript(t, "go", script)
	return stubDir, logFile
}

// TestBuildGoLocalEnvReachesEveryStep proves that on --local, --env is
// applied to "go test" and "go vet" and not only "go build", matching the
// container path where "docker run -e" applies to the whole container.
func TestBuildGoLocalEnvReachesEveryStep(t *testing.T) {
	tests := []struct {
		name    string
		project string
		fixture repoFixture
		want    []string
	}{
		{
			name:    "executable-build-and-test",
			project: "api",
			fixture: goExecFixture("api"),
			want:    []string{"build=on", "test=on"},
		},
		{
			name:    "library-vet-and-test",
			project: "libx",
			fixture: goLibFixture("libx"),
			want:    []string{"vet=on", "test=on"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := tt.fixture.scaffold(t)
			goStub, log := stubGoSubcommandEnvProbe(t)

			_, exitCode := runGolemWithStubs(t, dir, []string{goStub},
				"build", "go", tt.project, "--local",
				"--platforms", "linux/amd64", "--env", localEnvProbeKey+"=on",
			)
			assertExitCode(t, exitCode, 0)

			got := strings.Fields(readFileOrEmpty(t, log))
			if !slices.Equal(got, tt.want) {
				t.Errorf("go subcommand env mismatch:\n  want %v\n  got  %v", tt.want, got)
			}
		})
	}
}

// TestBuildGoLocalBareEnvKeyReachesGoTest covers the bare "--env KEY"
// inherit-from-host form on the "go test" step specifically, including the
// omitted-when-unset case.
//
// Note the asymmetry between the two cases: when the host sets the key, the
// child `go` stub would inherit it even without --env, so only the
// omitted-when-unset case is load-bearing here. resolveLocalEnv's exact
// resolution is pinned by the unit tests in internal/builder.
func TestBuildGoLocalBareEnvKeyReachesGoTest(t *testing.T) {
	tests := []struct {
		name      string
		hostSet   bool
		hostValue string
		want      []string
	}{
		{name: "inherited-from-host", hostSet: true, hostValue: "from-host", want: []string{"build=from-host", "test=from-host"}},
		{name: "omitted-when-unset", want: []string{"build=UNSET", "test=UNSET"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := goExecFixture("api").scaffold(t)
			goStub, log := stubGoSubcommandEnvProbe(t)

			// os.Unsetenv (not t.Setenv, which cannot express "absent") with
			// a manual restore: the unset case must prove the key is
			// genuinely undefined before the child inherits the environment.
			prevValue, prevWasSet := os.LookupEnv(localEnvProbeKey)
			t.Cleanup(func() {
				if prevWasSet {
					_ = os.Setenv(localEnvProbeKey, prevValue)
					return
				}
				_ = os.Unsetenv(localEnvProbeKey)
			})
			if tt.hostSet {
				if err := os.Setenv(localEnvProbeKey, tt.hostValue); err != nil {
					t.Fatalf("setenv: %v", err)
				}
			} else if err := os.Unsetenv(localEnvProbeKey); err != nil {
				t.Fatalf("unsetenv: %v", err)
			}

			_, exitCode := runGolemWithStubs(t, dir, []string{goStub},
				"build", "go", "api", "--local",
				"--platforms", "linux/amd64", "--env", localEnvProbeKey,
			)
			assertExitCode(t, exitCode, 0)

			got := strings.Fields(readFileOrEmpty(t, log))
			if !slices.Equal(got, tt.want) {
				t.Errorf("go subcommand env mismatch:\n  want %v\n  got  %v", tt.want, got)
			}
		})
	}
}
