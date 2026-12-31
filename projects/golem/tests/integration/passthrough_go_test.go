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

// The pass-through surfaces of "gol build go": operand ordering, --env,
// --platforms and --test-arg. The shared helpers are in passthrough_test.go.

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
