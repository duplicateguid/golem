package pipeline

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"charm.land/bubbles/v2/spinner"
	tea "charm.land/bubbletea/v2"
)

// ---------- StepStatus.String() ----------

func TestStepStatusString(t *testing.T) {
	tests := []struct {
		name   string
		status StepStatus
		want   string
	}{
		{name: "pending", status: StepPending, want: "pending"},
		{name: "running", status: StepRunning, want: "running"},
		{name: "done", status: StepDone, want: "done"},
		{name: "failed", status: StepFailed, want: "failed"},
		{name: "skipped", status: StepSkipped, want: "skipped"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := tc.status.String()
			if got != tc.want {
				t.Fatalf("StepStatus(%d).String() = %q, want %q", tc.status, got, tc.want)
			}
		})
	}
}

// ---------- FormatDuration ----------

func TestFormatDuration(t *testing.T) {
	tests := []struct {
		name string
		d    time.Duration
		want string
	}{
		{name: "zero", d: 0, want: "0s"},
		{name: "3s", d: 3 * time.Second, want: "3s"},
		{name: "59s", d: 59 * time.Second, want: "59s"},
		{name: "72s", d: 72 * time.Second, want: "1m 12s"},
		{name: "124s", d: 124 * time.Second, want: "2m 04s"},
		{name: "5m", d: 5 * time.Minute, want: "5m 00s"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := FormatDuration(tc.d)
			if got != tc.want {
				t.Fatalf("FormatDuration(%v) = %q, want %q", tc.d, got, tc.want)
			}
		})
	}
}

// ---------- lineWriter ----------

func TestLineWriter(t *testing.T) {
	t.Run("complete_lines", func(t *testing.T) {
		var lines []string
		lw := newLineWriter(func(line string) {
			lines = append(lines, line)
		}, nil)

		n, err := lw.Write([]byte("alpha\nbeta\n"))
		if err != nil {
			t.Fatalf("Write returned error: %v", err)
		}
		if n != 11 {
			t.Fatalf("Write returned n=%d, want 11", n)
		}
		if len(lines) != 2 {
			t.Fatalf("got %d lines, want 2", len(lines))
		}
		if lines[0] != "alpha" {
			t.Fatalf("lines[0] = %q, want %q", lines[0], "alpha")
		}
		if lines[1] != "beta" {
			t.Fatalf("lines[1] = %q, want %q", lines[1], "beta")
		}
	})

	t.Run("partial_then_complete", func(t *testing.T) {
		var lines []string
		lw := newLineWriter(func(line string) {
			lines = append(lines, line)
		}, nil)

		n, err := lw.Write([]byte("hel"))
		if err != nil {
			t.Fatalf("Write returned error: %v", err)
		}
		if n != 3 {
			t.Fatalf("Write returned n=%d, want 3", n)
		}
		if len(lines) != 0 {
			t.Fatalf("got %d lines after partial write, want 0", len(lines))
		}

		n, err = lw.Write([]byte("lo\n"))
		if err != nil {
			t.Fatalf("Write returned error: %v", err)
		}
		if n != 3 {
			t.Fatalf("Write returned n=%d, want 3", n)
		}
		if len(lines) != 1 {
			t.Fatalf("got %d lines, want 1", len(lines))
		}
		if lines[0] != "hello" {
			t.Fatalf("lines[0] = %q, want %q", lines[0], "hello")
		}
	})

	t.Run("flush_partial", func(t *testing.T) {
		var lines []string
		lw := newLineWriter(func(line string) {
			lines = append(lines, line)
		}, nil)

		_, err := lw.Write([]byte("partial"))
		if err != nil {
			t.Fatalf("Write returned error: %v", err)
		}
		if len(lines) != 0 {
			t.Fatalf("got %d lines before flush, want 0", len(lines))
		}

		lw.Flush()

		if len(lines) != 1 {
			t.Fatalf("got %d lines after flush, want 1", len(lines))
		}
		if lines[0] != "partial" {
			t.Fatalf("lines[0] = %q, want %q", lines[0], "partial")
		}
	})

	t.Run("log_sink_receives_copy", func(t *testing.T) {
		var lines []string
		var sink bytes.Buffer
		lw := newLineWriter(func(line string) {
			lines = append(lines, line)
		}, &sink)

		input := []byte("line1\nline2\n")
		_, err := lw.Write(input)
		if err != nil {
			t.Fatalf("Write returned error: %v", err)
		}
		if sink.String() != string(input) {
			t.Fatalf("logSink got %q, want %q", sink.String(), string(input))
		}
	})
}

// ---------- renderStepList ----------

func TestRenderStepList(t *testing.T) {
	spin := spinner.New()
	spin.Spinner = spinner.Dot

	tests := []struct {
		name     string
		status   StepStatus
		contains string
	}{
		{name: "done_glyph", status: StepDone, contains: "✓"},
		{name: "failed_glyph", status: StepFailed, contains: "✗"},
		{name: "pending_glyph", status: StepPending, contains: "○"},
		{name: "skipped_glyph", status: StepSkipped, contains: "⊘"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			steps := []Step{{Name: "Test Step", Status: tc.status}}
			got := renderStepList(steps, spin, 80)
			if !strings.Contains(got, tc.contains) {
				t.Fatalf("renderStepList with %s: output missing %q\ngot: %q", tc.status, tc.contains, got)
			}
		})
	}

	t.Run("skipped_label", func(t *testing.T) {
		steps := []Step{{Name: "Test Step", Status: StepSkipped}}
		got := renderStepList(steps, spin, 80)
		if !strings.Contains(got, "(skipped)") {
			t.Fatalf("renderStepList with skipped status missing '(skipped)'\ngot: %q", got)
		}
	})
}

// ---------- renderTitle ----------

