package taskrunner

import (
	"bytes"
	"context"
	"io"
	"os/exec"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

// headlessProgram builds a bubbletea program that neither reads nor writes a
// terminal, so the TUI branch of execCmd can run in a test environment that has
// no controlling terminal (go test, and the read-only CI build container).
func headlessProgram(m tea.Model, opts ...tea.ProgramOption) *tea.Program {
	base := []tea.ProgramOption{tea.WithInput(nil), tea.WithOutput(io.Discard)}
	return tea.NewProgram(m, append(base, opts...)...)
}

// useTUI forces execCmd down its TUI branch with a headless program, restoring
// both seams when the test ends.
func useTUI(t *testing.T, newProgram func(tea.Model) *tea.Program) {
	t.Helper()

	origTTY, origProgram, origVerbose := isTTYFn, newProgramFn, IsVerbose()
	t.Cleanup(func() {
		isTTYFn, newProgramFn = origTTY, origProgram
		SetVerbose(origVerbose)
	})

	SetVerbose(false)
	isTTYFn = func() bool { return true }
	newProgramFn = newProgram
}

func TestExecCmd_TUIBranch(t *testing.T) {
	tests := []struct {
		name           string
		cmd            func() *exec.Cmd
		showTaskOutput bool
		withSink       bool
		wantErr        bool
		wantErrSubstr  string
		wantSink       []string
		wantStderr     []string
		notWantStderr  []string
	}{
		{
			name:     "successful command returns nil and captures no stderr dump",
			cmd:      func() *exec.Cmd { return exec.Command("echo", "tui-ok") },
			wantErr:  false,
			wantSink: nil,
			// A successful run must not dump the "Full output" banner.
			notWantStderr: []string{"Full output"},
		},
		{
			name:     "output sink receives every captured line",
			cmd:      func() *exec.Cmd { return exec.Command("sh", "-c", "echo alpha; echo beta") },
			withSink: true,
			wantErr:  false,
			wantSink: []string{"alpha", "beta"},
		},
		{
			name:          "failing command returns the error and dumps full output",
			cmd:           func() *exec.Cmd { return exec.Command("sh", "-c", "echo boom-line; exit 3") },
			withSink:      true,
			wantErr:       true,
			wantErrSubstr: "exited with error",
			wantSink:      []string{"boom-line"},
			wantStderr:    []string{"Full output", "boom-line"},
		},
		{
			name:           "showTaskOutput does not change the returned error",
			cmd:            func() *exec.Cmd { return exec.Command("echo", "shown") },
			showTaskOutput: true,
			wantErr:        false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			useTUI(t, func(m tea.Model) *tea.Program { return headlessProgram(m) })

			opts := []Option{WithShowTaskOutput(tt.showTaskOutput)}
			var sink *bytes.Buffer
			if tt.withSink {
				sink = &bytes.Buffer{}
				opts = append(opts, WithOutputSink(sink))
			}
			r := NewTaskRunner(opts...)

			var err error
			stderr := captureStderr(t, func() {
				err = r.RunCmd("tui-label", tt.cmd())
			})

			if tt.wantErr && err == nil {
				t.Fatal("expected an error, got nil")
			}
			if !tt.wantErr && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if tt.wantErrSubstr != "" && !strings.Contains(err.Error(), tt.wantErrSubstr) {
				t.Errorf("error = %q, want it to contain %q", err, tt.wantErrSubstr)
			}

			for _, want := range tt.wantSink {
				if sink == nil {
					t.Fatalf("test wants sink content %q but no sink was configured", want)
				}
				if !strings.Contains(sink.String(), want) {
					t.Errorf("sink = %q, want it to contain %q", sink.String(), want)
				}
			}
			for _, want := range tt.wantStderr {
				if !strings.Contains(stderr, want) {
					t.Errorf("stderr = %q, want it to contain %q", stderr, want)
				}
			}
			for _, notWant := range tt.notWantStderr {
				if strings.Contains(stderr, notWant) {
					t.Errorf("stderr = %q, want it NOT to contain %q", stderr, notWant)
				}
			}
		})
	}
}

