// Package generators — suggested_tui.go implements the fullscreen bubbletea
// model for reviewing SUGGESTED workspace changes. The model is the
// interactive front end of the stateless review engine in suggested_review.go:
// it walks the caller-provided []SuggestedChange one at a time, renders a
// side-by-side (or, when the terminal is narrow, unified) diff of the on-disk
// content against what golem would generate, and records a whole-change
// accept/decline verdict per file. It records nothing itself — the decisions it
// returns are applied by ApplyDecisions, and declines write no state, so a
// declined change re-appears on the next run.
//
// All decision and navigation logic lives in the model's pure Update path so it
// is unit-testable without a real terminal (see suggested_tui_test.go); the
// runSuggestedReview runner is the only part that touches a live tea.Program.
package generators

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

// suggestedReviewModel is the bubbletea model driving the accept/decline review.
// decisions is index-aligned with changes; diffs caches the precomputed
// line diff per change so View never recomputes it.
type suggestedReviewModel struct {
	changes   []SuggestedChange
	diffs     [][]DiffLine
	decisions []Decision
	index     int
	scroll    int
	width     int
	height    int
	aborted   bool
	done      bool
}

// newSuggestedReviewModel builds the review model, precomputing the diff for
// every change so rendering stays allocation-light.
func newSuggestedReviewModel(changes []SuggestedChange) suggestedReviewModel {
	diffs := make([][]DiffLine, len(changes))
	for i := range changes {
		diffs[i] = LineDiff(string(changes[i].Actual), string(changes[i].Expected))
	}
	return suggestedReviewModel{
		changes:   changes,
		diffs:     diffs,
		decisions: make([]Decision, len(changes)),
		width:     80,
		height:    24,
	}
}

// Decisions returns the per-change verdicts collected so far, index-aligned with
// the changes the model was built from.
func (m suggestedReviewModel) Decisions() []Decision { return m.decisions }

// Aborted reports whether the user quit the review without confirming, in which
// case the decisions must be discarded and nothing applied.
func (m suggestedReviewModel) Aborted() bool { return m.aborted }

// ── tea.Model interface ────────────────────────────────────────────────────

// Init implements tea.Model; the review has no startup command.
func (m suggestedReviewModel) Init() tea.Cmd { return nil }

// Update implements tea.Model, dispatching window-resize and key events. The
// switch is intentionally small: all key handling is delegated to handleKey.
func (m suggestedReviewModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		return m, nil
	case tea.KeyMsg:
		return m.handleKey(msg)
	}
	return m, nil
}

// handleKey maps a keypress to a navigation, decision, scroll, or exit action.
// Each case delegates to a small helper so the function's cognitive complexity
// stays low.
func (m suggestedReviewModel) handleKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "ctrl+c", "esc", "q":
		m.aborted = true
		m.done = true
		return m, tea.Quit
	case "enter":
		m.done = true
		return m, tea.Quit
	case "left", "h", "shift+tab", "p":
		return m.moveTo(m.index - 1), nil
	case "right", "l", "tab", "n":
		return m.moveTo(m.index + 1), nil
	case "a", "y":
		return m.decideCurrent(DecisionAccept), nil
	case "d", "x":
		return m.decideCurrent(DecisionDecline), nil
	case "A":
		return m.decideAll(DecisionAccept), nil
	case "D":
		return m.decideAll(DecisionDecline), nil
	case "up", "k":
		return m.scrollBy(-1), nil
	case "down", "j":
		return m.scrollBy(1), nil
	}
	return m, nil
}

// moveTo focuses the change at index i, clamped to the valid range, and resets
// the diff scroll for the newly focused change.
func (m suggestedReviewModel) moveTo(i int) suggestedReviewModel {
	if i < 0 {
		i = 0
	}
	if i > len(m.changes)-1 {
		i = len(m.changes) - 1
	}
	if i < 0 {
		i = 0
	}
	m.index = i
	m.scroll = 0
	return m
}

// decideCurrent records verdict d for the focused change and advances to the
// next change, so repeated a/d keypresses walk the list.
func (m suggestedReviewModel) decideCurrent(d Decision) suggestedReviewModel {
	if len(m.changes) == 0 {
		return m
	}
	m.decisions[m.index] = d
	return m.moveTo(m.index + 1)
}

// decideAll records verdict d for every change at once.
func (m suggestedReviewModel) decideAll(d Decision) suggestedReviewModel {
	for i := range m.decisions {
		m.decisions[i] = d
	}
	return m
}

// scrollBy adjusts the diff scroll offset by delta, clamped so it never runs
// past the diff of the focused change.
func (m suggestedReviewModel) scrollBy(delta int) suggestedReviewModel {
	m.scroll += delta
	if m.scroll < 0 {
		m.scroll = 0
	}
	if max := m.currentDiffLen() - 1; m.scroll > max {
		if max < 0 {
			max = 0
		}
		m.scroll = max
	}
	return m
}

// currentDiffLen returns the number of diff lines for the focused change.
func (m suggestedReviewModel) currentDiffLen() int {
	if m.index < 0 || m.index >= len(m.diffs) {
		return 0
	}
	return len(m.diffs[m.index])
}

