package live

import (
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"
)

const (
	minChartWidth = 20
	maxChartWidth = 80
	// tickGap is the smallest distance between two times on the axis.
	tickGap = 10
)

// axisSteps are the distances between the times on the axis.
var axisSteps = []time.Duration{
	time.Second, 2 * time.Second, 5 * time.Second, 10 * time.Second, 15 * time.Second, 30 * time.Second,
	time.Minute, 2 * time.Minute, 5 * time.Minute, 10 * time.Minute, 15 * time.Minute, 30 * time.Minute,
	time.Hour, 2 * time.Hour, 6 * time.Hour, 12 * time.Hour,
}

// chart draws when each step and item ran, against one time axis.
func (t *tracker) chart(th theme, width int) string {
	t.mu.Lock()
	defer t.mu.Unlock()
	total := t.ended.Sub(t.started)
	nameW := t.nameWidth()
	// The name, its margin, and a duration after the longest bar.
	w := min(maxChartWidth, width-nameW-4-10)
	if w < minChartWidth || total <= 0 || len(t.steps) == 0 {
		return ""
	}
	cell := func(d time.Duration) int { return int(float64(w) * float64(d) / float64(total)) }

	var b strings.Builder
	_, _ = fmt.Fprintln(&b)
	row := func(n *node, name string, bar string) {
		if n.start.IsZero() {
			return
		}
		from := min(cell(n.start.Sub(t.started)), w-1)
		size := min(max(1, cell(n.elapsed(t.ended))), w-from)
		style := th.accent
		if bar == "━" {
			style = th.info
		}
		if n.status == Failed {
			style = th.danger
		}
		_, _ = fmt.Fprintln(&b, "  "+th.nameStyle(n.status).Render(pad(name, nameW))+"  "+
			strings.Repeat(" ", from)+style.Render(strings.Repeat(bar, size))+
			th.muted.Render(" "+formatDuration(n.elapsed(t.ended))))
	}
	for _, s := range t.steps {
		row(&s.node, s.name, "━")
		for _, it := range s.items {
			row(&it.node, "  "+it.name, "▆")
		}
	}
	_, _ = fmt.Fprintln(&b, "  "+strings.Repeat(" ", nameW+2)+th.muted.Render(axis(total, w)))
	return b.String()
}

// axis is the line of times under a chart that is w cells wide.
func axis(total time.Duration, w int) string {
	step := axisSteps[len(axisSteps)-1]
	for _, s := range axisSteps {
		if float64(w)*float64(s)/float64(total) >= tickGap {
			step = s
			break
		}
	}
	line := ""
	for at := time.Duration(0); at <= total; at += step {
		x := int(float64(w) * float64(at) / float64(total))
		line += strings.Repeat(" ", max(0, x-ansi.StringWidth(line))) + wholeSeconds(at)
	}
	return line
}

// wholeSeconds is [formatDuration] without tenths.
func wholeSeconds(d time.Duration) string {
	if d < time.Minute {
		return fmt.Sprintf("%ds", int(d.Seconds()))
	}
	return formatDuration(d)
}