func TestExecCmd_TUIProgramFailureIsWrapped(t *testing.T) {
	// A program whose context is already cancelled cannot run, which is the
	// deterministic stand-in for "the terminal could not be opened".
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	useTUI(t, func(m tea.Model) *tea.Program {
		return headlessProgram(m, tea.WithContext(ctx))
	})

	err := NewTaskRunner().RunCmd("tui-label", exec.Command("echo", "unused"))
	if err == nil {
		t.Fatal("expected an error when the TUI program cannot run, got nil")
	}
	if !strings.Contains(err.Error(), "TUI error") {
		t.Errorf("error = %q, want it to contain %q", err, "TUI error")
	}
}

func TestExecCmd_PipelineSinkBypassesTUI(t *testing.T) {
	// Pipeline state must win over the TUI branch, so force the TUI seam on to
	// prove the sink check happens first.
	useTUI(t, func(tea.Model) *tea.Program {
		t.Error("TUI program must not be constructed when a pipeline sink is set")
		return nil
	})

	sink := &bytes.Buffer{}
	r := NewTaskRunner()
	restore := r.SetPipelineState(sink, context.Background())
	defer restore()

	if err := r.RunCmd("pipeline-label", exec.Command("echo", "sink-line")); err != nil {
		t.Fatalf("RunCmd failed: %v", err)
	}
	if !strings.Contains(sink.String(), "sink-line") {
		t.Errorf("sink = %q, want it to contain %q", sink.String(), "sink-line")
	}
}

// runHeadless drives a headless program while runCmdAsync feeds it, returning
// the final model.
func runHeadless(t *testing.T, ctx context.Context, cmd *exec.Cmd) buildModel {
	t.Helper()

	p := headlessProgram(newBuildModel("async", func() {}, true))

	type result struct {
		model tea.Model
		err   error
	}
	done := make(chan result, 1)
	go func() {
		m, err := p.Run()
		done <- result{m, err}
	}()

	// Give the program a moment to start so Send is not dropped.
	time.Sleep(100 * time.Millisecond)
	runCmdAsync(ctx, p, "async", cmd)

	select {
	case res := <-done:
		if res.err != nil {
			t.Fatalf("program returned error: %v", res.err)
		}
		final, ok := res.model.(buildModel)
		if !ok {
			t.Fatalf("final model has type %T, want buildModel", res.model)
		}
		return final
	case <-time.After(30 * time.Second):
		t.Fatal("runCmdAsync did not finish")
		return buildModel{}
	}
}

func TestRunCmdAsync(t *testing.T) {
	tests := []struct {
		name          string
		cmd           func() *exec.Cmd
		wantErr       bool
		wantErrSubstr string
		wantLines     []string
	}{
		{
			name:      "streams stdout lines then reports success",
			cmd:       func() *exec.Cmd { return exec.Command("sh", "-c", "echo one; echo two") },
			wantLines: []string{"one", "two"},
		},
		{
			name:      "streams stderr through the same pipe",
			cmd:       func() *exec.Cmd { return exec.Command("sh", "-c", "echo to-stderr 1>&2") },
			wantLines: []string{"to-stderr"},
		},
		{
			// The output after the long line overfills the pipe, so the command
			// can only exit if it is still being read.
			name: "a line over 64 KB does not block the command",
			cmd: func() *exec.Cmd {
				return exec.Command("sh", "-c", "head -c 200000 /dev/zero | tr '\\0' x; echo; head -c 200000 /dev/zero | tr '\\0' x | fold -w 1000; echo; echo end")
			},
			wantLines: []string{"end"},
		},
		{
			name:          "non-zero exit is reported as a task error",
			cmd:           func() *exec.Cmd { return exec.Command("sh", "-c", "echo before-fail; exit 7") },
			wantErr:       true,
			wantErrSubstr: "async exited with error",
			wantLines:     []string{"before-fail"},
		},
		{
			name:          "unstartable command is reported without hanging",
			cmd:           func() *exec.Cmd { return exec.Command("/nonexistent/taskrunner/binary") },
			wantErr:       true,
			wantErrSubstr: "failed to start command",
		},
		{
			name: "a caller-owned Stdout is reported as a pipe failure",
			cmd: func() *exec.Cmd {
				// RunCmd documents that the caller must not set Stdout; doing so
				// makes StdoutPipe fail, which must surface rather than hang.
				c := exec.Command("echo", "unused")
				c.Stdout = io.Discard
				return c
			},
			wantErr:       true,
			wantErrSubstr: "failed to create stdout pipe",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			final := runHeadless(t, context.Background(), tt.cmd())

			if !final.done {
				t.Fatal("final model was never marked done")
			}
			if tt.wantErr && final.err == nil {
				t.Fatal("expected an error in the final model, got nil")
			}
			if !tt.wantErr && final.err != nil {
				t.Fatalf("unexpected error in final model: %v", final.err)
			}
			if tt.wantErrSubstr != "" && !strings.Contains(final.err.Error(), tt.wantErrSubstr) {
				t.Errorf("model error = %q, want it to contain %q", final.err, tt.wantErrSubstr)
			}

			got := strings.Join(final.allLines, "\n")
			for _, want := range tt.wantLines {
				if !strings.Contains(got, want) {
					t.Errorf("captured lines = %q, want them to contain %q", got, want)
				}
			}
		})
	}
}

