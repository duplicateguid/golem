//go:build integration && linux

package integration

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Plugin check logic lives in POSIX scripts under each plugin's lib/ rather
// than in its Taskfile command blocks, and these tests run those scripts with
// `sh`. That is not a stylistic choice: the container this suite runs in (the
// golem/build-go image pinned in .github/go-build-image) ships neither
// `task`, `yq` nor `python3` — of the tools these plugins use, only `git` is
// present. Logic left in a Taskfile body therefore cannot be executed by any
// test here, which is how `repo-health` came to count failures and exit 0, and
// how `setup-dev doctor` came to accept any version of any tool. This was
// addendum 11.
//
// Golem itself is never invoked by these tests, so the aqua bin directory is
// never prepended to PATH and GOLEM_SKIP_PREFLIGHT is irrelevant here: a stub
// placed first on PATH genuinely wins. Every test that stubs a tool proves it
// anyway, by asserting the stub's own invocation log is non-empty.

// repoRootForPlugins returns the repository root that holds projects/.
//
// It FAILS rather than skips when the root cannot be found, for the same
// reason guard_scripts_test.go does: these tests cover checks whose failure
// mode is passing while nothing is verified, and a test that quietly skips
// itself is indistinguishable from one of those.
func repoRootForPlugins(t *testing.T) string {
	t.Helper()

	candidates := []string{os.Getenv("GOLEM_REPO_ROOT")}
	// Host runs from projects/golem/tests/integration; four levels up.
	if fallback, err := filepath.Abs(filepath.Join("..", "..", "..", "..")); err == nil {
		candidates = append(candidates, fallback)
	}

	for _, candidate := range candidates {
		if candidate == "" {
			continue
		}
		marker := filepath.Join(candidate, "projects", "golem-repo-health", "plugin.yaml")
		if info, err := os.Stat(marker); err == nil && !info.IsDir() {
			return candidate
		}
	}

	t.Fatalf("cannot locate a repository root containing projects/golem-repo-health "+
		"(tried %v); set GOLEM_REPO_ROOT, or mount the repository root into the "+
		"container. This fails instead of skipping on purpose.", candidates)
	return ""
}

// pluginFile returns the absolute path of a file inside a plugin's source
// directory, failing when it is missing.
func pluginFile(t *testing.T, plugin string, parts ...string) string {
	t.Helper()

	segments := append([]string{repoRootForPlugins(t), "projects", plugin}, parts...)
	path := filepath.Join(segments...)
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("plugin file %s/%s not found: %v", plugin, filepath.Join(parts...), err)
	}
	return path
}

// readPluginFile returns the contents of a file inside a plugin's source
// directory.
func readPluginFile(t *testing.T, plugin string, parts ...string) string {
	t.Helper()

	path := pluginFile(t, plugin, parts...)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(data)
}

// shellRun executes a POSIX shell script and returns its combined output and
// exit code. The script is invoked through `sh` so a read-only mount without
// the execute bit still works, as guard_scripts_test.go does for bash.
//
// extraEnv entries are appended after the base environment, so they win.
func shellRun(t *testing.T, workDir string, extraEnv []string, script string, args ...string) (string, int) {
	t.Helper()

	cmd := exec.Command("sh", append([]string{script}, args...)...)
	cmd.Dir = workDir
	// NO_COLOR makes the output assertable; HOME is redirected so nothing can
	// reach the developer's real dotfiles. Ambient PATH is kept because these
	// scripts need grep/head/sed, and callers prepend their stubs to it.
	cmd.Env = append(os.Environ(),
		"NO_COLOR=1",
		"HOME="+workDir,
	)
	cmd.Env = append(cmd.Env, extraEnv...)

	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf

	exitCode := 0
	if err := cmd.Run(); err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			exitCode = exitErr.ExitCode()
		} else {
			t.Fatalf("running %s: %v\noutput: %s", script, err, buf.String())
		}
	}

	return buf.String(), exitCode
}