func TestRenderTitle(t *testing.T) {
	t.Run("width_zero", func(t *testing.T) {
		got := renderTitle("Build", 3*time.Second, 0)
		if !strings.Contains(got, "Build") {
			t.Fatalf("renderTitle missing title, got: %q", got)
		}
		if !strings.Contains(got, "3s") {
			t.Fatalf("renderTitle missing elapsed, got: %q", got)
		}
	})

	t.Run("width_60", func(t *testing.T) {
		got := renderTitle("Build", 3*time.Second, 60)
		if !strings.Contains(got, "Build") {
			t.Fatalf("renderTitle missing title, got: %q", got)
		}
		if !strings.Contains(got, "3s") {
			t.Fatalf("renderTitle missing elapsed, got: %q", got)
		}
		// With non-zero width the elapsed time should be right-aligned with padding.
		// Verify there is whitespace between title and elapsed.
		buildIdx := strings.Index(got, "Build")
		elapsedIdx := strings.Index(got, "3s")
		if elapsedIdx <= buildIdx {
			t.Fatalf("elapsed should be to the right of title, buildIdx=%d elapsedIdx=%d", buildIdx, elapsedIdx)
		}
	})
}

// ---------- renderSeparator ----------

func TestRenderSeparator(t *testing.T) {
	got := renderSeparator(40)

	if !strings.Contains(got, "─") {
		t.Fatalf("renderSeparator missing '─' character, got: %q", got)
	}
	if !strings.HasSuffix(got, "\n") {
		t.Fatalf("renderSeparator should end with newline, got: %q", got)
	}
}

// ---------- renderLogViewport ----------

func TestRenderLogViewport(t *testing.T) {
	tests := []struct {
		name       string
		lines      []string
		height     int
		scrollOff  int
		width      int
		done       bool
		err        error
		wantEmpty  bool
		contains   []string
		notContain []string
	}{
		{
			name:      "empty_lines_not_done",
			lines:     nil,
			height:    10,
			scrollOff: 0,
			width:     80,
			done:      false,
			err:       nil,
			wantEmpty: true,
		},
		{
			name:      "success_with_lines",
			lines:     []string{"output line 1", "output line 2"},
			height:    10,
			scrollOff: 0,
			width:     80,
			done:      true,
			err:       nil,
			contains:  []string{"Build complete"},
		},
		{
			name:      "error_few_lines",
			lines:     []string{"err line 1", "err line 2", "err line 3"},
			height:    20,
			scrollOff: 0,
			width:     80,
			done:      true,
			err:       errors.New("build failed"),
			contains:  []string{"err line 1", "err line 2", "err line 3"},
		},
		{
			name:       "error_many_lines_truncated",
			lines:      generateLines(30),
			height:     20,
			scrollOff:  0,
			width:      80,
			done:       true,
			err:        errors.New("build failed"),
			contains:   []string{"showing 20", "line 29"},
			notContain: []string{"line 00", "line 01", "line 02", "line 09"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := renderLogViewport(tc.lines, tc.height, tc.scrollOff, tc.width, tc.done, tc.err, false, false)

			if tc.wantEmpty {
				if got != "" {
					t.Fatalf("expected empty string, got: %q", got)
				}
				return
			}

			for _, s := range tc.contains {
				if !strings.Contains(got, s) {
					t.Fatalf("output missing %q\ngot:\n%s", s, got)
				}
			}

			for _, s := range tc.notContain {
				if strings.Contains(got, s) {
					t.Fatalf("output should not contain %q\ngot:\n%s", s, got)
				}
			}
		})
	}
}

func generateLines(n int) []string {
	lines := make([]string, n)
	for i := range n {
		lines[i] = fmt.Sprintf("line %02d", i)
	}
	return lines
}

// ---------- viewportHeight ----------

func TestViewportHeight(t *testing.T) {
	tests := []struct {
		name      string
		height    int
		stepCount int
		want      int
	}{
		{
			name:      "normal",
			height:    30,
			stepCount: 5,
			want:      21, // 30 - 2 - 5 - 1 - 1
		},
		{
			name:      "very_small_clamped",
			height:    5,
			stepCount: 3,
			want:      5, // 5 - 2 - 3 - 1 - 1 = -2 → clamped to 5
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m := timelineModel{
				height: tc.height,
				steps:  make([]Step, tc.stepCount),
			}
			got := m.viewportHeight()
			if got != tc.want {
				t.Fatalf("viewportHeight() = %d, want %d", got, tc.want)
			}
		})
	}
}

// ---------- newTimelineModel ----------

func TestNewTimelineModel(t *testing.T) {
	p := &Pipeline{
		Title: "Test Pipeline",
		Steps: []StepEntry{
			{Name: "step-a"},
			{Name: "step-b"},
			{Name: "step-c"},
		},
	}
	cancel := func() {} // no-op cancel for testing
	m := newTimelineModel(p, context.CancelFunc(cancel))

	if len(m.steps) != 3 {
		t.Fatalf("expected 3 steps, got %d", len(m.steps))
	}

	for i, step := range m.steps {
		if step.Status != StepPending {
			t.Fatalf("step[%d].Status = %v, want StepPending", i, step.Status)
		}
		if step.Name != p.Steps[i].Name {
			t.Fatalf("step[%d].Name = %q, want %q", i, step.Name, p.Steps[i].Name)
		}
	}

	if m.activeStep != -1 {
		t.Fatalf("activeStep = %d, want -1", m.activeStep)
	}
	if m.done {
		t.Fatal("done should be false")
	}
	if m.err != nil {
		t.Fatalf("err should be nil, got %v", m.err)
	}
}

// ---------- viewportHeight maximized ----------

