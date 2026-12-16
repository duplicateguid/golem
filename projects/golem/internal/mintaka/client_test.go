package mintaka

import (
	"bytes"
	"errors"
	"os/exec"
	"strings"
	"testing"
)

// newStubClient returns a Client whose subprocess seam is replaced by run,
// along with a pointer to the last *exec.Cmd it was given so tests can assert
// on the constructed argument vector and working directory.
func newStubClient(run func(cmd *exec.Cmd) ([]byte, error)) (*Client, **exec.Cmd) {
	var captured *exec.Cmd
	c := &Client{runFn: func(cmd *exec.Cmd) ([]byte, error) {
		captured = cmd
		return run(cmd)
	}}
	return c, &captured
}

func TestRepoVersion_Delegation(t *testing.T) {
	tests := []struct {
		name        string
		opts        Options
		stdout      string
		wantTag     string
		wantBase    string
		wantRelease bool
	}{
		{
			name:        "release",
			opts:        Options{},
			stdout:      `{"version_tag":"1.2.3","base_version":"1.2.3","is_release":true}`,
			wantTag:     "1.2.3",
			wantBase:    "1.2.3",
			wantRelease: true,
		},
		{
			name:        "prerelease with extra fields ignored",
			opts:        Options{PrereleaseName: "alpha"},
			stdout:      `{"version_tag":"1.2.3-alpha.5.h3b51683d","base_version":"1.2.3","is_release":false,"major":1,"minor":2,"patch":3,"name":"alpha"}`,
			wantTag:     "1.2.3-alpha.5.h3b51683d",
			wantBase:    "1.2.3",
			wantRelease: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, captured := newStubClient(func(*exec.Cmd) ([]byte, error) {
				return []byte(tt.stdout), nil
			})

			got, err := c.RepoVersion("/work/dir", tt.opts)
			if err != nil {
				t.Fatalf("RepoVersion() error: %v", err)
			}
			if got.VersionTag != tt.wantTag {
				t.Errorf("VersionTag = %q, want %q", got.VersionTag, tt.wantTag)
			}
			if got.BaseVersion != tt.wantBase {
				t.Errorf("BaseVersion = %q, want %q", got.BaseVersion, tt.wantBase)
			}
			if got.IsRelease != tt.wantRelease {
				t.Errorf("IsRelease = %v, want %v", got.IsRelease, tt.wantRelease)
			}

			cmd := *captured
			if cmd == nil {
				t.Fatal("subprocess seam was not invoked")
			}
			if cmd.Dir != "/work/dir" {
				t.Errorf("cmd.Dir = %q, want %q", cmd.Dir, "/work/dir")
			}
		})
	}
}

