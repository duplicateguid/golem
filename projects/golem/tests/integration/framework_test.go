//go:build integration && linux

package integration

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/duplicateguid/golem/projects/golem/tests/harness"
)

var golemBin string

// TestMain refuses to run a misconfigured integration suite. See
// tests/harness for why this fails rather than skips.
func TestMain(m *testing.M) {
	harness.DisableToolTelemetry()
	golemBin = harness.MustResolveGolemBin("integration")
	os.Exit(m.Run())
}

// repoFixture describes a minimal git repository layout for test scaffolding.
type repoFixture struct {
	versionYAML string            // contents of version.yaml (empty = don't create)
	dirs        []string          // directories to create (relative to root)
	files       map[string]string // path → file contents (relative to root)
	tag         string            // git tag (default: "v0.1.0")
}

// scaffold creates a temporary git repository from the fixture definition.
// It returns the path to the repository root.
func (f repoFixture) scaffold(t *testing.T) string {
	t.Helper()

	dir := t.TempDir()

	if f.versionYAML != "" {
		writeFile(t, filepath.Join(dir, "version.yaml"), f.versionYAML)
	}

	for _, d := range f.dirs {
		if err := os.MkdirAll(filepath.Join(dir, d), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", d, err)
		}
	}

	for path, content := range f.files {
		full := filepath.Join(dir, path)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatalf("mkdir parent of %s: %v", path, err)
		}
		writeFile(t, full, content)
	}

	tag := f.tag
	if tag == "" {
		tag = "v0.1.0"
	}

	gitCommands := [][]string{
		{"init"},
		{"add", "."},
		{"-c", "user.email=test@test.com", "-c", "user.name=test", "-c", "commit.gpgSign=false", "commit", "--allow-empty", "-m", "init"},
		{"-c", "tag.gpgSign=false", "tag", tag},
	}
	for _, args := range gitCommands {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}

	return dir
}

// writeFile writes content to the given path, failing the test on error.
func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

// runGolemWithExit executes the golem binary and returns combined output and exit code.
// It uses a dedicated process group so the entire tree can be killed on timeout.
func runGolemWithExit(t *testing.T, dir string, args ...string) (string, int) {
	t.Helper()
	return runGolemEnv(t, dir, nil, args...)
}

// runGolemEnv is runGolemWithExit with extraEnv appended to the child
// environment. Appended last, the entries are the effective values.
func runGolemEnv(t *testing.T, dir string, extraEnv []string, args ...string) (string, int) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, golemBin, args...)
	cmd.Dir = dir
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Setpgid:   true,            // new process group so we can kill the whole tree
		Pdeathsig: syscall.SIGKILL, // auto-kill child if test process dies
	}
	cmd.Env = append(os.Environ(),
		"NO_COLOR=1",
		"HOME="+dir, // no sudo; keeps any writes under the temp dir
		// Pin the config dir into the temp dir. HOME alone is not enough: an
		// ambient XDG_CONFIG_HOME selects a directory outside the fixture, so
		// a run would exercise ambient machine state. GOLEM_CONFIG_DIR is
		// resolved ahead of the XDG default, so it pins the location.
		"GOLEM_CONFIG_DIR="+filepath.Join(dir, ".golem"),
		// Prepend a mintaka stub so version-resolving commands work without the
		// real (aqua-managed) binary present in the integration environment.
		"PATH="+mintakaStubDir(t)+string(filepath.ListSeparator)+os.Getenv("PATH"),
		"GOLEM_SKIP_PREFLIGHT=1", // integration tests exercise command behaviour, not the tool/docker preflight gate
	)
	cmd.Env = append(cmd.Env, extraEnv...)
	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	if err := cmd.Start(); err != nil {
		t.Fatalf("failed to start golem: %v", err)
	}
	waitDone := make(chan error, 1)
	go func() { waitDone <- cmd.Wait() }()
	var err error
	select {
	case err = <-waitDone:
	case <-ctx.Done():
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		<-waitDone
		t.Fatalf("golem timed out after 60s: args=%v\noutput: %s", args, buf.String())
	}
	exitCode := 0
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			exitCode = exitErr.ExitCode()
		} else {
			t.Fatalf("failed to run golem: %v\noutput: %s", err, buf.String())
		}
	}
	return buf.String(), exitCode
}