func TestViewportHeight_Maximized(t *testing.T) {
	m := timelineModel{
		height:    30,
		steps:     make([]Step, 5),
		maximized: true,
	}
	// maximized: 30 - 2 (title+blank) - 1 (sep) - 1 (footer) = 26
	got := m.viewportHeight()
	if got != 26 {
		t.Fatalf("viewportHeight() maximized = %d, want 26", got)
	}
}

// ---------- renderFooter ----------

func TestRenderFooter(t *testing.T) {
	tests := []struct {
		name      string
		done      bool
		err       error
		maximized bool
		contains  string
	}{
		{
			name:     "running",
			done:     false,
			err:      nil,
			contains: "cancel",
		},
		{
			name:      "failure_normal",
			done:      true,
			err:       errors.New("fail"),
			maximized: false,
			contains:  "maximize",
		},
		{
			name:      "failure_maximized",
			done:      true,
			err:       errors.New("fail"),
			maximized: true,
			contains:  "minimize",
		},
		{
			name: "success",
			done: true,
			err:  nil,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := renderFooter(tc.done, tc.err, tc.maximized)
			if tc.contains != "" && !strings.Contains(got, tc.contains) {
				t.Fatalf("footer missing %q\ngot: %q", tc.contains, got)
			}
			if tc.done && tc.err == nil && got != "" {
				t.Fatalf("success footer should be empty, got: %q", got)
			}
		})
	}
}

// ---------- ExplainRequestedError ----------

func TestExplainRequestedError(t *testing.T) {
	origErr := errors.New("build failed")
	explainErr := &ExplainRequestedError{
		StepName: "Build projects",
		LogFile:  "/tmp/logs/build-projects-failure.log",
		Err:      origErr,
	}

	if explainErr.Error() != "build failed" {
		t.Fatalf("Error() = %q, want %q", explainErr.Error(), "build failed")
	}
	if explainErr.Unwrap() != origErr {
		t.Fatal("Unwrap() did not return original error")
	}
	if explainErr.StepName != "Build projects" {
		t.Fatalf("StepName = %q, want %q", explainErr.StepName, "Build projects")
	}
	if explainErr.LogFile != "/tmp/logs/build-projects-failure.log" {
		t.Fatalf("LogFile = %q, want %q", explainErr.LogFile, "/tmp/logs/build-projects-failure.log")
	}
}

// ---------- Model Update handlers ----------

func testModel(opts ...func(*timelineModel)) timelineModel {
	p := &Pipeline{
		Title: "test",
		Steps: []StepEntry{
			{Name: "step-a"},
			{Name: "step-b"},
		},
	}
	m := newTimelineModel(p, func() {})
	m.width = 80
	m.height = 30
	for _, opt := range opts {
		opt(&m)
	}
	return m
}

func TestHandleWindowSize(t *testing.T) {
	m := testModel()
	out, _ := m.handleWindowSize(tea.WindowSizeMsg{Width: 120, Height: 40})
	got := out.(timelineModel)
	if got.width != 120 || got.height != 40 {
		t.Fatalf("width=%d height=%d, want 120, 40", got.width, got.height)
	}
}

func TestHandleStepStart(t *testing.T) {
	m := testModel()
	out, _ := m.handleStepStart(stepStartMsg{index: 0})
	got := out.(timelineModel)
	if got.activeStep != 0 {
		t.Fatalf("activeStep = %d, want 0", got.activeStep)
	}
	if got.steps[0].Status != StepRunning {
		t.Fatalf("status = %v, want StepRunning", got.steps[0].Status)
	}
}

func TestHandleStepStart_OutOfBounds(t *testing.T) {
	m := testModel()
	out, _ := m.handleStepStart(stepStartMsg{index: 99})
	got := out.(timelineModel)
	if got.activeStep != 99 {
		t.Fatalf("activeStep = %d, want 99", got.activeStep)
	}
}

func TestHandleStepSkipped(t *testing.T) {
	m := testModel()
	out, _ := m.handleStepSkipped(stepSkippedMsg{index: 1})
	got := out.(timelineModel)
	if got.steps[1].Status != StepSkipped {
		t.Fatalf("status = %v, want StepSkipped", got.steps[1].Status)
	}
}

func TestHandleStepSkipped_OutOfBounds(t *testing.T) {
	m := testModel()
	out, _ := m.handleStepSkipped(stepSkippedMsg{index: -1})
	got := out.(timelineModel)
	// Should not panic; steps unchanged.
	if got.steps[0].Status != StepPending {
		t.Fatalf("status = %v, want StepPending", got.steps[0].Status)
	}
}

func TestHandleStepOutput(t *testing.T) {
	m := testModel()
	out, _ := m.handleStepOutput(stepOutputMsg{index: 0, line: "hello"})
	got := out.(timelineModel)
	if len(got.logLines) != 1 || got.logLines[0] != "hello" {
		t.Fatalf("logLines = %v, want [hello]", got.logLines)
	}
	if len(got.steps[0].Lines) != 1 || got.steps[0].Lines[0] != "hello" {
		t.Fatalf("step lines = %v, want [hello]", got.steps[0].Lines)
	}
	if got.scrollOffset != 0 {
		t.Fatalf("scrollOffset = %d, want 0", got.scrollOffset)
	}
}

func TestHandleStepDone_Success(t *testing.T) {
	m := testModel()
	dur := 3 * time.Second
	out, _ := m.handleStepDone(stepDoneMsg{index: 0, err: nil, duration: dur})
	got := out.(timelineModel)
	if got.steps[0].Status != StepDone {
		t.Fatalf("status = %v, want StepDone", got.steps[0].Status)
	}
	if got.steps[0].Duration != dur {
		t.Fatalf("duration = %v, want %v", got.steps[0].Duration, dur)
	}
}

