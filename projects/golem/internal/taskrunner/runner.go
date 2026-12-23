package taskrunner

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"charm.land/bubbles/v2/spinner"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/log"
	"github.com/duplicateguid/golem/projects/golem/internal/toolexec"
	"github.com/mattn/go-isatty"
)

const maxOutputLines = 15

// cancelGracePeriod is how long we wait after sending SIGINT before
// escalating to SIGKILL when a context is cancelled. It is a var rather than a
// const purely so tests can shrink it; production never reassigns it.
var cancelGracePeriod = 5 * time.Second

// TaskRunner executes Taskfile tasks and arbitrary commands, routing output to
// the configured sink. All mutable state is instance-scoped, eliminating
// package-level globals.
//
// Create via NewTaskRunner. Safe for concurrent use once constructed; pipeline
// state is mutex-protected internally.
type TaskRunner struct {
	// outputSink receives a copy of all command output (for command logging).
	// Nil means no logging.
	outputSink io.Writer

	// showTaskOutput controls whether successful task output stays visible
	// in the TUI after completion.
	showTaskOutput bool

	// pipelineMu guards pipelineSink and pipelineCtx.
	pipelineMu   sync.Mutex
	pipelineSink io.Writer
	pipelineCtx  context.Context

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
	// runCmdFn must close over r so it can read r.outputSink and pipeline state.
	r.runCmdFn = r.execCmd
	for _, o := range opts {
		o(r)
	}
	return r
}

// NewTestTaskRunner returns a TaskRunner that calls stubFn instead of
// executing real commands. Preflight is skipped. Intended for unit tests only.
//
// Note: since the stub bypasses execCmd, calls to SetPipelineState on this
// runner will mutate internal state but the sink redirection will never be
// observed by the stub function. Tests that need pipeline-aware execution
// should use NewTaskRunner with appropriate options instead.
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

// RunCmd executes an arbitrary command, routing output through TUI / direct /
// pipeline mode as appropriate. Satisfies the CommandRunner interface.
//
// The caller must NOT set cmd.Stdout or cmd.Stderr — RunCmd takes ownership
// of those fields.
func (r *TaskRunner) RunCmd(label string, cmd *exec.Cmd) error {
	return r.runCmdFn(label, cmd)
}

// SetPipelineState atomically sets the pipeline sink and context, returning a
// function that restores the previous values. The caller must invoke the
// returned function when done (typically via defer).
func (r *TaskRunner) SetPipelineState(sink io.Writer, ctx context.Context) func() {
	r.pipelineMu.Lock()
	prev, prevCtx := r.pipelineSink, r.pipelineCtx
	r.pipelineSink, r.pipelineCtx = sink, ctx
	r.pipelineMu.Unlock()
	return func() {
		r.pipelineMu.Lock()
		r.pipelineSink, r.pipelineCtx = prev, prevCtx
		r.pipelineMu.Unlock()
	}
}

// GetPipelineState returns a snapshot of the current pipeline sink and context.
func (r *TaskRunner) GetPipelineState() (io.Writer, context.Context) {
	r.pipelineMu.Lock()
	defer r.pipelineMu.Unlock()
	return r.pipelineSink, r.pipelineCtx
}

