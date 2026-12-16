package pipeline

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/duplicateguid/golem/projects/golem/internal/taskrunner"
)

// StepStatus represents the current state of a pipeline step.
type StepStatus int

const statusUnknown = "unknown"

const (
	StepPending StepStatus = iota
	StepRunning
	StepDone
	StepFailed
	StepSkipped
)

// String returns a human-readable label for the step status.
func (s StepStatus) String() string {
	switch s {
	case StepPending:
		return "pending"
	case StepRunning:
		return "running"
	case StepDone:
		return "done"
	case StepFailed:
		return "failed"
	case StepSkipped:
		return "skipped"
	}
	return statusUnknown
}

// Step holds the runtime state of a single pipeline step.
type Step struct {
	Name     string
	Status   StepStatus
	Duration time.Duration
	Lines    []string // All captured output lines
	Err      error
	Children []Step // Substeps (e.g., per-registry push)
}

// StepFunc is the function signature for pipeline step execution.
// It receives a context for cancellation and a sink to write output to.
type StepFunc func(ctx context.Context, sink io.Writer) error

// StepEntry defines a step in the pipeline before execution begins.
type StepEntry struct {
	Name      string
	Condition func() bool // nil = always run; false = mark StepSkipped
	Run       StepFunc
}

// Pipeline defines a multi-step command pipeline.
type Pipeline struct {
	Title string
	Steps []StepEntry
}

// ExplainRequestedError is returned by Run when the user presses the 'e'
// shortcut to request AI error analysis. The caller should handle this by
// invoking explain.AnalyzeFileWithSpinner with the provided LogFile path.
type ExplainRequestedError struct {
	StepName string // name of the failed pipeline step
	LogFile  string // absolute path to the focused failure log file
	Err      error  // the original pipeline error
}

func (e *ExplainRequestedError) Error() string {
	return e.Err.Error()
}

func (e *ExplainRequestedError) Unwrap() error {
	return e.Err
}

// ---------- tea.Msg types ----------

type stepStartMsg struct{ index int }
type stepSkippedMsg struct{ index int }

type stepOutputMsg struct {
	index int
	line  string
}

type stepDoneMsg struct {
	index    int
	err      error
	duration time.Duration
}

type pipelineDoneMsg struct{ err error }

type tickMsg time.Time

// explainQuitMsg is sent after a short delay when the user presses 'e',
// giving time for the "Analyzing..." message to render before quitting.
type explainQuitMsg struct{}

// ---------- Pipeline execution ----------

// newPipelineProgramFn constructs the bubbletea program driven by [Pipeline.Run].
// Production builds the default program, which reads from and writes to the
// controlling terminal; tests substitute a headless program so that Run is
// exercisable in an environment with no /dev/tty.
var newPipelineProgramFn = func(m tea.Model) *tea.Program {
	return tea.NewProgram(m)
}

// Run executes the pipeline using the interactive timeline TUI.
// tr is the TaskRunner instance used to redirect command output to the
// timeline view. logSink receives a copy of all output for log file capture
// (typically the cmdlog session writer). Callers should only invoke Run when
// IsTTY() is true and timeline mode is enabled; otherwise use the existing
// sequential execution.
func (p *Pipeline) Run(tr *taskrunner.TaskRunner, logSink io.Writer) error {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	m := newTimelineModel(p, cancel)
	prog := newPipelineProgramFn(m)

	go p.executeSteps(ctx, prog, tr, logSink)

	finalModel, err := prog.Run()
	if err != nil {
		return fmt.Errorf("TUI error: %w", err)
	}

	fm, ok := finalModel.(timelineModel)
	if !ok {
		return fmt.Errorf("unexpected model type from TUI")
	}

	if fm.explainRequested && fm.err != nil {
		logContent, stepName := failedStepLog(fm.steps, fm.logLines)
		logFile, _ := writeFailureLog(p.Title, stepName, logContent)
		return &ExplainRequestedError{
			StepName: stepName,
			LogFile:  logFile,
			Err:      fm.err,
		}
	}

	return fm.err
}

// executeSteps runs each pipeline step sequentially in a goroutine, sending
// messages to the bubbletea program as steps start, produce output, and finish.
func (p *Pipeline) executeSteps(ctx context.Context, prog *tea.Program, tr *taskrunner.TaskRunner, logSink io.Writer) {
	for i, entry := range p.Steps {
		if ctx.Err() != nil {
			prog.Send(pipelineDoneMsg{err: ctx.Err()})
			return
		}

		if entry.Condition != nil && !entry.Condition() {
			prog.Send(stepSkippedMsg{index: i})
			continue
		}

		prog.Send(stepStartMsg{index: i})
		start := time.Now()

		lw := newLineWriter(func(line string) {
			prog.Send(stepOutputMsg{index: i, line: line})
		}, logSink)

		// Redirect the runner's RunCmd output to our line writer so that
		// builder functions that internally call RunCmd write to the
		// pipeline TUI instead of launching their own per-task spinners.
		// SetPipelineState returns a restore func; defer guarantees
		// restoration even on panic.
		restore := tr.SetPipelineState(lw, ctx)
		err := func() error {
			defer func() {
				lw.Flush()
				restore()
			}()

			return entry.Run(ctx, lw)
		}()

		duration := time.Since(start)

		if err != nil {
			prog.Send(stepDoneMsg{index: i, err: err, duration: duration})
			prog.Send(pipelineDoneMsg{err: fmt.Errorf("step %q failed: %w", entry.Name, err)})
			return
		}

		prog.Send(stepDoneMsg{index: i, err: nil, duration: duration})
	}

	prog.Send(pipelineDoneMsg{err: nil})
}

