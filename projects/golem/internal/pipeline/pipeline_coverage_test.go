package pipeline

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"charm.land/bubbles/v2/spinner"
	tea "charm.land/bubbletea/v2"

	"github.com/duplicateguid/golem/projects/golem/internal/taskrunner"
)

// quitNudgeInterval is how often the test harness re-sends a quit message to a
// timeline program that has stopped on a failure. The timeline deliberately
// stays interactive after a failed step so the user can scroll the logs, so a
// test driving that path has to supply the keystroke a human would.
const quitNudgeInterval = 100 * time.Millisecond

// headlessPipelineProgram builds a bubbletea program that touches no terminal,
// which is what makes [Pipeline.Run] runnable under `go test`.
func headlessPipelineProgram(m tea.Model, opts ...tea.ProgramOption) *tea.Program {
	base := []tea.ProgramOption{tea.WithInput(nil), tea.WithOutput(io.Discard)}
	return tea.NewProgram(m, append(base, opts...)...)
}

// useHeadlessPipeline swaps the program seam for the duration of the test.
func useHeadlessPipeline(t *testing.T, newProgram func(tea.Model) *tea.Program) {
	t.Helper()

	orig := newPipelineProgramFn
	t.Cleanup(func() { newPipelineProgramFn = orig })
	newPipelineProgramFn = newProgram
}

// nudger repeatedly sends a message to a program until it is stopped. It is
// started only once the pipeline is known to have finished, so the nudge cannot
// race ahead of the pipelineDoneMsg that carries the real outcome.
type nudger struct {
	start sync.Once
	stop  chan struct{}
	done  sync.WaitGroup
}

func newNudger(t *testing.T) *nudger {
	t.Helper()

	n := &nudger{stop: make(chan struct{})}
	t.Cleanup(n.halt)
	return n
}

// begin starts sending msg to prog every quitNudgeInterval, after an initial
// interval of grace so that messages already queued by executeSteps are
// processed first.
func (n *nudger) begin(prog *tea.Program, msg tea.Msg) {
	n.start.Do(func() {
		n.done.Add(1)
		go func() {
			defer n.done.Done()

			ticker := time.NewTicker(quitNudgeInterval)
			defer ticker.Stop()

			for {
				select {
				case <-n.stop:
					return
				case <-ticker.C:
					prog.Send(msg)
				}
			}
		}()
	})
}

func (n *nudger) halt() {
	select {
	case <-n.stop:
	default:
		close(n.stop)
	}
	n.done.Wait()
}