func TestHandleStepDone_Failure(t *testing.T) {
	m := testModel()
	out, _ := m.handleStepDone(stepDoneMsg{index: 0, err: errors.New("fail"), duration: time.Second})
	got := out.(timelineModel)
	if got.steps[0].Status != StepFailed {
		t.Fatalf("status = %v, want StepFailed", got.steps[0].Status)
	}
	if got.steps[0].Err == nil {
		t.Fatal("Err should be set")
	}
}

func TestHandleStepDone_OutOfBounds(t *testing.T) {
	m := testModel()
	out, _ := m.handleStepDone(stepDoneMsg{index: -1})
	got := out.(timelineModel)
	// Should not panic.
	if got.steps[0].Status != StepPending {
		t.Fatalf("status = %v, want StepPending", got.steps[0].Status)
	}
}

func TestHandlePipelineDone_Success(t *testing.T) {
	m := testModel()
	out, cmd := m.handlePipelineDone(pipelineDoneMsg{err: nil})
	got := out.(timelineModel)
	if !got.done {
		t.Fatal("done should be true")
	}
	if got.err != nil {
		t.Fatalf("err = %v, want nil", got.err)
	}
	if cmd == nil {
		t.Fatal("cmd should be tea.Quit")
	}
}

func TestHandlePipelineDone_Failure(t *testing.T) {
	m := testModel()
	out, cmd := m.handlePipelineDone(pipelineDoneMsg{err: errors.New("fail")})
	got := out.(timelineModel)
	if !got.done {
		t.Fatal("done should be true")
	}
	if got.err == nil {
		t.Fatal("err should be set")
	}
	if cmd != nil {
		t.Fatal("cmd should be nil on failure (stay interactive)")
	}
}

func TestHandleTick_Running(t *testing.T) {
	m := testModel()
	m.startTime = time.Now().Add(-5 * time.Second)
	out, cmd := m.handleTick()
	got := out.(timelineModel)
	if got.totalElapsed < 4*time.Second {
		t.Fatalf("totalElapsed = %v, want >= 4s", got.totalElapsed)
	}
	if cmd == nil {
		t.Fatal("tick should schedule another tick when not done")
	}
}

func TestHandleTick_Done(t *testing.T) {
	m := testModel(func(m *timelineModel) { m.done = true })
	_, cmd := m.handleTick()
	if cmd != nil {
		t.Fatal("tick should not schedule when done")
	}
}

func TestHandleKeyMsg_Delegates(t *testing.T) {
	// Running state: 'q' should cancel.
	m := testModel()
	out, cmd := m.handleKeyMsg(tea.KeyPressMsg{Code: 'q', Text: "q"})
	got := out.(timelineModel)
	if !got.done {
		t.Fatal("q should cancel and set done=true when running")
	}
	if cmd == nil {
		t.Fatal("q should return tea.Quit")
	}

	// Completed state: 'q' should quit.
	m2 := testModel(func(m *timelineModel) {
		m.done = true
		m.err = errors.New("fail")
	})
	_, cmd2 := m2.handleKeyMsg(tea.KeyPressMsg{Code: 'q', Text: "q"})
	if cmd2 == nil {
		t.Fatal("q in completed state should return tea.Quit")
	}
}

// ---------- Scroll helpers ----------

func TestScrollUp(t *testing.T) {
	m := testModel()
	m.logLines = generateLines(50)
	m.scrollUp(10)
	if m.scrollOffset != 10 {
		t.Fatalf("scrollOffset = %d, want 10", m.scrollOffset)
	}
}

func TestScrollUp_ClampsAtMax(t *testing.T) {
	m := testModel()
	m.logLines = generateLines(5)
	m.scrollUp(100)
	// With 5 lines and viewport ~21, max offset = 0.
	if m.scrollOffset != 0 {
		t.Fatalf("scrollOffset = %d, want 0", m.scrollOffset)
	}
}

func TestScrollDown(t *testing.T) {
	m := testModel()
	m.scrollOffset = 10
	m.scrollDown(3)
	if m.scrollOffset != 7 {
		t.Fatalf("scrollOffset = %d, want 7", m.scrollOffset)
	}
}

func TestScrollDown_ClampsAtZero(t *testing.T) {
	m := testModel()
	m.scrollOffset = 2
	m.scrollDown(10)
	if m.scrollOffset != 0 {
		t.Fatalf("scrollOffset = %d, want 0", m.scrollOffset)
	}
}

// ---------- Key handlers ----------

func TestRunningKey_ScrollUp(t *testing.T) {
	m := testModel()
	m.logLines = generateLines(50)
	out, _ := m.handleRunningKey(tea.KeyPressMsg{Code: tea.KeyUp})
	got := out.(timelineModel)
	if got.scrollOffset != 1 {
		t.Fatalf("scrollOffset = %d, want 1", got.scrollOffset)
	}
}

func TestRunningKey_PageDown(t *testing.T) {
	m := testModel()
	m.scrollOffset = 20
	out, _ := m.handleRunningKey(tea.KeyPressMsg{Code: tea.KeyPgDown})
	got := out.(timelineModel)
	if got.scrollOffset != 5 {
		t.Fatalf("scrollOffset = %d, want 5", got.scrollOffset)
	}
}

func TestCompletedKey_Maximize(t *testing.T) {
	m := testModel(func(m *timelineModel) { m.done = true; m.err = errors.New("x") })
	out, _ := m.handleCompletedKey(tea.KeyPressMsg{Code: 'm', Text: "m"})
	got := out.(timelineModel)
	if !got.maximized {
		t.Fatal("m should toggle maximized to true")
	}
}

