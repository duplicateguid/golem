package sudoutil

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"reflect"
	"strings"
	"testing"
)

type recordedCommand struct {
	name   string
	args   []string
	stdin  io.Reader
	stdout io.Writer
	stderr io.Writer
}

type sudoFakes struct {
	commands  []recordedCommand
	stdin     io.Reader
	stderrOut string
}

func withSudoFakes(t *testing.T, euid int, tty bool, useSudo bool, runErr error, stderrOut string) *sudoFakes {
	t.Helper()
	origEUID := geteuidFn
	origTTY := stdinIsTTYFn
	origUseSudo := useSudoFn
	origRun := runCommandFn
	origStdin := stdinReaderFn
	fakes := &sudoFakes{stdin: strings.NewReader("stdin"), stderrOut: stderrOut}

	geteuidFn = func() int { return euid }
	stdinIsTTYFn = func() bool { return tty }
	useSudoFn = func() bool { return useSudo }
	stdinReaderFn = func() io.Reader { return fakes.stdin }
	runCommandFn = func(invocation commandInvocation) error {
		fakes.commands = append(fakes.commands, recordedCommand{
			name:   invocation.Name,
			args:   append([]string{}, invocation.Args...),
			stdin:  invocation.Stdin,
			stdout: invocation.Stdout,
			stderr: invocation.Stderr,
		})
		if invocation.Stdout != nil && invocation.Stdout != os.Stdout {
			_, _ = invocation.Stdout.Write([]byte("stdout"))
		}
		if invocation.Stderr != nil && invocation.Stderr != os.Stderr {
			output := fakes.stderrOut
			if output == "" {
				output = "stderr"
			}
			_, _ = invocation.Stderr.Write([]byte(output))
		}
		return runErr
	}

	t.Cleanup(func() {
		geteuidFn = origEUID
		stdinIsTTYFn = origTTY
		useSudoFn = origUseSudo
		runCommandFn = origRun
		stdinReaderFn = origStdin
	})
	return fakes
}

func TestRun(t *testing.T) {
	tests := []struct {
		name        string
		euid        int
		tty         bool
		useSudo     bool
		runErr      error
		stderrOut   string
		wantName    string
		wantArgs    []string
		wantErrSub  string
		avoidErrSub string
		wantRawErr  bool
	}{
		{
			name:     "root runs command without sudo",
			euid:     0,
			tty:      false,
			useSudo:  true,
			wantName: "install",
			wantArgs: []string{"-m", "755"},
		},
		{
			name:     "no tty uses non-interactive sudo",
			euid:     1000,
			tty:      false,
			useSudo:  true,
			wantName: "sudo",
			wantArgs: []string{"-n", "install", "-m", "755"},
		},
		{
			name:       "no tty sudo auth failure is actionable",
			euid:       1000,
			tty:        false,
			useSudo:    true,
			runErr:     errors.New("sudo password required"),
			stderrOut:  "sudo: a password is required",
			wantName:   "sudo",
			wantArgs:   []string{"-n", "install", "-m", "755"},
			wantErrSub: "run `sudo -v` first",
		},
		{
			name:        "no tty command failure returns raw error",
			euid:        1000,
			tty:         false,
			useSudo:     true,
			runErr:      errors.New("exit status 1"),
			stderrOut:   "install: cannot create regular file: Permission denied",
			wantName:    "sudo",
			wantArgs:    []string{"-n", "install", "-m", "755"},
			avoidErrSub: "run `sudo -v` first",
			wantRawErr:  true,
		},
		{
			name:        "no tty sudo missing returns raw error",
			euid:        1000,
			tty:         false,
			useSudo:     true,
			runErr:      fmt.Errorf("sudo lookup failed: %w", exec.ErrNotFound),
			stderrOut:   "sudo: a password is required",
			wantName:    "sudo",
			wantArgs:    []string{"-n", "install", "-m", "755"},
			avoidErrSub: "run `sudo -v` first",
			wantRawErr:  true,
		},
		{
			name:     "opt out skips sudo",
			euid:     1000,
			tty:      false,
			useSudo:  false,
			wantName: "install",
			wantArgs: []string{"-m", "755"},
		},
		{
			name:     "interactive tty allows sudo prompt",
			euid:     1000,
			tty:      true,
			useSudo:  true,
			wantName: "sudo",
			wantArgs: []string{"install", "-m", "755"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fakes := withSudoFakes(t, tt.euid, tt.tty, tt.useSudo, tt.runErr, tt.stderrOut)
			err := RunWithStderr(io.Discard, "install", "-m", "755")
			if tt.wantErrSub == "" && tt.avoidErrSub == "" && !tt.wantRawErr && err != nil {
				t.Fatalf("RunWithStderr() unexpected error: %v", err)
			}
			if tt.wantErrSub != "" {
				if err == nil {
					t.Fatal("RunWithStderr() expected error")
				}
				if !strings.Contains(err.Error(), tt.wantErrSub) {
					t.Fatalf("error = %q, want substring %q", err.Error(), tt.wantErrSub)
				}
			}
			if tt.avoidErrSub != "" {
				if err == nil {
					t.Fatal("RunWithStderr() expected error")
				}
				if strings.Contains(err.Error(), tt.avoidErrSub) {
					t.Fatalf("error = %q, did not want substring %q", err.Error(), tt.avoidErrSub)
				}
			}
			if tt.wantRawErr && err != tt.runErr {
				t.Fatalf("RunWithStderr() error = %v, want raw error %v", err, tt.runErr)
			}
			if len(fakes.commands) != 1 {
				t.Fatalf("command count = %d, want 1", len(fakes.commands))
			}
			got := fakes.commands[0]
			if got.name != tt.wantName {
				t.Errorf("command name = %q, want %q", got.name, tt.wantName)
			}
			if !reflect.DeepEqual(got.args, tt.wantArgs) {
				t.Errorf("command args = %v, want %v", got.args, tt.wantArgs)
			}
			if got.stdin == nil {
				t.Fatal("command stdin is nil")
			}
			if got.stdin != fakes.stdin {
				t.Errorf("command stdin = %p, want sentinel %p", got.stdin, fakes.stdin)
			}
			if got.stdout != os.Stdout {
				t.Fatalf("command stdout = %p, want os.Stdout %p", got.stdout, os.Stdout)
			}
		})
	}
}