func TestPipelineRun(t *testing.T) {
	stepErr := errors.New("step blew up")

	tests := []struct {
		name         string
		steps        func(record func(string)) []StepEntry
		wantErrIs    error
		wantErrText  string
		wantRunOrder []string
	}{
		{
			name: "all steps run in order",
			steps: func(record func(string)) []StepEntry {
				return []StepEntry{
					{Name: "first", Run: func(context.Context, io.Writer) error { record("first"); return nil }},
					{Name: "second", Run: func(context.Context, io.Writer) error { record("second"); return nil }},
				}
			},
			wantRunOrder: []string{"first", "second"},
		},
		{
			name: "a false condition skips the step",
			steps: func(record func(string)) []StepEntry {
				return []StepEntry{
					{
						Name:      "skipped",
						Condition: func() bool { return false },
						Run:       func(context.Context, io.Writer) error { record("skipped"); return nil },
					},
					{Name: "ran", Run: func(context.Context, io.Writer) error { record("ran"); return nil }},
				}
			},
			wantRunOrder: []string{"ran"},
		},
		{
			name: "a true condition runs the step",
			steps: func(record func(string)) []StepEntry {
				return []StepEntry{
					{
						Name:      "conditional",
						Condition: func() bool { return true },
						Run:       func(context.Context, io.Writer) error { record("conditional"); return nil },
					},
				}
			},
			wantRunOrder: []string{"conditional"},
		},
		{
			name: "a failing step stops the pipeline",
			steps: func(record func(string)) []StepEntry {
				return []StepEntry{
					{Name: "boom", Run: func(_ context.Context, w io.Writer) error {
						record("boom")
						_, _ = w.Write([]byte("things went wrong\n"))
						return stepErr
					}},
					{Name: "never", Run: func(context.Context, io.Writer) error { record("never"); return nil }},
				}
			},
			wantErrIs:    stepErr,
			wantErrText:  `step "boom" failed`,
			wantRunOrder: []string{"boom"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var (
				mu    sync.Mutex
				order []string
			)
			record := func(name string) {
				mu.Lock()
				defer mu.Unlock()
				order = append(order, name)
			}

			nudge := newNudger(t)
			var prog *tea.Program
			useHeadlessPipeline(t, func(m tea.Model) *tea.Program {
				prog = headlessPipelineProgram(m)
				return prog
			})

			steps := tt.steps(record)
			// The timeline deliberately stays open after a failure, so arrange
			// for the quit to be sent only once a step has already reported its
			// error — that keeps it strictly behind the pipelineDoneMsg that
			// carries the real outcome.
			for i := range steps {
				inner := steps[i].Run
				steps[i].Run = func(ctx context.Context, w io.Writer) error {
					err := inner(ctx, w)
					if err != nil {
						nudge.begin(prog, explainQuitMsg{})
					}
					return err
				}
			}

			p := &Pipeline{Title: "test pipeline", Steps: steps}
			err := p.Run(taskrunner.NewTaskRunner(), io.Discard)

			assertPipelineErr(t, err, tt.wantErrIs, tt.wantErrText)

			mu.Lock()
			defer mu.Unlock()
			if strings.Join(order, ",") != strings.Join(tt.wantRunOrder, ",") {
				t.Errorf("steps run = %v, want %v", order, tt.wantRunOrder)
			}
		})
	}
}

func assertPipelineErr(t *testing.T, err, wantIs error, wantText string) {
	t.Helper()

	if wantIs == nil {
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		return
	}
	if err == nil {
		t.Fatal("expected an error, got nil")
	}
	if !errors.Is(err, wantIs) {
		t.Errorf("error = %v, want it to wrap %v", err, wantIs)
	}
	if wantText != "" && !strings.Contains(err.Error(), wantText) {
		t.Errorf("error = %q, want it to contain %q", err, wantText)
	}
}

func TestPipelineRun_ProgramFailureIsWrapped(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	useHeadlessPipeline(t, func(m tea.Model) *tea.Program {
		return headlessPipelineProgram(m, tea.WithContext(ctx))
	})

	p := &Pipeline{Title: "test pipeline", Steps: []StepEntry{
		{Name: "noop", Run: func(context.Context, io.Writer) error { return nil }},
	}}

	err := p.Run(taskrunner.NewTaskRunner(), io.Discard)
	if err == nil {
		t.Fatal("expected an error when the TUI cannot run, got nil")
	}
	if !strings.Contains(err.Error(), "TUI error") {
		t.Errorf("error = %q, want it to contain %q", err, "TUI error")
	}
}