// writeScript writes a shell script into dir and returns its path.
func writeScript(t *testing.T, dir, name, body string) string {
	t.Helper()

	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
		t.Fatalf("write script %s: %v", name, err)
	}
	return path
}

// stubVersionTool writes an executable named `name` into a fresh directory that
// prints versionOutput and appends every invocation to a log file.
//
// The log is the point. A check that passes everything and a check that
// consulted nothing produce the same output, so a test asserting only the
// verdict cannot tell them apart — that is the defect itself. An
// empty log means the script under test never ran the stub, and the assertion
// proved nothing.
func stubVersionTool(t *testing.T, name, versionOutput string) (stubDir, logFile string) {
	t.Helper()

	stubDir = t.TempDir()
	logFile = filepath.Join(t.TempDir(), name+".invocations")
	escaped := strings.ReplaceAll(versionOutput, "'", `'\''`)
	body := fmt.Sprintf("#!/bin/sh\necho \"$@\" >> %q\nprintf '%%s\\n' '%s'\n", logFile, escaped)
	if err := os.WriteFile(filepath.Join(stubDir, name), []byte(body), 0o755); err != nil {
		t.Fatalf("write stub %s: %v", name, err)
	}
	return stubDir, logFile
}

// assertStubWasInvoked fails when the stub's log is missing or empty.
func assertStubWasInvoked(t *testing.T, logFile, name string) {
	t.Helper()

	data, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatalf("stub %q was never invoked (no log at %s): the check under test "+
			"did not consult it, so the assertion below proves nothing", name, logFile)
	}
	if len(bytes.TrimSpace(data)) == 0 {
		t.Fatalf("stub %q log is empty: the check under test did not consult it", name)
	}
}

// pathWith returns a PATH= entry with dir prepended to the ambient PATH.
func pathWith(dir string) string {
	return "PATH=" + dir + string(filepath.ListSeparator) + os.Getenv("PATH")
}

// TestPluginShellHarnessIsWired proves this file's own instrument works before
// any test relies on it: that the environment redirection reaches the child,
// that a stub prepended to PATH is what `command -v` resolves, and that a
// non-zero exit is reported as such rather than swallowed.
//
// Without this, a harness that silently failed to redirect anything would let
// every test below pass while measuring the machine instead of the code.
func TestPluginShellHarnessIsWired(t *testing.T) {
	dir := t.TempDir()

	t.Run("home redirection reaches the child", func(t *testing.T) {
		script := writeScript(t, t.TempDir(), "probe.sh",
			"#!/bin/sh\nprintf 'HOME=%s\\n' \"$HOME\"\n")
		out, code := shellRun(t, dir, nil, script)
		if code != 0 {
			t.Fatalf("probe exited %d: %s", code, out)
		}
		if got := strings.TrimSpace(out); got != "HOME="+dir {
			t.Fatalf("HOME redirection did not take: got %q, want %q", got, "HOME="+dir)
		}
	})

	t.Run("stub on PATH wins", func(t *testing.T) {
		stubDir, logFile := stubVersionTool(t, "go", "go version go9.9.9 linux/amd64")
		script := writeScript(t, t.TempDir(), "probe.sh",
			"#!/bin/sh\ncommand -v go\ngo version\n")
		out, code := shellRun(t, dir, []string{pathWith(stubDir)}, script)
		if code != 0 {
			t.Fatalf("probe exited %d: %s", code, out)
		}
		if !strings.Contains(out, "go9.9.9") {
			t.Fatalf("a real go answered instead of the stub; got:\n%s", out)
		}
		assertStubWasInvoked(t, logFile, "go")
	})

	t.Run("non-zero exit is reported", func(t *testing.T) {
		script := writeScript(t, t.TempDir(), "fail.sh", "#!/bin/sh\nexit 3\n")
		_, code := shellRun(t, dir, nil, script)
		if code != 3 {
			t.Fatalf("exit code: got %d, want 3", code)
		}
	})
}
