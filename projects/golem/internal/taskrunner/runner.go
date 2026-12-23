package taskrunner

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/log"
	"github.com/duplicateguid/golem/projects/golem/internal/live"
	"github.com/duplicateguid/golem/projects/golem/internal/toolexec"
	"github.com/mattn/go-isatty"
)

// cancelGracePeriod is how long we wait after sending SIGINT before
// escalating to SIGKILL when a context is cancelled. It is a var rather than a
// const purely so tests can shrink it; production never reassigns it.
var cancelGracePeriod = 5 * time.Second

// TaskRunner executes Taskfile tasks and arbitrary commands, routing output to
// the configured sink. All mutable state is instance-scoped, eliminating
// package-level globals.
//
// Create via NewTaskRunner. Safe for concurrent use once constructed.
type TaskRunner struct {
	// outputSink receives a copy of all command output (for command logging).
	// Nil means no logging.
	outputSink io.Writer

	// showTaskOutput controls whether successful task output stays visible
	// in the TUI after completion.
	showTaskOutput bool

	// preflightFn and runCmdFn are internal seams for unit tests.
	preflightFn func(dir, taskName string) error
	runCmdFn    func(label string, cmd *exec.Cmd) error
}

// Option configures a TaskRunner.
type Option func(*TaskRunner)

// WithOutputSink sets the writer that receives a copy of all command output.
func WithOutputSink(w io.Writer) Option {
	return func(r *TaskRunner) { r.outputSink = w }
}

// WithShowTaskOutput controls whether successful output remains visible in the TUI.
func WithShowTaskOutput(show bool) Option {
	return func(r *TaskRunner) { r.showTaskOutput = show }
}

// NewTaskRunner returns a TaskRunner configured with the given options.
// Without options, output is rendered to the terminal only (no logging sink).
func NewTaskRunner(opts ...Option) *TaskRunner {
	r := &TaskRunner{
		preflightFn: RunPreflight,
	}
	// runCmdFn must close over r so it can read r.outputSink.
	r.runCmdFn = r.execCmd
	for _, o := range opts {
		o(r)
	}
	return r
}

// NewTestTaskRunner returns a TaskRunner that calls stubFn instead of
// executing real commands. Preflight is skipped. Intended for unit tests only.
func NewTestTaskRunner(stubFn func(label string, cmd *exec.Cmd) error) *TaskRunner {
	return &TaskRunner{
		preflightFn: func(string, string) error { return nil },
		runCmdFn:    stubFn,
	}
}

// NewTestTaskRunnerFromRunWithVars returns a test TaskRunner that decodes the
// underlying *exec.Cmd back into the (dir, taskName, vars) arguments of
// RunWithVars before invoking fn. It centralises the decoding logic so command
// tests across packages share a single implementation.
func NewTestTaskRunnerFromRunWithVars(fn func(dir, task string, vars map[string]string) error) *TaskRunner {
	return NewTestTaskRunner(func(_ string, cmd *exec.Cmd) error {
		task := ""
		vars := map[string]string{}
		if len(cmd.Args) > 1 {
			task = cmd.Args[1]
		}
		for _, arg := range cmd.Args[2:] {
			parts := strings.SplitN(arg, "=", 2)
			if len(parts) == 2 {
				vars[parts[0]] = parts[1]
			}
		}
		return fn(cmd.Dir, task, vars)
	})
}

// NewTestTaskRunnerFromRun returns a test TaskRunner that decodes the
// underlying *exec.Cmd back into the (dir, taskName) arguments of Run before
// invoking fn.
func NewTestTaskRunnerFromRun(fn func(dir, task string) error) *TaskRunner {
	return NewTestTaskRunner(func(_ string, cmd *exec.Cmd) error {
		task := ""
		if len(cmd.Args) > 1 {
			task = cmd.Args[1]
		}
		return fn(cmd.Dir, task)
	})
}

// OutputSinkWriter returns the current output sink (may be nil).
func (r *TaskRunner) OutputSinkWriter() io.Writer {
	return r.outputSink
}

// Run executes preflight checks and then runs the given task name.
func (r *TaskRunner) Run(dir, taskName string) error {
	return r.RunWithVars(dir, taskName, nil)
}

// RunWithVars executes a named Taskfile task with optional KEY=VALUE variables.
func (r *TaskRunner) RunWithVars(dir, taskName string, vars map[string]string) error {
	if err := r.preflightFn(dir, taskName); err != nil {
		return err
	}
	cmd := buildTaskCmd(dir, taskName, vars)
	label := fmt.Sprintf("task: %s", taskName)
	return r.runCmdFn(label, cmd)
}

// RunCmd executes an arbitrary command, showing its output in the live tree or
// streaming it, as appropriate. Satisfies the CommandRunner interface.
//
// The caller must NOT set cmd.Stdout or cmd.Stderr — RunCmd takes ownership
// of those fields.
func (r *TaskRunner) RunCmd(label string, cmd *exec.Cmd) error {
	return r.runCmdFn(label, cmd)
}

