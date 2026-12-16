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
// projects/<name>, including a .sln and a project-build-config.yaml with a
// single "publish" entry (the minimum BuildDotnetProject requires).
func dotnetFixture(name string) repoFixture {
	return repoFixture{
		versionYAML: "major: 1\nminor: 0\npatch: 0\n",
		dirs:        []string{filepath.Join("projects", name)},
		files: map[string]string{
			filepath.Join("projects", name, name+".sln"):                 "Microsoft Visual Studio Solution File\n",
			filepath.Join("projects", name, "project-build-config.yaml"): fmt.Sprintf("publish:\n  - project: %s/%s.csproj\n", name, name),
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
// 1. Trailing "--" pass-through parsing through real cobra, for all five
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

// dashVerbCases returns the table of all five build verbs under test.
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
// 2. Go operand ordering: a regression guard.
// ---------------------------------------------------------------------------

// TestBuildGoOperandOrdering locks in the operand ordering: on the "go
// build"/"go test" container command line, pass-through args (from "--")
// must be placed after every golem-generated flag but BEFORE the build
// package operand, and the package operand must be the final argument.
// Previously these pass-through args were appended AFTER the package,
// which fails with "malformed import path" because "go build" stops
// parsing flags at the first operand. This is the single most valuable
// test in this block: no unit test can observe this, since unit tests
// call the builder functions directly and never see the assembled argv
// go through cobra and then get replayed onto a real "go build" line.
func TestBuildGoOperandOrdering(t *testing.T) {
	tests := []struct {
		name       string
		extraFlags []string // in addition to --platforms linux/amd64
		wantCiCmd  string   // "build" or "test": the container entrypoint command
	}{
		{
			name:       "build command (non-validating, --skip-validation)",
			extraFlags: []string{"--skip-validation"},
			wantCiCmd:  "build",
		},
		{
			name:       "test command (validating platform, default)",
			extraFlags: nil,
			wantCiCmd:  "test",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := goExecFixture("api").scaffold(t)
			dockerStub, log := stubDockerCaptureExact(t)
			taskStub := taskListAllStubDir(t)

			args := []string{"build", "go", "api", "--platforms", "linux/amd64"}
			args = append(args, tt.extraFlags...)
			args = append(args, "--", "-trimpath", "-tags=prod")
			_, exitCode := runGolemWithStubs(t, dir, []string{dockerStub, taskStub}, args...)
			assertExitCode(t, exitCode, 0)

			invocations := readDockerInvocations(t, log)
			if len(invocations) != 1 {
				t.Fatalf("expected exactly 1 docker invocation, got %d:\n%v", len(invocations), invocations)
			}
			tokens := invocations[0]

			ciIdx := indexOfToken(tokens, tt.wantCiCmd)
			if ciIdx < 0 {
				t.Fatalf("expected %q command in docker args, got:\n%v", tt.wantCiCmd, tokens)
			}

			assertPackageOperandOrdering(t, tokens, []string{"-trimpath", "-tags=prod"})
		})
	}
}

// assertPackageOperandOrdering asserts that tokens end with extraArgs
// (in order) immediately followed by the build package operand, and that
// the package operand is the final token — the invariant that was once broken.
func assertPackageOperandOrdering(t *testing.T, tokens []string, extraArgs []string) {
	t.Helper()
	if len(tokens) == 0 {
		t.Fatal("empty docker argv")
	}
	last := tokens[len(tokens)-1]
	if last != buildPackageOperand {
		t.Errorf("expected build package operand %q as the final argument, got %q\nfull argv: %v", buildPackageOperand, last, tokens)
	}
	wantTail := append(append([]string{}, extraArgs...), buildPackageOperand)
	if len(tokens) < len(wantTail) {
		t.Fatalf("argv too short to contain expected tail %v: %v", wantTail, tokens)
	}
	gotTail := tokens[len(tokens)-len(wantTail):]
	if !slices.Equal(gotTail, wantTail) {
		t.Errorf("expected pass-through args %v immediately before the build package operand;\ngot tail: %v\nfull argv: %v", extraArgs, gotTail, tokens)
	}
}

// ---------------------------------------------------------------------------
// 3. --env end to end (go).
// ---------------------------------------------------------------------------

// TestBuildGoEnvFlag_Repeatable verifies that repeated --env KEY=VALUE flags
// are rendered as ordered, individual Docker -e pairs, that a value
// containing a comma survives intact (proving StringArrayVar is used, not
// StringSliceVar, which would split on commas), and that caller -e flags
// are appended after golem's own -e flags so the caller wins.
func TestBuildGoEnvFlag_Repeatable(t *testing.T) {
	dir := goExecFixture("api").scaffold(t)
	dockerStub, log := stubDockerCaptureExact(t)
	taskStub := taskListAllStubDir(t)

	_, exitCode := runGolemWithStubs(t, dir, []string{dockerStub, taskStub},
		"build", "go", "api", "--skip-validation", "--platforms", "linux/amd64",
		"--env", "GOFLAGS=-mod=mod,-x",
		"--env", "CGO_ENABLED=1",
	)
	assertExitCode(t, exitCode, 0)

	invocations := readDockerInvocations(t, log)
	if len(invocations) != 1 {
		t.Fatalf("expected exactly 1 docker invocation, got %d", len(invocations))
	}
	tokens := invocations[0]

	// Both caller -e pairs must appear, in the order given, with the comma
	// in the first value preserved intact as one token.
	first := indexOfToken(tokens, "GOFLAGS=-mod=mod,-x")
	second := indexOfToken(tokens, "CGO_ENABLED=1")
	if first < 0 || second < 0 {
		t.Fatalf("expected both --env values verbatim in docker args, got:\n%v", tokens)
	}
	if first >= second {
		t.Errorf("expected --env values in caller order (GOFLAGS before CGO_ENABLED), got indices %d, %d in:\n%v", first, second, tokens)
	}
	// Golem's own built-in -e GOTOOLCHAIN=auto must precede every
	// caller-supplied -e so the caller's values win (Docker's last -e for
	// a given key wins).
	golem := indexOfToken(tokens, "GOTOOLCHAIN=auto")
	if golem < 0 || golem >= first {
		t.Errorf("expected golem's own -e GOTOOLCHAIN=auto before caller --env values, got golem index %d, first caller index %d", golem, first)
	}
	// Each value must be preceded by its own "-e" flag (repeatable
	// StringArrayVar, not one flattened value).
	for _, idx := range []int{first, second} {
		if tokens[idx-1] != "-e" {
			t.Errorf("expected %q to be preceded by its own -e flag, got %q", tokens[idx], tokens[idx-1])
		}
	}
}

// TestBuildGoEnvFlag_BareKeyLocal verifies the --local path's bare "--env
// KEY" (no "=") behaviour: it inherits KEY from the host environment when
// set, and is omitted entirely from the subprocess environment (not passed
// through as an empty value) when unset. This is the --local path's
// resolveLocalEnv contract; the container path renders every ExtraEnv
// entry unconditionally as "-e KEY" and lets Docker itself resolve
// inheritance from its own environment, so the "omitted when unset"
// behaviour is only independently observable end-to-end on --local, where
// golem's own code makes that decision before invoking the go toolchain.
func TestBuildGoEnvFlag_BareKeyLocal(t *testing.T) {
	const bareKey = "GOLEM_IT_BARE_ENV_VAR"

	tests := []struct {
		name      string
		hostValue string
		hostSet   bool
	}{
		{name: "inherits when set on host", hostValue: "present-value", hostSet: true},
		{name: "omitted entirely when unset on host", hostSet: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := goExecFixture("api").scaffold(t)
			goStub, log := stubGoEnvProbe(t, bareKey)

			// os.Unsetenv (not t.Setenv, which cannot express "absent")
			// with a manual restore, since the "unset" case must prove
			// the key is genuinely undefined in this process's
			// environment before it is inherited by the stub.
			prevValue, prevWasSet := os.LookupEnv(bareKey)
			t.Cleanup(func() {
				if prevWasSet {
					_ = os.Setenv(bareKey, prevValue)
				} else {
					_ = os.Unsetenv(bareKey)
				}
			})
			if tt.hostSet {
				if err := os.Setenv(bareKey, tt.hostValue); err != nil {
					t.Fatalf("setenv: %v", err)
				}
			} else if err := os.Unsetenv(bareKey); err != nil {
				t.Fatalf("unsetenv: %v", err)
			}

			_, exitCode := runGolemWithStubs(t, dir, []string{goStub},
				"build", "go", "api", "--local", "--skip-validation",
				"--platforms", "linux/amd64", "--env", bareKey,
			)
			assertExitCode(t, exitCode, 0)

			got := strings.TrimSpace(readFileOrEmpty(t, log))
			if tt.hostSet {
				if got != "SET:"+tt.hostValue {
					t.Errorf("expected inherited value %q, got %q", tt.hostValue, got)
				}
			} else if got != "UNSET" {
				t.Errorf("expected the bare --env key to be entirely absent from the subprocess environment, got %q", got)
			}
		})
	}
}

// stubGoEnvProbe creates a `go` stub that, on every invocation, records
// whether bareKey is set in its own environment (and its value if so) to
// a log file, then exits 0 without doing any real compilation. Used to
// observe --local pass-through env resolution (resolveLocalEnv) without
// depending on a real Go toolchain executing the build.
func stubGoEnvProbe(t *testing.T, bareKey string) (stubDir, logFile string) {
	t.Helper()
	logDir := t.TempDir()
	logFile = filepath.Join(logDir, "go-env.log")
	script := fmt.Sprintf(`if [ "${%s+x}" = "x" ]; then
  echo "SET:${%s}" >> %q
else
  echo "UNSET" >> %q
fi
exit 0`, bareKey, bareKey, logFile, logFile)
	stubDir = stubToolScript(t, "go", script)
	return stubDir, logFile
}

// ---------------------------------------------------------------------------
// 4. Go --platforms.
// ---------------------------------------------------------------------------

// TestBuildGoPlatforms_MultipleTargets verifies that multiple --platforms
// entries produce one docker invocation per platform, that linux/amd64
// (the image's native target) emits NONE of the GOOS/GOARCH/CGO_ENABLED
// overrides (byte-identical to the single-platform argument list, by design), and
// that every other platform emits all three, plus correct binary naming
// for each case.
func TestBuildGoPlatforms_MultipleTargets(t *testing.T) {
	dir := goExecFixture("api").scaffold(t)
	dockerStub, log := stubDockerCaptureExact(t)
	taskStub := taskListAllStubDir(t)

	_, exitCode := runGolemWithStubs(t, dir, []string{dockerStub, taskStub},
		"build", "go", "api", "--skip-validation",
		"--platforms", "linux/amd64,windows/amd64,linux/arm64",
	)
	assertExitCode(t, exitCode, 0)

	invocations := readDockerInvocations(t, log)
	if len(invocations) != 3 {
		t.Fatalf("expected 3 docker invocations (one per platform), got %d", len(invocations))
	}

	tests := []struct {
		name       string
		wantEnvs   []string // "-e GOOS=..." etc, expected present
		absentEnvs []string // expected absent
		wantOutput string   // "-o artifacts/<binary>"
	}{
		{
			name:       "linux/amd64 (native, no overrides)",
			absentEnvs: []string{"GOOS=linux", "GOARCH=amd64", "CGO_ENABLED=0"},
			wantOutput: "artifacts/api",
		},
		{
			name:       "windows/amd64",
			wantEnvs:   []string{"GOOS=windows", "GOARCH=amd64", "CGO_ENABLED=0"},
			wantOutput: "artifacts/api.exe",
		},
		{
			name:       "linux/arm64 (disambiguated name)",
			wantEnvs:   []string{"GOOS=linux", "GOARCH=arm64", "CGO_ENABLED=0"},
			wantOutput: "artifacts/api-linux-arm64",
		},
	}

	for i, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tokens := invocations[i]
			for _, want := range tt.wantEnvs {
				if indexOfToken(tokens, want) < 0 {
					t.Errorf("expected -e %s present, got:\n%v", want, tokens)
				}
			}
			for _, absent := range tt.absentEnvs {
				if indexOfToken(tokens, absent) >= 0 {
					t.Errorf("expected -e %s absent (native default target), got:\n%v", absent, tokens)
				}
			}
			outIdx := -1
			for j, tok := range tokens {
				if tok == "-o" && j+1 < len(tokens) {
					outIdx = j + 1
					break
				}
			}
			if outIdx < 0 || tokens[outIdx] != tt.wantOutput {
				got := ""
				if outIdx >= 0 {
					got = tokens[outIdx]
				}
				t.Errorf("expected -o %s, got %q\nfull argv: %v", tt.wantOutput, got, tokens)
			}
		})
	}
}

