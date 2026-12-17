package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
)

const (
	cmdPlugin     = "plugin"
	verbInstall   = "install"
	verbUpdate    = "update"
	verbRemove    = "remove"
	verbEnable    = "enable"
	verbDisable   = "disable"
	verbRollback  = "rollback"
	verbReinstall = "reinstall"
	verbSync      = "sync"
	flagJSON      = "--json"
	flagYes       = "--yes"
	argsEnd       = "--"

	fmtRunning = "running gol %s"
)

var errFlagName = errors.New("a plugin name cannot start with a dash")

// golemBin returns the golem binary this plugin should shell out to.
//
// The host exports GOLEM_BIN with the path of the binary that launched us
// (internal/plugin/executor.go). Preferring it is what keeps plugin-manager
// reporting and mutating state through the *same* CLI the user invoked. A bare
// "gol" resolves through PATH, which on a developer machine is routinely a
// different build — so this tool, whose entire purpose is an authoritative view
// of plugin state, could report on one installation while the user was running
// another.
//
// The fallback is retained for a plugin run outside a golem host, e.g. by a
// developer invoking bin/golem-plugin-manager directly.
func golemBin() string {
	if bin := os.Getenv("GOLEM_BIN"); bin != "" {
		return bin
	}
	return "gol"
}

// commandFn creates the exec.Cmd of a gol invocation. Injectable for testing.
var commandFn = func(args ...string) *exec.Cmd {
	return exec.Command(golemBin(), args...)
}

// execCommandFn creates the exec.Cmd for FetchInstalled. Injectable for testing.
var execCommandFn = func() *exec.Cmd {
	return commandFn(cmdPlugin, "list", flagJSON)
}

// CoreError is a gol command that failed: its exit code, the error code of its
// document when it wrote one, and what it said.
type CoreError struct {
	Command  string // the arguments after "gol"
	Code     string
	Message  string
	Stderr   string
	ExitCode int
	err      error
}

// Error implements error.
func (e *CoreError) Error() string {
	head := fmt.Sprintf(fmtRunning, e.Command)
	if e.Message != "" {
		return fmt.Sprintf("%s: %s (%s)", head, e.Message, e.Code)
	}
	return fmt.Sprintf("%s: %s: %v", head, e.Stderr, e.err)
}

// Unwrap exposes the process error.
func (e *CoreError) Unwrap() error { return e.err }

// output runs cmd and returns its stdout. Output(), not CombinedOutput():
// stdout is a machine-readable document, and the CLI writes diagnostics to
// stderr routinely — the workspace-drift notice, preflight warnings. Merging
// them prepends an ANSI-coloured line to the JSON and every parse fails.
func output(cmd *exec.Cmd, command string) ([]byte, error) {
	out, err := cmd.Output()
	if err == nil {
		return out, nil
	}
	return out, failureOf(command, out, err)
}

// failureOf is the *CoreError of a command that exited with err, having
// written out.
func failureOf(command string, out []byte, err error) *CoreError {
	failure := &CoreError{Command: command, Stderr: capturedStderr(err), err: err}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		failure.ExitCode = exitErr.ExitCode()
	}
	// A command that fails with --json still writes its document.
	var doc struct {
		Error *DocError `json:"error"`
	}
	if json.Unmarshal(out, &doc) == nil && doc.Error != nil {
		failure.Code, failure.Message = oneLine(doc.Error.Code), oneLine(doc.Error.Message)
	}
	return failure
}

// capturedStderr returns the failed command's stderr, which Output() records on
// the ExitError. Separating the streams must not cost the diagnostic: the
// reason a command failed is on stderr, and it is the only useful thing to show
// the user when it does.
func capturedStderr(err error) string {
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		if msg := strings.TrimSpace(cleanText(string(exitErr.Stderr))); msg != "" {
			return msg
		}
	}
	return "(no stderr)"
}

// decode reads one document and cleans every string in it.
func decode(out []byte, what string, doc any) error {
	if err := json.Unmarshal(out, doc); err != nil {
		return fmt.Errorf("parse %s: %w", what, err)
	}
	sanitize(doc)
	return nil
}

// fetch runs a read command and decodes its document.
func fetch(what string, doc any, args ...string) error {
	out, err := output(commandFn(args...), strings.Join(args[:len(args)-1], " "))
	if err != nil {
		return err
	}
	return decode(out, what, doc)
}