// assertExitCode checks that the actual exit code matches the expected value.
func assertExitCode(t *testing.T, got, want int) {
	t.Helper()
	if got != want {
		t.Errorf("exit code: got %d, want %d", got, want)
	}
}

// assertFilesExist checks that every path in paths exists under dir.
func assertFilesExist(t *testing.T, dir string, paths []string) {
	t.Helper()
	for _, p := range paths {
		full := filepath.Join(dir, p)
		if _, err := os.Stat(full); err != nil {
			t.Errorf("expected file to exist: %s (error: %v)", p, err)
		}
	}
}

// assertFilesAbsent checks that none of the paths exist under dir.
func assertFilesAbsent(t *testing.T, dir string, paths []string) {
	t.Helper()
	for _, p := range paths {
		full := filepath.Join(dir, p)
		if _, err := os.Stat(full); err == nil {
			t.Errorf("expected file to be absent: %s", p)
		}
	}
}

// assertFileContains checks that each file contains all listed substrings.
func assertFileContains(t *testing.T, dir string, contains map[string][]string) {
	t.Helper()
	for file, substrings := range contains {
		data, err := os.ReadFile(filepath.Join(dir, file))
		if err != nil {
			t.Errorf("read %s: %v", file, err)
			continue
		}
		content := string(data)
		for _, sub := range substrings {
			if !strings.Contains(content, sub) {
				t.Errorf("%s: expected to contain %q", file, sub)
			}
		}
	}
}

// assertFileExcludes checks that each file does NOT contain any listed substrings.
func assertFileExcludes(t *testing.T, dir string, excludes map[string][]string) {
	t.Helper()
	for file, substrings := range excludes {
		data, err := os.ReadFile(filepath.Join(dir, file))
		if err != nil {
			t.Errorf("read %s: %v", file, err)
			continue
		}
		content := string(data)
		for _, sub := range substrings {
			if strings.Contains(content, sub) {
				t.Errorf("%s: expected NOT to contain %q", file, sub)
			}
		}
	}
}

// assertOutputContains checks that the output string contains all listed substrings.
func assertOutputContains(t *testing.T, output string, substrings []string) {
	t.Helper()
	for _, sub := range substrings {
		if !strings.Contains(output, sub) {
			t.Errorf("output: expected to contain %q\ngot:\n%s", sub, output)
		}
	}
}

// assertNoPanic checks that the output does not contain Go panic markers.
func assertNoPanic(t *testing.T, output string) {
	t.Helper()
	if strings.Contains(output, "panic:") || strings.Contains(output, "runtime error:") {
		t.Errorf("detected panic/runtime error in output:\n%s", output)
	}
}

// stubTool creates a minimal executable shell script in a temporary directory
// that the test can prepend to PATH. The script simply exits with the given code.
// Returns the directory containing the stub.
// buildOutputEmitter is a POSIX-sh prologue that materialises the file the
// invocation was told to write with "-o", the way a real compiler would.
//
// Without it a stubbed build produces no binaries at all, which is why an
// integration test could assert that `gol build go` "succeeds" against a
// docker stub that compiled nothing — and why nothing here noticed that a build
// can lose a platform's binary and still report success. A stub that
// accepts an intent it never carries out cannot be used to check a
// post-condition on the result.
//
// The local path passes an absolute "-o"; the CI path passes a
// container-relative "artifacts/<name>" plus a "dst=/app" bind mount, so the
// mount's src performs the same translation the container would. An
// unresolvable relative path emits nothing rather than writing next to the test.
const buildOutputEmitter = `golem_stub_emit_output() {
  out=""; src=""; prev=""
  for a in "$@"; do
    if [ "$prev" = "-o" ]; then out="$a"; fi
    case "$a" in
      type=bind,src=*,dst=/app)
        src=${a#type=bind,src=}
        src=${src%,dst=/app}
        ;;
    esac
    prev="$a"
  done
  [ -n "$out" ] || return 0
  case "$out" in
    /*) path="$out" ;;
    *) [ -n "$src" ] || return 0; path="$src/$out" ;;
  esac
  mkdir -p "$(dirname "$path")" || return 0
  printf 'stub-binary' > "$path" || return 0
}
golem_stub_emit_output "$@"
`

