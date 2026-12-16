// Package sudoutil centralizes local privilege escalation for golem-issued
// commands so automated runs never block on a sudo password prompt.
package sudoutil

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"

	"github.com/duplicateguid/golem/projects/golem/internal/config"
	"github.com/mattn/go-isatty"
)

const nonInteractiveSudoMessage = "sudo password required but no TTY is available (non-interactive run); run `sudo -v` first to prime credentials, or re-run with --no-sudo and manage privileges yourself"

var sudoAuthMarkers = []string{
	"a password is required",
	"a terminal is required",
	"no tty present",
	"no askpass",
	"sorry, try again",
}

type commandInvocation struct {
	Name   string
	Args   []string
	Stdin  io.Reader
	Stdout io.Writer
	Stderr io.Writer
}

type commandRunner func(commandInvocation) error

var (
	geteuidFn                   = os.Geteuid
	stdinIsTTYFn                = stdinIsTTY
	useSudoFn                   = config.UseSudo
	lookPathFn                  = exec.LookPath
	runCommandFn  commandRunner = defaultRunCommand
	stdinReaderFn               = func() io.Reader { return os.Stdin }
)

// Available reports whether sudoutil can run privileged commands in the
// current configuration. It is true when already root, when sudo is opted out,
// or when the sudo binary is available on PATH.
func Available() bool {
	if geteuidFn() == 0 || !useSudoFn() {
		return true
	}
	_, err := lookPathFn("sudo")
	return err == nil
}

// neverPrompt forces `sudo -n` even when stdin is a terminal.
var neverPrompt atomic.Bool

// SetNeverPrompt declares that this process must not block on a sudo password
// prompt, as `--non-interactive` does. Without it a privileged step still
// prompts whenever stdin happens to be a TTY, which is exactly the hang that
// flag exists to prevent; with it, a missing credential fails fast with the
// usual `sudo -v` guidance instead.
//
// This is process-wide state on purpose. Whether prompting is permitted is a
// property of how the CLI was invoked, not of any one privileged call, and
// sudoutil already resolves the comparable `use-sudo` decision globally.
func SetNeverPrompt(v bool) { neverPrompt.Store(v) }

// NeverPrompt reports the current setting, so callers that sequence privileged
// work can assert prompting was disabled before they reached it.
func NeverPrompt() bool { return neverPrompt.Load() }

// Run executes args with appropriate sudo handling and streams stderr to the
// process stderr.
func Run(args ...string) error {
	return RunWithStderr(os.Stderr, args...)
}

// RunWithStderr executes args with appropriate sudo handling and streams stderr
// to the supplied writer.
func RunWithStderr(stderr io.Writer, args ...string) error {
	return run(args, os.Stdout, stderr)
}

// Output executes args with appropriate sudo handling and returns combined
// stdout/stderr output.
func Output(args ...string) (string, error) {
	var buf bytes.Buffer
	err := run(args, &buf, &buf)
	return strings.TrimSpace(buf.String()), err
}

func run(args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		return fmt.Errorf("sudo command requires at least one argument")
	}
	invocation, nonInteractive := buildInvocation(args, stdout, stderr)
	if nonInteractive {
		return runNonInteractive(invocation, stderr)
	}
	if err := runCommandFn(invocation); err != nil {
		return err
	}
	return nil
}

func runNonInteractive(invocation commandInvocation, stderr io.Writer) error {
	var capturedStderr bytes.Buffer
	if stderr != nil {
		invocation.Stderr = io.MultiWriter(stderr, &capturedStderr)
	} else {
		invocation.Stderr = &capturedStderr
	}

	err := runCommandFn(invocation)
	if err == nil {
		return nil
	}
	if isSudoAuthFailure(err, capturedStderr.String()) {
		return fmt.Errorf("%s: %w", nonInteractiveSudoMessage, err)
	}
	return err
}

func isSudoAuthFailure(err error, capturedStderr string) bool {
	if errors.Is(err, exec.ErrNotFound) {
		return false
	}
	lowerStderr := strings.ToLower(capturedStderr)
	for _, marker := range sudoAuthMarkers {
		if strings.Contains(lowerStderr, marker) {
			return true
		}
	}
	return false
}

func buildInvocation(args []string, stdout, stderr io.Writer) (commandInvocation, bool) {
	if geteuidFn() == 0 || !useSudoFn() {
		return commandInvocation{Name: args[0], Args: args[1:], Stdin: stdinReaderFn(), Stdout: stdout, Stderr: stderr}, false
	}
	if stdinIsTTYFn() && !neverPrompt.Load() {
		return commandInvocation{Name: "sudo", Args: args, Stdin: stdinReaderFn(), Stdout: stdout, Stderr: stderr}, false
	}
	sudoArgs := append([]string{"-n"}, args...)
	return commandInvocation{Name: "sudo", Args: sudoArgs, Stdin: stdinReaderFn(), Stdout: stdout, Stderr: stderr}, true
}

func defaultRunCommand(invocation commandInvocation) error {
	cmd := exec.Command(invocation.Name, invocation.Args...)
	cmd.Stdin = invocation.Stdin
	cmd.Stdout = invocation.Stdout
	cmd.Stderr = invocation.Stderr
	return cmd.Run()
}

func stdinIsTTY() bool {
	return isatty.IsTerminal(os.Stdin.Fd()) || isatty.IsCygwinTerminal(os.Stdin.Fd())
}