// ── View ───────────────────────────────────────────────────────────────────

// View implements tea.Model, rendering the review fullscreen.
func (m suggestedReviewModel) View() tea.View {
	v := tea.NewView(m.viewContent())
	v.AltScreen = true
	return v
}

// viewContent renders the whole review panel to a plain string.
func (m suggestedReviewModel) viewContent() string {
	if len(m.changes) == 0 {
		return StyleSubText.Render("No suggested changes to review.")
	}
	rows := []string{
		m.viewHeader(),
		m.viewStatus(),
		"",
		m.viewDiff(),
		"",
		m.viewFooter(),
	}
	content := strings.Join(rows, "\n")
	return StylePanel.BorderForeground(ColorSecondary).Width(m.width - 2).Render(content)
}

// viewHeader renders the title with the current position and file path.
func (m suggestedReviewModel) viewHeader() string {
	c := m.changes[m.index]
	title := StylePanelTitle.Render("Suggested change")
	pos := StyleSubText.Render(fmt.Sprintf("(%d/%d)", m.index+1, len(m.changes)))
	path := StyleAccent.Render(c.Path)
	return strings.Join([]string{title, pos, path}, "  ")
}

// viewStatus renders the drift state, decision badge, and optional reason for
// the focused change.
func (m suggestedReviewModel) viewStatus() string {
	c := m.changes[m.index]
	parts := []string{
		StyleSubText.Render(c.State.String()),
		decisionBadge(m.decisions[m.index]),
	}
	if c.Reason != "" {
		parts = append(parts, StyleSubText.Render(c.Reason))
	}
	return strings.Join(parts, "  ·  ")
}

// viewFooter renders the key hints and the running accept/decline tally.
func (m suggestedReviewModel) viewFooter() string {
	accepted, declined, pending := m.tally()
	hints := "a accept · d decline · ←/→ change · ↑/↓ scroll · A/D all · enter apply · q quit"
	tally := fmt.Sprintf("%d accepted · %d declined · %d pending", accepted, declined, pending)
	return StyleKeyHint.Render(hints) + "\n" + StyleSubText.Render(tally)
}

// tally counts the decisions by verdict. The switch is exhaustive over Decision.
func (m suggestedReviewModel) tally() (accepted, declined, pending int) {
	for _, d := range m.decisions {
		switch d {
		case DecisionAccept:
			accepted++
		case DecisionDecline:
			declined++
		case DecisionPending:
			pending++
		default:
			pending++
		}
	}
	return accepted, declined, pending
}

// decisionBadge renders a colored badge for a decision. The switch is exhaustive
// over Decision.
func decisionBadge(d Decision) string {
	switch d {
	case DecisionAccept:
		return StyleSuccess.Render("✓ accepted")
	case DecisionDecline:
		return StyleError.Render("✗ declined")
	case DecisionPending:
		return StyleWarn.Render("• pending")
	default:
		return StyleWarn.Render("• pending")
	}
}

// diffViewportHeight returns how many diff lines fit in the panel, leaving room
// for the header, status, footer, and borders.
func (m suggestedReviewModel) diffViewportHeight() int {
	h := m.height - 10
	if h < 3 {
		h = 3
	}
	return h
}

// viewDiff renders the focused change's diff, scrolled and clipped to the
// available height. It chooses side-by-side when the terminal is wide enough and
// falls back to a unified view otherwise.
func (m suggestedReviewModel) viewDiff() string {
	lines := m.diffs[m.index]
	if len(lines) == 0 {
		return StyleSubText.Render("(no textual difference)")
	}
	rendered := renderDiffLines(lines, m.width-8, m.sideBySide())
	return clipLines(rendered, m.scroll, m.diffViewportHeight())
}

// sideBySide reports whether the terminal is wide enough for a two-column diff.
func (m suggestedReviewModel) sideBySide() bool {
	return m.width >= 100
}

// renderDiffLines renders diff lines either side-by-side or unified, coloring
// insertions green and deletions red.
func renderDiffLines(lines []DiffLine, width int, sideBySide bool) []string {
	if sideBySide {
		return renderSideBySide(lines, width)
	}
	return renderUnified(lines)
}

// renderUnified renders a single-column diff with +/-/space gutters.
func renderUnified(lines []DiffLine) []string {
	out := make([]string, 0, len(lines))
	for _, l := range lines {
		out = append(out, styleDiffLine(l.Op, diffGutter(l.Op)+l.Text))
	}
	return out
}

// renderSideBySide renders a two-column diff: actual on the left, expected on
// the right, pairing deletions with the following insertions where possible.
func renderSideBySide(lines []DiffLine, width int) []string {
	col := width / 2
	if col < 8 {
		col = 8
	}
	rows := pairDiffRows(lines)
	out := make([]string, 0, len(rows))
	for _, r := range rows {
		left := styleDiffLine(r.leftOp, fitCell(r.left, col))
		right := styleDiffLine(r.rightOp, fitCell(r.right, col))
		out = append(out, left+" "+right)
	}
	return out
}