func TestCompletedKey_Explain(t *testing.T) {
	m := testModel(func(m *timelineModel) { m.done = true; m.err = errors.New("x") })
	out, cmd := m.handleCompletedKey(tea.KeyPressMsg{Code: 'e', Text: "e"})
	got := out.(timelineModel)
	if !got.explainRequested {
		t.Fatal("e should set explainRequested")
	}
	if cmd == nil {
		t.Fatal("e should return a tick command")
	}
}

func TestCompletedKey_Explain_NoErrorNoop(t *testing.T) {
	m := testModel(func(m *timelineModel) { m.done = true })
	out, _ := m.handleCompletedKey(tea.KeyPressMsg{Code: 'e', Text: "e"})
	got := out.(timelineModel)
	if got.explainRequested {
		t.Fatal("e with no error should not set explainRequested")
	}
}

// ---------- View ----------

func TestView_Running(t *testing.T) {
	m := testModel()
	m.logLines = []string{"line1", "line2"}
	m.totalElapsed = 5 * time.Second
	out := m.viewContent()
	if !strings.Contains(out, "test") {
		t.Fatal("View should contain pipeline title")
	}
	if !strings.Contains(out, "step-a") {
		t.Fatal("View should contain step names")
	}
	if !strings.Contains(out, "cancel") {
		t.Fatal("View should show cancel hint when running")
	}
}

func TestView_Done_Error(t *testing.T) {
	m := testModel(func(m *timelineModel) {
		m.done = true
		m.err = errors.New("fail")
		m.logLines = []string{"error output"}
	})
	out := m.viewContent()
	if !strings.Contains(out, "error output") {
		t.Fatal("View should show error log lines")
	}
	if !strings.Contains(out, "quit") {
		t.Fatal("View should show quit hint on error")
	}
}

func TestView_Done_ExplainRequested(t *testing.T) {
	m := testModel(func(m *timelineModel) {
		m.done = true
		m.err = errors.New("fail")
		m.explainRequested = true
		m.logLines = []string{"error output"}
	})
	out := m.viewContent()
	// Explain footer should be empty (spinner takes over externally).
	if strings.Contains(out, "quit") {
		t.Fatal("View should not show shortcuts when explain requested")
	}
}

func TestView_Maximized(t *testing.T) {
	m := testModel(func(m *timelineModel) {
		m.done = true
		m.err = errors.New("fail")
		m.maximized = true
	})
	out := m.viewContent()
	if strings.Contains(out, "step-a") {
		t.Fatal("maximized view should hide step list")
	}
	if !strings.Contains(out, "minimize") {
		t.Fatal("maximized view should show minimize hint")
	}
}

func TestView_HeightPadding_Running(t *testing.T) {
	m := testModel()
	m.height = 20
	out := m.viewContent()
	lines := strings.Count(out, "\n")
	if lines < 19 {
		t.Fatalf("running view should pad to height, got %d lines", lines)
	}
}

func TestView_NoPadding_Done(t *testing.T) {
	m := testModel(func(m *timelineModel) { m.done = true })
	m.height = 20
	out := m.viewContent()
	// Done view should NOT pad; line count should be much less than height.
	lines := strings.Count(out, "\n")
	if lines >= 19 {
		t.Fatalf("done view should not pad, got %d lines", lines)
	}
}

// ---------- View rendering gaps ----------

func TestRenderActiveLog_Empty(t *testing.T) {
	got := renderActiveLog(nil, 10, 0, false)
	if got != "" {
		t.Fatalf("expected empty, got %q", got)
	}
}

func TestRenderActiveLog_CapAtMaxLogLines(t *testing.T) {
	lines := generateLines(30)
	got := renderActiveLog(lines, 30, 0, false)
	rendered := strings.Count(got, "\n")
	if rendered > maxLogLines {
		t.Fatalf("active log should cap at %d lines, got %d", maxLogLines, rendered)
	}
}

func TestRenderActiveLog_Scrolled(t *testing.T) {
	lines := generateLines(20)
	got := renderActiveLog(lines, 15, 0, true)
	// With scrolled=true, should use lighter color (just verify it renders)
	if !strings.Contains(got, "line 19") {
		t.Fatal("scrolled active log should show last line")
	}
}

func TestRenderExplainFooter(t *testing.T) {
	got := renderExplainFooter()
	if got != "" {
		t.Fatalf("explain footer should be empty, got %q", got)
	}
}

func TestTailLines(t *testing.T) {
	tests := []struct {
		name  string
		lines []string
		n     int
		want  int
	}{
		{"fewer_than_n", []string{"a", "b"}, 5, 2},
		{"exact", []string{"a", "b", "c"}, 3, 3},
		{"more_than_n", []string{"a", "b", "c", "d"}, 2, 2},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := tailLines(tc.lines, tc.n)
			if len(got) != tc.want {
				t.Fatalf("tailLines(%d) returned %d items, want %d", tc.n, len(got), tc.want)
			}
		})
	}
}

func TestStepGlyph_Running(t *testing.T) {
	s := spinner.New()
	glyph, suffix := stepGlyph(StepRunning, s)
	if glyph == "" {
		t.Fatal("running glyph should not be empty")
	}
	if suffix != "" {
		t.Fatalf("running suffix should be empty, got %q", suffix)
	}
}

func TestStepGlyph_Unknown(t *testing.T) {
	s := spinner.New()
	glyph, _ := stepGlyph(StepStatus(99), s)
	if !strings.Contains(glyph, "?") {
		t.Fatal("unknown status should produce ? glyph")
	}
}

func TestShowDuration(t *testing.T) {
	tests := []struct {
		status StepStatus
		want   bool
	}{
		{StepDone, true},
		{StepFailed, true},
		{StepRunning, true},
		{StepPending, false},
		{StepSkipped, false},
	}
	for _, tc := range tests {
		got := showDuration(tc.status)
		if got != tc.want {
			t.Fatalf("showDuration(%v) = %v, want %v", tc.status, got, tc.want)
		}
	}
}

