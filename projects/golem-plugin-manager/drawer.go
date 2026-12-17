package main

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// The log drawer lists every finished action, newest at the bottom: the
// command, what it wrote on stderr and how each result went. Everything in it
// came through cleanText, as stderr is decoded.

const (
	keyLog      = "l"
	keyClearLog = "c"

	textLogEmpty = "No actions yet."
	textLogNew   = "l log (%d new)"
)

// toggleDrawer opens the drawer, which takes the focus, or closes it.
func (m model) toggleDrawer() (model, tea.Cmd) {
	m.drawer = !m.drawer
	m.focusLog = m.drawer
	m.unseen, m.logScroll = 0, 0
	if m.drawer {
		m.focusDetail = false
	}
	return m, nil
}

// handleLogKey handles the keys the focused drawer takes; ok is false for
// the others.
func (m model) handleLogKey(key string) (model, bool) {
	switch key {
	case keyClearLog:
		m.logs, m.logScroll = nil, 0
	case keyEsc:
		m.drawer, m.focusLog, m.logScroll = false, false, 0
	default:
		return m, false
	}
	return m, true
}

// logLines is the whole log, wrapped to width.
func (m model) logLines(width int) []string {
	t := m.theme
	var lines []string
	for _, e := range m.logs {
		lines = append(lines, wrapLog(t, Muted, "$ "+e.command, width)...)
		for _, s := range e.stderr {
			lines = append(lines, wrapLog(t, Muted, s, width)...)
		}
		for _, r := range e.results {
			lines = append(lines, wrapLog(t, r.role, r.text, width)...)
		}
	}
	return lines
}

func wrapLog(t theme, role Role, s string, width int) []string {
	var out []string
	for _, part := range strings.Split(ansi.Wrap(s, max(1, width), " "), "\n") {
		out = append(out, t.fg(role).Render(part))
	}
	return out
}

// scrollLog moves the log by delta lines, up being older.
func (m model) scrollLog(delta int) model {
	l := m.layout()
	all := len(m.logLines(l.width - borderCells*2))
	m.logScroll = max(0, min(m.logScroll-delta, all-(l.drawerH-borderCells)))
	return m
}

// drawerPane draws the drawer, showing the newest lines unless scrolled.
func (m model) drawerPane(l layout) []string {
	lines := m.logLines(l.width - borderCells*2)
	if len(lines) == 0 {
		lines = []string{m.theme.fg(Muted).Render(textLogEmpty)}
	}
	room := l.drawerH - borderCells
	end := max(0, len(lines)-m.logScroll)
	start := max(0, end-room)
	return box(m.theme, padded(lines[start:end]), l.width, l.drawerH, m.focusLog)
}

// logNotice is the right end of the status line while the drawer is closed
// and has unread entries.
func (m model) logNotice() string {
	if m.drawer || m.unseen == 0 {
		return ""
	}
	return m.theme.fg(Muted).Render(fmt.Sprintf(textLogNew, m.unseen))
}