func TestPassthroughHelpersWireOutput(t *testing.T) {
	stderr := &strings.Builder{}
	tests := []struct {
		name       string
		run        func() error
		wantStderr io.Writer
	}{
		{
			name:       "Run",
			run:        func() error { return Run("install", "-m", "755") },
			wantStderr: os.Stderr,
		},
		{
			name:       "RunWithStderr",
			run:        func() error { return RunWithStderr(stderr, "install", "-m", "755") },
			wantStderr: stderr,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fakes := withSudoFakes(t, 0, false, true, nil, "")
			if err := tt.run(); err != nil {
				t.Fatalf("%s() unexpected error: %v", tt.name, err)
			}
			if len(fakes.commands) != 1 {
				t.Fatalf("command count = %d, want 1", len(fakes.commands))
			}
			got := fakes.commands[0]
			if got.stdout != os.Stdout {
				t.Fatalf("command stdout = %p, want os.Stdout %p", got.stdout, os.Stdout)
			}
			if got.stderr != tt.wantStderr {
				t.Fatalf("command stderr = %p, want %p", got.stderr, tt.wantStderr)
			}
		})
	}
}

func TestOutputCapturesCombinedOutput(t *testing.T) {
	_ = withSudoFakes(t, 1000, false, true, nil, "")
	out, err := Output("apt-get", "install")
	if err != nil {
		t.Fatalf("Output() unexpected error: %v", err)
	}
	if out != "stdoutstderr" {
		t.Fatalf("Output() = %q, want combined output", out)
	}
}

func TestAvailable(t *testing.T) {
	tests := []struct {
		name    string
		euid    int
		useSudo bool
		lookErr error
		want    bool
	}{
		{name: "root", euid: 0, useSudo: true, want: true},
		{name: "opt out", euid: 1000, useSudo: false, want: true},
		{name: "sudo found", euid: 1000, useSudo: true, want: true},
		{name: "sudo missing", euid: 1000, useSudo: true, lookErr: errors.New("missing"), want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			origEUID := geteuidFn
			origUseSudo := useSudoFn
			origLookPath := lookPathFn
			geteuidFn = func() int { return tt.euid }
			useSudoFn = func() bool { return tt.useSudo }
			lookPathFn = func(string) (string, error) { return "/usr/bin/sudo", tt.lookErr }
			t.Cleanup(func() {
				geteuidFn = origEUID
				useSudoFn = origUseSudo
				lookPathFn = origLookPath
			})
			if got := Available(); got != tt.want {
				t.Fatalf("Available() = %v, want %v", got, tt.want)
			}
		})
	}
}

// TestSetNeverPrompt_ForcesNonInteractiveSudoOnATTY covers the `--non-interactive`
// contract: a privileged step must fail fast rather than block on a password
// prompt, even when stdin happens to be a terminal.
func TestSetNeverPrompt_ForcesNonInteractiveSudoOnATTY(t *testing.T) {
	tests := []struct {
		name        string
		neverPrompt bool
		wantArgs    []string
	}{
		{"prompting allowed", false, []string{"install", "-m", "755"}},
		{"prompting forbidden", true, []string{"-n", "install", "-m", "755"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			origEuid, origSudo, origTTY := geteuidFn, useSudoFn, stdinIsTTYFn
			geteuidFn = func() int { return 1000 }
			useSudoFn = func() bool { return true }
			stdinIsTTYFn = func() bool { return true }
			t.Cleanup(func() {
				geteuidFn, useSudoFn, stdinIsTTYFn = origEuid, origSudo, origTTY
				SetNeverPrompt(false)
			})

			SetNeverPrompt(tt.neverPrompt)

			inv, nonInteractive := buildInvocation([]string{"install", "-m", "755"}, nil, nil)
			if inv.Name != "sudo" {
				t.Fatalf("Name = %q, want sudo", inv.Name)
			}
			if nonInteractive != tt.neverPrompt {
				t.Errorf("nonInteractive = %v, want %v", nonInteractive, tt.neverPrompt)
			}
			if strings.Join(inv.Args, " ") != strings.Join(tt.wantArgs, " ") {
				t.Errorf("Args = %v, want %v", inv.Args, tt.wantArgs)
			}
		})
	}
}
