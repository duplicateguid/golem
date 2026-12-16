// Package sys holds the process seams: every external program the plugin runs
// (aqua, the aqua installer, gh, golem) goes through a [Runner], so tests
// substitute a fake and never touch the network or a real binary.
package sys

import (
	"context"
	"io"
	"os"
	"os/exec"
	"strings"

	"golang.org/x/term"
)

// Command is one program invocation.
type Command struct {
	// Name is the program, resolved on PATH when it has no separator.
	Name string
	// Args are the arguments after the program name.
	Args []string
	// Env is the full environment; nil inherits the current process's.
	Env []string
	// Stdout and Stderr receive the output; nil discards it.
	Stdout io.Writer
	Stderr io.Writer
}

// Runner runs commands.
type Runner interface {
	Run(ctx context.Context, c Command) error
}

// ExecRunner runs commands as real subprocesses.
type ExecRunner struct{}

// Run executes c and waits for it.
func (ExecRunner) Run(ctx context.Context, c Command) error {
	cmd := exec.CommandContext(ctx, c.Name, c.Args...)
	cmd.Env = c.Env
	cmd.Stdout = c.Stdout
	cmd.Stderr = c.Stderr
	return cmd.Run()
}

// Env is the environment the plugin reads, behind a seam.
type Env struct {
	// Getenv reads one variable.
	Getenv func(string) string
	// Environ returns the whole environment, for subprocesses.
	Environ func() []string
	// LookPath resolves a program on PATH.
	LookPath func(string) (string, error)
	// HomeDir returns the user's home directory.
	HomeDir func() (string, error)
}

// OSEnv is the real process environment.
func OSEnv() Env {
	return Env{Getenv: os.Getenv, Environ: os.Environ, LookPath: exec.LookPath, HomeDir: os.UserHomeDir}
}

// IsCI reports whether CI is set to a truthy value, exactly as core decides
// it (internal/preflight/detect.go).
func (e Env) IsCI() bool {
	switch strings.ToLower(strings.TrimSpace(e.Getenv("CI"))) {
	case "", "0", "false", "no", "off":
		return false
	default:
		return true
	}
}

// IsTerminal reports whether f is attached to a terminal. It is a variable so
// tests decide interactivity without a TTY.
var IsTerminal = func(f *os.File) bool { return term.IsTerminal(int(f.Fd())) }
