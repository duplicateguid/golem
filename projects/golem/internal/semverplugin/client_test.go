package semverplugin

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/cmdutil"
	"github.com/duplicateguid/golem/projects/golem/internal/plugin"
)

const stubVersion = "1.4.2"

// stubManifest is the manifest of a stand-in semver plugin.
const stubManifest = `apiVersion: golem.udit.ca/v2
name: semver
version: ` + stubVersion + `
golemMajor: 1
shortDescription: stand-in semver plugin
examples:
  - gol semver repo-version
command: ./bin/golem-semver
`

// installStub installs a stand-in plugin with the given manifest under a new
// plugin directory and returns that directory.
func installStub(t *testing.T, manifest string) string {
	t.Helper()
	pluginDir := t.TempDir()
	bin := filepath.Join(pluginDir, PluginName, "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "golem-semver"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pluginDir, PluginName, "plugin.yaml"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	return pluginDir
}

// stubClient returns a Client for an installed stand-in plugin whose subprocess
// seam is run, and a pointer to the last command it was given.
func stubClient(t *testing.T, run func(cmd *exec.Cmd) ([]byte, error)) (*Client, **exec.Cmd) {
	t.Helper()
	pluginDir := installStub(t, stubManifest)
	var captured *exec.Cmd
	c := &Client{
		pluginDirFn: func() string { return pluginDir },
		runFn: func(cmd *exec.Cmd) ([]byte, error) {
			captured = cmd
			return run(cmd)
		},
	}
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
			stdout:      `{"version_tag":"1.2.3","base_version":"1.2.3","is_release":true}`,
			wantTag:     "1.2.3",
			wantBase:    "1.2.3",
			wantRelease: true,
		},
		{
			name:     "prerelease with extra fields ignored",
			opts:     Options{PrereleaseName: "alpha"},
			stdout:   `{"version_tag":"1.2.3-alpha.5.h3b51683d","base_version":"1.2.3","is_release":false,"major":1,"name":"alpha"}`,
			wantTag:  "1.2.3-alpha.5.h3b51683d",
			wantBase: "1.2.3",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, captured := stubClient(t, func(*exec.Cmd) ([]byte, error) {
				return []byte(tt.stdout), nil
			})

			got, err := c.RepoVersion("/work/dir", tt.opts)
			if err != nil {
				t.Fatalf("RepoVersion() error: %v", err)
			}
			if got.VersionTag != tt.wantTag || got.BaseVersion != tt.wantBase || got.IsRelease != tt.wantRelease {
				t.Errorf("RepoVersion() = %+v, want %q %q %v", got, tt.wantTag, tt.wantBase, tt.wantRelease)
			}
			cmd := *captured
			if cmd == nil {
				t.Fatal("subprocess seam was not invoked")
			}
			if cmd.Dir != "/work/dir" {
				t.Errorf("cmd.Dir = %q, want %q", cmd.Dir, "/work/dir")
			}
			if base := filepath.Base(cmd.Path); base != "golem-semver" {
				t.Errorf("cmd.Path = %q, want the plugin binary", cmd.Path)
			}
			// The stand-in is a legacy install, migrated into the store.
			dirVar := "GOLEM_PLUGIN_DIR=" + filepath.Join(plugin.StoreDirFor(c.pluginDirFn()), PluginName, stubVersion)
			if !slices.Contains(cmd.Env, dirVar) {
				t.Errorf("cmd.Env does not hold %q", dirVar)
			}
		})
	}
}

