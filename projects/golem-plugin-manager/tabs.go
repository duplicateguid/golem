package main

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"
)

// tabID is one of the four tabs.
type tabID int

const (
	tabInstalled tabID = iota
	tabAvailable
	tabUpdates
	tabRepos
	tabCount
)

const (
	screenTitle = "Golem plugins"
	shortTitle  = "Golem"
)

var tabNames = [tabCount]string{"Installed", "Available", "Updates", "Repos"}

var tabRoles = [tabCount]Role{Success, Info, Update, Muted}

// renderTab is one tab label with its count pill; the active tab is filled
// with Brand.
func renderTab(t theme, id tabID, count string, active bool) string {
	g := t.glyphs()
	pill := t.pill(tabRoles[id], count)
	if t.coloured() {
		pill = t.pill(tabRoles[id], " "+count+" ")
	}
	if !active {
		return " " + t.fg(SubText).Render(tabNames[id]) + " " + pill + " "
	}
	name := tabNames[id]
	if t.coloured() {
		name = t.pill(Brand, name)
	} else {
		name = t.fg(Brand).Bold(true).Render(name)
	}
	return t.fg(Brand).Render(g.activeLeft) + name + " " + pill + t.fg(Brand).Render(g.activeRight)
}

// age says how long ago at was, in its largest whole unit.
func age(d time.Duration) string {
	switch {
	case d >= 24*time.Hour:
		return strconv.Itoa(int(d/(24*time.Hour))) + "d"
	case d >= time.Hour:
		return strconv.Itoa(int(d/time.Hour)) + "h"
	default:
		return strconv.Itoa(int(max(0, d)/time.Minute)) + "m"
	}
}

// refreshIndicator says how old the repo data is, "" when that is unknown.
func refreshIndicator(t theme, fetchedAt string, now time.Time, width int) string {
	at, err := time.Parse(time.RFC3339, fetchedAt)
	if err != nil {
		return ""
	}
	g := t.glyphs()
	if width < repoColumn {
		return t.fg(Muted).Render(g.refresh + " " + age(now.Sub(at)))
	}
	return t.fg(Muted).Render(fmt.Sprintf("%s refreshed %s ago", g.refresh, age(now.Sub(at))))
}

// titleBar joins the title, the tabs and the indicator, which sits at the
// right edge. What does not fit is dropped: the indicator, then the long
// title.
func titleBar(t theme, tabs, spinner, indicator string, width int) string {
	for _, title := range []string{screenTitle, shortTitle} {
		left := " " + t.title(title) + spinner + "  " + tabs
		if gap := width - ansi.StringWidth(left) - ansi.StringWidth(indicator) - 1; gap >= 1 && indicator != "" {
			return left + strings.Repeat(" ", gap) + indicator + " "
		}
		if ansi.StringWidth(left) <= width {
			return left
		}
	}
	return fit(" "+tabs, width, t.glyphs().ellipsis)
}