// dockerImageProbeAbsent answers the builders' probe for a locally built
// default image (`docker image inspect`, builder.ResolveDefaultImage) with
// "not present", before anything is logged, so stubbed runs resolve the
// published default and record only the calls a test is about.
const dockerImageProbeAbsent = "[ \"$1 $2\" = \"image inspect\" ] && exit 1\n"

// emitterFor returns the output-materialising prologue for a stubbed tool, or ""
// for tools that compile nothing. It is keyed on the tool name so a stub for,
// say, helm — where "-o json" selects an output format rather than a file — is
// never given compiler behaviour.
func emitterFor(name string) string {
	switch name {
	case "docker":
		return dockerImageProbeAbsent + buildOutputEmitter
	case "go":
		return buildOutputEmitter
	default:
		return ""
	}
}

func stubTool(t *testing.T, name string, exitCode int) string {
	t.Helper()
	dir := t.TempDir()
	prologue := ""
	// A compiler that fails produces nothing, so only a succeeding stub emits.
	if exitCode == 0 {
		prologue = emitterFor(name)
	}
	script := fmt.Sprintf("#!/bin/sh\n%sexit %d\n", prologue, exitCode)
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatalf("write stub %s: %v", name, err)
	}
	return dir
}

// stubToolWithOutput creates a stub executable that prints the given output to stdout
// and exits with the given exit code. The output is safely escaped for embedding
// in a shell script (single quotes are handled via the POSIX '\” pattern).
func stubToolWithOutput(t *testing.T, name string, output string, exitCode int) string {
	t.Helper()
	dir := t.TempDir()
	escaped := strings.ReplaceAll(output, "'", `'\''`)
	prologue := ""
	if exitCode == 0 {
		prologue = emitterFor(name)
	}
	script := fmt.Sprintf("#!/bin/sh\n%sprintf '%%s' '%s'\nexit %d\n", prologue, escaped, exitCode)
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatalf("write stub %s: %v", name, err)
	}
	return dir
}

// stubToolScript creates a stub executable with a custom shell script body.
// Used for stubs that need to inspect arguments or create output files.
func stubToolScript(t *testing.T, name string, script string) string {
	t.Helper()
	dir := t.TempDir()
	body := "#!/bin/sh\n" + emitterFor(name) + script + "\n"
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
		t.Fatalf("write stub %s: %v", name, err)
	}
	return dir
}

// mintakaRepoVersionStub is a POSIX-sh stub for `mintaka repo-version --json`.
// Golem delegates version resolution to the external mintaka binary, which is
// not guaranteed to be installed in every local/CI integration context. The
// stub reproduces mintaka's contract from the version.yaml in the working
// directory so version-resolving commands (build/deploy/publish/...) behave as
// they did when the computation lived in-core.
const mintakaRepoVersionStub = `#!/bin/sh
set -e
if [ "$1" != "repo-version" ]; then
  exit 0
fi
shift
file="version.yaml"
prerelease=""
while [ $# -gt 0 ]; do
  case "$1" in
    --file) shift; file="$1" ;;
    --file=*) file="${1#--file=}" ;;
    --prerelease-name) shift; prerelease="$1" ;;
    --prerelease-name=*) prerelease="${1#--prerelease-name=}" ;;
  esac
  shift
done
if [ ! -f "$file" ]; then
  echo "mintaka: reading $file: no such file or directory" >&2
  exit 1
fi
major=$(sed -n 's/^major:[[:space:]]*\([0-9][0-9]*\).*/\1/p' "$file")
minor=$(sed -n 's/^minor:[[:space:]]*\([0-9][0-9]*\).*/\1/p' "$file")
patch=$(sed -n 's/^patch:[[:space:]]*\([0-9][0-9]*\).*/\1/p' "$file")
name=$(sed -n 's/^name:[[:space:]]*\([A-Za-z0-9._-][A-Za-z0-9._-]*\).*/\1/p' "$file")
[ -n "$major" ] || major=0
[ -n "$minor" ] || minor=0
[ -n "$patch" ] || patch=0
base="${major}.${minor}.${patch}"
if [ -n "$prerelease" ]; then
  name="$prerelease"
fi
if [ -n "$name" ]; then
  vt="${base}-${name}.1.hstub000"
  rel="false"
else
  vt="$base"
  rel="true"
fi
printf '{"version_tag":"%s","base_version":"%s","is_release":%s}\n' "$vt" "$base" "$rel"
`

