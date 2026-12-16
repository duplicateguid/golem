package pipeline

import (
	"fmt"
	"strings"
	"time"

	"charm.land/bubbles/v2/spinner"
	"charm.land/lipgloss/v2"
)

// ---------- Style definitions ----------

// maxLogLines is the maximum number of output lines shown in the log
// viewport while the pipeline is running. This matches the existing
// per-task spinner view (maxOutputLines in taskrunner/runner.go).
const maxLogLines = 15

var (
	titleStyle           = lipgloss.NewStyle().Bold(true)
	elapsedStyle         = lipgloss.NewStyle().Foreground(lipgloss.Color("8"))
	stepDoneStyle        = lipgloss.NewStyle().Foreground(lipgloss.Color("10"))
	stepFailStyle        = lipgloss.NewStyle().Foreground(lipgloss.Color("9"))
	stepDimStyle         = lipgloss.NewStyle().Foreground(lipgloss.Color("8"))
	separatorStyle       = lipgloss.NewStyle().Foreground(lipgloss.Color("8"))
	logLineStyle         = lipgloss.NewStyle().Foreground(lipgloss.Color("8"))
	logLineScrolledStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("252"))
	successStyle         = lipgloss.NewStyle().Foreground(lipgloss.Color("10"))
	errorInfoStyle       = lipgloss.NewStyle().Foreground(lipgloss.Color("9"))
	footerStyle          = lipgloss.NewStyle().Foreground(lipgloss.Color("8"))
)

// ---------- Title ----------

// renderTitle renders the pipeline title bar with the elapsed time right-aligned.
func renderTitle(title string, elapsed time.Duration, width int) string {
	left := "  " + titleStyle.Render(title)
	right := elapsedStyle.Render(FormatDuration(elapsed))

	if width == 0 {
		return left + "  " + right
	}

	// Compute visible widths (without ANSI sequences).
	leftLen := lipgloss.Width(left)
	rightLen := lipgloss.Width(right)
	gap := width - leftLen - rightLen
	if gap < 1 {
		gap = 1
	}

	return left + strings.Repeat(" ", gap) + right
}

// ---------- Step list ----------

// renderStepList renders all pipeline steps as a vertical list with glyphs,
// dot-leaders, and durations.
func renderStepList(steps []Step, spin spinner.Model, width int) string {
	var b strings.Builder
	for _, step := range steps {
		renderStep(&b, step, spin, width, 2) // 2-space base indent
	}
	return b.String()
}

// renderStep writes a single step line (and any children) into the builder.
func renderStep(b *strings.Builder, step Step, spin spinner.Model, width, indent int) {
	glyph, nameExtra := stepGlyph(step.Status, spin)
	displayName := step.Name + nameExtra

	prefix := strings.Repeat(" ", indent)
	line := prefix + glyph + " " + displayName

	if showDuration(step.Status) {
		dur := " " + FormatDuration(step.Duration)
		line = appendDotLeader(line, dur, width)
	}

	_, _ = fmt.Fprintln(b, line)

	for _, child := range step.Children {
		renderChild(b, child, spin, width, indent+4)
	}
}

// renderChild writes an indented child step with an arrow prefix.
func renderChild(b *strings.Builder, child Step, spin spinner.Model, width, indent int) {
	glyph, nameExtra := stepGlyph(child.Status, spin)
	displayName := "→ " + child.Name + nameExtra

	prefix := strings.Repeat(" ", indent)
	line := prefix + glyph + " " + displayName

	if showDuration(child.Status) {
		dur := " " + FormatDuration(child.Duration)
		line = appendDotLeader(line, dur, width)
	}

	_, _ = fmt.Fprintln(b, line)
}

// stepGlyph returns the rendered glyph and any name suffix for a status.
func stepGlyph(status StepStatus, spin spinner.Model) (glyph, nameSuffix string) {
	switch status {
	case StepDone:
		return stepDoneStyle.Render("✓"), ""
	case StepFailed:
		return stepFailStyle.Render("✗"), ""
	case StepRunning:
		return spin.View(), ""
	case StepPending:
		return stepDimStyle.Render("○"), ""
	case StepSkipped:
		return stepDimStyle.Render("⊘"), " (skipped)"
	}
	return stepDimStyle.Render("?"), ""
}

// showDuration reports whether a step status should display a duration.
func showDuration(s StepStatus) bool {
	switch s {
	case StepDone, StepFailed, StepRunning:
		return true
	case StepPending, StepSkipped:
		return false
	}
	return false
}