// repoRoot caches the git repository root path for relative path display.
// repoRootOnce ensures getRepoRoot runs the git command only once. It is a
// pointer so that tests can reset it via repoRootOnce = new(sync.Once) without
// copying the lock value (which go vet flags as unsafe).
var repoRootOnce = new(sync.Once)
var repoRoot string

// verbose enables enhanced command output when true. When set, RunCmd prints
// the exact shell command being executed with repo-relative paths and streams
// all output directly instead of hiding it behind the TUI spinner.
//
// It is process-wide CLI invocation state (set once from the root --verbose
// flag) rather than per-runner state, so it is kept package-level but
// encapsulated behind SetVerbose/IsVerbose to avoid a bare mutable global.
var verbose bool

// SetVerbose sets the process-wide verbose flag. Called once from the root
// command's --verbose handling (and from command Deps wiring).
func SetVerbose(v bool) { verbose = v }

// IsVerbose reports whether verbose command output is enabled.
func IsVerbose() bool { return verbose }

// verboseCmdStyle is the lipgloss style for verbose command display.
var verboseCmdStyle = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("14"))

// verboseDirStyle is the lipgloss style for the working directory hint.
var verboseDirStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("8"))

// getRepoRoot returns the git repository root, caching the result.
// Falls back to the current working directory if git is unavailable.
// Thread-safe via sync.Once.
func getRepoRoot() string {
	repoRootOnce.Do(func() {
		cmd := exec.Command("git", "rev-parse", "--show-toplevel")
		out, err := cmd.Output()
		if err == nil {
			repoRoot = strings.TrimSpace(string(out))
		} else {
			repoRoot, _ = os.Getwd()
		}
	})
	return repoRoot
}

// RelativePath converts an absolute path to a path relative to the repo root.
// If the path is already relative or cannot be made relative, it is returned as-is.
func RelativePath(absPath string) string {
	if absPath == "" || !filepath.IsAbs(absPath) {
		return absPath
	}
	root := getRepoRoot()
	if root == "" {
		return absPath
	}
	rel, err := filepath.Rel(root, absPath)
	if err != nil {
		return absPath
	}
	if !strings.HasPrefix(rel, "..") {
		return "./" + rel
	}
	return absPath
}

// secretFlags lists flag names whose values should be redacted in verbose output.
var secretFlags = map[string]bool{
	"--password":       true,
	"--password-stdin": true,
	"--token":          true,
	"--secret":         true,
	"--secret-key":     true,
	"--access-key":     true,
	"-p":               true,
}

// redactArgs returns a copy of args with values following secret-bearing flags replaced with "***".
func redactArgs(args []string) []string {
	redacted := make([]string, len(args))
	copy(redacted, args)
	for i := 0; i < len(redacted)-1; i++ {
		if secretFlags[redacted[i]] {
			redacted[i+1] = "***"
		}
	}
	return redacted
}

// PrintVerboseCommand prints the command being executed in a prominent format
// with repo-relative paths when verbose mode is enabled. Exported for use by
// packages that run commands outside of RunCmd (e.g. hauler).
// Secret-bearing flag values are redacted to avoid leaking credentials.
func PrintVerboseCommand(cmd *exec.Cmd) {
	if !verbose || len(cmd.Args) == 0 {
		return
	}

	args := redactArgs(cmd.Args)

	cmdStr := strings.Join(args, " ")
	_, _ = fmt.Fprintln(os.Stderr, verboseCmdStyle.Render("▶ "+cmdStr))

	if cmd.Dir != "" {
		dirDisplay := RelativePath(cmd.Dir)
		_, _ = fmt.Fprintln(os.Stderr, verboseDirStyle.Render("  in "+dirDisplay))
	}
	_, _ = fmt.Fprintln(os.Stderr)
}

// PrintVerboseShellCommand prints an already-rendered shell command line in the
// same prominent style as PrintVerboseCommand, when verbose mode is enabled.
// Use this for "final" commands that golem performs without an *exec.Cmd (e.g.
// native HTTP calls rendered as an equivalent curl command), so the orchestrator
// can still show the exact command a user could run by hand. The caller is
// responsible for shell-quoting and for redacting any secrets.
func PrintVerboseShellCommand(cmdline string) {
	if !verbose || cmdline == "" {
		return
	}
	_, _ = fmt.Fprintln(os.Stderr, verboseCmdStyle.Render("▶ "+cmdline))
	_, _ = fmt.Fprintln(os.Stderr)
}

