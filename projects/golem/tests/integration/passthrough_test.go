//go:build integration && linux

package integration

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// This file covers integration-level behaviour for the "gol build <lang>
// -- <passthrough>" / "--env" / "--platforms" / "--test-arg" feature
// that unit tests structurally cannot reach: real cobra
// argument parsing (splitDashArgs / ArgsLenAtDash and the maxPositionalArgs
// validator), and the exact Docker argv produced end to end.
//
// Assertion strategy: stubDockerCaptureExact records one argument per line
// (via `printf '%s\n' "$@"`), which preserves exact argv boundaries even
// when an argument itself contains spaces (e.g. the quoted -ldflags value
// or a --env value with an embedded space). Where a test only needs to
// prove a substring reached the docker invocation and no argument under
// test contains a space, the simpler stubToolCapture (`echo "$@"`) is used
// instead; each such use is a deliberate choice, not an oversight.

// dockerInvocationSep is written by stubDockerCaptureExact after each
// invocation's argv so multi-invocation logs (e.g. multi-platform builds)
// can be split back into one token slice per docker call.
const dockerInvocationSep = "===GOLEM-IT-DOCKER-CALL==="

// taskListAllScript is the shared `task` stub body used by build verbs
// whose preflight check shells out to `task --list-all`.
const taskListAllScript = `
case "$*" in
  *--list-all*) echo '* build-projects:'; exit 0 ;;
esac
exit 0
`

// buildPackageOperand is the default Go build package operand ("."),
// matching GoBuildOptions.BuildPackage's default (see resolveGoDefaults).
const buildPackageOperand = "."

// stubDockerCaptureExact creates a `docker` stub that records the exact
// argv of every invocation, one argument per line, terminated by
// dockerInvocationSep. Returns the stub directory (for PATH) and the log
// file path (for assertions via readDockerInvocations).
//
// `docker image inspect` (the builders' probe for a locally built default
// image, builder.ResolveDefaultImage) is answered "not present" and not
// recorded, so tests see the published default and only the build calls.
func stubDockerCaptureExact(t *testing.T) (stubDir, logFile string) {
	t.Helper()
	logDir := t.TempDir()
	logFile = filepath.Join(logDir, "docker.log")
	script := fmt.Sprintf(dockerImageProbeAbsent+"printf '%%s\\n' \"$@\" >> %q\necho %s >> %q\nexit 0",
		logFile, dockerInvocationSep, logFile)
	stubDir = stubToolScript(t, "docker", script)
	return stubDir, logFile
}

// readDockerInvocations parses a stubDockerCaptureExact log into one token
// slice per docker invocation, in call order.
func readDockerInvocations(t *testing.T, logFile string) [][]string {
	t.Helper()
	data := readFileOrEmpty(t, logFile)
	if data == "" {
		return nil
	}
	blocks := strings.Split(data, dockerInvocationSep+"\n")
	invocations := make([][]string, 0, len(blocks))
	for _, b := range blocks {
		b = strings.TrimSuffix(b, "\n")
		if b == "" {
			continue
		}
		invocations = append(invocations, strings.Split(b, "\n"))
	}
	return invocations
}

// indexOfToken returns the first index of target in tokens, or -1.
func indexOfToken(tokens []string, target string) int {
	for i, tok := range tokens {
		if tok == target {
			return i
		}
	}
	return -1
}

// taskListAllStubDir returns a `task` stub directory answering
// `task --list-all` for the build preflight check.
func taskListAllStubDir(t *testing.T) string {
	t.Helper()
	return stubToolScript(t, "task", taskListAllScript)
}

// goExecFixture scaffolds a minimal executable Go project named name under
// projects/<name>.
func goExecFixture(name string) repoFixture {
	return repoFixture{
		versionYAML: "major: 1\nminor: 0\npatch: 0\n",
		dirs:        []string{filepath.Join("projects", name)},
		files: map[string]string{
			filepath.Join("projects", name, "go.mod"):  fmt.Sprintf("module example.com/%s\n\ngo 1.25.3\n", name),
			filepath.Join("projects", name, "main.go"): "package main\n\nfunc main() {}\n",
		},
	}
}

