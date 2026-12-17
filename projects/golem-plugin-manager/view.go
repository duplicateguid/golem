package main

import (
	"fmt"
	"os"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

const (
	textReading  = "Reading plugins"
	textNoRows   = "Nothing to show."
	textNoMatch  = "No plugin matches the filter."
	textFatal    = "Could not list plugins"
	textTooSmall = "Terminal too small: need %d%s%d, have %d%s%d"

	textRefreshing = "refreshing"
)

var lookupEnv = os.LookupEnv

// View renders the UI as a full-screen tea.View.
func (m model) View() tea.View {
	v := tea.NewView(m.render())
	v.AltScreen = true
	// A terminal that can then marks a repeat of the keys it reports as
	// events. Letters and enter usually stay plain text, unmarked, so the
	// dialogs' quiet periods do not depend on it.
	v.KeyboardEnhancements.ReportEventTypes = true
	return v
}

func (m model) layout() layout {
	return computeLayout(m.width, m.height, m.drawer, len(m.banners()))
}

func (m model) render() string {
	if m.width == 0 {
		return textReading + m.theme.glyphs().ellipsis
	}
	l := m.layout()
	if l.tooSmall {
		return m.tooSmall()
	}
	lines := []string{m.titleLine()}
	lines = append(lines, m.banners()...)
	lines = append(lines, m.panes(l)...)
	if l.drawerH > 0 {
		lines = append(lines, m.drawerPane(l)...)
	}
	lines = append(lines, m.hintLine(), m.statusText())
	return strings.Join(lines, "\n")
}

func (m model) tooSmall() string {
	times := "×"
	if m.theme.ascii {
		times = "x"
	}
	text := fmt.Sprintf(textTooSmall, minWidth, times, minHeight, m.width, times, m.height) +
		"\n" + renderHint(m.theme, hint{keyQuit, labelQuit})
	if m.confirmQuit {
		text += "\n" + m.theme.fg(Warning).Render(fmt.Sprintf(textQuitAgain, m.busySummary()))
	}
	return text
}

func (m model) titleLine() string {
	g := m.theme.glyphs()
	var tabs []string
	for id := range tabCount {
		count := g.unknown
		if rows, known := m.tabRows(id); known {
			count = strconv.Itoa(len(rows))
		}
		if m.refreshing() && (id == tabAvailable || id == tabUpdates) {
			count = m.refreshingPill()
		}
		tabs = append(tabs, renderTab(m.theme, id, count, id == m.tab))
	}
	spinner := ""
	frame := g.spinner[m.frame%len(g.spinner)]
	switch {
	case m.refreshing():
		spinner = " " + m.theme.fg(Brand).Render(g.refresh+frame)
	case m.loading && m.listed:
		spinner = " " + m.theme.fg(Brand).Render(frame)
	}
	indicator := ""
	if m.search != nil {
		indicator = refreshIndicator(m.theme, m.search.Cache.OldestFetchedAt, m.now(), m.width)
	}
	return titleBar(m.theme, strings.Join(tabs, ""), spinner, indicator, m.width)
}

// refreshingPill is the count of a tab being refreshed: the word where the
// title bar has room for it.
func (m model) refreshingPill() string {
	if m.width < repoColumn {
		return m.theme.glyphs().ellipsis
	}
	return textRefreshing + m.theme.glyphs().ellipsis
}

// panes draws everything between the title and the hints.
func (m model) panes(l layout) []string {
	switch {
	case m.overlay != nil:
		return m.overlayPanes(l)
	case m.err != nil:
		return m.fatal(l)
	case l.single && m.focusDetail:
		return m.detailPane(l)
	case l.single:
		return m.listPane(l)
	default:
		return beside(m.listPane(l), m.detailPane(l))
	}
}

// overlayPanes draws an overlay: one of the detail pane beside the list, any
// other across both panes.
func (m model) overlayPanes(l layout) []string {
	o, ok := m.overlay.(detailOverlay)
	switch {
	case !ok:
		return box(m.theme, m.overlay.lines(m, l.width-borderCells), l.width, l.paneH, true)
	case l.single:
		return boxRole(m.theme, o.lines(m, l.width-borderCells), l.width, l.paneH, o.border())
	default:
		return beside(m.listPane(l), boxRole(m.theme, o.lines(m, l.detailW-borderCells), l.detailW, l.paneH, o.border()))
	}
}

// padded indents lines by the pane's padding.
func padded(lines []string) []string {
	out := make([]string, len(lines))
	for i, line := range lines {
		out[i] = " " + line
	}
	return out
}

func (m model) listPane(l layout) []string {
	g := m.theme.glyphs()
	inner := l.listW - borderCells
	var lines []string
	if m.adding != nil {
		lines = m.addLines(inner)
	}
	if m.filtering || m.filter != "" {
		lines = append(lines, " "+m.theme.fg(Brand).Bold(true).Render(keyFilter)+" "+
			m.theme.fg(Text).Render(m.filter))
	}
	rows := m.visibleRows()
	_, known := m.tabRows(m.tab)
	switch {
	case !known:
		spin := g.spinner[m.frame%len(g.spinner)]
		lines = append(lines, " "+m.theme.fg(Muted).Render(spin+" "+textReading+g.ellipsis))
	case len(rows) == 0:
		lines = append(lines, padded(wrapWords(m.theme, Muted, m.emptyText(), inner-borderCells))...)
	}
	cols := columnsFor(m.theme, rows, inner, l.width)
	cursor := min(m.cursor[m.tab], max(0, len(rows)-1))
	visible := l.paneH - borderCells - len(lines)
	for i := max(0, cursor-visible+1); i < len(rows); i++ {
		marked := m.isMarked(rows[i].key)
		lines = append(lines, renderRow(m.theme, rows[i], cols, inner, i == cursor, marked))
	}
	return box(m.theme, lines, l.listW, l.paneH, !m.focusDetail && !m.focusLog && m.overlay == nil)
}

// detailLines is the whole detail of the selected row, before scrolling.
func (m model) detailLines(l layout) []string {
	d := newDetail(m.theme, l.detailW-borderCells*2, l.width)
	r, ok := m.selectedRow()
	if !ok {
		return nil
	}
	switch {
	case r.plugin != nil:
		var info *infoState
		if known, found := m.info[r.plugin.Name]; found {
			info = &known
		}
		d.pluginDetail(*r.plugin, info, m.activity[r.plugin.Name])
	case r.found != nil:
		d.availableDetail(*r.found, m.activity[r.found.Name])
	case r.source != nil:
		d.repoDetail(*r.source)
		d.layerDetail(m.layers())
	}
	return padded(d.lines)
}

func (m model) detailPane(l layout) []string {
	lines := m.detailLines(l)
	lines = lines[min(m.detailScroll, len(lines)):]
	return box(m.theme, lines, l.detailW, l.paneH, m.focusDetail)
}

func (m model) hintLine() string {
	hints := hintsFor(m.tab, m.items, m.actionRows())
	if m.layout().single && m.focusDetail {
		hints = append([]hint{hintBack}, hints...)
	}
	if m.err != nil || !m.listed {
		hints = []hint{{keyQuit, labelQuit}}
	}
	if m.err != nil {
		hints = append([]hint{{keyReload, "retry"}}, hints...)
		return " " + renderHint(m.theme, hints[0]) + "  " + renderHint(m.theme, hints[1])
	}
	return hintBar(m.theme, hints, m.width)
}

// statusText is the status, or the quit question, with the log notice at the
// right edge.
func (m model) statusText() string {
	status := m.status
	if m.confirmQuit {
		status = statusLine{m.quitPrompt(), Warning}
	}
	notice := m.logNotice()
	room := m.width - ansi.StringWidth(notice) - 1
	if notice != "" {
		room--
	}
	text := ""
	if status.text != "" {
		text = fit(" "+m.theme.fg(status.role).Render(status.text), room, m.theme.glyphs().ellipsis)
	}
	if notice == "" {
		return text
	}
	return fit(text, room+1, "") + notice
}