// TestBuildGoPlatforms_WindowsArm64Naming verifies the general (non
// legacy) binary naming rule: an unlisted platform combination gets
// "<name>-<goos>-<goarch>" plus ".exe" on Windows.
func TestBuildGoPlatforms_WindowsArm64Naming(t *testing.T) {
	dir := goExecFixture("api").scaffold(t)
	dockerStub, log := stubDockerCaptureExact(t)
	taskStub := taskListAllStubDir(t)

	_, exitCode := runGolemWithStubs(t, dir, []string{dockerStub, taskStub},
		"build", "go", "api", "--skip-validation", "--platforms", "windows/arm64",
	)
	assertExitCode(t, exitCode, 0)

	invocations := readDockerInvocations(t, log)
	if len(invocations) != 1 {
		t.Fatalf("expected 1 docker invocation, got %d", len(invocations))
	}
	if !strings.Contains(strings.Join(invocations[0], " "), "-o artifacts/api-windows-arm64.exe") {
		t.Errorf("expected windows/arm64 binary name artifacts/api-windows-arm64.exe, got:\n%v", invocations[0])
	}
}

// TestBuildGoPlatforms_InvalidSpec verifies that a malformed --platforms
// entry exits non-zero with the documented, actionable error message
// rather than silently building nothing or falling back to defaults, and
// that rejection happens at the CLI boundary before any container runs.
func TestBuildGoPlatforms_InvalidSpec(t *testing.T) {
	tests := []struct {
		name       string
		platforms  string
		wantOutput string
	}{
		{
			name:       "missing slash separator",
			platforms:  "notaplatform",
			wantOutput: `invalid platform "notaplatform": expected "<goos>/<goarch>"`,
		},
		{
			name:       "explicitly empty value",
			platforms:  "",
			wantOutput: `requires at least one "<goos>/<goarch>" entry`,
		},
		{
			// Both components are interpolated into the artifact filename,
			// so path syntax is rejected up front instead of producing a
			// bizarre output name and a confusing downstream failure.
			name:       "path syntax in goos",
			platforms:  `..\..\tmp/amd64`,
			wantOutput: `invalid platform "..\\..\\tmp/amd64": expected "<goos>/<goarch>"`,
		},
		{
			name:       "uppercase component",
			platforms:  "linux/AMD64",
			wantOutput: `invalid platform "linux/AMD64": expected "<goos>/<goarch>"`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := goExecFixture("api").scaffold(t)
			dockerStub, dockerLog := stubToolCapture(t, "docker")
			taskStub := taskListAllStubDir(t)

			out, exitCode := runGolemWithStubs(t, dir, []string{dockerStub, taskStub},
				"build", "go", "api", "--platforms", tt.platforms,
			)
			assertExitCode(t, exitCode, 1)
			if !strings.Contains(out, tt.wantOutput) {
				t.Errorf("expected error containing %q, got:\n%s", tt.wantOutput, out)
			}
			if got := readFileOrEmpty(t, dockerLog); got != "" {
				t.Errorf("expected the spec to be rejected before any container ran, got:\n%s", got)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// 5. Go --test-arg.
// ---------------------------------------------------------------------------

// TestBuildGoTestArg verifies that --test-arg entries are emitted as
// repeated "--test-arg <value>" pairs on the container "test" command path
// only (never on "build"), and that on "test" they are placed after the
// golem-generated flags but before caller pass-through args (and
// therefore before the build package operand).
func TestBuildGoTestArg(t *testing.T) {
	t.Run("emitted on validating (test) target", func(t *testing.T) {
		dir := goExecFixture("api").scaffold(t)
		dockerStub, log := stubDockerCaptureExact(t)
		taskStub := taskListAllStubDir(t)

		_, exitCode := runGolemWithStubs(t, dir, []string{dockerStub, taskStub},
			"build", "go", "api", "--platforms", "linux/amd64",
			"--test-arg", "-race", "--test-arg", "-run=TestSlow",
			"--", "-trimpath",
		)
		assertExitCode(t, exitCode, 0)

		invocations := readDockerInvocations(t, log)
		if len(invocations) != 1 {
			t.Fatalf("expected 1 docker invocation, got %d", len(invocations))
		}
		tokens := invocations[0]

		testIdx := indexOfToken(tokens, "test")
		raceIdx := indexOfToken(tokens, "-race")
		runIdx := indexOfToken(tokens, "-run=TestSlow")
		extraIdx := indexOfToken(tokens, "-trimpath")
		pkgIdx := len(tokens) - 1

		if testIdx < 0 || raceIdx < 0 || runIdx < 0 || extraIdx < 0 {
			t.Fatalf("expected test/--test-arg/pass-through all present, got:\n%v", tokens)
		}
		if tokens[pkgIdx] != buildPackageOperand {
			t.Fatalf("expected build package operand last, got:\n%v", tokens)
		}
		// Ordering: test command < --test-arg pairs < pass-through args < package.
		if !(testIdx < raceIdx && raceIdx < runIdx && runIdx < extraIdx && extraIdx < pkgIdx) {
			t.Errorf("expected order test < --test-arg values < pass-through < package, got indices test=%d race=%d run=%d extra=%d pkg=%d\nfull argv: %v",
				testIdx, raceIdx, runIdx, extraIdx, pkgIdx, tokens)
		}
		if tokens[raceIdx-1] != "--test-arg" || tokens[runIdx-1] != "--test-arg" {
			t.Errorf("expected each --test-arg value preceded by its own --test-arg flag, got:\n%v", tokens)
		}
	})

	t.Run("not emitted on non-validating (build) target", func(t *testing.T) {
		dir := goExecFixture("api").scaffold(t)
		dockerStub, log := stubDockerCaptureExact(t)
		taskStub := taskListAllStubDir(t)

		_, exitCode := runGolemWithStubs(t, dir, []string{dockerStub, taskStub},
			"build", "go", "api", "--skip-validation", "--platforms", "linux/amd64",
			"--test-arg", "-race",
		)
		assertExitCode(t, exitCode, 0)

		invocations := readDockerInvocations(t, log)
		if len(invocations) != 1 {
			t.Fatalf("expected 1 docker invocation, got %d", len(invocations))
		}
		tokens := invocations[0]
		if indexOfToken(tokens, "--test-arg") >= 0 {
			t.Errorf("expected --test-arg to be entirely absent on the non-validating build target, got:\n%v", tokens)
		}
		if indexOfToken(tokens, "build") < 0 {
			t.Fatalf("expected the build command, got:\n%v", tokens)
		}
	})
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
// invocation runs the image's build-and-test entrypoint: linux/amd64 wins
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

// ciCommandTestToken is the build image's build-and-test entrypoint command.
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
