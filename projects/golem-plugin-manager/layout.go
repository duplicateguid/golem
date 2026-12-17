package main

import (
	"strings"

	"github.com/charmbracelet/x/ansi"
)

const (
	minWidth    = 60
	minHeight   = 16
	twoPanes    = 80  // below it one pane is shown at a time
	repoColumn  = 100 // list rows name the repo from here
	descColumn  = 140 // and show the description from here
	minList     = 34
	maxList     = 56
	mockList    = 42 // the width the design draws at exactly 100 columns
	chromeRows  = 3  // title and tabs, key hints, status
	borderCells = 2
	minDrawer   = 6
	drawerShare = 35 // percent of the pane height
)

// layout is the geometry of one frame. Widths include borders.
type layout struct {
	width, height    int
	tooSmall, single bool
	listW, detailW   int
	paneH, drawerH   int
}

// computeLayout places the panes, leaving banner rows above them and, when the
// log drawer is open, its share below them.
func computeLayout(width, height int, drawer bool, banners int) layout {
	l := layout{width: width, height: height}
	if width < minWidth || height < minHeight {
		l.tooSmall = true
		return l
	}
	l.paneH = height - chromeRows - banners
	if drawer {
		l.drawerH = max(minDrawer, l.paneH*drawerShare/100)
		l.paneH -= l.drawerH
	}
	if width < twoPanes {
		l.single, l.listW, l.detailW = true, width, width
		return l
	}
	l.listW = listWidth(width)
	l.detailW = width - l.listW
	return l
}

func listWidth(width int) int {
	if width == repoColumn {
		return mockList
	}
	return min(maxList, max(minList, width*2/5))
}

// fit cuts or pads s to exactly width cells.
func fit(s string, width int, tail string) string {
	if ansi.StringWidth(s) > width {
		s = ansi.Truncate(s, width, tail)
	}
	return s + strings.Repeat(" ", max(0, width-ansi.StringWidth(s)))
}

// box draws lines in a bordered pane of width by height cells.
func box(t theme, lines []string, width, height int, focused bool) []string {
	role := Muted
	if focused {
		role = Accent
	}
	return boxRole(t, lines, width, height, role)
}

// boxRole is box with a border of the given role.
func boxRole(t theme, lines []string, width, height int, role Role) []string {
	g := t.glyphs()
	border := t.fg(role)
	inner := width - borderCells
	rule := strings.Repeat(g.horizontal, inner)
	out := make([]string, 0, height)
	out = append(out, border.Render(g.topLeft+rule+g.topRight))
	for i := range height - borderCells {
		line := ""
		if i < len(lines) {
			line = lines[i]
		}
		side := border.Render(g.vertical)
		out = append(out, side+fit(line, inner, g.ellipsis)+side)
	}
	return append(out, border.Render(g.bottomLeft+rule+g.bottomRight))
}

// beside joins two blocks of the same height, left to right.
func beside(left, right []string) []string {
	out := make([]string, len(left))
	for i := range left {
		out[i] = left[i] + right[i]
	}
	return out
}