// javaFixture scaffolds a minimal Java/Maven project named name under
// projects/<name>.
func javaFixture(name string) repoFixture {
	return repoFixture{
		versionYAML: "major: 1\nminor: 0\npatch: 0\n",
		dirs:        []string{filepath.Join("projects", name)},
		files: map[string]string{
			filepath.Join("projects", name, "pom.xml"): "<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n<project>\n  <packaging>jar</packaging>\n</project>\n",
		},
	}
}

// dotnetFixture scaffolds a minimal .NET project named name under
// projects/<name>, including a .sln and a build-config.yaml with a
// single "publish" entry (the minimum BuildDotnetProject requires).
func dotnetFixture(name string) repoFixture {
	return repoFixture{
		versionYAML: "major: 1\nminor: 0\npatch: 0\n",
		dirs:        []string{filepath.Join("projects", name)},
		files: map[string]string{
			filepath.Join("projects", name, name+".sln"):                 "Microsoft Visual Studio Solution File\n",
			filepath.Join("projects", name, "build-config.yaml"): fmt.Sprintf("publish:\n  - project: %s/%s.csproj\n", name, name),
		},
	}
}

// pnpmFixture scaffolds a minimal pnpm/Node project named name under
// projects/<name>: a package.json with only a "build" script (so
// --skip-validation is the only flag needed to reach the docker
// invocation without a test script) and a committed pnpm-lock.yaml
// (required by the default --frozen-lockfile install).
func pnpmFixture(name string) repoFixture {
	return repoFixture{
		versionYAML: "major: 1\nminor: 0\npatch: 0\n",
		dirs:        []string{filepath.Join("projects", name)},
		files: map[string]string{
			filepath.Join("projects", name, "package.json"):   `{"scripts":{"build":"echo build"}}`,
			filepath.Join("projects", name, "pnpm-lock.yaml"): "lockfileVersion: '9.0'\n",
		},
	}
}

// ---------------------------------------------------------------------------
// 1. Trailing "--" pass-through parsing through real cobra, for all six
//    "gol build <lang>" verbs.
// ---------------------------------------------------------------------------

// dashVerbCase describes one "gol build <lang>" verb for the pass-through
// dash-parsing table test.
type dashVerbCase struct {
	name       string
	fixture    repoFixture
	verbArgs   []string // e.g. {"go", "api"}: verb + positional project name
	extraFlags []string // flags needed to reach the docker invocation, e.g. --skip-validation
	stubs      func(t *testing.T) (stubDirs []string, dockerLog string)
	// requires, when non-nil, is invoked at the start of the case and may
	// t.Skip the whole case when the host cannot run the verb hermetically
	// (e.g. the java verb shells out to real Maven/Spotless). It mirrors the
	// requireTask guard used elsewhere in the integration suite.
	requires func(t *testing.T)
}

// requireHermeticJavaBuild skips the java build sub-cases when the host would
// run the real host Maven/Spotless toolchain against the fixture instead of the
// docker stub. BuildJavaProject (internal/builder/java.go) runs
// `mvn spotless:apply` locally whenever the build is *not* detected as CI and
// M2_HOME is set — see runSpotless. On a developer host or worktree that
// exports M2_HOME outside CI, that real invocation runs against the minimal
// fixture pom.xml and exits 1 before the docker stub is ever reached, which is
// a property of the host environment, not of golem. In that configuration the
// java build is not hermetic, so this guard skips — mirroring requireTask. When
// Spotless would be skipped instead (CI env detected, or M2_HOME unset) the
// build stays hermetic and the java sub-cases run and pass normally.
func requireHermeticJavaBuild(t *testing.T) {
	t.Helper()
	if detectCIForTest() || os.Getenv("M2_HOME") == "" {
		return // Spotless is skipped; the java build is docker-stubbed (hermetic).
	}
	t.Skip("M2_HOME set outside CI: `gol build java` runs the host's real " +
		"`mvn spotless:apply` against the minimal fixture pom (non-hermetic); " +
		"skipping java build sub-cases on this host")
}

