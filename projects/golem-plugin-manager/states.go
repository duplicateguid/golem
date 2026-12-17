package main

import (
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"
)

// The empty, error and stale states of the screen (spec §11.6).

const (
	textNoPlugins    = "No plugins installed. Press 2 to browse available plugins, or run `gol plugin install <name>`."
	textAllInstalled = "Everything available is installed."
	textNoRepoData   = "No repo data yet. Press R to refresh (needs network and gh)."
	textUpToDate     = "Everything is up to date (repo data from %s ago). Press R to check now."
	textStaleBanner  = "%s Repo data is %s old %s R refresh"
	textFailedHead   = "%s %s could not be refreshed (%s): "
	textFailedTail   = " %s see Repos"
	textFailedShort  = "%s %s could not be refreshed: "

	minReason = 8 // below it the banner drops the repo names
)

// emptyText is what the list of a tab without rows says.
func (m model) emptyText() string {
	switch {
	case m.filter != "":
		return textNoMatch
	case m.tab == tabInstalled:
		return textNoPlugins
	case m.tab == tabAvailable && m.fetchedAt() == "":
		return textNoRepoData
	case m.tab == tabAvailable:
		return textAllInstalled
	case m.tab == tabUpdates:
		return m.upToDate()
	default:
		return textNoRows
	}
}

// fetchedAt is when the oldest repo data was fetched, "" when there is none.
func (m model) fetchedAt() string {
	if m.search == nil {
		return ""
	}
	return m.search.Cache.OldestFetchedAt
}

func (m model) upToDate() string {
	at, err := time.Parse(time.RFC3339, m.fetchedAt())
	if err != nil {
		return textNoRepoData
	}
	return fmt.Sprintf(textUpToDate, age(m.now().Sub(at)))
}

// longAge is age in words.
func longAge(d time.Duration) string {
	switch {
	case d >= 24*time.Hour:
		return plural(int(d/(24*time.Hour)), "day")
	case d >= time.Hour:
		return plural(int(d/time.Hour), "hour")
	default:
		return plural(int(max(0, d)/time.Minute), "minute")
	}
}

// banners are the warnings above the panes of Available, Updates and Repos,
// one line each.
func (m model) banners() []string {
	if m.err != nil {
		return nil
	}
	var notices []notice
	switch m.tab {
	case tabAvailable, tabUpdates:
		notices = []notice{{Warning, m.staleBanner()}, {Warning, m.failedBanner()}}
	case tabRepos:
		notices = layerNotices(m.layers())
		for i := range notices {
			notices[i].text = m.theme.glyphs().warn + " " + notices[i].text
		}
	case tabInstalled, tabCount:
	}
	var out []string
	for _, n := range notices {
		if n.text != "" {
			out = append(out, fit(" "+m.theme.fg(n.role).Render(n.text), m.width, m.theme.glyphs().ellipsis))
		}
	}
	return out
}

// layers are the layers of the index, none until the repos have been read.
func (m model) layers() []Layer {
	if m.repos == nil {
		return nil
	}
	return m.repos.Layers
}

func (m model) staleBanner() string {
	at, err := time.Parse(time.RFC3339, m.fetchedAt())
	if err != nil || !m.search.Cache.Stale {
		return ""
	}
	g := m.theme.glyphs()
	return fmt.Sprintf(textStaleBanner, g.stale, longAge(m.now().Sub(at)), g.sep)
}

// failedBanner names the repos whose last refresh failed and the first
// reason, cutting the reason so that where to look stays in view.
func (m model) failedBanner() string {
	if m.repos == nil {
		return ""
	}
	var names []string
	reason := ""
	for _, r := range m.repos.Repos {
		if r.Cache.Status != cacheError {
			continue
		}
		names = append(names, oneLine(r.Repo))
		if reason == "" {
			reason = oneLine(r.Cache.Error)
		}
	}
	if len(names) == 0 {
		return ""
	}
	g := m.theme.glyphs()
	tail := fmt.Sprintf(textFailedTail, g.sep)
	head := fmt.Sprintf(textFailedHead, g.stale, plural(len(names), cmdRepo), strings.Join(names, ", "))
	room := m.width - 1 - ansi.StringWidth(head) - ansi.StringWidth(tail)
	if room >= minReason {
		return head + ansi.Truncate(reason, room, g.ellipsis) + tail
	}
	// The reason gives way, then the names: the Repos tab has both.
	short := strings.TrimSuffix(head, ": ")
	if ansi.StringWidth(short)+ansi.StringWidth(tail) < m.width {
		return short + tail
	}
	head = fmt.Sprintf(textFailedShort, g.stale, plural(len(names), cmdRepo))
	room = m.width - 1 - ansi.StringWidth(head) - ansi.StringWidth(tail)
	return head + ansi.Truncate(reason, max(1, room), g.ellipsis) + tail
}

// fatal shows the failed list command across both panes, scrollable, with its
// keys pinned below.
func (m model) fatal(l layout) []string {
	body, footer := m.fatalText(l)
	lines := scrolled(body, footer, l.paneH-borderCells, m.detailScroll)
	return boxRole(m.theme, lines, l.width, l.paneH, Danger)
}

func (m model) fatalText(l layout) (body, footer []string) {
	width := l.width - borderCells*2
	body = wrapWords(m.theme, Danger, textFatal, width)
	body = append(body, "")
	body = append(body, wrapHard(m.theme, Text, cleanText(m.err.Error()), width, 0)...)
	keys := "r retry " + m.theme.glyphs().sep + " q quit"
	return body, []string{"", m.theme.fg(Muted).Render(keys)}
}

// handleFatalKey takes only the keys of the fatal box: retry, quit and scroll.
func (m model) handleFatalKey(key string) (model, bool) {
	body, footer := m.fatalText(m.layout())
	limit := scrollLimit(body, footer, m.layout().paneH-borderCells)
	delta, moves := m.movement(key)
	if moves {
		m.detailScroll = max(0, min(m.detailScroll+delta, limit))
	}
	return m, moves
}
