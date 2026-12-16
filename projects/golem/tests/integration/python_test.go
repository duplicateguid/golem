//go:build integration && linux

package integration

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// pythonDockerStub creates a `docker` stub that records its arguments to a log
// file and simulates the hardened python build image: it parses the bind-mount
// source and the --commands/--name flags, then writes the artifacts that the
// corresponding commands would produce into <src>/artifacts. It returns the
// stub directory (for PATH) and the log file path (for assertions).
func pythonDockerStub(t *testing.T) (stubDir, logFile string) {
	t.Helper()
	logDir := t.TempDir()
	logFile = filepath.Join(logDir, "docker.log")
	script := fmt.Sprintf(`log=%q
echo "$@" >> "$log"
src=""
commands=""
name=""
while [ $# -gt 0 ]; do
  case "$1" in
    --mount) src=$(echo "$2" | sed -n 's/.*src=\([^,]*\).*/\1/p'); shift 2;;
    --commands) commands="$2"; shift 2;;
    --name) name="$2"; shift 2;;
    *) shift 1;;
  esac
done
[ -n "$src" ] || exit 0
mkdir -p "$src/artifacts"
case "$commands" in *test*) mkdir -p "$src/artifacts/test-results"; echo "<xml/>" > "$src/artifacts/test-results/junit.xml"; echo "<coverage/>" > "$src/artifacts/test-results/coverage.xml";; esac
case "$commands" in *wheel*) echo whl > "$src/artifacts/${name}-1.0.0-py3-none-any.whl";; esac
case "$commands" in *onefile*) echo bin > "$src/artifacts/${name}";; esac
exit 0`, logFile)
	stubDir = stubToolScript(t, "docker", script)
	return stubDir, logFile
}

// pythonFixture builds a minimal golem repo containing a single Python project
// under projects/<name> with the given marker files.
func pythonFixture(name string, markers map[string]string) repoFixture {
	files := make(map[string]string, len(markers))
	for marker, content := range markers {
		files[filepath.Join("projects", name, marker)] = content
	}
	return repoFixture{
		versionYAML: "major: 1\nminor: 0\npatch: 0\n",
		dirs:        []string{filepath.Join("projects", name)},
		files:       files,
	}
}

func readDockerLog(t *testing.T, logFile string) string {
	t.Helper()
	data, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatalf("read docker log: %v", err)
	}
	return string(data)
}

// TestBuildPython_Detection verifies build-system auto-detection and the
// command list emitted to the build image for each toolchain.
func TestBuildPython_Detection(t *testing.T) {
	tests := []struct {
		name           string
		markers        map[string]string
		wantBuildSys   string
		wantCommands   string
		wantDetectText string
	}{
		{
			name:           "uv",
			markers:        map[string]string{"pyproject.toml": "[project]\nname='api'\n", "uv.lock": ""},
			wantBuildSys:   "--build-system uv",
			wantCommands:   "--commands test,lint",
			wantDetectText: "Detected Python build system: uv",
		},
		{
			name:           "poetry",
			markers:        map[string]string{"pyproject.toml": "[tool.poetry]\nname='api'\n"},
			wantBuildSys:   "--build-system poetry",
			wantCommands:   "--commands test,lint",
			wantDetectText: "Detected Python build system: poetry",
		},
		{
			name:           "requirements",
			markers:        map[string]string{"requirements.txt": "requests\n"},
			wantBuildSys:   "--build-system requirements",
			wantCommands:   "--commands test,lint",
			wantDetectText: "Detected Python build system: requirements",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := pythonFixture("api", tt.markers).scaffold(t)
			stubDir, logFile := pythonDockerStub(t)

			out, exitCode := runGolemWithStubs(t, dir, []string{stubDir}, "build", "python", "api")
			assertExitCode(t, exitCode, 0)
			assertNoPanic(t, out)
			assertOutputContains(t, out, []string{tt.wantDetectText})

			log := readDockerLog(t, logFile)
			for _, want := range []string{tt.wantCommands, tt.wantBuildSys, "--name api"} {
				if !strings.Contains(log, want) {
					t.Errorf("docker args missing %q\nlog: %s", want, log)
				}
			}
			// Validation-only build → only test-results land in the artifact dir.
			// Both JUnit and coverage XML are produced (image contract).
			assertFilesExist(t, dir, []string{
				filepath.Join("artifacts", "projects", "api", "test-results", "junit.xml"),
				filepath.Join("artifacts", "projects", "api", "test-results", "coverage.xml"),
			})
		})
	}
}

