//go:build golden && linux

package golden

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/duplicateguid/golem/projects/golem/tests/harness"
)

// runnerTagRe matches the version-dependent runner image tag produced by the
// CI workflow generator.  The major-version portion varies between dev builds
// (no ldflags → "dev") and release builds (e.g. "4").  Normalising it to a
// fixed placeholder keeps golden files stable across build variants.
var runnerTagRe = regexp.MustCompile(`golem-runner:\S+-latest`)

// actionRefRe matches the version-dependent tag in golem action/workflow
// references (e.g. @v4 or @vdev).  Normalising to @vVERSION keeps golden
// files stable across build variants.
var actionRefRe = regexp.MustCompile(`(duplicateguid/golem/\.github/(?:actions|workflows)/\S+@v)\S+`)

// sectionMarkerVersionRe matches the version stamp in a golem:generated section
// begin marker (e.g. `# golem:generated build-api 5`). The stamp is the CLI
// major version, which differs between dev ("dev") and release ("5") builds, so
// it is normalised to a fixed placeholder to keep golden files build-variant
// independent. The end marker (`golem:generated-end <name>`) carries no version
// and is left untouched.
var sectionMarkerVersionRe = regexp.MustCompile(`(golem:generated \S+ )\S+`)

// stampVersionRe returns the pattern for a begin marker's content-hash stamp
// recording exactly the given CLI version (e.g.
// `sha256:0123456789ab@5.1.0-alpha.3`). That is the full build version, so it
// is normalised for the same reason as the marker version. The hash itself is
// kept: it pins the exact body golem wrote.
//
// Only the version of the binary under test is normalised. Any other token —
// the major version alone, a version from another build, anything the stamp
// ordering cannot compare — stays in the output and fails the comparison, so
// the goldens pin that every write path stamps the CLI's own version.
func stampVersionRe(version string) *regexp.Regexp {
	return regexp.MustCompile(`(sha256:[0-9a-f]{12})@` + regexp.QuoteMeta(version) + `(\s|$)`)
}

var (
	golemBin string
	// binaryStampRe matches a stamp recording the version of golemBin.
	binaryStampRe *regexp.Regexp
	update        = flag.Bool("update", false, "update golden files")
)

// TestMain refuses to run a misconfigured golden suite.
//
// It deliberately does NOT skip. A skipped package still prints "ok" and exits
// 0, which makes an inert suite indistinguishable from a passing one at the
// only signal a script or a skim-reading human actually consumes: the exit
// code. The golden suite is the sole thing pinning byte-for-byte generator
// output, so an absence wearing the costume of success is the worst possible
// failure mode here. A genuine skip (non-linux, or the `golden` tag absent)
// remains a skip — it is enforced by the build constraint on this file, not by
// this function.
//
// The validation itself lives in tests/harness, shared with the integration and
// e2e tiers. It was local to this file until it moved, which is precisely how the
// other two suites came to lack it.
func TestMain(m *testing.M) {
	flag.Parse()
	harness.DisableToolTelemetry()
	golemBin = harness.MustResolveGolemBin("golden")
	binaryStampRe = stampVersionRe(mustBinaryVersion())
	os.Exit(m.Run())
}

// mustBinaryVersion returns the version golemBin reports, which is the
// version it stamps into every managed section it writes. It exits the suite
// when the version cannot be read, rather than normalising nothing.
func mustBinaryVersion() string {
	home, err := os.MkdirTemp("", "golden-version-")
	if err != nil {
		_, _ = fmt.Fprintf(os.Stderr, "golden: creating a home for `gol version`: %v\n", err)
		os.Exit(1)
	}
	defer func() { _ = os.RemoveAll(home) }()
	cmd := exec.Command(golemBin, "version")
	cmd.Env = append(os.Environ(), "NO_COLOR=1", "GOLEM_SKIP_PREFLIGHT=1", "HOME="+home,
		"GOLEM_CONFIG_DIR="+filepath.Join(home, ".golem"))
	out, err := cmd.Output()
	version := strings.TrimSpace(string(out))
	if err != nil || version == "" || strings.ContainsAny(version, " \t\r\n") {
		_, _ = fmt.Fprintf(os.Stderr, "golden: `%s version` did not print a single version (err %v):\n%s\n", golemBin, err, out)
		os.Exit(1)
	}
	return version
}

// repoFixture describes a minimal git repository layout for test scaffolding.
type repoFixture struct {
	versionYAML string            // contents of version.yaml (empty = don't create)
	dirs        []string          // directories to create (relative to root)
	files       map[string]string // path → file contents (relative to root)
	tag         string            // git tag (default: "v0.1.0")
	remoteURL   string            // origin remote URL (empty = don't add a remote)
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

	f.commit(t, dir)

	// Created after the git setup so it is never picked up by `git add .` and
	// cannot influence what the generators see in the fixture repo.
	disableGoTelemetry(t, dir)

	return dir
}

