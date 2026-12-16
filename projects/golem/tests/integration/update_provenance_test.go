//go:build integration && linux

package integration

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// These tests run the real binary through the two things `gol update`
// relies on from a release: that `gol version` prints exactly its version,
// and that a download which fails verification is never installed. Every
// external command is a stand-in: nothing reaches the network, a real `gh`,
// or sudo, and the binary that updates itself is a copy in a temp dir.

// releaseVersionLine is the whole of what `gol version` may print on stdout
// for the updater's version probe to accept it: a semver release or prerelease
// and one newline. internal/updater/verify.go compares the trimmed output with
// the requested tag exactly, so any other stdout — a banner, a migration
// notice, a warning printed to the wrong stream — makes the release impossible
// to install with `gol update`, and the updater cannot repair itself.
var releaseVersionLine = regexp.MustCompile(`^\d+\.\d+\.\d+(-[0-9A-Za-z.-]+)?\n$`)

// probeTimeout bounds each run of the binary under test.
const probeTimeout = 60 * time.Second

// binRun is the outcome of one run of a golem binary.
type binRun struct {
	stdout, stderr string
	exit           int
}

// runBinary runs bin with args in dir with a private HOME and config dir,
// preflight skipped as the updater's probe does, and extraPath prepended to
// PATH when set. stdout and stderr are kept apart.
func runBinary(t *testing.T, bin, dir, home, extraPath string, args ...string) binRun {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), probeTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir = dir
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGKILL}
	path := os.Getenv("PATH")
	if extraPath != "" {
		path = extraPath + string(filepath.ListSeparator) + path
	}
	cmd.Env = append(os.Environ(),
		"NO_COLOR=1",
		"HOME="+home,
		"GOLEM_CONFIG_DIR="+filepath.Join(home, ".golem"),
		"GOLEM_SKIP_PREFLIGHT=1",
		"PATH="+path,
	)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	if ctx.Err() != nil {
		t.Fatalf("%s %v timed out after %s\nstdout: %s\nstderr: %s", bin, args, probeTimeout, stdout.String(), stderr.String())
	}
	run := binRun{stdout: stdout.String(), stderr: stderr.String()}
	var exitErr *exec.ExitError
	switch {
	case errors.As(err, &exitErr):
		run.exit = exitErr.ExitCode()
	case err != nil:
		t.Fatalf("running %s %v: %v", bin, args, err)
	}
	return run
}

// stampedVersion is the version the binary under test was built with. An
// unstamped build reports "dev", which the updater refuses to update from and
// no release could ever report, so it fails here with the reason rather than
// letting the tests below pass or skip vacuously.
func stampedVersion(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	run := runBinary(t, golemBin, home, home, "", "version", "--json")
	if run.exit != 0 {
		t.Fatalf("gol version --json exited %d: %s", run.exit, run.stderr)
	}
	var v struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal([]byte(run.stdout), &v); err != nil {
		t.Fatalf("gol version --json is not JSON: %v\n%s", err, run.stdout)
	}
	if v.Version == "" || v.Version == "dev" {
		t.Fatalf("%s reports version %q: it was built without the cmd.Version ldflag "+
			"(tasks/go.yml GO_LDFLAGS). Build it with `task build-cli`; an unstamped "+
			"binary can never pass the updater's version probe", golemBin, v.Version)
	}
	return v.Version
}

// TestVersionStdoutIsExactlyTheVersion pins the contract the updater's
// version probe reads. The probe runs `<binary> version` with preflight
// skipped, from the binary's own directory, and compares stdout alone.
func TestVersionStdoutIsExactlyTheVersion(t *testing.T) {
	want := stampedVersion(t) + "\n"
	sharedHome := t.TempDir()

	tests := []struct {
		name string
		// dir and home return where to run and the HOME to run with.
		dir, home func(t *testing.T) string
	}{
		{
			name: "fresh home",
			dir:  func(t *testing.T) string { return t.TempDir() },
			home: func(t *testing.T) string { return t.TempDir() },
		},
		{
			// Run twice in one HOME: a first run that writes config or
			// prints a one-off notice must not leave the second different.
			name: "first run in a home",
			dir:  func(t *testing.T) string { return t.TempDir() },
			home: func(*testing.T) string { return sharedHome },
		},
		{
			name: "second run in the same home",
			dir:  func(t *testing.T) string { return t.TempDir() },
			home: func(*testing.T) string { return sharedHome },
		},
		{
			name: "from the binary's own directory, as the probe runs it",
			dir:  func(*testing.T) string { return filepath.Dir(golemBin) },
			home: func(t *testing.T) string { return t.TempDir() },
		},
	}
	// Not parallel: the shared-home rows depend on running in order.
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			run := runBinary(t, golemBin, tt.dir(t), tt.home(t), "", "version")

			if run.exit != 0 {
				t.Fatalf("gol version exited %d\nstderr: %s", run.exit, run.stderr)
			}
			if !releaseVersionLine.MatchString(run.stdout) {
				t.Errorf("stdout = %q, want exactly one version line matching %s", run.stdout, releaseVersionLine)
			}
			if run.stdout != want {
				t.Errorf("stdout = %q, want the stamped version %q", run.stdout, want)
			}
		})
	}
}