// TestBuildPython_Outputs verifies --output produces a distributable and copies
// it to the artifact directory.
func TestBuildPython_Outputs(t *testing.T) {
	tests := []struct {
		name         string
		args         []string
		wantCommands string
		wantArtifact string
	}{
		{
			name:         "wheel",
			args:         []string{"build", "python", "api", "--output", "wheel"},
			wantCommands: "--commands test,lint,wheel",
			wantArtifact: filepath.Join("artifacts", "projects", "api", "api-1.0.0-py3-none-any.whl"),
		},
		{
			name:         "onefile skip-lint",
			args:         []string{"build", "python", "api", "--output", "onefile", "--skip-lint"},
			wantCommands: "--commands test,onefile",
			wantArtifact: filepath.Join("artifacts", "projects", "api", "api"),
		},
		{
			name:         "wheel skip-validation",
			args:         []string{"build", "python", "api", "--output", "wheel", "--skip-validation"},
			wantCommands: "--commands wheel",
			wantArtifact: filepath.Join("artifacts", "projects", "api", "api-1.0.0-py3-none-any.whl"),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			markers := map[string]string{"pyproject.toml": "[project]\nname='api'\n", "uv.lock": ""}
			dir := pythonFixture("api", markers).scaffold(t)
			stubDir, logFile := pythonDockerStub(t)

			out, exitCode := runGolemWithStubs(t, dir, []string{stubDir}, tt.args...)
			assertExitCode(t, exitCode, 0)
			assertNoPanic(t, out)

			if log := readDockerLog(t, logFile); !strings.Contains(log, tt.wantCommands) {
				t.Errorf("docker args missing %q\nlog: %s", tt.wantCommands, log)
			}
			assertFilesExist(t, dir, []string{tt.wantArtifact})
		})
	}
}

// TestBuildPython_ExplicitBuildSystem verifies --build-system overrides
// detection.
func TestBuildPython_ExplicitBuildSystem(t *testing.T) {
	t.Parallel()
	// requirements.txt would auto-detect as requirements; override to uv.
	dir := pythonFixture("api", map[string]string{"requirements.txt": "requests\n"}).scaffold(t)
	stubDir, logFile := pythonDockerStub(t)

	out, exitCode := runGolemWithStubs(t, dir, []string{stubDir},
		"build", "python", "api", "--build-system", "uv")
	assertExitCode(t, exitCode, 0)
	assertNoPanic(t, out)

	if log := readDockerLog(t, logFile); !strings.Contains(log, "--build-system uv") {
		t.Errorf("expected explicit --build-system uv\nlog: %s", log)
	}
}

// TestBuildPython_PullPolicy verifies the pull policy reaches docker.
func TestBuildPython_PullPolicy(t *testing.T) {
	t.Parallel()
	markers := map[string]string{"pyproject.toml": "[project]\nname='api'\n", "uv.lock": ""}
	dir := pythonFixture("api", markers).scaffold(t)
	stubDir, logFile := pythonDockerStub(t)

	_, exitCode := runGolemWithStubs(t, dir, []string{stubDir},
		"build", "python", "api", "--pull", "never")
	assertExitCode(t, exitCode, 0)

	if log := readDockerLog(t, logFile); !strings.Contains(log, "--pull never") {
		t.Errorf("expected --pull never\nlog: %s", log)
	}
}

// TestBuildPython_ExplicitLinter verifies --linter is forwarded to the image
// only when the lint step runs.
func TestBuildPython_ExplicitLinter(t *testing.T) {
	t.Parallel()
	markers := map[string]string{"pyproject.toml": "[project]\nname='api'\n", "uv.lock": ""}

	t.Run("pylint forwarded", func(t *testing.T) {
		t.Parallel()
		dir := pythonFixture("api", markers).scaffold(t)
		stubDir, logFile := pythonDockerStub(t)
		_, exitCode := runGolemWithStubs(t, dir, []string{stubDir},
			"build", "python", "api", "--linter", "pylint")
		assertExitCode(t, exitCode, 0)
		if log := readDockerLog(t, logFile); !strings.Contains(log, "--linter pylint") {
			t.Errorf("expected --linter pylint\nlog: %s", log)
		}
	})

	t.Run("default omits flag", func(t *testing.T) {
		t.Parallel()
		dir := pythonFixture("api", markers).scaffold(t)
		stubDir, logFile := pythonDockerStub(t)
		_, exitCode := runGolemWithStubs(t, dir, []string{stubDir},
			"build", "python", "api")
		assertExitCode(t, exitCode, 0)
		if log := readDockerLog(t, logFile); strings.Contains(log, "--linter") {
			t.Errorf("expected no --linter on the default path\nlog: %s", log)
		}
	})

	t.Run("not forwarded with skip-lint", func(t *testing.T) {
		t.Parallel()
		dir := pythonFixture("api", markers).scaffold(t)
		stubDir, logFile := pythonDockerStub(t)
		_, exitCode := runGolemWithStubs(t, dir, []string{stubDir},
			"build", "python", "api", "--linter", "pylint", "--skip-lint")
		assertExitCode(t, exitCode, 0)
		if log := readDockerLog(t, logFile); strings.Contains(log, "--linter") {
			t.Errorf("expected no --linter when lint is skipped\nlog: %s", log)
		}
	})
}

