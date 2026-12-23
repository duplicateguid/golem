package live

import (
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"
)

const (
	// logHeight is the fixed height of the log area. It never changes, so
	// nothing below or above it moves.
	logHeight = 3
	// chrome is the number of lines around the tree: the bar and a blank line
	// above it, a blank line, the log area and the hint below it, and one line
	// that stays free so that the terminal does not scroll.
	chrome = 2 + 1 + logHeight + 1 + 1
	// minHeightForLog is the terminal height below which the log area goes.
	minHeightForLog = chrome + 4
	maxNameWidth    = 40
	minBarWidth     = 10
	maxBarWidth     = 40
)

// frame draws the tree while work is running, at most width by height.
func (t *tracker) frame(th theme, width, height, tick int) string {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := t.now()

	room := height - chrome
	withLog := height >= minHeightForLog
	if !withLog {
		room += logHeight + 1
	}
	lines := []string{t.barLine(th, width, now), ""}
	lines = append(lines, t.treeLines(th, now, tick, max(1, room))...)
	if withLog {
		lines = append(lines, "")
		lines = append(lines, t.logLines(th)...)
	}
	hint := "  ctrl+c to stop"
	if t.stopping {
		hint = "  Stopping… press ctrl+c again to stop at once"
	}
	lines = append(lines, th.muted.Render(hint))
	for i, l := range lines {
		lines[i] = ansi.Truncate(l, width-1, "…")
	}
	return strings.Join(lines, "\n")
}

// progress counts the finished and all known pieces of work: a step's items,
// or the step itself when it has none. fraction includes partly done work.
func (t *tracker) progress() (done, total int, fraction float64) {
	count := func(n *node) {
		total++
		fraction += n.fraction()
		if n.status == Done || n.status == Failed || n.status == Skipped {
			done++
		}
	}
	for _, s := range t.steps {
		if len(s.items) == 0 {
			count(&s.node)
		}
		for _, it := range s.items {
			count(&it.node)
		}
	}
	if total == 0 {
		return 0, 0, 0
	}
	return done, total, fraction / float64(total)
}

func (t *tracker) barLine(th theme, width int, now time.Time) string {
	done, total, fraction := t.progress()
	elapsed := now.Sub(t.started)
	remaining, known := t.remaining(now)
	if known {
		fraction = float64(elapsed) / float64(max(1, elapsed+remaining))
	}
	t.shown = max(t.shown, fraction)

	left := " " + th.brand.Render(ansi.Truncate(t.opts.Title, max(10, width/2), "…")) + "  "
	right := fmt.Sprintf("  %d of %d", done, total)
	clock := " · " + wholeSeconds(elapsed)
	if known {
		right = fmt.Sprintf("  %d%%", int(t.shown*100))
		clock += " · about " + wholeSeconds(remaining+time.Second) + " left"
	}
	space := width - ansi.StringWidth(left) - ansi.StringWidth(right) - ansi.StringWidth(clock) - 2
	if space < minBarWidth {
		return left + th.bold.Render(strings.TrimSpace(right)) + th.muted.Render(clock)
	}
	w := min(space, maxBarWidth)
	full := int(t.shown * float64(w))
	return left + th.info.Render(strings.Repeat("━", full)) +
		th.muted.Faint(true).Render(strings.Repeat("─", w-full)) +
		th.bold.Render(right) + th.muted.Render(clock)
}

// treeLines draws the steps in at most room lines. When they do not fit, items
// that are done or waiting become a count.
func (t *tracker) treeLines(th theme, now time.Time, tick, room int) []string {
	nameW := t.nameWidth()
	lines := t.renderTree(th, now, tick, nameW, false)
	if len(lines) > room {
		lines = t.renderTree(th, now, tick, nameW, true)
	}
	if len(lines) <= room {
		return lines
	}
	// Keep the part around the running step.
	from := 0
	for i, s := range t.steps {
		if s.status == Running {
			from = min(i, len(lines)-room)
		}
	}
	out := append([]string{}, lines[from:from+room]...)
	if hidden := len(lines) - from - room; hidden > 0 && room > 1 {
		out[room-1] = th.muted.Render(fmt.Sprintf("  … %d more", hidden+1))
	}
	return out
}

func (t *tracker) nameWidth() int {
	w := 0
	for _, s := range t.steps {
		w = max(w, ansi.StringWidth(s.name))
		for _, it := range s.items {
			w = max(w, ansi.StringWidth(it.name)+4)
		}
	}
	return min(w, maxNameWidth)
}

func (t *tracker) renderTree(th theme, now time.Time, tick, nameW int, fold bool) []string {
	var lines []string
	for _, s := range t.steps {
		lines = append(lines, "  "+th.glyph(s.status, tick)+" "+
			th.nameStyle(s.status).Render(pad(s.name, nameW))+"  "+stepDetail(th, s, now))
		// The items of a step that is over are in its count.
		if s.status == Running || s.status == Failed {
			lines = append(lines, itemLines(th, s, now, tick, nameW, fold)...)
		}
	}
	return lines
}