// PipelineController exposes pipeline sink/context management to callers
// outside this package (notably the builder's parallel image build) that need
// to coordinate a shared output sink across concurrently executed commands.
// *TaskRunner satisfies this interface.
type PipelineController interface {
	SetPipelineState(sink io.Writer, ctx context.Context) func()
	GetPipelineState() (io.Writer, context.Context)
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

// dispatchCmd runs cmd in the mode the runner is in: captured into the pipeline
// sink, streamed directly, or behind the TUI spinner.
func (r *TaskRunner) dispatchCmd(label string, cmd *exec.Cmd) error {
	if sink, pCtx := r.GetPipelineState(); sink != nil {
		return runCmdToSink(label, cmd, sink, pCtx)
	}

	// In verbose mode, bypass the TUI spinner and stream output directly.
	if verbose || !IsTTY() {
		return r.runCmdDirect(label, cmd)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	m := newBuildModel(label, cancel, r.showTaskOutput)
	p := newProgramFn(m)

	go runCmdAsync(ctx, p, label, cmd)

	finalModel, err := p.Run()
	if err != nil {
		return fmt.Errorf("TUI error: %w", err)
	}

	fm := finalModel.(buildModel)

	// Write all captured lines to the output sink for command logging.
	if r.outputSink != nil && len(fm.allLines) > 0 {
		for _, line := range fm.allLines {
			_, _ = fmt.Fprintln(r.outputSink, line)
		}
	}

	if fm.err != nil {
		// Dump the full buffered output so the user can see what went
		// wrong — the TUI only showed the last N lines while running.
		if len(fm.allLines) > 0 {
			_, _ = fmt.Fprintln(os.Stderr)
			_, _ = fmt.Fprintln(os.Stderr, headerFail.Render(fmt.Sprintf("── Full output: %s ──", label)))
			for _, line := range fm.allLines {
				_, _ = fmt.Fprintln(os.Stderr, "  "+line)
			}
			_, _ = fmt.Fprintln(os.Stderr)
		}
		return fm.err
	}

	return nil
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
// ctx is cancelled, escalating to SIGKILL after cancelGracePeriod if the
// process is still running. Call the returned stop function when the command
// exits to prevent the goroutine from leaking.
func interruptOnCancel(ctx context.Context, cmd *exec.Cmd) (stop func()) {
	done := make(chan struct{})
	if ctx != nil {
		go func() {
			select {
			case <-ctx.Done():
				if cmd.Process != nil {
					_ = cmd.Process.Signal(os.Interrupt)
					select {
					case <-done:
					case <-time.After(cancelGracePeriod):
						_ = cmd.Process.Kill()
					}
				}
			case <-done:
			}
		}()
	}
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

// newProgramFn constructs the bubbletea program driven by the TUI branch of
// [TaskRunner.execCmd]. Production builds the default program, which reads and
// writes the controlling terminal; tests substitute a headless program so that
// branch is exercisable in an environment with no /dev/tty.
var newProgramFn = func(m tea.Model) *tea.Program {
	return tea.NewProgram(m)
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

// runCmdToSink executes a command with stdout and stderr redirected to the
// given sink. Used by the pipeline timeline view to capture output from
// builder functions without launching per-task TUI spinners.
func runCmdToSink(label string, cmd *exec.Cmd, sink io.Writer, ctx context.Context) error {
	cmd.Stdout = sink
	cmd.Stderr = sink

	if err := cmd.Start(); err != nil {
		return fmt.Errorf("%s failed to start: %w", label, err)
	}

	stop := interruptOnCancel(ctx, cmd)

	err := cmd.Wait()
	stop()

	if err != nil {
		return fmt.Errorf("%s exited with error: %w", label, err)
	}
	return nil
}

// ---------- bubbletea messages ----------

type outputMsg string
type taskDoneMsg struct{ err error }

// ---------- model ----------

type buildModel struct {
	label          string
	spinner        spinner.Model
	lines          []string // last N lines for the live view
	allLines       []string // ALL lines — dumped on failure
	done           bool
	err            error
	cancelFn       context.CancelFunc // kills subprocess on ctrl+c
	showTaskOutput bool               // show output on success
}

func newBuildModel(label string, cancel context.CancelFunc, showTaskOutput bool) buildModel {
	s := spinner.New()
	s.Spinner = spinner.Dot
	s.Style = lipgloss.NewStyle().Foreground(lipgloss.Color("12"))

	return buildModel{
		label:          label,
		spinner:        s,
		cancelFn:       cancel,
		showTaskOutput: showTaskOutput,
	}
}

func (m buildModel) Init() tea.Cmd {
	return m.spinner.Tick
}

func (m buildModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {

	case outputMsg:
		line := string(msg)
		m.allLines = append(m.allLines, line)
		m.lines = append(m.lines, line)
		if len(m.lines) > maxOutputLines {
			m.lines = m.lines[len(m.lines)-maxOutputLines:]
		}
		return m, nil

	case taskDoneMsg:
		m.done = true
		m.err = msg.err
		return m, tea.Quit

	case spinner.TickMsg:
		var cmd tea.Cmd
		m.spinner, cmd = m.spinner.Update(msg)
		return m, cmd

	case tea.KeyMsg:
		if msg.String() == "ctrl+c" {
			if m.cancelFn != nil {
				m.cancelFn()
			}
			m.done = true
			m.err = fmt.Errorf("interrupted")
			return m, tea.Quit
		}
	}

	return m, nil
}

var (
	headerRunning = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("12"))
	headerSuccess = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("10"))
	headerFail    = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("9"))
	outputStyle   = lipgloss.NewStyle().Foreground(lipgloss.Color("8"))
	failMsgStyle  = lipgloss.NewStyle().Foreground(lipgloss.Color("9"))
)

func (m buildModel) View() tea.View { return tea.NewView(m.viewContent()) }

// viewContent renders the model to a plain string.
func (m buildModel) viewContent() string {
	var b strings.Builder

	// Header
	if !m.done {
		_, _ = fmt.Fprintf(&b, "%s %s\n",
			m.spinner.View(),
			headerRunning.Render(fmt.Sprintf("Running %s", m.label)))
	} else if m.err != nil {
		_, _ = fmt.Fprintln(&b, headerFail.Render(fmt.Sprintf("✗ %s failed", m.label)))
	} else {
		_, _ = fmt.Fprintln(&b, headerSuccess.Render(fmt.Sprintf("✓ %s completed", m.label)))
	}

	// Output window — last N lines of output.
	// On success, output is hidden unless showTaskOutput was set.
	showOutput := !m.done || m.err != nil || m.showTaskOutput
	if showOutput && len(m.lines) > 0 {
		_, _ = fmt.Fprintln(&b)
		for _, line := range m.lines {
			_, _ = fmt.Fprintln(&b, outputStyle.Render("  "+line))
		}
	}

	// Error detail on failure
	if m.done && m.err != nil {
		_, _ = fmt.Fprintln(&b)
		_, _ = fmt.Fprintln(&b, failMsgStyle.Render(fmt.Sprintf("  %v", m.err)))
	}

	return b.String()
}

// ---------- async command execution ----------

// runCmdAsync starts the command process and streams output lines into the
// bubbletea program via p.Send(). When the process ends it sends taskDoneMsg.
// If ctx is cancelled (e.g. ctrl+c in TUI), the subprocess receives SIGINT.
func runCmdAsync(ctx context.Context, p *tea.Program, label string, cmd *exec.Cmd) {
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		p.Send(taskDoneMsg{err: fmt.Errorf("failed to create stdout pipe: %w", err)})
		return
	}
	cmd.Stderr = cmd.Stdout

	if err := cmd.Start(); err != nil {
		p.Send(taskDoneMsg{err: fmt.Errorf("failed to start command: %w", err)})
		return
	}

	stop := interruptOnCancel(ctx, cmd)

	streamOutput(p, stdout)

	err = cmd.Wait()
	stop()

	if err != nil {
		p.Send(taskDoneMsg{err: fmt.Errorf("%s exited with error: %w", label, err)})
		return
	}

	p.Send(taskDoneMsg{err: nil})
}

// streamOutput reads lines from r and sends each as an outputMsg to the program.
//
// It reads until r ends, whatever the length of a line. A bufio.Scanner stops
// at a line over 64 KB, and a command whose output nobody reads blocks forever
// once the pipe is full.
func streamOutput(p *tea.Program, r io.Reader) {
	br := bufio.NewReader(r)
	for {
		line, err := br.ReadString('\n')
		if line != "" {
			line = strings.TrimSuffix(line, "\n")
			p.Send(outputMsg(strings.TrimSuffix(line, "\r")))
		}
		if err != nil {
			return
		}
	}
}