// Stand-in release identity for the refusal tests. The commit is arbitrary:
// the stand-in gh resolves every tag to it.
const (
	stubReleaseTag    = "99.0.0"
	stubReleaseCommit = "7b7e76657deb1a6542b6d9514cfd8bdc8a5b1f12"
	releaseSignerSAN  = "https://github.com/duplicateguid/golem/.github/workflows/publish_release.yml@refs/heads/master"
)

// ghReleaseStub is a POSIX-sh stand-in for every gh call `gol update
// --version` makes. Each placeholder is replaced per case:
//
//	@LOG@           file each invocation's argv is appended to
//	@GH_VERSION@    what `gh --version` reports
//	@COMMIT_EXIT@   exit status of the tag→commit lookup
//	@REPORTS@       what the downloaded "binary" prints for `version`
//	@ATTESTED@      1 to attest the download with the release identity, 0 for gh's 404
//
// Any other call fails loudly, so an unexpected network-bound request cannot
// pass unnoticed.
const ghReleaseStub = `#!/bin/sh
echo "$*" >> '@LOG@'
case "$1" in
--version)
  echo "gh version @GH_VERSION@ (2026-08-20)"
  exit 0 ;;
api)
  case "$2" in
  */releases/tags/*) echo "` + stubReleaseTag + `"; exit 0 ;;
  */commits/*)
    if [ @COMMIT_EXIT@ -ne 0 ]; then echo "HTTP 502: Bad Gateway" >&2; exit @COMMIT_EXIT@; fi
    echo "` + stubReleaseCommit + `"; exit 0 ;;
  esac ;;
release)
  dir=""; prev=""
  for a in "$@"; do [ "$prev" = "-D" ] && dir="$a"; prev="$a"; done
  printf '#!/bin/sh\necho @REPORTS@\n' > "$dir/gol"
  exit 0 ;;
attestation)
  if [ @ATTESTED@ -ne 1 ]; then
    echo "Error: HTTP 404: Not Found (https://api.github.com/repos/duplicateguid/golem/attestations)" >&2
    exit 1
  fi
  digest=$(sha256sum "$3" | cut -d' ' -f1)
  printf '[{"verificationResult":{"signature":{"certificate":{"subjectAlternativeName":"%s","sourceRepositoryURI":"https://github.com/duplicateguid/golem","sourceRepositoryRef":"refs/heads/master","sourceRepositoryDigest":"%s"}},"statement":{"subject":[{"name":"gol","digest":{"sha256":"%s"}}]}}}]\n' \
    "` + releaseSignerSAN + `" "` + stubReleaseCommit + `" "$digest"
  exit 0 ;;
esac
echo "unexpected gh call: $*" >&2
exit 97
`