func TestWriteLogLines_Scrolled(t *testing.T) {
	lines := generateLines(10)
	var b strings.Builder
	writeLogLines(&b, lines, 0, 5, true)
	got := b.String()
	if !strings.Contains(got, "line 09") {
		t.Fatal("scrolled writeLogLines should contain last line")
	}
}

func TestWriteLogLines_Empty(t *testing.T) {
	var b strings.Builder
	writeLogLines(&b, nil, 0, 5, false)
	if b.Len() != 0 {
		t.Fatal("writeLogLines with nil should produce no output")
	}
}

// ---------- Keys ----------

func TestRunningKeys(t *testing.T) {
	k := runningKeys()
	if !k.Cancel.Enabled() {
		t.Fatal("Cancel should be enabled")
	}
	if !k.Up.Enabled() {
		t.Fatal("Up should be enabled")
	}
	if !k.PageUp.Enabled() {
		t.Fatal("PageUp should be enabled")
	}
}

func TestCompletedKeys(t *testing.T) {
	k := completedKeys()
	if !k.Quit.Enabled() {
		t.Fatal("Quit should be enabled")
	}
	if !k.Maximize.Enabled() {
		t.Fatal("Maximize should be enabled")
	}
	if !k.Explain.Enabled() {
		t.Fatal("Explain should be enabled")
	}
}

// ---------- Update dispatch ----------

func TestUpdate_ExplainQuitMsg(t *testing.T) {
	m := testModel(func(m *timelineModel) {
		m.done = true
		m.err = errors.New("x")
		m.explainRequested = true
	})
	_, cmd := m.Update(explainQuitMsg{})
	if cmd == nil {
		t.Fatal("explainQuitMsg should return tea.Quit")
	}
}

func TestUpdate_SpinnerTick(t *testing.T) {
	m := testModel()
	_, cmd := m.Update(m.spinner.Tick())
	// Spinner tick should update spinner and return another tick.
	if cmd == nil {
		t.Fatal("spinner tick should return a command")
	}
}

func TestInit(t *testing.T) {
	m := testModel()
	cmd := m.Init()
	if cmd == nil {
		t.Fatal("Init should return a batch command")
	}
}

// ---------- Additional Update dispatch ----------

func TestUpdate_WindowSizeMsg(t *testing.T) {
	m := testModel()
	out, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 50})
	got := out.(timelineModel)
	if got.width != 100 {
		t.Fatalf("width = %d, want 100", got.width)
	}
}

func TestUpdate_StepStartMsg(t *testing.T) {
	m := testModel()
	out, _ := m.Update(stepStartMsg{index: 0})
	got := out.(timelineModel)
	if got.steps[0].Status != StepRunning {
		t.Fatal("step should be running")
	}
}

func TestUpdate_StepSkippedMsg(t *testing.T) {
	m := testModel()
	out, _ := m.Update(stepSkippedMsg{index: 1})
	got := out.(timelineModel)
	if got.steps[1].Status != StepSkipped {
		t.Fatal("step should be skipped")
	}
}

func TestUpdate_StepOutputMsg(t *testing.T) {
	m := testModel()
	out, _ := m.Update(stepOutputMsg{index: 0, line: "hi"})
	got := out.(timelineModel)
	if len(got.logLines) != 1 {
		t.Fatal("should have 1 log line")
	}
}

func TestUpdate_StepDoneMsg(t *testing.T) {
	m := testModel()
	out, _ := m.Update(stepDoneMsg{index: 0, duration: time.Second})
	got := out.(timelineModel)
	if got.steps[0].Status != StepDone {
		t.Fatal("step should be done")
	}
}

func TestUpdate_PipelineDoneMsg(t *testing.T) {
	m := testModel()
	out, _ := m.Update(pipelineDoneMsg{err: nil})
	got := out.(timelineModel)
	if !got.done {
		t.Fatal("should be done")
	}
}

func TestUpdate_TickMsg(t *testing.T) {
	m := testModel()
	m.startTime = time.Now().Add(-2 * time.Second)
	out, cmd := m.Update(tickMsg(time.Now()))
	got := out.(timelineModel)
	if got.totalElapsed < time.Second {
		t.Fatal("elapsed should have been updated")
	}
	if cmd == nil {
		t.Fatal("tick should schedule another tick")
	}
}

func TestUpdate_UnknownMsg(t *testing.T) {
	m := testModel()
	_, cmd := m.Update("unknown msg type")
	if cmd != nil {
		t.Fatal("unknown msg should return nil cmd")
	}
}

// ---------- Completed key scroll ----------

func TestCompletedKey_ScrollUp(t *testing.T) {
	m := testModel(func(m *timelineModel) {
		m.done = true
		m.err = errors.New("x")
		m.logLines = generateLines(50)
	})
	out, _ := m.handleCompletedKey(tea.KeyPressMsg{Code: tea.KeyUp})
	got := out.(timelineModel)
	if got.scrollOffset < 1 {
		t.Fatal("scroll up should increase offset")
	}
}

func TestCompletedKey_ScrollDown(t *testing.T) {
	m := testModel(func(m *timelineModel) {
		m.done = true
		m.err = errors.New("x")
		m.scrollOffset = 5
	})
	out, _ := m.handleCompletedKey(tea.KeyPressMsg{Code: tea.KeyDown})
	got := out.(timelineModel)
	if got.scrollOffset != 4 {
		t.Fatalf("scrollOffset = %d, want 4", got.scrollOffset)
	}
}