func TestRepoVersionArgs(t *testing.T) {
	tests := []struct {
		name string
		opts Options
		want string
	}{
		{name: "defaults", want: "repo-version --json"},
		{name: "prerelease name", opts: Options{PrereleaseName: "beta"}, want: "repo-version --json --prerelease-name beta"},
		{name: "create tag", opts: Options{CreateTag: true}, want: "repo-version --json --tag"},
		{
			name: "prerelease and tag",
			opts: Options{PrereleaseName: "rc", CreateTag: true},
			want: "repo-version --json --prerelease-name rc --tag",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := strings.Join(repoVersionArgs(tt.opts), " "); got != tt.want {
				t.Errorf("repoVersionArgs() = %q, want %q", got, tt.want)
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
		{name: "invalid json", stdout: "not json", wantSub: "parsing " + ToolName + " output"},
		{name: "empty version tag", stdout: `{"base_version":"1.2.3","is_release":true}`, wantSub: "no version_tag"},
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

// TestRepoVersion_RunError verifies a subprocess failure is surfaced to the
// caller rather than swallowed.
func TestRepoVersion_RunError(t *testing.T) {
	wantErr := errors.New("reading version.yaml: no such file")
	c, _ := stubClient(t, func(*exec.Cmd) ([]byte, error) { return nil, wantErr })

	if _, err := c.RepoVersion(t.TempDir(), Options{}); !errors.Is(err, wantErr) {
		t.Errorf("RepoVersion() error = %v, want %v", err, wantErr)
	}
}

// TestDefaultRun_NonZeroExit exercises the real subprocess path: a command that
// writes to stderr and exits non-zero must have its stderr surfaced.
func TestDefaultRun_NonZeroExit(t *testing.T) {
	_, err := defaultRun(exec.Command("sh", "-c", "echo 'boom from the plugin' >&2; exit 3"))
	if err == nil {
		t.Fatal("defaultRun() expected error, got nil")
	}
	for _, want := range []string{"boom from the plugin", failedMessage} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error = %q, want substring %q", err.Error(), want)
		}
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
			if (err != nil) != tt.wantErr {
				t.Fatalf("MajorOf(%q) error = %v, wantErr %v", tt.version, err, tt.wantErr)
			}
			if got != tt.want {
				t.Errorf("MajorOf(%q) = %d, want %d", tt.version, got, tt.want)
			}
		})
	}
}

// TestForwardRepoVersion_Passthrough verifies args are forwarded verbatim after
// the "repo-version" subcommand, the streams are wired onto the subprocess, and
// the exit code is returned unchanged.
func TestForwardRepoVersion_Passthrough(t *testing.T) {
	tests := []struct {
		name     string
		args     []string
		code     int
		wantArgs string
	}{
		{name: "no args", wantArgs: "repo-version"},
		{
			name:     "flags forwarded verbatim",
			args:     []string{"--json", "--prerelease-name", "alpha"},
			wantArgs: "repo-version --json --prerelease-name alpha",
		},
		{name: "non-zero exit code propagated", args: []string{"--json"}, code: 7, wantArgs: "repo-version --json"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, _ := stubClient(t, nil)
			var captured *exec.Cmd
			c.forwardFn = func(cmd *exec.Cmd) (int, error) {
				captured = cmd
				return tt.code, nil
			}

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
			if got := strings.Join(captured.Args[1:], " "); got != tt.wantArgs {
				t.Errorf("args = %q, want %q", got, tt.wantArgs)
			}
			if captured.Stdout != &out || captured.Stderr != &errBuf {
				t.Error("the provided streams were not wired to the subprocess")
			}
		})
	}
}

// TestForwardRepoVersion_SpawnError surfaces a spawn failure to the caller with a
// non-zero code and the error intact.
func TestForwardRepoVersion_SpawnError(t *testing.T) {
	wantErr := errors.New("exec format error")
	c, _ := stubClient(t, nil)
	c.forwardFn = func(*exec.Cmd) (int, error) { return 1, wantErr }

	code, err := c.ForwardRepoVersion(nil, Streams{})
	if !errors.Is(err, wantErr) || code != 1 {
		t.Errorf("ForwardRepoVersion() = %d, %v; want 1, %v", code, err, wantErr)
	}
}

// TestDefaultForward_ExitCodes exercises the real subprocess path: a clean run
// yields code 0, and a non-zero exit is returned as that code with a nil error.
func TestDefaultForward_ExitCodes(t *testing.T) {
	tests := []struct {
		name     string
		script   string
		wantCode int
	}{
		{name: "clean exit", script: "exit 0"},
		{name: "non-zero exit", script: "echo boom >&2; exit 5", wantCode: 5},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, err := defaultForward(exec.Command("sh", "-c", tt.script))
			if err != nil {
				t.Fatalf("defaultForward() unexpected error: %v", err)
			}
			if code != tt.wantCode {
				t.Errorf("code = %d, want %d", code, tt.wantCode)
			}
		})
	}
}

