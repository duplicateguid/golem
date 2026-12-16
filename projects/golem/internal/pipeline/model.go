package pipeline

import (
	"context"
	"fmt"
	"strings"
	"time"

	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/spinner"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

// timelineModel is the bubbletea Model for the pipeline timeline view.
type timelineModel struct {
	pipeline         *Pipeline
	steps            []Step
	activeStep       int
	startTime        time.Time
	totalElapsed     time.Duration
	width            int
	height           int
	done             bool
	err              error
	logLines         []string
	scrollOffset     int
	cancelFn         context.CancelFunc
	spinner          spinner.Model
	maximized        bool // hide step list, full-height log viewport
	explainRequested bool // user pressed 'e' to request AI error analysis
}

func newTimelineModel(p *Pipeline, cancel context.CancelFunc) timelineModel {
	steps := make([]Step, len(p.Steps))
	for i, entry := range p.Steps {
		steps[i] = Step{Name: entry.Name, Status: StepPending}
	}

	s := spinner.New()
	s.Spinner = spinner.Dot
	s.Style = lipgloss.NewStyle().Foreground(lipgloss.Color("12"))

	return timelineModel{
		pipeline:   p,
		steps:      steps,
		activeStep: -1,
		startTime:  time.Now(),
		cancelFn:   cancel,
		spinner:    s,
	}
}

// ---------- tea.Model interface ----------

func (m timelineModel) Init() tea.Cmd {
	return tea.Batch(m.spinner.Tick, tickCmd())
}

func (m timelineModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		return m.handleWindowSize(msg)
	case stepStartMsg:
		return m.handleStepStart(msg)
	case stepSkippedMsg:
		return m.handleStepSkipped(msg)
	case stepOutputMsg:
		return m.handleStepOutput(msg)
	case stepDoneMsg:
		return m.handleStepDone(msg)
	case pipelineDoneMsg:
		return m.handlePipelineDone(msg)
	case tickMsg:
		return m.handleTick()
	case spinner.TickMsg:
		return m.handleSpinnerTick(msg)
	case tea.KeyMsg:
		return m.handleKeyMsg(msg)
	case explainQuitMsg:
		return m, tea.Quit
	}
	return m, nil
}

func (m timelineModel) View() tea.View { return tea.NewView(m.viewContent()) }

// viewContent renders the model to a plain string.
func (m timelineModel) viewContent() string {
	var b strings.Builder
	b.WriteString(renderTitle(m.pipeline.Title, m.totalElapsed, m.width))
	b.WriteString("\n")
	if !m.maximized {
		b.WriteString(renderStepList(m.steps, m.spinner, m.width))
	}
	b.WriteString(renderSeparator(m.width))
	vpHeight := m.viewportHeight()
	scrolled := m.scrollOffset > 0
	b.WriteString(renderLogViewport(m.logLines, vpHeight, m.scrollOffset, m.width, m.done, m.err, scrolled, m.explainRequested))

	if m.explainRequested {
		b.WriteString(renderExplainFooter())
	} else {
		b.WriteString(renderFooter(m.done, m.err, m.maximized))
	}

	output := b.String()

	// While running, pad to a fixed height so bubbletea's cursor-based
	// rewriting always overwrites the full previous frame. Without this,
	// terminal scrolling causes text duplication. On the final render
	// (m.done), skip padding so the prompt appears right below the output.
	if !m.done && m.height > 0 {
		rendered := strings.Count(output, "\n")
		for rendered < m.height-1 {
			output += "\n"
			rendered++
		}
	}
	return output
}

// ---------- Update helpers ----------

func (m timelineModel) handleWindowSize(msg tea.WindowSizeMsg) (tea.Model, tea.Cmd) {
	m.width = msg.Width
	m.height = msg.Height
	return m, nil
}

func (m timelineModel) handleStepStart(msg stepStartMsg) (tea.Model, tea.Cmd) {
	m.activeStep = msg.index
	if msg.index >= 0 && msg.index < len(m.steps) {
		m.steps[msg.index].Status = StepRunning
	}
	return m, nil
}

func (m timelineModel) handleStepSkipped(msg stepSkippedMsg) (tea.Model, tea.Cmd) {
	if msg.index >= 0 && msg.index < len(m.steps) {
		m.steps[msg.index].Status = StepSkipped
	}
	return m, nil
}