// ---------- Failure log helpers ----------

// unsafeChars matches characters that are not filesystem-friendly.
var unsafeChars = regexp.MustCompile(`[^a-z0-9\-]`)

// failedStepLog finds the first failed step and returns its captured output
// lines joined with newlines, along with the step name. If no step has
// StepFailed status, it falls back to all accumulated log lines.
func failedStepLog(steps []Step, allLines []string) (logContent, stepName string) {
	for _, s := range steps {
		if s.Status == StepFailed {
			return strings.Join(s.Lines, "\n"), s.Name
		}
	}
	return strings.Join(allLines, "\n"), statusUnknown
}

// writeFailureLog writes content to logs/<sanitised-step-name>-failure.log
// with a header block matching the cmdlog format, and returns the absolute
// path of the written file.
func writeFailureLog(pipelineTitle, stepName, content string) (string, error) {
	if err := os.MkdirAll("logs", 0o755); err != nil {
		return "", fmt.Errorf("failed to create logs directory: %w", err)
	}

	safe := sanitiseStepName(stepName)
	relPath := filepath.Join("logs", safe+"-failure.log")

	var out bytes.Buffer
	_, _ = fmt.Fprintln(&out, "=====================================")
	_, _ = fmt.Fprintf(&out, "%s — Step Failure Log\n", pipelineTitle)
	_, _ = fmt.Fprintf(&out, "Step:    %s\n", stepName)
	_, _ = fmt.Fprintln(&out, "Status:  FAILURE")
	_, _ = fmt.Fprintf(&out, "Date:    %s\n", time.Now().Format(time.RFC3339))
	_, _ = fmt.Fprintln(&out, "=====================================")
	_, _ = fmt.Fprintln(&out)
	_, _ = out.WriteString(content)

	if err := os.WriteFile(relPath, out.Bytes(), 0o644); err != nil {
		return "", fmt.Errorf("failed to write failure log %s: %w", relPath, err)
	}

	absPath, err := filepath.Abs(relPath)
	if err != nil {
		return relPath, nil
	}
	return absPath, nil
}

// sanitiseStepName converts a human-readable step name into a filesystem-safe
// slug (lowercase, spaces and special chars replaced with hyphens, collapsed).
func sanitiseStepName(name string) string {
	s := strings.ToLower(strings.TrimSpace(name))
	s = strings.ReplaceAll(s, " ", "-")
	s = unsafeChars.ReplaceAllString(s, "-")
	// Collapse consecutive hyphens.
	for strings.Contains(s, "--") {
		s = strings.ReplaceAll(s, "--", "-")
	}
	s = strings.Trim(s, "-")
	if s == "" {
		s = statusUnknown
	}
	return s
}

// ---------- lineWriter ----------

// lineWriter buffers partial lines and invokes onLine for each complete line.
// It also writes a verbatim copy to logSink (when non-nil) for log capture.
type lineWriter struct {
	mu      sync.Mutex
	buf     []byte
	onLine  func(string)
	logSink io.Writer
}

func newLineWriter(onLine func(string), logSink io.Writer) *lineWriter {
	return &lineWriter{onLine: onLine, logSink: logSink}
}

func (w *lineWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if w.logSink != nil {
		_, _ = w.logSink.Write(p)
	}

	w.buf = append(w.buf, p...)
	for {
		idx := bytes.IndexByte(w.buf, '\n')
		if idx < 0 {
			break
		}
		line := string(w.buf[:idx])
		w.buf = w.buf[idx+1:]
		w.onLine(line)
	}
	return len(p), nil
}

// Flush sends any remaining buffered content as a final line.
func (w *lineWriter) Flush() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.buf) > 0 {
		w.onLine(string(w.buf))
		w.buf = nil
	}
}

// ---------- Duration formatting ----------

// FormatDuration formats a duration for display in the timeline view.
// Examples: "3s", "1m 12s", "2m 04s".
func FormatDuration(d time.Duration) string {
	d = d.Round(time.Second)
	if d < time.Minute {
		return fmt.Sprintf("%ds", int(d.Seconds()))
	}
	mins := int(d.Minutes())
	secs := int(d.Seconds()) % 60
	return fmt.Sprintf("%dm %02ds", mins, secs)
}