// TestDefaultForward_SpawnFailure verifies a binary that cannot be started
// yields a non-zero code and an error naming the delegated command.
func TestDefaultForward_SpawnFailure(t *testing.T) {
	code, err := defaultForward(exec.Command(filepath.Join(t.TempDir(), "absent")))
	if err == nil || code != 1 {
		t.Fatalf("defaultForward() = %d, %v; want 1 and an error", code, err)
	}
	if !strings.Contains(err.Error(), "running "+ToolName) {
		t.Errorf("error = %q, want it to name %q", err.Error(), ToolName)
	}
}

func TestFind(t *testing.T) {
	tests := []struct {
		name      string
		pluginDir func(t *testing.T) string
		wantSub   string
	}{
		{name: "installed", pluginDir: func(t *testing.T) string { return installStub(t, stubManifest) }},
		{name: "no plugin directory", pluginDir: func(*testing.T) string { return "" }, wantSub: InstallHint},
		{name: "absent", pluginDir: func(t *testing.T) string { return t.TempDir() }, wantSub: InstallHint},
		{
			name:      "broken manifest",
			pluginDir: func(t *testing.T) string { return installStub(t, "name: [") },
			wantSub:   "--force",
		},
		{
			name:      "disabled",
			pluginDir: func(t *testing.T) string { return installStub(t, stubManifest+"enabled: false\n") },
			wantSub:   "gol plugin enable semver",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			version, err := InstalledVersion(tt.pluginDir(t))
			if tt.wantSub == "" {
				if err != nil || version != stubVersion {
					t.Fatalf("InstalledVersion() = %q, %v; want %q", version, err, stubVersion)
				}
				return
			}
			if !errors.Is(err, ErrNotInstalled) || !strings.Contains(err.Error(), tt.wantSub) {
				t.Errorf("InstalledVersion() error = %v, want ErrNotInstalled with %q", err, tt.wantSub)
			}
		})
	}
}

// TestFind_LockErrorsPassThrough: a workspace lock that refuses the plugin is
// reported as it is, with the integrity exit code and no advice to reinstall
// with --force, which would not change what the lock says.
func TestFind_LockErrorsPassThrough(t *testing.T) {
	for _, kind := range []error{plugin.ErrLockMissingVersion, plugin.ErrLockMismatch, plugin.ErrLockStale} {
		t.Run(kind.Error(), func(t *testing.T) {
			orig := locateFn
			locateFn = func(string, string) (plugin.Located, error) {
				return plugin.Located{}, fmt.Errorf("semver is locked: %w; run `gol plugin sync`", kind)
			}
			t.Cleanup(func() { locateFn = orig })

			_, err := Find(t.TempDir())
			var exitErr *cmdutil.ExitError
			if !errors.As(err, &exitErr) || exitErr.Code != cmdutil.ExitIntegrity || !errors.Is(err, kind) {
				t.Fatalf("Find = %v, want the lock error with exit %d", err, cmdutil.ExitIntegrity)
			}
			if strings.Contains(err.Error(), "--force") || errors.Is(err, ErrNotInstalled) {
				t.Errorf("err = %q, want no reinstall advice", err)
			}
		})
	}
}

// TestClient_NotInstalled verifies neither way of running the plugin starts a
// process when it is absent.
func TestClient_NotInstalled(t *testing.T) {
	c := &Client{pluginDirFn: func() string { return t.TempDir() }}

	if _, err := c.RepoVersion(t.TempDir(), Options{}); !errors.Is(err, ErrNotInstalled) {
		t.Errorf("RepoVersion() error = %v, want ErrNotInstalled", err)
	}
	if code, err := c.ForwardRepoVersion(nil, Streams{}); !errors.Is(err, ErrNotInstalled) || code != 1 {
		t.Errorf("ForwardRepoVersion() = %d, %v; want 1, ErrNotInstalled", code, err)
	}
}