// stepDetail is the right-hand side of a step's line.
func stepDetail(th theme, s *step, now time.Time) string {
	count := ""
	if len(s.items) > 0 {
		noun := s.items[0].plan.Kind
		done := 0
		for _, it := range s.items {
			if it.status == Done {
				done++
			}
		}
		if s.status == Done || s.status == Waiting {
			count = plural(len(s.items), noun)
		} else {
			count = fmt.Sprintf("%d of %s", done, plural(len(s.items), noun))
		}
	}
	dur := ""
	if s.status != Waiting && s.status != Skipped {
		dur = formatDuration(s.elapsed(now))
	}
	switch {
	case count == "":
		return th.muted.Render(dur)
	case dur == "":
		return th.muted.Render(count)
	default:
		return th.muted.Render(dur + " · " + count)
	}
}

func itemLines(th theme, s *step, now time.Time, tick, nameW int, fold bool) []string {
	type row struct{ glyph, name, detail string }
	var rows []row
	done, waiting := 0, 0
	for _, it := range s.items {
		if fold && it.status == Done {
			done++
			continue
		}
		if fold && it.status == Waiting {
			waiting++
			continue
		}
		rows = append(rows, row{th.glyph(it.status, tick), th.nameStyle(it.status).Render(pad(it.name, nameW-4)), itemDetail(th, it, now)})
	}
	if done > 0 {
		rows = append([]row{{th.glyph(Done, tick), th.muted.Render(fmt.Sprintf("%d done", done)), ""}}, rows...)
	}
	if waiting > 0 {
		rows = append(rows, row{th.glyph(Waiting, tick), th.muted.Render(fmt.Sprintf("%d waiting", waiting)), ""})
	}
	lines := make([]string, len(rows))
	for i, r := range rows {
		branch := "├─"
		if i == len(rows)-1 {
			branch = "╰─"
		}
		lines[i] = "    " + th.muted.Faint(true).Render(branch) + " " + r.glyph + " " + r.name + "  " + r.detail
	}
	return lines
}

func itemDetail(th theme, it *item, now time.Time) string {
	switch it.status {
	case Running:
		d := th.muted.Render(formatDuration(it.elapsed(now)))
		if at, of := it.stage(); of > 0 {
			d += th.info.Render(fmt.Sprintf("  stage %d of %d", at, of))
		}
		return d
	case Done, Failed:
		return th.muted.Render(formatDuration(it.elapsed(now)))
	case Waiting:
		if it.plan.After != "" {
			return th.muted.Render("after " + it.plan.After)
		}
	case Skipped:
		return th.muted.Render("not run")
	}
	return ""
}

// logLines are the last lines of output, always logHeight of them.
func (t *tracker) logLines(th theme) []string {
	out := make([]string, 0, logHeight)
	for _, l := range t.tail {
		out = append(out, th.muted.Faint(true).Render("  │ ")+th.muted.Render(l))
	}
	for len(out) < logHeight {
		out = append(out, th.muted.Faint(true).Render("  │"))
	}
	return out
}

// report is what stays on the terminal: one line per step, the items of a
// failed one, and the headline or the error cards.
func (t *tracker) report(th theme, width int, err error) string {
	t.mu.Lock()
	defer t.mu.Unlock()
	var b strings.Builder
	line := func(s string) { _, _ = fmt.Fprintln(&b, s) }
	for _, l := range t.renderTree(th, t.ended, 0, t.nameWidth(), false) {
		line(ansi.Truncate(l, max(1, width-1), "…"))
	}
	if t.opts.KeepOutput {
		t.writeKept(&b, th)
	}
	total := formatDuration(t.ended.Sub(t.started))
	switch {
	case t.stopping:
		line("\n" + th.warning.Render("■ Stopped") + th.muted.Render(" after "+total))
	case err == nil:
		headline := t.opts.Title
		if t.opts.Success != nil {
			headline = t.opts.Success()
		}
		if headline != "" {
			line("\n" + th.success.Bold(true).Render("✓ "+headline) + th.muted.Render(" in "+total))
		}
	default:
		t.writeFailures(&b, th, width)
	}
	for _, w := range t.warnings {
		line(th.warning.Render("! ") + th.text.Render(w))
	}
	return b.String()
}

// keptLines is how much of a command's output show-task-output leaves behind.
const keptLines = 15

func (t *tracker) writeKept(b *strings.Builder, th theme) {
	for _, n := range t.leaves() {
		if n.status != Done || len(n.lines) == 0 {
			continue
		}
		_, _ = fmt.Fprintln(b, "\n"+th.bold.Render(n.name))
		for _, l := range n.lines[max(0, len(n.lines)-keptLines):] {
			_, _ = fmt.Fprintln(b, th.muted.Render("  "+l))
		}
	}
}

// leaves lists the steps and items in order.
func (t *tracker) leaves() []*node {
	var out []*node
	for _, s := range t.steps {
		out = append(out, &s.node)
		for _, it := range s.items {
			out = append(out, &it.node)
		}
	}
	return out
}
