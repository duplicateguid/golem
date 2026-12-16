package wizard

import (
	"context"
	"fmt"
	"strings"

	"charm.land/bubbles/v2/spinner"
	tea "charm.land/bubbletea/v2"

	"github.com/duplicateguid/golem/projects/golem-tools/internal/install"
	"github.com/duplicateguid/golem/projects/golem-tools/internal/ui"
)

// StepStartedMsg reports a step starting.
type StepStartedMsg struct{ Step install.Step }

// StepFinishedMsg reports a step ending.
type StepFinishedMsg struct {
	Step    install.Step
	Outcome install.Outcome
}

// DoneMsg reports the install ending.
type DoneMsg struct {
	Result install.Result
	Err    error
}

// ChannelReporter forwards engine progress to the progress model.
type ChannelReporter struct{ ch chan<- tea.Msg }

// NewChannelReporter reports onto ch, which must be buffered for every event
// (see [EventBuffer]) so the engine never blocks on a closed display.
func NewChannelReporter(ch chan<- tea.Msg) ChannelReporter { return ChannelReporter{ch: ch} }

// EventBuffer is the channel capacity that holds every event of one install.
var EventBuffer = 2*len(install.Steps) + 1

// Start implements [install.Reporter].
func (r ChannelReporter) Start(s install.Step) { r.ch <- StepStartedMsg{Step: s} }

// Finish implements [install.Reporter].
func (r ChannelReporter) Finish(s install.Step, o install.Outcome) {
	r.ch <- StepFinishedMsg{Step: s, Outcome: o}
}

type stepState int

const (
	statePending stepState = iota
	stateRunning
	stateDone
	stateSkipped
	stateFailed
)

type stepView struct {
	state stepState
	note  string
}

// ProgressModel shows the install steps as they run.
type ProgressModel struct {
	events     <-chan tea.Msg
	cancel     context.CancelFunc
	spinner    spinner.Model
	styles     ui.Styler
	steps      map[install.Step]*stepView
	done       bool
	cancelling bool
	result     install.Result
	err        error
}

// NewProgressModel shows events; cancel stops the install on ctrl+c.
func NewProgressModel(events <-chan tea.Msg, cancel context.CancelFunc, styles ui.Styler) ProgressModel {
	steps := make(map[install.Step]*stepView, len(install.Steps))
	for _, s := range install.Steps {
		steps[s] = &stepView{}
	}
	return ProgressModel{
		events:  events,
		cancel:  cancel,
		spinner: spinner.New(spinner.WithSpinner(spinner.MiniDot)),
		styles:  styles,
		steps:   steps,
	}
}

// Init starts the spinner and waits for the first event.
func (m ProgressModel) Init() tea.Cmd { return tea.Batch(m.spinner.Tick, m.wait()) }

func (m ProgressModel) wait() tea.Cmd {
	ch := m.events
	return func() tea.Msg { return <-ch }
}

// Update applies one message.
func (m ProgressModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case StepStartedMsg:
		m.steps[msg.Step].state = stateRunning
		return m, m.wait()
	case StepFinishedMsg:
		m.steps[msg.Step].state, m.steps[msg.Step].note = finishedState(msg.Outcome)
		return m, m.wait()
	case DoneMsg:
		m.done, m.result, m.err = true, msg.Result, msg.Err
		return m, tea.Quit
	case tea.KeyPressMsg:
		if msg.String() == "ctrl+c" && !m.cancelling {
			m.cancelling = true
			m.cancel()
		}
		return m, nil
	case spinner.TickMsg:
		var cmd tea.Cmd
		m.spinner, cmd = m.spinner.Update(msg)
		return m, cmd
	default:
		return m, nil
	}
}

func finishedState(o install.Outcome) (stepState, string) {
	switch {
	case o.Err != nil:
		return stateFailed, o.Err.Error()
	case o.Skipped:
		return stateSkipped, o.Note
	default:
		return stateDone, o.Note
	}
}

// View renders the step list.
func (m ProgressModel) View() tea.View {
	var b strings.Builder
	b.WriteString(m.styles.Title("Installing tools") + "\n")
	for _, s := range install.Steps {
		v := m.steps[s]
		b.WriteString(m.stepLine(s, v) + "\n")
	}
	if m.cancelling && !m.done {
		b.WriteString(m.styles.Warn("Cancelling…") + "\n")
	}
	return tea.NewView(b.String())
}

func (m ProgressModel) stepLine(s install.Step, v *stepView) string {
	note := ""
	if v.note != "" {
		note = " " + m.styles.Muted("("+v.note+")")
	}
	switch v.state {
	case statePending:
		return "  " + m.styles.Muted("· "+s.String())
	case stateRunning:
		return "  " + m.spinner.View() + " " + s.String()
	case stateDone:
		return "  " + m.styles.OK("✓") + " " + s.String() + note
	case stateSkipped:
		return "  " + m.styles.Muted("- "+s.String()) + note
	case stateFailed:
		return "  " + m.styles.Err("✗ "+s.String()) + note
	default:
		return "  " + s.String()
	}
}

// Finished reports whether the install ended, and how.
func (m ProgressModel) Finished() (bool, install.Result, error) { return m.done, m.result, m.err }

// TextReporter prints progress as plain lines, for pipes, CI, accessible mode
// and the `install` command.
type TextReporter struct {
	Out    func(string)
	Styles ui.Styler
}

// Start implements [install.Reporter].
func (r TextReporter) Start(s install.Step) { r.Out(r.Styles.Info("→") + " " + s.String() + "…") }

// Finish implements [install.Reporter].
func (r TextReporter) Finish(s install.Step, o install.Outcome) {
	state, note := finishedState(o)
	if note != "" {
		note = " (" + note + ")"
	}
	switch state {
	case stateFailed:
		r.Out(r.Styles.Err("✗") + " " + s.String() + note)
	case stateSkipped:
		r.Out(r.Styles.Muted("-") + " " + s.String() + note)
	case stateDone:
		r.Out(r.Styles.OK("✓") + " " + s.String() + note)
	case statePending, stateRunning:
		r.Out(fmt.Sprintf("? %s%s", s, note))
	}
}