func TestCompletedKey_PageUp(t *testing.T) {
	m := testModel(func(m *timelineModel) {
		m.done = true
		m.err = errors.New("x")
		m.logLines = generateLines(100)
	})
	out, _ := m.handleCompletedKey(tea.KeyPressMsg{Code: tea.KeyPgUp})
	got := out.(timelineModel)
	if got.scrollOffset < 1 {
		t.Fatal("page up should increase offset")
	}
}

func TestCompletedKey_PageDown(t *testing.T) {
	m := testModel(func(m *timelineModel) {
		m.done = true
		m.err = errors.New("x")
		m.scrollOffset = 20
	})
	out, _ := m.handleCompletedKey(tea.KeyPressMsg{Code: tea.KeyPgDown})
	got := out.(timelineModel)
	if got.scrollOffset >= 20 {
		t.Fatal("page down should decrease offset")
	}
}

// ---------- renderChild ----------

func TestRenderChild(t *testing.T) {
	s := spinner.New()
	step := Step{Name: "child-step", Status: StepDone, Duration: 2 * time.Second}
	var b strings.Builder
	renderChild(&b, step, s, 80, 4)
	got := b.String()
	if !strings.Contains(got, "child-step") {
		t.Fatal("renderChild should contain step name")
	}
	if !strings.Contains(got, "✓") {
		t.Fatal("renderChild should contain done glyph")
	}
}

// ---------- renderSeparator with width=0 ----------

func TestRenderSeparator_ZeroWidth(t *testing.T) {
	got := renderSeparator(0)
	if got == "" {
		t.Fatal("separator should not be empty even with width=0")
	}
}

// ---------- appendDotLeader with short name ----------

func TestAppendDotLeader_ShortWidth(t *testing.T) {
	got := appendDotLeader("  ✓ test", "2s", 10)
	// With very short width, should still produce output.
	if got == "" {
		t.Fatal("appendDotLeader should produce output")
	}
}

// ---------- showDuration unknown status ----------

func TestShowDuration_Unknown(t *testing.T) {
	got := showDuration(StepStatus(99))
	if got {
		t.Fatal("unknown status should return false")
	}
}

// ---------- StepStatus.String unknown ----------

func TestStepStatusString_Unknown(t *testing.T) {
	got := StepStatus(99).String()
	if got != "unknown" {
		t.Fatalf("unknown status String() = %q, want 'unknown'", got)
	}
}

// ---------- handleRunningKey branches ----------

func TestRunningKey_Cancel(t *testing.T) {
	cancelled := false
	m := testModel(func(m *timelineModel) {
		m.cancelFn = func() { cancelled = true }
	})
	_, cmd := m.handleRunningKey(tea.KeyPressMsg{Mod: tea.ModCtrl, Code: 'c'})
	if !cancelled {
		t.Fatal("cancel should have been called")
	}
	if cmd == nil {
		t.Fatal("cancel should return tea.Quit")
	}
}

func TestRunningKey_ScrollUpDown(t *testing.T) {
	m := testModel(func(m *timelineModel) {
		m.logLines = generateLines(50)
		m.scrollOffset = 5
	})
	up, _ := m.handleRunningKey(tea.KeyPressMsg{Code: tea.KeyUp})
	gotUp := up.(timelineModel)
	if gotUp.scrollOffset != 6 {
		t.Fatalf("up: scrollOffset = %d, want 6", gotUp.scrollOffset)
	}

	down, _ := m.handleRunningKey(tea.KeyPressMsg{Code: tea.KeyDown})
	gotDown := down.(timelineModel)
	if gotDown.scrollOffset != 4 {
		t.Fatalf("down: scrollOffset = %d, want 4", gotDown.scrollOffset)
	}
}

func TestRunningKey_PageUpDown(t *testing.T) {
	m := testModel(func(m *timelineModel) {
		m.logLines = generateLines(100)
		m.scrollOffset = maxLogLines
	})
	up, _ := m.handleRunningKey(tea.KeyPressMsg{Code: tea.KeyPgUp})
	gotUp := up.(timelineModel)
	if gotUp.scrollOffset != maxLogLines*2 {
		t.Fatalf("pgup: scrollOffset = %d, want %d", gotUp.scrollOffset, maxLogLines*2)
	}

	down, _ := m.handleRunningKey(tea.KeyPressMsg{Code: tea.KeyPgDown})
	gotDown := down.(timelineModel)
	if gotDown.scrollOffset != 0 {
		t.Fatalf("pgdown: scrollOffset = %d, want 0", gotDown.scrollOffset)
	}
}

// ---------- handleCompletedKey additional branches ----------

func TestCompletedKey_MaximizeToggle(t *testing.T) {
	m := testModel(func(m *timelineModel) {
		m.done = true
		m.maximized = false
	})
	out, _ := m.handleCompletedKey(tea.KeyPressMsg{Code: 'm', Text: "m"})
	got := out.(timelineModel)
	if !got.maximized {
		t.Fatal("maximize toggle should set maximized=true")
	}
}

func TestCompletedKey_Quit(t *testing.T) {
	m := testModel(func(m *timelineModel) {
		m.done = true
	})
	_, cmd := m.handleCompletedKey(tea.KeyPressMsg{Code: 'q', Text: "q"})
	if cmd == nil {
		t.Fatal("quit should return tea.Quit")
	}
}

func TestCompletedKey_ExplainNoErr(t *testing.T) {
	m := testModel(func(m *timelineModel) {
		m.done = true
		m.err = nil // no error
	})
	out, cmd := m.handleCompletedKey(tea.KeyPressMsg{Code: 'e', Text: "e"})
	got := out.(timelineModel)
	if got.explainRequested {
		t.Fatal("explain should not be requested when err is nil")
	}
	if cmd != nil {
		t.Fatal("should return nil cmd when no error")
	}
}

// ---------- renderTitle with narrow width ----------