func TestRunCmdAsync_ContextCancelInterruptsProcess(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(150 * time.Millisecond)
		cancel()
	}()
	defer cancel()

	start := time.Now()
	final := runHeadless(t, ctx, exec.Command("sh", "-c", "echo started; exec sleep 30"))
	elapsed := time.Since(start)

	if final.err == nil {
		t.Fatal("expected an error after the context was cancelled, got nil")
	}
	if elapsed > 10*time.Second {
		t.Errorf("cancellation took %v, want the process to be signalled promptly", elapsed)
	}
}

func TestStreamOutput(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  []string
	}{
		{name: "multiple lines", input: "first\nsecond\nthird\n", want: []string{"first", "second", "third"}},
		{name: "trailing line without newline", input: "no-newline", want: []string{"no-newline"}},
		{name: "empty reader sends nothing", input: "", want: nil},
		{name: "carriage return before the newline is dropped", input: "crlf\r\nnext\n", want: []string{"crlf", "next"}},
		{name: "blank lines are kept", input: "a\n\nb\n", want: []string{"a", "", "b"}},
		{
			name:  "line over 64 KB is kept whole and reading goes on",
			input: strings.Repeat("x", 200_000) + "\nafter\n",
			want:  []string{strings.Repeat("x", 200_000), "after"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := headlessProgram(newBuildModel("stream", func() {}, true))

			type result struct {
				model tea.Model
				err   error
			}
			done := make(chan result, 1)
			go func() {
				m, err := p.Run()
				done <- result{m, err}
			}()

			time.Sleep(100 * time.Millisecond)
			streamOutput(p, strings.NewReader(tt.input))
			p.Send(taskDoneMsg{})

			select {
			case res := <-done:
				if res.err != nil {
					t.Fatalf("program returned error: %v", res.err)
				}
				final, ok := res.model.(buildModel)
				if !ok {
					t.Fatalf("final model has type %T, want buildModel", res.model)
				}
				if len(final.allLines) != len(tt.want) {
					t.Fatalf("captured %d lines (%q), want %d", len(final.allLines), final.allLines, len(tt.want))
				}
				for i, want := range tt.want {
					if final.allLines[i] != want {
						t.Errorf("line %d = %q, want %q", i, final.allLines[i], want)
					}
				}
			case <-time.After(30 * time.Second):
				t.Fatal("streamOutput did not finish")
			}
		})
	}
}

func TestBuildModel_ViewMatchesViewContent(t *testing.T) {
	tests := []struct {
		name  string
		model func() buildModel
	}{
		{
			name: "running",
			model: func() buildModel {
				m := newBuildModel("running-label", func() {}, false)
				m.lines = []string{"line-a"}
				return m
			},
		},
		{
			name: "succeeded",
			model: func() buildModel {
				m := newBuildModel("done-label", func() {}, true)
				m.done = true
				m.lines = []string{"line-b"}
				return m
			},
		},
		{
			name: "failed",
			model: func() buildModel {
				m := newBuildModel("failed-label", func() {}, false)
				m.done = true
				m.err = context.Canceled
				return m
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := tt.model()
			view := m.View()

			// View must be a faithful wrapper around viewContent — anything
			// else means the rendered TUI and the failure dump disagree.
			if got, want := view.Content, m.viewContent(); got != want {
				t.Errorf("View() rendered %q, want %q", got, want)
			}
		})
	}
}