// detectCIForTest mirrors cmd/build.detectCI: it reports whether any of the
// CI-signalling environment variables the java builder consults to decide
// whether to skip Spotless are set. Kept in lockstep with that list so this
// guard predicts the subprocess's Spotless decision exactly.
func detectCIForTest() bool {
	for _, v := range []string{"VERSION_TAG", "GOLEM_CI", "CI", "GITHUB_ACTIONS", "GITLAB_CI", "JENKINS_URL"} {
		if os.Getenv(v) != "" {
			return true
		}
	}
	return false
}

// dockerCaptureStubs returns the standard docker+task stub pair used by
// most verbs.
func dockerCaptureStubs(t *testing.T) (stubDirs []string, dockerLog string) {
	t.Helper()
	dockerStub, log := stubToolCapture(t, "docker")
	return []string{dockerStub, taskListAllStubDir(t)}, log
}

// dashVerbCases returns the table of all six build verbs under test.
func dashVerbCases() []dashVerbCase {
	return []dashVerbCase{
		{
			name:     "go",
			fixture:  goExecFixture("api"),
			verbArgs: []string{"go", "api"},
			stubs:    dockerCaptureStubs,
		},
		{
			name:     "java",
			fixture:  javaFixture("svc"),
			verbArgs: []string{"java", "svc"},
			stubs:    dockerCaptureStubs,
			requires: requireHermeticJavaBuild,
		},
		{
			name:     "dotnet",
			fixture:  dotnetFixture("app"),
			verbArgs: []string{"dotnet", "app"},
			stubs:    dockerCaptureStubs,
		},
		{
			name:       "pnpm",
			fixture:    pnpmFixture("ui"),
			verbArgs:   []string{"pnpm", "ui"},
			extraFlags: []string{"--skip-validation"},
			stubs:      dockerCaptureStubs,
		},
		{
			name:     "python",
			fixture:  pythonFixture("api", map[string]string{"requirements.txt": "requests\n"}),
			verbArgs: []string{"python", "api"},
			stubs: func(t *testing.T) (stubDirs []string, dockerLog string) {
				stubDir, log := pythonDockerStub(t)
				return []string{stubDir, taskListAllStubDir(t)}, log
			},
		},
		{
			// --blood-dir "" mounts nothing, so the host's Blood is not touched.
			name:       "blood",
			fixture:    bloodFixtureRepo(map[string]string{"package.blood": bloodLibrary}),
			verbArgs:   []string{"blood", bloodProject},
			extraFlags: []string{"--blood-dir", ""},
			stubs:      dockerCaptureStubs,
		},
	}
}