func TestRenderTitle_NarrowWidth(t *testing.T) {
	got := renderTitle("Test Pipeline", 0, 30)
	if !strings.Contains(got, "Test Pipeline") {
		t.Fatal("should contain title")
	}
}

// ---------- writeLogLines scrolled style ----------

func TestWriteLogLines_ScrolledStyle(t *testing.T) {
	var b strings.Builder
	lines := []string{"line1", "line2", "line3"}
	writeLogLines(&b, lines, 0, 10, true)
	got := b.String()
	if !strings.Contains(got, "line1") {
		t.Fatal("should contain log lines")
	}
}

// ---------- failedStepLog ----------

func TestFailedStepLog(t *testing.T) {
	tests := []struct {
		name         string
		steps        []Step
		allLines     []string
		wantContent  string
		wantStepName string
	}{
		{
			name: "returns failed step lines only",
			steps: []Step{
				{Name: "Step A", Status: StepDone, Lines: []string{"a1", "a2"}},
				{Name: "Step B", Status: StepFailed, Lines: []string{"b1", "b2", "b3"}},
			},
			allLines:     []string{"a1", "a2", "b1", "b2", "b3"},
			wantContent:  "b1\nb2\nb3",
			wantStepName: "Step B",
		},
		{
			name: "returns first failed step when multiple fail",
			steps: []Step{
				{Name: "First Fail", Status: StepFailed, Lines: []string{"f1"}},
				{Name: "Second Fail", Status: StepFailed, Lines: []string{"f2"}},
			},
			allLines:     []string{"f1", "f2"},
			wantContent:  "f1",
			wantStepName: "First Fail",
		},
		{
			name: "falls back to all lines when no step failed",
			steps: []Step{
				{Name: "Step A", Status: StepDone, Lines: []string{"a1"}},
				{Name: "Step B", Status: StepDone, Lines: []string{"b1"}},
			},
			allLines:     []string{"a1", "b1"},
			wantContent:  "a1\nb1",
			wantStepName: "unknown",
		},
		{
			name:         "empty steps falls back to all lines",
			steps:        []Step{},
			allLines:     []string{"log1"},
			wantContent:  "log1",
			wantStepName: "unknown",
		},
		{
			name: "failed step with no lines returns empty content",
			steps: []Step{
				{Name: "Empty Fail", Status: StepFailed, Lines: nil},
			},
			allLines:     []string{"x"},
			wantContent:  "",
			wantStepName: "Empty Fail",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			content, stepName := failedStepLog(tc.steps, tc.allLines)
			if content != tc.wantContent {
				t.Fatalf("content = %q, want %q", content, tc.wantContent)
			}
			if stepName != tc.wantStepName {
				t.Fatalf("stepName = %q, want %q", stepName, tc.wantStepName)
			}
		})
	}
}

// ---------- sanitiseStepName ----------

func TestSanitiseStepName(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{name: "simple", in: "Build projects", want: "build-projects"},
		{name: "special chars", in: "Validate Helm charts!", want: "validate-helm-charts"},
		{name: "multiple spaces", in: "Build  container  images", want: "build-container-images"},
		{name: "already clean", in: "build", want: "build"},
		{name: "leading trailing spaces", in: "  Build  ", want: "build"},
		{name: "empty", in: "", want: "unknown"},
		{name: "all special", in: "!!!", want: "unknown"},
		{name: "mixed case and symbols", in: "Deploy → Cluster #1", want: "deploy-cluster-1"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := sanitiseStepName(tc.in)
			if got != tc.want {
				t.Fatalf("sanitiseStepName(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

// ---------- writeFailureLog ----------

func TestWriteFailureLog(t *testing.T) {
	tmpDir := t.TempDir()
	origDir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(tmpDir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chdir(origDir); err != nil {
			t.Fatalf("failed to restore working directory: %v", err)
		}
	})

	tests := []struct {
		name          string
		pipelineTitle string
		stepName      string
		content       string
		wantFileName  string
		wantParts     []string // substrings expected in the file
	}{
		{
			name:          "basic step name",
			pipelineTitle: "gol build",
			stepName:      "Build projects",
			content:       "error: build failed\nline 2",
			wantFileName:  "build-projects-failure.log",
			wantParts: []string{
				"=====================================",
				"gol build — Step Failure Log",
				"Step:    Build projects",
				"Status:  FAILURE",
				"Date:",
				"error: build failed\nline 2",
			},
		},
		{
			name:          "step with special chars",
			pipelineTitle: "gol deploy --cluster devs",
			stepName:      "Validate Helm charts!",
			content:       "chart lint failed",
			wantFileName:  "validate-helm-charts-failure.log",
			wantParts: []string{
				"gol deploy --cluster devs — Step Failure Log",
				"Step:    Validate Helm charts!",
				"chart lint failed",
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Clean logs dir between subtests.
			_ = os.RemoveAll(filepath.Join(tmpDir, "logs"))

			absPath, err := writeFailureLog(tc.pipelineTitle, tc.stepName, tc.content)
			if err != nil {
				t.Fatalf("writeFailureLog() error: %v", err)
			}

			if !filepath.IsAbs(absPath) {
				t.Fatalf("expected absolute path, got %q", absPath)
			}

			wantSuffix := filepath.Join("logs", tc.wantFileName)
			if !strings.HasSuffix(absPath, wantSuffix) {
				t.Fatalf("path %q does not end with %q", absPath, wantSuffix)
			}

			data, err := os.ReadFile(absPath)
			if err != nil {
				t.Fatalf("failed to read log file: %v", err)
			}

			fileContent := string(data)
			for _, part := range tc.wantParts {
				if !strings.Contains(fileContent, part) {
					t.Errorf("log file missing %q\ngot:\n%s", part, fileContent)
				}
			}
		})
	}
}