// mintakaStubDir writes the mintaka repo-version stub to a temp dir and returns
// the directory (for prepending to PATH).
func mintakaStubDir(t *testing.T) string {
	t.Helper()
	return stubToolScript(t, "mintaka", strings.TrimPrefix(mintakaRepoVersionStub, "#!/bin/sh\n"))
}

// stubToolCapture creates a stub executable that logs all arguments to a file
// on each invocation (one line per call) and exits with code 0. This allows
// tests to inspect what arguments were passed to the stubbed tool.
// Returns the stub directory (for PATH) and the log file path (for assertions).
func stubToolCapture(t *testing.T, name string) (stubDir, logFile string) {
	t.Helper()
	logDir := t.TempDir()
	logFile = filepath.Join(logDir, name+".log")
	script := fmt.Sprintf("#!/bin/sh\n%secho \"$@\" >> %q\nexit 0\n", emitterFor(name), logFile)
	stubDir = t.TempDir()
	path := filepath.Join(stubDir, name)
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatalf("write capture stub %s: %v", name, err)
	}
	return stubDir, logFile
}

// runGolemWithStubs executes the golem binary with stub directories prepended to PATH.
// stubDirs are prepended in order (first dir has highest priority).
func runGolemWithStubs(t *testing.T, dir string, stubDirs []string, args ...string) (string, int) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, golemBin, args...)
	cmd.Dir = dir
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Setpgid:   true,
		Pdeathsig: syscall.SIGKILL,
	}

	// Build PATH with stubs prepended (only prefix when non-empty to avoid
	// a leading ":" which implicitly adds the current directory to PATH).
	// A mintaka stub is always appended after any caller-supplied stubs (so a
	// test may still override it) so version-resolving commands work without
	// the real aqua-managed binary present.
	origPath := os.Getenv("PATH")
	allStubDirs := append(append([]string{}, stubDirs...), mintakaStubDir(t))
	stubPath := strings.Join(allStubDirs, string(filepath.ListSeparator)) + string(filepath.ListSeparator) + origPath

	cmd.Env = append(os.Environ(),
		"NO_COLOR=1",
		"HOME="+dir,
		// Pin the config dir into the temp dir, as runGolemWithExit does.
		// Without it a run reads the developer's real config
		// ($XDG_CONFIG_HOME/golem), so a test can pass on ambient
		// machine state.
		"GOLEM_CONFIG_DIR="+filepath.Join(dir, ".golem"),
		"PATH="+stubPath,
		"SHELL=/bin/bash", // ensure bash detection works in minimal CI containers
		"GOLEM_SKIP_PREFLIGHT=1",
	)
	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	if err := cmd.Start(); err != nil {
		t.Fatalf("failed to start golem: %v", err)
	}
	waitDone := make(chan error, 1)
	go func() { waitDone <- cmd.Wait() }()
	var err error
	select {
	case err = <-waitDone:
	case <-ctx.Done():
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		<-waitDone
		t.Fatalf("golem timed out after 60s: args=%v\noutput: %s", args, buf.String())
	}
	exitCode := 0
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			exitCode = exitErr.ExitCode()
		} else {
			t.Fatalf("failed to run golem: %v\noutput: %s", err, buf.String())
		}
	}
	return buf.String(), exitCode
}

// collapseWhitespace reduces every run of whitespace to a single space and
// trims the ends, so an assertion can pin a message's WORDS without pinning the
// width the renderer happened to wrap them at.
//
// It must be used only where the line structure is genuinely presentational.
// Where the structure carries meaning — a diagnosis line, a blank line, then a
// remediation line — assert the structure instead; collapsing it there is what
// the renderer used to do wrongly.
func collapseWhitespace(s string) string {
	return strings.Join(strings.Fields(s), " ")
}