// FetchInstalled runs `gol plugin list --json` and returns the result.
func FetchInstalled() ([]InstalledPlugin, error) {
	out, err := output(execCommandFn(), "plugin list")
	if err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return nil, nil // golem not installed — empty list is valid
		}
		return nil, err
	}

	trimmed := strings.TrimSpace(string(out))
	if trimmed == "" || trimmed == "[]" || trimmed == "null" {
		return nil, nil
	}

	var plugins []InstalledPlugin
	if err := decode([]byte(trimmed), "installed plugins", &plugins); err != nil {
		return nil, err
	}
	return plugins, nil
}

// FetchSearch runs `gol plugin search --json`, which reads only the cache.
func FetchSearch() (SearchDoc, error) {
	var doc SearchDoc
	err := fetch("search results", &doc, cmdPlugin, "search", flagJSON)
	return doc, err
}

// FetchRepos runs `gol plugin repo list --json`, which reads only the cache.
func FetchRepos() (RepoListDoc, error) {
	var doc RepoListDoc
	err := fetch("repos", &doc, cmdPlugin, "repo", "list", flagJSON)
	return doc, err
}

// FetchInfo runs `gol plugin info <name> --json`.
func FetchInfo(name string) (InfoDoc, error) {
	var doc InfoDoc
	if strings.HasPrefix(name, "-") {
		return doc, errFlagName
	}
	err := fetch("plugin info", &doc, cmdPlugin, "info", name, flagJSON)
	return doc, err
}

// RunAction runs a mutating command with --json. The document is returned
// whenever the command wrote one, including when it failed, with stderr for
// the log. A *CoreError carries the exit code (0, 1, 2, 3, 4 or 5).
func RunAction(args []string) (ActionDoc, string, error) {
	return runAction(args, &process{})
}

// withJSON adds --json to args, before the "--" that ends the flags if there
// is one, so that it is never read as a name.
func withJSON(args []string) []string {
	full := make([]string, 0, len(args)+1)
	for i, a := range args {
		if a == argsEnd {
			full = append(full, flagJSON)
			return append(full, args[i:]...)
		}
		full = append(full, a)
	}
	return append(full, flagJSON)
}

// runAction is RunAction with the process kept in p, so that it can be
// interrupted.
func runAction(args []string, p *process) (ActionDoc, string, error) {
	out, log, runErr := runGol(args, p)
	var doc ActionDoc
	if err := decode(out, "action result", &doc); err != nil {
		if runErr == nil {
			return doc, log, err
		}
		return doc, log, runErr
	}
	revealConsent(out, &doc)
	return doc, log, runErr
}

// runGol runs a mutating command with --json and returns what it wrote on
// stdout, its cleaned stderr and, when it failed, a *CoreError.
func runGol(args []string, p *process) ([]byte, string, error) {
	var stdout, stderr bytes.Buffer
	cmd := commandFn(withJSON(args)...)
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	var runErr error
	if err := p.run(cmd); err != nil {
		failure := failureOf(strings.Join(args, " "), stdout.Bytes(), err)
		if log := strings.TrimSpace(cleanText(stderr.String())); log != "" {
			failure.Stderr = log
		}
		runErr = failure
	}
	return stdout.Bytes(), cleanText(stderr.String()), runErr
}

// process is the gol an action is running, which quitting interrupts.
type process struct {
	mu      sync.Mutex
	cmd     *exec.Cmd
	stopped bool
}

var errInterrupted = errors.New("interrupted before it started")

// run starts cmd and waits for it, unless the process was interrupted.
func (p *process) run(cmd *exec.Cmd) error {
	p.mu.Lock()
	if p.stopped {
		p.mu.Unlock()
		return errInterrupted
	}
	if err := cmd.Start(); err != nil {
		p.mu.Unlock()
		return err
	}
	p.cmd = cmd
	p.mu.Unlock()
	err := cmd.Wait()
	p.mu.Lock()
	p.cmd = nil
	p.mu.Unlock()
	return err
}

// interrupt sends SIGINT to the running gol and keeps any other from starting.
func (p *process) interrupt() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.stopped = true
	if p.cmd != nil && p.cmd.Process != nil {
		_ = p.cmd.Process.Signal(os.Interrupt)
	}
}