// TestBuildPython_PytestMarker verifies --pytest-marker is forwarded to the
// image only when the test step runs.
func TestBuildPython_PytestMarker(t *testing.T) {
	t.Parallel()
	markers := map[string]string{"pyproject.toml": "[project]\nname='api'\n", "uv.lock": ""}

	t.Run("forwarded", func(t *testing.T) {
		t.Parallel()
		dir := pythonFixture("api", markers).scaffold(t)
		stubDir, logFile := pythonDockerStub(t)
		_, exitCode := runGolemWithStubs(t, dir, []string{stubDir},
			"build", "python", "api", "--pytest-marker", "smoke")
		assertExitCode(t, exitCode, 0)
		if log := readDockerLog(t, logFile); !strings.Contains(log, "--pytest-marker smoke") {
			t.Errorf("expected --pytest-marker smoke\nlog: %s", log)
		}
	})

	t.Run("still forwarded with skip-lint", func(t *testing.T) {
		t.Parallel()
		dir := pythonFixture("api", markers).scaffold(t)
		stubDir, logFile := pythonDockerStub(t)
		_, exitCode := runGolemWithStubs(t, dir, []string{stubDir},
			"build", "python", "api", "--pytest-marker", "smoke", "--skip-lint")
		assertExitCode(t, exitCode, 0)
		if log := readDockerLog(t, logFile); !strings.Contains(log, "--pytest-marker smoke") {
			t.Errorf("expected --pytest-marker smoke even when lint skipped\nlog: %s", log)
		}
	})

	t.Run("not forwarded with skip-validation", func(t *testing.T) {
		t.Parallel()
		dir := pythonFixture("api", markers).scaffold(t)
		stubDir, logFile := pythonDockerStub(t)
		_, exitCode := runGolemWithStubs(t, dir, []string{stubDir},
			"build", "python", "api", "--pytest-marker", "smoke", "--skip-validation", "--output", "wheel")
		assertExitCode(t, exitCode, 0)
		if log := readDockerLog(t, logFile); strings.Contains(log, "--pytest-marker") {
			t.Errorf("expected no --pytest-marker when validation skipped\nlog: %s", log)
		}
	})

	t.Run("default omits flag", func(t *testing.T) {
		t.Parallel()
		dir := pythonFixture("api", markers).scaffold(t)
		stubDir, logFile := pythonDockerStub(t)
		_, exitCode := runGolemWithStubs(t, dir, []string{stubDir},
			"build", "python", "api")
		assertExitCode(t, exitCode, 0)
		if log := readDockerLog(t, logFile); strings.Contains(log, "--pytest-marker") {
			t.Errorf("expected no --pytest-marker on the default path\nlog: %s", log)
		}
	})
}

// TestBuildPython_Errors verifies error paths that fail before invoking docker.
func TestBuildPython_Errors(t *testing.T) {
	tests := []struct {
		name         string
		markers      map[string]string
		args         []string
		wantContains string
	}{
		{
			name:         "invalid output",
			markers:      map[string]string{"pyproject.toml": "[project]\n"},
			args:         []string{"build", "python", "api", "--output", "tarball"},
			wantContains: "invalid --output",
		},
		{
			name:         "invalid build system",
			markers:      map[string]string{"pyproject.toml": "[project]\n"},
			args:         []string{"build", "python", "api", "--build-system", "conda"},
			wantContains: "invalid --build-system",
		},
		{
			name:         "invalid linter",
			markers:      map[string]string{"pyproject.toml": "[project]\n"},
			args:         []string{"build", "python", "api", "--linter", "flake8"},
			wantContains: "invalid --linter",
		},
		{
			name:         "missing project markers",
			markers:      map[string]string{"README.md": "no markers here\n"},
			args:         []string{"build", "python", "api"},
			wantContains: "pyproject.toml or requirements.txt",
		},
		{
			name:         "invalid pull policy",
			markers:      map[string]string{"pyproject.toml": "[project]\n"},
			args:         []string{"build", "python", "api", "--pull", "sometimes"},
			wantContains: "invalid pull policy",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := pythonFixture("api", tt.markers).scaffold(t)
			// Provide a docker stub so a regression that reaches docker would
			// still be caught by the exit code rather than a missing binary.
			stubDir, _ := pythonDockerStub(t)
			out, exitCode := runGolemWithStubs(t, dir, []string{stubDir}, tt.args...)
			assertExitCode(t, exitCode, 1)
			assertOutputContains(t, out, []string{tt.wantContains})
		})
	}
}

// TestBuildPython_Help verifies the python subcommand responds to --help.
func TestBuildPython_Help(t *testing.T) {
	t.Parallel()
	dir := repoFixture{versionYAML: "major: 1\nminor: 0\npatch: 0\n"}.scaffold(t)
	out, exitCode := runGolemWithExit(t, dir, "build", "python", "--help")
	assertExitCode(t, exitCode, 0)
	assertOutputContains(t, out, []string{"Build a Python project", "--build-system", "--output", "--linter", "--skip-lint"})
}