// TestBuildVerbs_DashPassthrough verifies, for every "gol build <lang>"
// verb, that: (1) a baseline invocation with no "--" is unaffected; (2)
// arguments after "--" reach the docker invocation verbatim; (3) the
// maxPositionalArgs validator still rejects too many real positional
// arguments; and (4) arguments after "--" are never counted toward that
// positional limit, even when there are more of them than the limit.
// This exercises real cobra parsing (ArgsLenAtDash / splitDashArgs), which
// the builder-level unit tests cannot reach since they call the build
// functions directly with a pre-populated options struct.
func TestBuildVerbs_DashPassthrough(t *testing.T) {
	for _, tc := range dashVerbCases() {
		t.Run(tc.name, func(t *testing.T) {
			if tc.requires != nil {
				tc.requires(t)
			}
			t.Run("no dash leaves baseline unaffected", func(t *testing.T) {
				dir := tc.fixture.scaffold(t)
				stubDirs, log := tc.stubs(t)
				args := append([]string{"build"}, tc.verbArgs...)
				args = append(args, tc.extraFlags...)
				_, exitCode := runGolemWithStubs(t, dir, stubDirs, args...)
				assertExitCode(t, exitCode, 0)
				if readFileOrEmpty(t, log) == "" {
					t.Fatalf("expected docker to have been invoked at least once")
				}
			})

			t.Run("args after dash reach docker verbatim", func(t *testing.T) {
				dir := tc.fixture.scaffold(t)
				stubDirs, log := tc.stubs(t)
				args := append([]string{"build"}, tc.verbArgs...)
				args = append(args, tc.extraFlags...)
				args = append(args, "--", "golem-it-passthrough-marker")
				_, exitCode := runGolemWithStubs(t, dir, stubDirs, args...)
				assertExitCode(t, exitCode, 0)
				if !strings.Contains(readFileOrEmpty(t, log), "golem-it-passthrough-marker") {
					t.Errorf("expected pass-through marker in docker args, got:\n%s", readFileOrEmpty(t, log))
				}
			})

			t.Run("too many positionals before dash are rejected", func(t *testing.T) {
				dir := tc.fixture.scaffold(t)
				stubDirs, _ := tc.stubs(t)
				args := append([]string{"build"}, tc.verbArgs...)
				args = append(args, "extra-positional", "--", "x")
				out, exitCode := runGolemWithStubs(t, dir, stubDirs, args...)
				assertExitCode(t, exitCode, 1)
				if !strings.Contains(out, "accepts at most 1 positional arg(s) before") {
					t.Errorf("expected positional-count error, got:\n%s", out)
				}
			})

			t.Run("many args after dash are not counted as positionals", func(t *testing.T) {
				dir := tc.fixture.scaffold(t)
				stubDirs, _ := tc.stubs(t)
				args := append([]string{"build"}, tc.verbArgs...)
				args = append(args, tc.extraFlags...)
				// Five pass-through args: comfortably more than the
				// single positional the verb accepts, proving they are
				// excluded from the positional count.
				args = append(args, "--", "a", "b", "c", "d", "e")
				_, exitCode := runGolemWithStubs(t, dir, stubDirs, args...)
				assertExitCode(t, exitCode, 0)
			})
		})
	}
}

// ---------------------------------------------------------------------------
// 6. Backwards compatibility: a baseline invocation with none of the new
//    flags must be unaffected by their addition.
// ---------------------------------------------------------------------------

// TestBuildGo_BackwardCompatBaseline captures the exact docker argv for a
// plain "gol build go <name>" invocation (no --env/--platforms/--
// /--test-arg) so any future refactor that accidentally perturbs the
// default argument list is caught immediately. Values that vary with the
// host (e.g. the Go cache directories, derived from $HOME) are asserted
// via Contains rather than full equality; everything golem itself
// controls is asserted exactly.
func TestBuildGo_BackwardCompatBaseline(t *testing.T) {
	dir := goExecFixture("api").scaffold(t)
	dockerStub, log := stubDockerCaptureExact(t)
	taskStub := taskListAllStubDir(t)

	_, exitCode := runGolemWithStubs(t, dir, []string{dockerStub, taskStub}, "build", "go", "api")
	assertExitCode(t, exitCode, 0)

	invocations := readDockerInvocations(t, log)
	if len(invocations) != 2 {
		t.Fatalf("expected 2 docker invocations (linux/amd64 test + windows/amd64 build), got %d", len(invocations))
	}

	linuxTokens := invocations[0]
	if got := linuxTokens[len(linuxTokens)-1]; got != buildPackageOperand {
		t.Errorf("expected linux/amd64 invocation to end with the build package operand, got %q", got)
	}
	if indexOfToken(linuxTokens, "test") < 0 {
		t.Errorf("expected linux/amd64 (validating) invocation to run the test command, got:\n%v", linuxTokens)
	}
	for _, absent := range []string{"GOOS=linux", "GOARCH=amd64", "CGO_ENABLED=0"} {
		if indexOfToken(linuxTokens, absent) >= 0 {
			t.Errorf("expected -e %s absent on the native linux/amd64 target, got:\n%v", absent, linuxTokens)
		}
	}
	if indexOfToken(linuxTokens, "--test-arg") >= 0 {
		t.Errorf("expected no --test-arg without --test-arg flags, got:\n%v", linuxTokens)
	}

	windowsTokens := invocations[1]
	if indexOfToken(windowsTokens, "build") < 0 {
		t.Errorf("expected windows/amd64 (non-validating) invocation to run the build command, got:\n%v", windowsTokens)
	}
	if indexOfToken(windowsTokens, "GOOS=windows") < 0 || indexOfToken(windowsTokens, "GOARCH=amd64") < 0 || indexOfToken(windowsTokens, "CGO_ENABLED=0") < 0 {
		t.Errorf("expected windows/amd64 GOOS/GOARCH/CGO_ENABLED overrides, got:\n%v", windowsTokens)
	}
	if got := windowsTokens[len(windowsTokens)-1]; got != buildPackageOperand {
		t.Errorf("expected windows/amd64 invocation to end with the build package operand, got %q", got)
	}
}