// commit turns dir into a git repository holding everything in it, in one
// tagged commit, and adds the fixture's remote.
func (f repoFixture) commit(t *testing.T, dir string) {
	t.Helper()
	tag := f.tag
	if tag == "" {
		tag = "v0.1.0"
	}

	gitCommands := [][]string{
		{"init", "--initial-branch=main"},
		{"add", "."},
		{"-c", "user.email=test@test.com", "-c", "user.name=test", "-c", "commit.gpgSign=false", "commit", "--allow-empty", "-m", "init"},
		{"-c", "tag.gpgSign=false", "tag", tag},
	}
	if f.remoteURL != "" {
		gitCommands = append(gitCommands, []string{"remote", "add", "origin", f.remoteURL})
	}
	for _, args := range gitCommands {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
}

// disableGoTelemetry opts the Go toolchain out of telemetry inside the fixture's
// private config dir.
//
// runGolemEnv points XDG_CONFIG_HOME at <dir>/.config so config writes stay in
// the temp tree. Generators that shell out to the real `go` toolchain (docs
// go.mod bumping, for example) therefore make it write telemetry counters under
// <dir>/.config/go/telemetry — and it does so from a background process that
// outlives the `go` invocation. That write races t.TempDir()'s RemoveAll and
// fails the whole package with:
//
//	TempDir RemoveAll cleanup: unlinkat .../.config/go/telemetry: directory not empty
//
// The failure is timing-dependent, so it appears only under load: an
// intermittent red that has nothing to do with generator output. Writing the
// mode file up front is the documented opt-out and is deterministic, unlike
// relying on an environment variable the toolchain may stop honouring.
func disableGoTelemetry(t *testing.T, dir string) {
	t.Helper()
	telemetryDir := filepath.Join(dir, ".config", "go", "telemetry")
	if err := os.MkdirAll(telemetryDir, 0o755); err != nil {
		t.Fatalf("mkdir telemetry dir: %v", err)
	}
	writeFile(t, filepath.Join(telemetryDir, "mode"), "off\n")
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
	return runGolemEnv(t, dir, nil, nil, args...)
}

// runGolemWithStubs executes the golem binary with stub directories prepended to PATH.
// stubDirs are prepended in order (first dir has highest priority).
func runGolemWithStubs(t *testing.T, dir string, stubDirs []string, args ...string) (string, int) {
	t.Helper()
	return runGolemEnv(t, dir, stubDirs, nil, args...)
}

// runGolemEnv executes the golem binary with stubDirs prepended to PATH and
// extraEnv appended to the child environment. Because the entries are appended
// last they are the effective values, which keeps the call deterministic inside
// the cross-compiling CI container that already exports its own GOOS/GOARCH.
func runGolemEnv(t *testing.T, dir string, stubDirs, extraEnv []string, args ...string) (string, int) {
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
	origPath := os.Getenv("PATH")
	var stubPath string
	if len(stubDirs) > 0 {
		stubPath = strings.Join(stubDirs, string(filepath.ListSeparator)) + string(filepath.ListSeparator) + origPath
	} else {
		stubPath = origPath
	}

	cmd.Env = append(os.Environ(),
		"NO_COLOR=1",
		"HOME="+dir,
		// Pin the config dir OUTSIDE the fixture. HOME alone is not enough: it
		// relocates the per-user default into the fixture, and an ambient
		// XDG_CONFIG_HOME would point elsewhere entirely, so a test asserting
		// an unchanged tree could see a phantom config.yaml. It must be outside `dir`
		// rather than filepath.Join(dir, ".golem") as the integration harness
		// uses, because golden tests snapshot `dir` and compare it byte for byte.
		"GOLEM_CONFIG_DIR="+t.TempDir(),
		"PATH="+stubPath,
		"GOLEM_SKIP_PREFLIGHT=1", // golden tests exercise generation, not the tool/docker preflight gate
	)
	cmd.Env = append(cmd.Env, extraEnv...)
	return waitForGolem(t, ctx, cmd, args)
}

// waitForGolem starts cmd, captures its combined output and returns it with the
// process exit code, killing the whole process group if the run exceeds the
// context deadline.
func waitForGolem(t *testing.T, ctx context.Context, cmd *exec.Cmd, args []string) (string, int) {
	t.Helper()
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

// readFileBytes reads the file at path and returns its contents.
func readFileBytes(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return data
}

// normalizeGolden replaces build-variant-specific values with stable
// placeholders so golden files are identical regardless of build flags.
func normalizeGolden(data []byte) []byte {
	return normalizeGoldenStamps(data, binaryStampRe)
}

// normalizeGoldenStamps is normalizeGolden with the stamp pattern given, so the
// normalisation can be tested for a binary of any version.
func normalizeGoldenStamps(data []byte, stampRe *regexp.Regexp) []byte {
	data = runnerTagRe.ReplaceAll(data, []byte("golem-runner:VERSION-latest"))
	data = actionRefRe.ReplaceAll(data, []byte("${1}VERSION"))
	data = sectionMarkerVersionRe.ReplaceAll(data, []byte("${1}VERSION"))
	data = stampRe.ReplaceAll(data, []byte("${1}@VERSION${2}"))
	return data
}

// writeGolden writes data to the golden file at path, creating parent dirs as needed.
func writeGolden(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir for golden %s: %v", path, err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatalf("write golden %s: %v", path, err)
	}
}

// diffText produces a unified-diff-style comparison of two byte slices.
// Lines present only in a are prefixed with "-", lines only in b with "+".
func diffText(a, b []byte) string {
	aLines := strings.Split(string(a), "\n")
	bLines := strings.Split(string(b), "\n")

	var buf strings.Builder
	maxLen := len(aLines)
	if len(bLines) > maxLen {
		maxLen = len(bLines)
	}

	i, j := 0, 0
	for i < len(aLines) || j < len(bLines) {
		switch {
		case i < len(aLines) && j < len(bLines) && aLines[i] == bLines[j]:
			_, _ = fmt.Fprintf(&buf, " %s\n", aLines[i])
			i++
			j++
		case i < len(aLines) && (j >= len(bLines) || aLines[i] != bLines[j]):
			_, _ = fmt.Fprintf(&buf, "-%s\n", aLines[i])
			i++
		default:
			_, _ = fmt.Fprintf(&buf, "+%s\n", bLines[j])
			j++
		}
	}

	return buf.String()
}

func TestNormalizeGoldenActionRefs(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		expected string
	}{
		{
			name:     "action ref with numeric version",
			input:    "uses: duplicateguid/golem/.github/actions/golem-install@v4",
			expected: "uses: duplicateguid/golem/.github/actions/golem-install@vVERSION",
		},
		{
			name:     "action ref with dev version",
			input:    "uses: duplicateguid/golem/.github/actions/release-action@vdev",
			expected: "uses: duplicateguid/golem/.github/actions/release-action@vVERSION",
		},
		{
			name:     "workflow ref with numeric version",
			input:    "uses: duplicateguid/golem/.github/workflows/golem-docs.yaml@v4",
			expected: "uses: duplicateguid/golem/.github/workflows/golem-docs.yaml@vVERSION",
		},
		{
			name:     "golem-version action ref",
			input:    "uses: duplicateguid/golem/.github/actions/golem-version@v5",
			expected: "uses: duplicateguid/golem/.github/actions/golem-version@vVERSION",
		},
		{
			name:     "runner tag normalized",
			input:    "image: ghcr.io/duplicateguid/golem/golem-runner:4-latest",
			expected: "image: ghcr.io/duplicateguid/golem/golem-runner:VERSION-latest",
		},
		{
			name:     "section marker begin version normalized",
			input:    "# golem:generated build-api 5",
			expected: "# golem:generated build-api VERSION",
		},
		{
			name:     "section marker stamp version normalized",
			input:    "    # golem:generated build-api 5 sha256:0123456789ab@5.1.0-alpha.3.h1",
			expected: "    # golem:generated build-api VERSION sha256:0123456789ab@VERSION",
		},
		{
			name:     "stamp of the major version alone is kept",
			input:    "    # golem:generated build-api 5 sha256:0123456789ab@5",
			expected: "    # golem:generated build-api VERSION sha256:0123456789ab@5",
		},
		{
			name:     "stamp of another build is kept",
			input:    "    # golem:generated build-api 5 sha256:0123456789ab@dev",
			expected: "    # golem:generated build-api VERSION sha256:0123456789ab@dev",
		},
		{
			name:     "stamp extending the binary version is kept",
			input:    "    # golem:generated build-api 5 sha256:0123456789ab@5.1.0-alpha.3.h1x",
			expected: "    # golem:generated build-api VERSION sha256:0123456789ab@5.1.0-alpha.3.h1x",
		},
		{
			name:     "section marker end left untouched",
			input:    "# golem:generated-end build-api",
			expected: "# golem:generated-end build-api",
		},
		{
			name:     "unrelated content unchanged",
			input:    "uses: actions/checkout@v4",
			expected: "uses: actions/checkout@v4",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := string(normalizeGoldenStamps([]byte(tt.input), stampVersionRe("5.1.0-alpha.3.h1")))
			if got != tt.expected {
				t.Errorf("normalizeGolden(%q) = %q, want %q", tt.input, got, tt.expected)
			}
		})
	}
}
