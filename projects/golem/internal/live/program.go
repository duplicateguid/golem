package live

import (
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

const tickInterval = 80 * time.Millisecond

// killWait is how long a second Ctrl+C waits for the work to notice.
const killWait = 2 * time.Second

type (
	tickMsg struct{}
	doneMsg struct{}
)

// newProgram builds the terminal program. Tests run it without a terminal.
var newProgram = func(m tea.Model, out io.Writer) *tea.Program {
	// Signals go to the tracker, because the work has to stop before the display.
	return tea.NewProgram(m, tea.WithOutput(out), tea.WithoutSignalHandler())
}

// Headless makes the display neither read nor write a terminal, for the tests of
// packages that use this one, until restore is called.
func Headless() (restore func()) {
	orig := newProgram
	newProgram = func(m tea.Model, _ io.Writer) *tea.Program {
		return tea.NewProgram(m, tea.WithInput(nil), tea.WithOutput(io.Discard), tea.WithoutSignalHandler(), tea.WithWindowSize(defaultWidth, 24))
	}
	return func() { newProgram = orig }
}

// screen redraws the tracker on a timer, so the amount of output a command
// writes does not affect how often the terminal is drawn.
type screen struct {
	t             *tracker
	dark          bool
	width, height int
	tick          int
	done          bool
}

func nextTick() tea.Cmd {
	return tea.Tick(tickInterval, func(time.Time) tea.Msg { return tickMsg{} })
}

func (s screen) Init() tea.Cmd {
	return tea.Batch(nextTick(), tea.RequestBackgroundColor)
}

func (s screen) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tickMsg:
		s.tick++
		return s, nextTick()
	case doneMsg:
		s.done = true
		return s, tea.Quit
	case tea.WindowSizeMsg:
		s.width, s.height = msg.Width, msg.Height
	case tea.BackgroundColorMsg:
		s.dark = msg.IsDark()
	case tea.KeyPressMsg:
		if msg.String() == "ctrl+c" {
			s.t.interrupt()
		}
	}
	return s, nil
}

func (s screen) View() tea.View {
	if s.done || s.width == 0 {
		return tea.NewView("")
	}
	return tea.NewView(s.t.frame(newTheme(s.dark), s.width, s.height, s.tick))
}

// interrupt asks the work to stop, and the second time makes it.
func (t *tracker) interrupt() {
	t.mu.Lock()
	again := t.stopping
	t.stopping = true
	t.mu.Unlock()
	t.stop()
	if again {
		t.killOnce.Do(func() { close(t.killed) })
	}
}

// Killed is closed when the user insists on stopping with a second Ctrl+C.
// Without a tree on the terminal it is nil and never ready.
func Killed() <-chan struct{} {
	if t := active.Load(); t != nil {
		return t.killed
	}
	return nil
}

// runVisible runs fn behind the tree and then prints what stays.
func (t *tracker) runVisible(fn func() error) error {
	stdout := os.Stdout
	release, err := t.captureStdio()
	if err != nil {
		return fmt.Errorf("failed to capture output: %w", err)
	}
	t.redirected()

	defer t.watchSignals()()
	p := newProgram(screen{t: t, dark: true}, stdout)
	result := make(chan error, 1)
	go func() {
		result <- t.work(fn)
		p.Send(doneMsg{})
	}()

	final, runErr := p.Run()
	if runErr != nil {
		// The terminal could not be driven. The work goes on without it.
		t.warn("progress display stopped: " + runErr.Error())
	}
	workErr := <-result

	release()
	t.redirected()
	t.close()

	th := newTheme(true)
	if s, ok := final.(screen); ok {
		th = newTheme(s.dark)
	}
	width := terminalWidth()
	t.printPlain(t.report(th, width, workErr))
	if t.opts.Chart {
		t.printPlain(t.chart(th, width))
	}
	t.recordRun(workErr)
	return t.reported(workErr)
}

// work runs fn until it ends. Once the user insists on stopping, it does not
// wait for work that cannot be interrupted.
func (t *tracker) work(fn func() error) error {
	done := make(chan error, 1)
	go func() { done <- fn() }()
	select {
	case err := <-done:
		return err
	case <-t.killed:
	}
	select {
	case err := <-done:
		return err
	case <-time.After(killWait):
		return ErrInterrupted
	}
}

// watchSignals treats a signal like Ctrl+C, which the terminal sends as a key
// while the tree is shown.
func (t *tracker) watchSignals() (stop func()) {
	sig := make(chan os.Signal, 2)
	done := make(chan struct{})
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	go func() {
		for {
			select {
			case <-sig:
				t.interrupt()
			case <-done:
				return
			}
		}
	}()
	return func() {
		signal.Stop(sig)
		close(done)
	}
}

func (t *tracker) redirected() {
	if t.opts.Redirected != nil {
		t.opts.Redirected()
	}
}

func (t *tracker) warn(msg string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.warnings = append(t.warnings, msg)
}

// printPlain writes s with the colours the terminal can show.
func (t *tracker) printPlain(s string) {
	if s != "" {
		_, _ = lipgloss.Fprint(os.Stdout, s)
	}
}

// reported marks err as already shown, when it was.
func (t *tracker) reported(err error) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	switch {
	case t.stopping:
		return &ReportedError{Err: ErrInterrupted}
	case err == nil || t.opts.LogPath == "":
		return err
	}
	for _, n := range t.leaves() {
		if n.status == Failed {
			return &ReportedError{Err: err}
		}
	}
	return err
}
