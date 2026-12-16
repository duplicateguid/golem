package skills

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// errHome is the sentinel returned by a home-directory lookup that fails.
var errHome = errors.New("no home directory")

// withFailingHomeDir points homeDir at a failing lookup for the test's duration.
func withFailingHomeDir(t *testing.T) {
	t.Helper()

	orig := homeDir
	t.Cleanup(func() { homeDir = orig })
	homeDir = func() (string, error) { return "", errHome }
}

// withHomeDir points homeDir at dir for the test's duration.
func withHomeDir(t *testing.T, dir string) {
	t.Helper()

	orig := homeDir
	t.Cleanup(func() { homeDir = orig })
	homeDir = func() (string, error) { return dir, nil }
}

// withStubbedCommands replaces the exec seams for the test's duration. Any tool
// name is resolved to itself unless it appears in missing.
func withStubbedCommands(t *testing.T, run func(name string, args ...string) (string, error), missing ...string) {
	t.Helper()

	origExec, origLook := execCommand, lookPathFn
	t.Cleanup(func() { execCommand, lookPathFn = origExec, origLook })

	absent := map[string]bool{}
	for _, m := range missing {
		absent[m] = true
	}
	lookPathFn = func(file string) (string, error) {
		if absent[file] {
			return "", fmt.Errorf("%s not found", file)
		}
		return "/usr/bin/" + file, nil
	}
	execCommand = run
}

func TestHomeDirFailurePropagates(t *testing.T) {
	tests := []struct {
		name string
		call func() error
	}{
		{
			name: "copilotDir",
			call: func() error { _, err := copilotDir(); return err },
		},
		{
			name: "marketplaceCloneDir",
			call: func() error { _, err := marketplaceCloneDir(); return err },
		},
		{
			name: "RegisterMarketplace",
			call: func() error { _, err := RegisterMarketplace(); return err },
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			withFailingHomeDir(t)

			err := tt.call()
			if err == nil {
				t.Fatal("expected an error when the home directory cannot be determined, got nil")
			}
			if !errors.Is(err, errHome) {
				t.Errorf("error = %v, want it to wrap %v", err, errHome)
			}
		})
	}
}

func TestRunCommandOutput(t *testing.T) {
	tests := []struct {
		name    string
		cmd     string
		args    []string
		want    string
		wantErr bool
	}{
		{name: "captures trimmed stdout", cmd: "echo", args: []string{"hello"}, want: "hello"},
		{name: "captures stderr too", cmd: "sh", args: []string{"-c", "echo oops 1>&2; exit 1"}, want: "oops", wantErr: true},
		{name: "missing binary errors", cmd: "/nonexistent/skills/binary", want: "", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out, err := runCommandOutput(tt.cmd, tt.args...)

			if tt.wantErr && err == nil {
				t.Fatal("expected an error, got nil")
			}
			if !tt.wantErr && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if out != tt.want {
				t.Errorf("output = %q, want %q", out, tt.want)
			}
		})
	}
}

func TestRegisterMarketplace_Failures(t *testing.T) {
	tests := []struct {
		name string
		// prepare seeds the clone directory before the call.
		prepare    func(t *testing.T, cloneDir string)
		run        func(name string, args ...string) (string, error)
		wantErr    string
		wantNotErr bool
		wantMsg    string
	}{
		{
			name: "clone failure aborts registration",
			run: func(name string, _ ...string) (string, error) {
				if name == "/usr/bin/gh" {
					return "auth required", errors.New("exit status 1")
				}
				return "", nil
			},
			wantErr: "cloning marketplace repo",
		},
		{
			name: "unexpected registration failure is returned",
			run: func(name string, args ...string) (string, error) {
				if len(args) > 0 && args[0] == "plugin" {
					return "boom", errors.New("exit status 1")
				}
				_ = name
				return "", nil
			},
			wantErr: "registering marketplace",
		},
		{
			name: "failed git pull falls back to the existing clone",
			prepare: func(t *testing.T, cloneDir string) {
				t.Helper()
				if err := os.MkdirAll(filepath.Join(cloneDir, ".git"), 0755); err != nil {
					t.Fatalf("seeding clone dir: %v", err)
				}
			},
			run: func(name string, _ ...string) (string, error) {
				if name == "git" {
					return "detached head", errors.New("exit status 1")
				}
				return "", nil
			},
			wantNotErr: true,
			wantMsg:    "Could not update marketplace repo",
		},
		{
			name: "stale clone directory is removed and re-cloned",
			prepare: func(t *testing.T, cloneDir string) {
				t.Helper()
				if err := os.MkdirAll(cloneDir, 0755); err != nil {
					t.Fatalf("seeding clone dir: %v", err)
				}
			},
			run: func(name string, _ ...string) (string, error) {
				if name == "/usr/bin/gh" {
					return "network unreachable", errors.New("exit status 1")
				}
				return "", nil
			},
			wantErr: "cloning marketplace repo",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			home := t.TempDir()
			withHomeDir(t, home)
			withStubbedCommands(t, tt.run)

			if tt.prepare != nil {
				tt.prepare(t, filepath.Join(home, defaultCopilotDir, marketplacesSubdir, marketplaceName()))
			}

			msgs, err := RegisterMarketplace()

			if tt.wantNotErr {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				if !strings.Contains(strings.Join(msgs, "\n"), tt.wantMsg) {
					t.Errorf("messages = %q, want them to contain %q", msgs, tt.wantMsg)
				}
				return
			}

			if err == nil {
				t.Fatal("expected an error, got nil")
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("error = %q, want it to contain %q", err, tt.wantErr)
			}
		})
	}
}

func TestCloneOrUpdateMarketplace_UncreatableParent(t *testing.T) {
	// A regular file where the marketplaces directory should be makes MkdirAll
	// fail, which must surface rather than being silently ignored.
	root := t.TempDir()
	blocker := filepath.Join(root, "marketplaces")
	if err := os.WriteFile(blocker, []byte("not a directory"), 0644); err != nil {
		t.Fatalf("seeding blocker file: %v", err)
	}

	withStubbedCommands(t, func(string, ...string) (string, error) { return "", nil })

	_, err := cloneOrUpdateMarketplace("/usr/bin/gh", filepath.Join(blocker, "orion-skills"))
	if err == nil {
		t.Fatal("expected an error when the parent directory cannot be created, got nil")
	}
	if !strings.Contains(err.Error(), "creating marketplace directory") {
		t.Errorf("error = %q, want it to contain %q", err, "creating marketplace directory")
	}
}