// TestBuildVerbs_BackwardCompatBaseline verifies that, for java, dotnet,
// python, and pnpm, a baseline invocation with none of the new pass-through
// flags reaches docker with no trace of the new feature (no stray "-e", no
// dangling "--"), matching single-platform behaviour.
func TestBuildVerbs_BackwardCompatBaseline(t *testing.T) {
	t.Run("java", func(t *testing.T) {
		requireHermeticJavaBuild(t)
		dir := javaFixture("svc").scaffold(t)
		dockerStub, log := stubToolCapture(t, "docker")
		taskStub := taskListAllStubDir(t)
		_, exitCode := runGolemWithStubs(t, dir, []string{dockerStub, taskStub}, "build", "java", "svc")
		assertExitCode(t, exitCode, 0)
		got := readFileOrEmpty(t, log)
		if strings.Contains(got, "-e ") {
			t.Errorf("expected no -e flags without --env, got:\n%s", got)
		}
	})

	t.Run("dotnet", func(t *testing.T) {
		dir := dotnetFixture("app").scaffold(t)
		dockerStub, log := stubToolCapture(t, "docker")
		taskStub := taskListAllStubDir(t)
		_, exitCode := runGolemWithStubs(t, dir, []string{dockerStub, taskStub}, "build", "dotnet", "app")
		assertExitCode(t, exitCode, 0)
		got := readFileOrEmpty(t, log)
		if strings.Contains(got, "-e ") {
			t.Errorf("expected no -e flags without --env, got:\n%s", got)
		}
		if !strings.Contains(got, "--commands build,test,publish") {
			t.Errorf("expected unchanged --commands value, got:\n%s", got)
		}
	})

	t.Run("python", func(t *testing.T) {
		dir := pythonFixture("api", map[string]string{"requirements.txt": "requests\n"}).scaffold(t)
		stubDir, log := pythonDockerStub(t)
		taskStub := taskListAllStubDir(t)
		_, exitCode := runGolemWithStubs(t, dir, []string{stubDir, taskStub}, "build", "python", "api")
		assertExitCode(t, exitCode, 0)
		got := readDockerLog(t, log)
		if !strings.Contains(got, "--commands test,lint") {
			t.Errorf("expected unchanged --commands value, got:\n%s", got)
		}
	})

	t.Run("pnpm", func(t *testing.T) {
		dir := pnpmFixture("ui").scaffold(t)
		dockerStub, log := stubToolCapture(t, "docker")
		_, exitCode := runGolemWithStubs(t, dir, []string{dockerStub}, "build", "pnpm", "ui", "--skip-validation")
		assertExitCode(t, exitCode, 0)
		got := readFileOrEmpty(t, log)
		if !strings.Contains(got, "pnpm run build") {
			t.Errorf("expected unchanged build script invocation, got:\n%s", got)
		}
		if strings.Contains(got, "pnpm run build -- ") {
			t.Errorf("expected no pass-through suffix on the build step without a trailing --, got:\n%s", got)
		}
	})
}
