package sudoutil

import (
	"bytes"
	"errors"
	"io"
	"os"
	"os/exec"
	"strings"
	"testing"
)

// TestBuildInvocationUsesDefaultStdin exercises the default stdinReaderFn
// closure (the one wired at package init) by leaving it unswapped. It proves the
// closure returns os.Stdin.
func TestBuildInvocationUsesDefaultStdin(t *testing.T) {
	origEUID := geteuidFn
	origUseSudo := useSudoFn
	geteuidFn = func() int { return 0 }
	useSudoFn = func() bool { return true }
	t.Cleanup(func() {
		geteuidFn = origEUID
		useSudoFn = origUseSudo
	})

	inv, nonInteractive := buildInvocation([]string{"echo"}, io.Discard, io.Discard)
	if nonInteractive {
		t.Fatal("root invocation should not be non-interactive")
	}
	if inv.Stdin != os.Stdin {
		t.Errorf("stdin = %v, want os.Stdin from default stdinReaderFn", inv.Stdin)
	}
}

// TestRunRejectsEmptyArgs covers the empty-args guard in run().
func TestRunRejectsEmptyArgs(t *testing.T) {
	err := run(nil, io.Discard, io.Discard)
	if err == nil {
		t.Fatal("run(nil) expected an error")
	}
	if !strings.Contains(err.Error(), "at least one argument") {
		t.Errorf("error = %q, want substring %q", err.Error(), "at least one argument")
	}
}

// TestRunInteractiveCommandError covers the interactive (tty) path returning the
// raw command error.
func TestRunInteractiveCommandError(t *testing.T) {
	sentinel := errors.New("interactive boom")
	fakes := withSudoFakes(t, 1000, true, true, sentinel, "")

	err := RunWithStderr(io.Discard, "install", "-m", "755")
	if err != sentinel {
		t.Fatalf("RunWithStderr() error = %v, want raw sentinel %v", err, sentinel)
	}
	if len(fakes.commands) != 1 {
		t.Fatalf("command count = %d, want 1", len(fakes.commands))
	}
	if fakes.commands[0].name != "sudo" {
		t.Errorf("command name = %q, want sudo", fakes.commands[0].name)
	}
}

// TestRunNonInteractiveNilStderr covers runNonInteractive's else branch, where a
// nil stderr writer is replaced by the internal captured buffer.
func TestRunNonInteractiveNilStderr(t *testing.T) {
	_ = withSudoFakes(t, 1000, false, true, nil, "")
	if err := run([]string{"install"}, io.Discard, nil); err != nil {
		t.Fatalf("run() with nil stderr unexpected error: %v", err)
	}
}

// TestDefaultRunCommandExecutes covers the real defaultRunCommand exec path with
// a benign command so no seam is required.
func TestDefaultRunCommandExecutes(t *testing.T) {
	path, err := exec.LookPath("true")
	if err != nil {
		t.Skip("true binary not available; skipping real-subprocess test")
	}
	var out bytes.Buffer
	inv := commandInvocation{Name: path, Stdout: &out, Stderr: &out}
	if err := defaultRunCommand(inv); err != nil {
		t.Fatalf("defaultRunCommand() error: %v", err)
	}
}

// TestStdinIsTTY covers the real isatty-backed stdinIsTTY helper. In the test
// harness stdin is not a terminal, so it returns false, but the body executes.
func TestStdinIsTTY(t *testing.T) {
	if stdinIsTTY() {
		t.Log("stdin reported as TTY; body still exercised")
	}
}