func TestPipelineRun_ExplainRequestedWritesFailureLog(t *testing.T) {
	// writeFailureLog writes to a relative logs/ directory, so run from a temp
	// directory — the CI build container's working directory is read-only.
	t.Chdir(t.TempDir())

	stepErr := errors.New("compile failed")

	nudge := newNudger(t)
	var prog *tea.Program
	useHeadlessPipeline(t, func(m tea.Model) *tea.Program {
		prog = headlessPipelineProgram(m)
		return prog
	})

	p := &Pipeline{Title: "explain pipeline", Steps: []StepEntry{
		{Name: "compile step", Run: func(_ context.Context, w io.Writer) error {
			_, _ = w.Write([]byte("undefined symbol\n"))
			// 'e' is ignored while the pipeline is still running, so re-sending
			// it until the program stops is both safe and self-correcting.
			nudge.begin(prog, tea.KeyPressMsg{Code: 'e', Text: "e"})
			return stepErr
		}},
	}}

	err := p.Run(taskrunner.NewTaskRunner(), io.Discard)
	if err == nil {
		t.Fatal("expected an error, got nil")
	}

	var explainErr *ExplainRequestedError
	if !errors.As(err, &explainErr) {
		t.Fatalf("error = %v (%T), want an *ExplainRequestedError", err, err)
	}
	if explainErr.StepName != "compile step" {
		t.Errorf("step name = %q, want %q", explainErr.StepName, "compile step")
	}
	if explainErr.LogFile == "" {
		t.Fatal("no failure log path was recorded")
	}
	if !errors.Is(explainErr, stepErr) {
		t.Errorf("error = %v, want it to wrap the step error", explainErr)
	}

	data, readErr := os.ReadFile(explainErr.LogFile)
	if readErr != nil {
		t.Fatalf("reading failure log: %v", readErr)
	}
	if !strings.Contains(string(data), "undefined symbol") {
		t.Errorf("failure log = %q, want it to contain the step output", data)
	}
}

func TestExecuteSteps_CancelledContextIsReported(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	var ran atomicFlag
	p := &Pipeline{Title: "cancelled", Steps: []StepEntry{
		{Name: "never", Run: func(context.Context, io.Writer) error { ran.set(); return nil }},
	}}

	m := newTimelineModel(p, func() {})
	prog := headlessPipelineProgram(m)

	nudge := newNudger(t)
	type result struct {
		model tea.Model
		err   error
	}
	done := make(chan result, 1)
	go func() {
		final, err := prog.Run()
		done <- result{final, err}
	}()

	p.executeSteps(ctx, prog, taskrunner.NewTaskRunner(), io.Discard)
	nudge.begin(prog, explainQuitMsg{})

	select {
	case res := <-done:
		if res.err != nil {
			t.Fatalf("program run error: %v", res.err)
		}
		fm, ok := res.model.(timelineModel)
		if !ok {
			t.Fatalf("final model has type %T, want timelineModel", res.model)
		}
		if fm.err == nil {
			t.Fatal("expected the cancellation to be reported as an error")
		}
		if !errors.Is(fm.err, context.Canceled) {
			t.Errorf("error = %v, want it to wrap context.Canceled", fm.err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("the timeline program did not stop")
	}

	if ran.get() {
		t.Error("a step ran despite the context already being cancelled")
	}
}

// atomicFlag is a tiny mutex-guarded bool, used so the race detector stays
// happy about a flag written from a pipeline step goroutine.
type atomicFlag struct {
	mu sync.Mutex
	v  bool
}

func (f *atomicFlag) set() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.v = true
}

func (f *atomicFlag) get() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.v
}

func TestWriteFailureLog_Failures(t *testing.T) {
	tests := []struct {
		name    string
		prepare func(t *testing.T)
		wantErr string
	}{
		{
			name: "logs path is occupied by a file",
			prepare: func(t *testing.T) {
				t.Helper()
				if err := os.WriteFile("logs", []byte("not a directory"), 0o644); err != nil {
					t.Fatalf("seeding blocker file: %v", err)
				}
			},
			wantErr: "failed to create logs directory",
		},
		{
			name: "log file path is occupied by a directory",
			prepare: func(t *testing.T) {
				t.Helper()
				if err := os.MkdirAll(filepath.Join("logs", "build-step-failure.log"), 0o755); err != nil {
					t.Fatalf("seeding blocker directory: %v", err)
				}
			},
			wantErr: "failed to write failure log",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			tt.prepare(t)

			path, err := writeFailureLog("pipeline", "build step", "content")
			if err == nil {
				t.Fatalf("expected an error, got nil (path %q)", path)
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("error = %q, want it to contain %q", err, tt.wantErr)
			}
			if path != "" {
				t.Errorf("path = %q, want an empty string on failure", path)
			}
		})
	}
}