func TestRepoVersionArgs(t *testing.T) {
	tests := []struct {
		name string
		opts Options
		want []string
	}{
		{
			name: "defaults",
			opts: Options{},
			want: []string{"repo-version", "--json"},
		},
		{
			name: "prerelease name",
			opts: Options{PrereleaseName: "beta"},
			want: []string{"repo-version", "--json", "--prerelease-name", "beta"},
		},
		{
			name: "create tag",
			opts: Options{CreateTag: true},
			want: []string{"repo-version", "--json", "--tag"},
		},
		{
			name: "prerelease and tag",
			opts: Options{PrereleaseName: "rc", CreateTag: true},
			want: []string{"repo-version", "--json", "--prerelease-name", "rc", "--tag"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := repoVersionArgs(tt.opts)
			if strings.Join(got, " ") != strings.Join(tt.want, " ") {
				t.Errorf("repoVersionArgs() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestParseRepoVersion_Errors(t *testing.T) {
	tests := []struct {
		name    string
		stdout  string
		wantSub string
	}{
		{
			name:    "invalid json",
			stdout:  "not json",
			wantSub: "parsing mintaka repo-version output",
		},
		{
			name:    "empty version tag",
			stdout:  `{"base_version":"1.2.3","is_release":true}`,
			wantSub: "no version_tag",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := parseRepoVersion([]byte(tt.stdout))
			if err == nil {
				t.Fatalf("parseRepoVersion(%q) expected error, got nil", tt.stdout)
			}
			if !strings.Contains(err.Error(), tt.wantSub) {
				t.Errorf("error = %q, want substring %q", err.Error(), tt.wantSub)
			}
		})
	}
}

// TestRepoVersion_RunError verifies a subprocess failure is surfaced verbatim
// to the caller rather than swallowed.
func TestRepoVersion_RunError(t *testing.T) {
	wantErr := errors.New("mintaka repo-version failed: reading version.yaml: no such file")
	c := &Client{runFn: func(*exec.Cmd) ([]byte, error) { return nil, wantErr }}

	_, err := c.RepoVersion(t.TempDir(), Options{})
	if err == nil {
		t.Fatal("RepoVersion() expected error, got nil")
	}
	if !errors.Is(err, wantErr) {
		t.Errorf("RepoVersion() error = %v, want %v", err, wantErr)
	}
}

// TestDefaultRun_NonZeroExit exercises the real subprocess path: a command that
// writes to stderr and exits non-zero must have its stderr surfaced.
func TestDefaultRun_NonZeroExit(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("sh not available; skipping real-subprocess error test")
	}
	cmd := exec.Command("sh", "-c", "echo 'boom from mintaka' >&2; exit 3")

	_, err := defaultRun(cmd)
	if err == nil {
		t.Fatal("defaultRun() expected error, got nil")
	}
	if !strings.Contains(err.Error(), "boom from mintaka") {
		t.Errorf("error = %q, want it to surface stderr", err.Error())
	}
	if !strings.Contains(err.Error(), "mintaka repo-version failed") {
		t.Errorf("error = %q, want mintaka prefix", err.Error())
	}
}

// TestDefaultRun_BinaryAbsent verifies the missing-binary case yields a clear,
// actionable error mentioning mintaka.
func TestDefaultRun_BinaryAbsent(t *testing.T) {
	cmd := exec.Command("mintaka-definitely-not-installed-xyz", "repo-version", "--json")

	_, err := defaultRun(cmd)
	if err == nil {
		t.Fatal("defaultRun() expected error for absent binary, got nil")
	}
	if !strings.Contains(err.Error(), "mintaka not found on PATH") {
		t.Errorf("error = %q, want 'mintaka not found on PATH'", err.Error())
	}
}

// TestVersion_Delegation verifies Version() reuses the runFn seam, invokes
// `mintaka version`, and parses the reported version.
func TestVersion_Delegation(t *testing.T) {
	c, captured := newStubClient(func(*exec.Cmd) ([]byte, error) {
		return []byte("mintaka version: 1.4.2\ncommit: abc123\nbuilt: 2026-01-02\n"), nil
	})

	got, err := c.Version()
	if err != nil {
		t.Fatalf("Version() error: %v", err)
	}
	if got != "1.4.2" {
		t.Errorf("Version() = %q, want %q", got, "1.4.2")
	}
	cmd := *captured
	if cmd == nil {
		t.Fatal("subprocess seam was not invoked")
	}
	if len(cmd.Args) < 2 || cmd.Args[len(cmd.Args)-1] != "version" {
		t.Errorf("cmd.Args = %v, want it to end with 'version'", cmd.Args)
	}
}

// TestVersion_RunError surfaces a subprocess failure verbatim.
func TestVersion_RunError(t *testing.T) {
	wantErr := errors.New("mintaka not found on PATH")
	c := &Client{runFn: func(*exec.Cmd) ([]byte, error) { return nil, wantErr }}
	if _, err := c.Version(); !errors.Is(err, wantErr) {
		t.Errorf("Version() error = %v, want %v", err, wantErr)
	}
}

func TestParseVersion(t *testing.T) {
	tests := []struct {
		name    string
		out     string
		want    string
		wantErr bool
	}{
		{name: "standard output", out: "mintaka version: 1.0.0\ncommit: x\nbuilt: y\n", want: "1.0.0"},
		{name: "v-prefixed", out: "mintaka version: v2.3.4\n", want: "v2.3.4"},
		{name: "prerelease", out: "mintaka version: 1.2.3-rc.1\n", want: "1.2.3-rc.1"},
		{name: "bare version fallback", out: "3.1.0\n", want: "3.1.0"},
		{name: "empty errors", out: "", wantErr: true},
		{name: "marker but empty value errors", out: "mintaka version:\n", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseVersion([]byte(tt.out))
			if tt.wantErr {
				if err == nil {
					t.Fatalf("parseVersion(%q) = %q, want error", tt.out, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("parseVersion(%q) error: %v", tt.out, err)
			}
			if got != tt.want {
				t.Errorf("parseVersion(%q) = %q, want %q", tt.out, got, tt.want)
			}
		})
	}
}

func TestMajorOf(t *testing.T) {
	tests := []struct {
		name    string
		version string
		want    int
		wantErr bool
	}{
		{name: "plain semver", version: "1.2.3", want: 1},
		{name: "v-prefixed", version: "v2.0.0", want: 2},
		{name: "prerelease", version: "1.0.0-rc.1", want: 1},
		{name: "build metadata", version: "3.0.0+build.5", want: 3},
		{name: "major only", version: "4", want: 4},
		{name: "whitespace", version: "  1.0.0  ", want: 1},
		{name: "dev build errors", version: "dev", wantErr: true},
		{name: "empty errors", version: "", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := MajorOf(tt.version)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("MajorOf(%q) = %d, want error", tt.version, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("MajorOf(%q) error: %v", tt.version, err)
			}
			if got != tt.want {
				t.Errorf("MajorOf(%q) = %d, want %d", tt.version, got, tt.want)
			}
		})
	}
}

// TestForwardRepoVersion_Passthrough verifies args are forwarded verbatim after
// the "repo-version" subcommand, the streams are wired onto the subprocess, and
// mintaka's exit code is returned unchanged.
func TestForwardRepoVersion_Passthrough(t *testing.T) {
	tests := []struct {
		name     string
		args     []string
		code     int
		wantArgs []string
	}{
		{
			name:     "no args",
			args:     nil,
			code:     0,
			wantArgs: []string{"mintaka", "repo-version"},
		},
		{
			name:     "flags forwarded verbatim",
			args:     []string{"--json", "--prerelease-name", "alpha"},
			code:     0,
			wantArgs: []string{"mintaka", "repo-version", "--json", "--prerelease-name", "alpha"},
		},
		{
			name:     "non-zero exit code propagated",
			args:     []string{"--json"},
			code:     7,
			wantArgs: []string{"mintaka", "repo-version", "--json"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var captured *exec.Cmd
			c := &Client{forwardFn: func(cmd *exec.Cmd) (int, error) {
				captured = cmd
				return tt.code, nil
			}}

			var out, errBuf bytes.Buffer
			code, err := c.ForwardRepoVersion(tt.args, Streams{Stdout: &out, Stderr: &errBuf})
			if err != nil {
				t.Fatalf("ForwardRepoVersion() error: %v", err)
			}
			if code != tt.code {
				t.Errorf("code = %d, want %d", code, tt.code)
			}
			if captured == nil {
				t.Fatal("subprocess seam was not invoked")
			}
			if strings.Join(captured.Args, " ") != strings.Join(tt.wantArgs, " ") {
				t.Errorf("cmd.Args = %v, want %v", captured.Args, tt.wantArgs)
			}
			if captured.Stdout != &out {
				t.Error("cmd.Stdout was not wired to the provided stream")
			}
			if captured.Stderr != &errBuf {
				t.Error("cmd.Stderr was not wired to the provided stream")
			}
		})
	}
}

// TestForwardRepoVersion_SpawnError surfaces a spawn failure to the caller with a
// non-zero code and the error intact.
func TestForwardRepoVersion_SpawnError(t *testing.T) {
	wantErr := errors.New("mintaka not found on PATH")
	c := &Client{forwardFn: func(*exec.Cmd) (int, error) { return 1, wantErr }}

	code, err := c.ForwardRepoVersion(nil, Streams{})
	if err == nil {
		t.Fatal("ForwardRepoVersion() expected error, got nil")
	}
	if !errors.Is(err, wantErr) {
		t.Errorf("error = %v, want %v", err, wantErr)
	}
	if code != 1 {
		t.Errorf("code = %d, want 1", code)
	}
}

// TestDefaultForward_ExitCodes exercises the real subprocess path: a clean run
// yields code 0, and a non-zero exit is returned as that code with a nil error
// (so the caller propagates the status rather than treating it as a failure).
func TestDefaultForward_ExitCodes(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("sh not available; skipping real-subprocess forward test")
	}

	tests := []struct {
		name     string
		script   string
		wantCode int
	}{
		{name: "clean exit", script: "exit 0", wantCode: 0},
		{name: "non-zero exit", script: "echo boom >&2; exit 5", wantCode: 5},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cmd := exec.Command("sh", "-c", tt.script)
			code, err := defaultForward(cmd)
			if err != nil {
				t.Fatalf("defaultForward() unexpected error: %v", err)
			}
			if code != tt.wantCode {
				t.Errorf("code = %d, want %d", code, tt.wantCode)
			}
		})
	}
}

// TestDefaultForward_BinaryAbsent verifies a missing binary yields a non-zero
// code and the shared actionable "mintaka not found on PATH" error.
func TestDefaultForward_BinaryAbsent(t *testing.T) {
	cmd := exec.Command("mintaka-definitely-not-installed-xyz", "repo-version")

	code, err := defaultForward(cmd)
	if err == nil {
		t.Fatal("defaultForward() expected error for absent binary, got nil")
	}
	if code != 1 {
		t.Errorf("code = %d, want 1", code)
	}
	if !strings.Contains(err.Error(), "mintaka not found on PATH") {
		t.Errorf("error = %q, want 'mintaka not found on PATH'", err.Error())
	}
	if !strings.Contains(err.Error(), "gol preflight") {
		t.Errorf("error = %q, want it to point at `gol preflight`", err.Error())
	}
}