// appendDotLeader fills the gap between the current line and the duration
// string with " ·" dot-leader characters.
func appendDotLeader(line, duration string, width int) string {
	lineLen := lipgloss.Width(line)
	durLen := lipgloss.Width(duration)

	available := width - lineLen - durLen
	if available < 2 {
		return line + duration
	}

	dots := available / 2
	leader := strings.Repeat(" ·", dots)
	// Pad with a trailing space if the available space is odd.
	if available%2 == 1 {
		leader += " "
	}

	return line + leader + duration
}

// ---------- Separator ----------

// renderSeparator renders a dim horizontal rule indented by one space.
func renderSeparator(width int) string {
	if width < 2 {
		width = 2
	}
	rule := " " + strings.Repeat("─", width-1)
	return separatorStyle.Render(rule) + "\n"
}

// ---------- Log viewport ----------

// renderLogViewport renders the scrollable output pane below the separator.
func renderLogViewport(lines []string, height, scrollOffset, width int, done bool, pipelineErr error, scrolled, explainRequested bool) string {
	if height < 1 {
		height = 1
	}

	if pipelineErr != nil {
		// Error logs always use the lighter color for readability.
		return renderFailureLog(lines, height, scrollOffset, width, explainRequested)
	}

	if done {
		return renderSuccessLog(lines, height, scrollOffset)
	}

	return renderActiveLog(lines, height, scrollOffset, scrolled)
}

// renderFailureLog shows log output after a pipeline failure. When there
// are more lines than fit in the viewport, a header and scroll hint are
// shown, and the user can scroll through the FULL output with ↑/↓.
func renderFailureLog(lines []string, height, scrollOffset, width int, explainRequested bool) string {
	total := len(lines)
	if total == 0 {
		return errorInfoStyle.Render("  Pipeline failed") + "\n"
	}

	var b strings.Builder

	if total > height && !explainRequested {
		header := fmt.Sprintf("  (%d lines, showing %d)", total, height)
		_, _ = fmt.Fprintln(&b, errorInfoStyle.Render(header))
	}

	// Error logs always use the lighter style for readability.
	writeLogLines(&b, lines, scrollOffset, height, true)

	if total > height && !explainRequested {
		_, _ = fmt.Fprintln(&b, errorInfoStyle.Render("  ↑/↓ Scroll for full output"))
	}

	return b.String()
}

// renderSuccessLog shows a clean completion message on success.
// Log lines from the run are not displayed — only the final status matters.
func renderSuccessLog(lines []string, height, scrollOffset int) string {
	return successStyle.Render("  Build complete") + "\n"
}

// renderActiveLog shows live output while the pipeline is still running.
// The number of visible lines is capped at maxLogLines to match the
// existing per-task spinner view.
func renderActiveLog(lines []string, height, scrollOffset int, scrolled bool) string {
	if len(lines) == 0 {
		return ""
	}

	if height > maxLogLines {
		height = maxLogLines
	}

	var b strings.Builder
	writeLogLines(&b, lines, scrollOffset, height, scrolled)
	return b.String()
}

// writeLogLines writes at most `height` lines from the tail of the slice,
// adjusted by scrollOffset, into the builder. When scrolled is true, a
// lighter color is used for improved readability.
func writeLogLines(b *strings.Builder, lines []string, scrollOffset, height int, scrolled bool) {
	total := len(lines)
	if total == 0 {
		return
	}

	style := logLineStyle
	if scrolled {
		style = logLineScrolledStyle
	}

	end := total - scrollOffset
	if end > total {
		end = total
	}
	if end < 1 {
		end = 1
	}

	start := end - height
	if start < 0 {
		start = 0
	}

	for _, l := range lines[start:end] {
		_, _ = fmt.Fprintln(b, style.Render("  "+l))
	}
}

// tailLines returns the last n lines of the slice, or all lines if fewer.
func tailLines(lines []string, n int) []string {
	if len(lines) <= n {
		return lines
	}
	return lines[len(lines)-n:]
}

// ---------- Footer ----------

// renderFooter renders contextual key hints below the log viewport.
func renderFooter(done bool, err error, maximized bool) string {
	if !done {
		return footerStyle.Render("  q cancel") + "\n"
	}
	if err != nil {
		toggle := "maximize"
		if maximized {
			toggle = "minimize"
		}
		hint := fmt.Sprintf("  ↑↓ pgup/pgdn scroll · m %s · e explain · q quit", toggle)
		return footerStyle.Render(hint) + "\n"
	}
	return ""
}

// renderExplainFooter replaces the normal footer when the user has pressed
// 'e' to explain errors, providing immediate visual feedback. The post-TUI
// spinner in explain.AnalyzeWithSpinner takes over from here.
func renderExplainFooter() string {
	return ""
}