// TestUpdateRefusesAnUnverifiedRelease runs a copy of the real binary's
// `update --version` against releases that each fail one verification step,
// and requires every one to be refused with the copy left byte for byte as it
// was. The unit tests prove the same refusals with in-process stubs; this
// proves the shipped binary wires them up.
func TestUpdateRefusesAnUnverifiedRelease(t *testing.T) {
	version := stampedVersion(t)
	tests := []struct {
		name       string
		ghVersion  string
		commitExit int
		attested   bool
		reports    string
		// wantCalls must each appear in gh's log: how far the update got.
		wantCalls []string
		wantErr   []string
		// wantInstalled is the control: a download that passes every check
		// is installed, so the refusals below are the checks at work and
		// not an artefact of the stand-in.
		wantInstalled bool
	}{
		{
			name:      "control: attested download reporting the requested version is installed",
			ghVersion: "2.98.0", attested: true, reports: stubReleaseTag,
			wantCalls:     []string{"release download " + stubReleaseTag, "attestation verify", "api repos/duplicateguid/golem/commits/" + stubReleaseTag},
			wantInstalled: true,
		},
		{
			name:      "download that carries no attestation",
			ghVersion: "2.98.0", reports: stubReleaseTag,
			wantCalls: []string{"release download " + stubReleaseTag, "attestation verify"},
			wantErr:   []string{"HTTP 404"},
		},
		{
			name:      "attested download that reports another version",
			ghVersion: "2.98.0", attested: true, reports: "0.0.1",
			wantCalls: []string{"attestation verify", "api repos/duplicateguid/golem/commits/" + stubReleaseTag},
			wantErr:   []string{`the attested binary reports version "0.0.1", not the requested release ` + stubReleaseTag},
		},
		{
			name:      "release tag that cannot be resolved to a commit",
			ghVersion: "2.98.0", commitExit: 1, attested: true, reports: stubReleaseTag,
			wantCalls: []string{"attestation verify", "api repos/duplicateguid/golem/commits/" + stubReleaseTag},
			wantErr:   []string{"could not resolve release tag " + stubReleaseTag + " to a commit", "HTTP 502"},
		},
		{
			name:      "gh too old to verify attestations",
			ghVersion: "2.65.0", attested: true, reports: stubReleaseTag,
			wantCalls: []string{"release download " + stubReleaseTag},
			wantErr:   []string{"gh 2.65.0 cannot verify release attestations"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			installDir := t.TempDir()
			bin := copyBinary(t, golemBin, filepath.Join(installDir, "gol"))
			before := fileDigest(t, bin)
			stubDir, ghLog := writeGhReleaseStub(t, strings.NewReplacer(
				"@GH_VERSION@", tt.ghVersion,
				"@COMMIT_EXIT@", strconv.Itoa(tt.commitExit),
				"@REPORTS@", tt.reports,
				"@ATTESTED@", boolFlag(tt.attested),
			))
			home := t.TempDir()

			run := runBinary(t, bin, home, home, stubDir, "update", "--version", stubReleaseTag)

			// The error renderer wraps to the terminal width; the words are
			// what is pinned, not where the lines break.
			out := collapseWhitespace(run.stdout + "\n" + run.stderr)
			assertNoPanic(t, out)
			assertOutputContains(t, readFileString(t, ghLog), tt.wantCalls)
			assertOnlyEntry(t, installDir, "gol")
			if tt.wantInstalled {
				assertUpdateInstalled(t, run, bin, before)
				return
			}
			if run.exit == 0 {
				t.Fatalf("%s update exited 0, want the release refused\n%s", version, out)
			}
			assertOutputContains(t, out, append([]string{
				"integrity verification failed",
				"was left untouched and is still runnable",
			}, tt.wantErr...))
			if after := fileDigest(t, bin); after != before {
				t.Errorf("the installed binary changed: sha256 %s → %s", before, after)
			}
		})
	}
}

// assertUpdateInstalled asserts the update succeeded and replaced bin.
func assertUpdateInstalled(t *testing.T, run binRun, bin, before string) {
	t.Helper()
	if run.exit != 0 {
		t.Fatalf("update exited %d, want the verified release installed\nstdout: %s\nstderr: %s", run.exit, run.stdout, run.stderr)
	}
	if after := fileDigest(t, bin); after == before {
		t.Error("update exited 0 but the installed binary is unchanged")
	}
}

// writeGhReleaseStub writes ghReleaseStub with its placeholders filled in and
// returns its directory, for PATH, and the file its calls are logged to.
func writeGhReleaseStub(t *testing.T, fill *strings.Replacer) (dir, log string) {
	t.Helper()
	dir = t.TempDir()
	log = filepath.Join(t.TempDir(), "gh.log")
	script := strings.ReplaceAll(fill.Replace(ghReleaseStub), "@LOG@", log)
	if err := os.WriteFile(filepath.Join(dir, "gh"), []byte(script), 0o755); err != nil {
		t.Fatalf("writing gh stand-in: %v", err)
	}
	return dir, log
}

// copyBinary copies src to dst as an executable, so the binary that updates
// itself is one nothing else uses.
func copyBinary(t *testing.T, src, dst string) string {
	t.Helper()
	in, err := os.Open(src)
	if err != nil {
		t.Fatalf("opening %s: %v", src, err)
	}
	defer func() { _ = in.Close() }()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		t.Fatalf("creating %s: %v", dst, err)
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		t.Fatalf("copying %s: %v", src, err)
	}
	if err := out.Close(); err != nil {
		t.Fatalf("closing %s: %v", dst, err)
	}
	return dst
}

func fileDigest(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading %s: %v", path, err)
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func readFileString(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading %s: %v", path, err)
	}
	return string(data)
}

// assertOnlyEntry asserts dir holds exactly name: a refused update leaves no
// staged download or staging directory beside the installed binary.
func assertOnlyEntry(t *testing.T, dir, name string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("listing %s: %v", dir, err)
	}
	if len(entries) != 1 || entries[0].Name() != name {
		names := make([]string, 0, len(entries))
		for _, e := range entries {
			names = append(names, e.Name())
		}
		t.Errorf("%s holds %q, want only %q", dir, names, name)
	}
}

func boolFlag(b bool) string {
	if b {
		return "1"
	}
	return "0"
}