func TestTimelineModel_ViewMatchesViewContent(t *testing.T) {
	p := &Pipeline{Title: "view pipeline", Steps: []StepEntry{
		{Name: "step", Run: func(context.Context, io.Writer) error { return nil }},
	}}
	m := newTimelineModel(p, func() {})

	if got, want := m.View().Content, m.viewContent(); got != want {
		t.Errorf("View() rendered %q, want %q", got, want)
	}
}

func TestTimelineModel_ExplainQuitMsgQuits(t *testing.T) {
	p := &Pipeline{Title: "quit pipeline", Steps: []StepEntry{
		{Name: "step", Run: func(context.Context, io.Writer) error { return nil }},
	}}
	m := newTimelineModel(p, func() {})

	_, cmd := m.Update(explainQuitMsg{})
	if cmd == nil {
		t.Fatal("Update(explainQuitMsg) returned no command, want tea.Quit")
	}
	if _, ok := cmd().(tea.QuitMsg); !ok {
		t.Errorf("command produced %T, want tea.QuitMsg", cmd())
	}
}

func TestTickCmd(t *testing.T) {
	cmd := tickCmd()
	if cmd == nil {
		t.Fatal("tickCmd() returned nil")
	}

	if msg := cmd(); !isTickMsg(msg) {
		t.Errorf("tickCmd produced %T, want tickMsg", msg)
	}
}

func isTickMsg(msg tea.Msg) bool {
	_, ok := msg.(tickMsg)
	return ok
}

func TestRenderTitle_WidthEdges(t *testing.T) {
	tests := []struct {
		name  string
		width int
	}{
		{name: "unknown width falls back to a fixed gap", width: 0},
		{name: "width too narrow for a gap clamps to one space", width: 1},
		{name: "roomy width pads between the two halves", width: 120},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := renderTitle("my pipeline", 90*time.Second, tt.width)

			if !strings.Contains(got, "my pipeline") {
				t.Errorf("title = %q, want it to contain the pipeline name", got)
			}
		})
	}
}

func TestRenderStep_RendersChildren(t *testing.T) {
	var b strings.Builder
	step := Step{
		Name:   "parent",
		Status: StepDone,
		Children: []Step{
			{Name: "child-one", Status: StepDone},
			{Name: "child-two", Status: StepFailed},
		},
	}

	renderStep(&b, step, spinner.New(), 80, 2)

	out := b.String()
	for _, want := range []string{"parent", "child-one", "child-two"} {
		if !strings.Contains(out, want) {
			t.Errorf("render = %q, want it to contain %q", out, want)
		}
	}
}

func TestRenderLogViewport_ClampsHeight(t *testing.T) {
	got := renderLogViewport([]string{"only line"}, 0, 0, 80, false, nil, false, false)

	if !strings.Contains(got, "only line") {
		t.Errorf("viewport = %q, want it to contain the log line even at height 0", got)
	}
}

func TestWriteLogLines_ScrollBounds(t *testing.T) {
	tests := []struct {
		name         string
		lines        []string
		scrollOffset int
		height       int
		wantContains []string
		wantEmpty    bool
	}{
		{name: "no lines renders nothing", height: 5, wantEmpty: true},
		{
			name:         "negative offset clamps to the end of the buffer",
			lines:        []string{"one", "two", "three"},
			scrollOffset: -5,
			height:       3,
			wantContains: []string{"three"},
		},
		{
			name:         "offset past the start clamps to the first line",
			lines:        []string{"one", "two", "three"},
			scrollOffset: 99,
			height:       2,
			wantContains: []string{"one"},
		},
		{
			name:         "height larger than the buffer shows everything",
			lines:        []string{"one", "two"},
			height:       99,
			wantContains: []string{"one", "two"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var b strings.Builder
			writeLogLines(&b, tt.lines, tt.scrollOffset, tt.height, false)

			got := b.String()
			if tt.wantEmpty {
				if got != "" {
					t.Fatalf("render = %q, want an empty string", got)
				}
				return
			}
			for _, want := range tt.wantContains {
				if !strings.Contains(got, want) {
					t.Errorf("render = %q, want it to contain %q", got, want)
				}
			}
		})
	}
}