// execCmd is the internal implementation of RunCmd. A failed command is passed
// through [toolexec.Explain], so a docker command with no daemon to talk to
// says so.
func (r *TaskRunner) execCmd(label string, cmd *exec.Cmd) error {
	PrintVerboseCommand(cmd)

	if err := missingRequiredToolError(cmd); err != nil {
		return fmt.Errorf("%s: %w", label, err)
	}

	if len(cmd.Args) > 0 {
		cmdStr := strings.Join(cmd.Args, " ")
		if cmd.Dir != "" {
			log.Debugf("Running: %s (in %s)", cmdStr, cmd.Dir)
		} else {
			log.Debugf("Running: %s", cmdStr)
		}
	}

	return toolexec.Explain(toolexec.Name(cmd.Path), r.dispatchCmd(label, cmd))
}

// dispatchCmd runs cmd behind the live tree of the command, or streams its
// output when there is nobody to draw a tree for or the user wants to see all
// of it. A command that has no tree gets one of its own.
func (r *TaskRunner) dispatchCmd(label string, cmd *exec.Cmd) error {
	if live.Visible() {
		return r.runCmdLive(label, cmd)
	}
	if verbose || !IsTTY() {
		return r.runCmdDirect(label, cmd)
	}
	return live.Run(live.Options{
		Title:      label,
		Visible:    true,
		KeepOutput: r.showTaskOutput,
		Success:    func() string { return "" },
	}, func() error {
		return live.Step(label, func() error { return r.runCmdLive(label, cmd) })
	})
}

// runCmdDirect executes a command without the TUI, streaming output directly
// to stdout/stderr. Used in CI or non-interactive environments.
func (r *TaskRunner) runCmdDirect(label string, cmd *exec.Cmd) error {
	stdout := io.Writer(os.Stdout)
	stderr := io.Writer(os.Stderr)
	if r.outputSink != nil {
		stdout = io.MultiWriter(os.Stdout, r.outputSink)
		stderr = io.MultiWriter(os.Stderr, r.outputSink)
	}
	cmd.Stdout = stdout
	cmd.Stderr = stderr

	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%s exited with error: %w", label, err)
	}
	return nil
}

// interruptOnCancel starts a goroutine that sends SIGINT to the process when
// ctx is cancelled, escalating to SIGKILL when killed is closed, or after
// cancelGracePeriod, if the process is still running. Call the returned stop
// function when the command exits to prevent the goroutine from leaking.
func interruptOnCancel(ctx context.Context, killed <-chan struct{}, cmd *exec.Cmd) (stop func()) {
	done := make(chan struct{})
	go func() {
		select {
		case <-done:
			return
		case <-ctx.Done():
			_ = cmd.Process.Signal(os.Interrupt)
		}
		select {
		case <-done:
			return
		case <-killed:
		case <-time.After(cancelGracePeriod):
		}
		_ = cmd.Process.Kill()
	}()
	return func() { close(done) }
}

// CommandRunner is the interface used by builder and validate packages to
// execute external commands (docker, syft, grype, etc.). Production code
// uses *TaskRunner; tests can substitute a fake.
type CommandRunner interface {
	RunCmd(label string, cmd *exec.Cmd) error
}

// IsTTY reports whether stdout is connected to an interactive terminal.
func IsTTY() bool {
	return isTTYFn()
}

// isTTYFn is the seam behind [IsTTY]. Production resolves it against the real
// os.Stdout; tests swap it so the TUI and non-TUI branches of [TaskRunner.execCmd]
// are both reachable without a pseudo-terminal.
var isTTYFn = func() bool {
	return isatty.IsTerminal(os.Stdout.Fd()) || isatty.IsCygwinTerminal(os.Stdout.Fd())
}

// buildTaskCmd creates the *exec.Cmd for a task invocation with optional
// KEY=VALUE variable arguments.
func buildTaskCmd(dir, taskName string, vars map[string]string) *exec.Cmd {
	args := []string{taskName}
	for k, v := range vars {
		args = append(args, fmt.Sprintf("%s=%s", k, v))
	}

	cmd := exec.Command("task", args...)
	cmd.Dir = dir
	return cmd
}

// runCmdLive runs cmd with its output going to the live tree. The output sink
// gets it in one piece at the end, so commands that run at the same time do not
// mix their lines in the log.
func (r *TaskRunner) runCmdLive(label string, cmd *exec.Cmd) error {
	ctx := live.Context()
	if ctx.Err() != nil {
		return fmt.Errorf("%s: %w", label, live.ErrInterrupted)
	}
	view := live.CommandOutput(label)
	defer func() { _ = view.Close() }()
	out := io.Writer(view)
	if r.outputSink != nil {
		var all bytes.Buffer
		defer func() { _, _ = r.outputSink.Write(all.Bytes()) }()
		out = io.MultiWriter(view, &all)
	}
	cmd.Stdout = out
	cmd.Stderr = out

	if err := cmd.Start(); err != nil {
		return fmt.Errorf("%s failed to start: %w", label, err)
	}
	stop := interruptOnCancel(ctx, live.Killed(), cmd)
	err := cmd.Wait()
	stop()
	if err != nil {
		return fmt.Errorf("%s exited with error: %w", label, err)
	}
	return nil
}