// sideRow is one row of a side-by-side diff: the left (actual) and right
// (expected) cell text plus the op that colors each cell.
type sideRow struct {
	left, right     string
	leftOp, rightOp DiffOp
}

// pairDiffRows converts a flat diff into aligned side-by-side rows, pairing a
// run of deletions with the run of insertions that follows so a changed line
// shows old and new next to each other.
func pairDiffRows(lines []DiffLine) []sideRow {
	var rows []sideRow
	i := 0
	for i < len(lines) {
		switch lines[i].Op {
		case DiffEqual:
			rows = append(rows, sideRow{left: lines[i].Text, right: lines[i].Text, leftOp: DiffEqual, rightOp: DiffEqual})
			i++
		case DiffDelete, DiffInsert:
			var block []DiffLine
			block, i = takeChangeBlock(lines, i)
			rows = append(rows, pairChangeBlock(block)...)
		default:
			i++
		}
	}
	return rows
}

// takeChangeBlock consumes the maximal run of non-equal lines starting at i,
// returning the run and the index just past it.
func takeChangeBlock(lines []DiffLine, i int) ([]DiffLine, int) {
	start := i
	for i < len(lines) && lines[i].Op != DiffEqual {
		i++
	}
	return lines[start:i], i
}

// pairChangeBlock splits a change block into its deletions and insertions and
// zips them into side-by-side rows, padding the shorter side with blanks.
func pairChangeBlock(block []DiffLine) []sideRow {
	var dels, ins []string
	for _, l := range block {
		if l.Op == DiffDelete {
			dels = append(dels, l.Text)
		} else {
			ins = append(ins, l.Text)
		}
	}
	n := len(dels)
	if len(ins) > n {
		n = len(ins)
	}
	rows := make([]sideRow, 0, n)
	for k := 0; k < n; k++ {
		rows = append(rows, sideRow{
			left:    cellAt(dels, k),
			right:   cellAt(ins, k),
			leftOp:  cellOp(dels, k, DiffDelete),
			rightOp: cellOp(ins, k, DiffInsert),
		})
	}
	return rows
}

// cellAt returns the k-th element of s, or "" when out of range.
func cellAt(s []string, k int) string {
	if k < len(s) {
		return s[k]
	}
	return ""
}

// cellOp returns op when s has a k-th element, or DiffEqual (rendered plain)
// when the cell is a blank pad.
func cellOp(s []string, k int, op DiffOp) DiffOp {
	if k < len(s) {
		return op
	}
	return DiffEqual
}

// diffGutter returns the unified-diff gutter symbol for an op. The switch is
// exhaustive over DiffOp.
func diffGutter(op DiffOp) string {
	switch op {
	case DiffInsert:
		return "+ "
	case DiffDelete:
		return "- "
	case DiffEqual:
		return "  "
	default:
		return "  "
	}
}

// styleDiffLine colors a rendered diff cell by op. The switch is exhaustive over
// DiffOp.
func styleDiffLine(op DiffOp, text string) string {
	switch op {
	case DiffInsert:
		return StyleSuccess.Render(text)
	case DiffDelete:
		return StyleError.Render(text)
	case DiffEqual:
		return StyleSubText.Render(text)
	default:
		return text
	}
}

// fitCell pads or truncates s to exactly width display columns so side-by-side
// columns line up.
func fitCell(s string, width int) string {
	w := lipgloss.Width(s)
	if w == width {
		return s
	}
	if w < width {
		return s + strings.Repeat(" ", width-w)
	}
	if width <= 1 {
		return s[:0]
	}
	return truncateToWidth(s, width-1) + "…"
}

// truncateToWidth returns the longest prefix of s whose display width does not
// exceed width.
func truncateToWidth(s string, width int) string {
	var b strings.Builder
	w := 0
	for _, r := range s {
		rw := lipgloss.Width(string(r))
		if w+rw > width {
			break
		}
		b.WriteRune(r)
		w += rw
	}
	return b.String()
}

// clipLines returns at most height lines of rendered starting at offset,
// joined by newlines, so a long diff scrolls within a fixed viewport.
func clipLines(rendered []string, offset, height int) string {
	if offset > len(rendered) {
		offset = len(rendered)
	}
	end := offset + height
	if end > len(rendered) {
		end = len(rendered)
	}
	return strings.Join(rendered[offset:end], "\n")
}

// runSuggestedReview runs the interactive review over changes and returns the
// per-change decisions plus whether the user aborted. It is the single point
// that touches a live tea.Program; ReviewAndApplySuggested calls it through the
// reviewRunner indirection so orchestration can be tested without a terminal.
func runSuggestedReview(changes []SuggestedChange) ([]Decision, bool, error) {
	final, err := tea.NewProgram(newSuggestedReviewModel(changes)).Run()
	if err != nil {
		return nil, false, fmt.Errorf("suggested review TUI: %w", err)
	}
	fm, ok := final.(suggestedReviewModel)
	if !ok {
		return nil, false, fmt.Errorf("unexpected model type %T from suggested review TUI", final)
	}
	if fm.aborted {
		return nil, true, nil
	}
	return fm.decisions, false, nil
}