func (m timelineModel) handleStepOutput(msg stepOutputMsg) (tea.Model, tea.Cmd) {
	if msg.index >= 0 && msg.index < len(m.steps) {
		m.steps[msg.index].Lines = append(m.steps[msg.index].Lines, msg.line)
	}
	m.logLines = append(m.logLines, msg.line)
	m.scrollOffset = 0
	return m, nil
}

func (m timelineModel) handleStepDone(msg stepDoneMsg) (tea.Model, tea.Cmd) {
	if msg.index < 0 || msg.index >= len(m.steps) {
		return m, nil
	}
	if msg.err != nil {
		m.steps[msg.index].Status = StepFailed
		m.steps[msg.index].Err = msg.err
	} else {
		m.steps[msg.index].Status = StepDone
	}
	m.steps[msg.index].Duration = msg.duration
	return m, nil
}

func (m timelineModel) handlePipelineDone(msg pipelineDoneMsg) (tea.Model, tea.Cmd) {
	m.done = true
	m.err = msg.err
	if msg.err == nil {
		return m, tea.Quit
	}
	// On failure stay interactive so the user can scroll logs.
	return m, nil
}

func (m timelineModel) handleTick() (tea.Model, tea.Cmd) {
	m.totalElapsed = time.Since(m.startTime)
	if !m.done {
		return m, tickCmd()
	}
	return m, nil
}

func (m timelineModel) handleSpinnerTick(msg spinner.TickMsg) (tea.Model, tea.Cmd) {
	var cmd tea.Cmd
	m.spinner, cmd = m.spinner.Update(msg)
	return m, cmd
}

func (m timelineModel) handleKeyMsg(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if m.done {
		return m.handleCompletedKey(msg)
	}
	return m.handleRunningKey(msg)
}

func (m timelineModel) handleRunningKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	keys := runningKeys()
	switch {
	case key.Matches(msg, keys.Cancel):
		m.cancelFn()
		m.done = true
		m.err = fmt.Errorf("cancelled")
		return m, tea.Quit
	case key.Matches(msg, keys.Up):
		m.scrollOffset++
	case key.Matches(msg, keys.Down):
		m.scrollDown(1)
	case key.Matches(msg, keys.PageUp):
		m.scrollOffset += maxLogLines
	case key.Matches(msg, keys.PageDown):
		m.scrollDown(maxLogLines)
	}
	return m, nil
}

func (m timelineModel) handleCompletedKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	keys := completedKeys()
	switch {
	case key.Matches(msg, keys.Quit):
		return m, tea.Quit
	case key.Matches(msg, keys.Up):
		m.scrollUp(1)
	case key.Matches(msg, keys.Down):
		m.scrollDown(1)
	case key.Matches(msg, keys.PageUp):
		m.scrollUp(maxLogLines)
	case key.Matches(msg, keys.PageDown):
		m.scrollDown(maxLogLines)
	case key.Matches(msg, keys.Maximize):
		m.maximized = !m.maximized
	case key.Matches(msg, keys.Explain):
		if m.err != nil {
			m.explainRequested = true
			// Render one frame showing the "Analyzing..." message, then quit.
			return m, tea.Tick(100*time.Millisecond, func(_ time.Time) tea.Msg {
				return explainQuitMsg{}
			})
		}
	}
	return m, nil
}

// scrollUp increases the scroll offset by delta, capping at the maximum
// meaningful offset so the user cannot scroll past the first line.
func (m *timelineModel) scrollUp(delta int) {
	vpHeight := m.viewportHeight()
	maxOffset := len(m.logLines) - vpHeight
	if maxOffset < 0 {
		maxOffset = 0
	}
	m.scrollOffset += delta
	if m.scrollOffset > maxOffset {
		m.scrollOffset = maxOffset
	}
}

// scrollDown decreases the scroll offset by delta, clamping at zero.
func (m *timelineModel) scrollDown(delta int) {
	m.scrollOffset -= delta
	if m.scrollOffset < 0 {
		m.scrollOffset = 0
	}
}

// ---------- Layout helpers ----------

// viewportHeight calculates the number of lines available for the log viewport.
func (m timelineModel) viewportHeight() int {
	var used int
	if m.maximized {
		// title + blank line = 2, separator = 1, footer = 1
		used = 2 + 1 + 1
	} else {
		// title + blank line = 2, one line per step, separator = 1, footer = 1
		used = 2 + len(m.steps) + 1 + 1
	}
	h := m.height - used
	if h < 5 {
		h = 5
	}
	return h
}

// ---------- Commands ----------

func tickCmd() tea.Cmd {
	return tea.Tick(time.Second, func(t time.Time) tea.Msg {
		return tickMsg(t)
	})
}
