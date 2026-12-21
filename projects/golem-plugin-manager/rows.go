package main

import (
	"strings"

	"github.com/charmbracelet/x/ansi"
)

const (
	badgeRequired     = "required"
	badgeBuiltIn      = "built in"
	badgeAdded        = "added"
	badgeFailed       = "failed"
	badgeBroken       = "broken"
	badgeMissing      = "missing"
	badgeIncompatible = "incompatible"
	badgeInert        = "inert"
	badgeReserved     = "reserved name"
	badgeNotSynced    = "not synced"
	badgeDisabled     = "disabled"
	badgeNotOffered   = "not offered"
	badgeQueued       = "queued"
	badgeError        = "error"
	badgeStale        = "stale"
	badgeNeverFetched = "not fetched"

	maxNameColumn    = 13
	minNameColumn    = 6
	maxRepoNameWidth = 40
	maxVersionColumn = 8
	maxRepoColumn    = 13
	minRepoColumn    = 4
	rowLead          = 4 // selection bar, mark, symbol, space
)

// badge is the word at the end of a row.
type badge struct {
	text string
	role Role
	pill bool
}

// rowActivity is what an action is doing, or did, to a plugin.
type rowActivity struct {
	Action string // the verb running or queued
	Queued bool
	Failed bool // the last action failed; kept until the next reload
}

// row is one line of a tab's list. Exactly one of plugin, found and source is
// set.
type row struct {
	key, name, version, repo, desc string
	symbol                         string
	symbolRole                     Role
	badge                          badge
	plugin                         *PluginItem
	found                          *SearchResult
	source                         *Repo
}

// marker is the symbol and badge of a row.
type marker struct {
	symbol string
	role   Role
	badge  badge
}

// activityMarker is the marker an action gives a row, if any.
func activityMarker(g glyphs, a rowActivity, frame int) (marker, bool) {
	switch {
	case a.Queued:
		return marker{g.queued, Muted, badge{text: badgeQueued, role: Muted}}, true
	case a.Action != "":
		spin := g.spinner[frame%len(g.spinner)]
		label := strings.ToLower(gerund(a.Action)) + g.ellipsis
		return marker{spin, Brand, badge{text: label, role: Brand}}, true
	case a.Failed:
		return marker{g.broken, Danger, badge{badgeFailed, Danger, true}}, true
	default:
		return marker{}, false
	}
}

// pluginMarker is the marker of an installed plugin's state; the first
// condition that holds wins.
func pluginMarker(g glyphs, p PluginItem) marker {
	switch {
	case !p.Installed:
		return marker{g.broken, Danger, badge{badgeMissing, Danger, true}}
	case p.broken():
		return marker{g.broken, Danger, badge{badgeBroken, Danger, true}}
	case p.Health == healthIncompatible:
		return marker{g.warn, Danger, badge{badgeIncompatible, Danger, true}}
	case p.Health == healthInert:
		return marker{g.warn, Warning, badge{text: badgeInert, role: Warning}}
	case p.Health == healthReserved:
		return marker{g.warn, Warning, badge{text: badgeReserved, role: Warning}}
	case p.Lock.Status == lockMissing || p.Lock.Status == lockMismatch:
		return marker{g.warn, Warning, badge{text: badgeNotSynced, role: Warning}}
	case !p.Enabled:
		return marker{g.disabled, Warning, badge{text: badgeDisabled, role: Warning}}
	case p.Health == healthUnoffered:
		return marker{g.warn, Warning, badge{text: badgeNotOffered, role: Warning}}
	case p.Required:
		return marker{g.enabled, Success, badge{badgeRequired, Required, true}}
	case p.UpdateAvailable:
		return marker{g.enabled, Success, badge{text: updateLabel(g, p.AvailableVersion), role: Update}}
	default:
		return marker{symbol: g.enabled, role: Success}
	}
}

func updateLabel(g glyphs, version string) string { return strings.TrimSpace(g.update + " " + version) }

// repoShortName is a repo without its owner.
func repoShortName(repo string) string {
	_, name, found := strings.Cut(repo, "/")
	if !found {
		return repo
	}
	return name
}

func pluginRow(g glyphs, p PluginItem, a rowActivity, frame int) row {
	m, acting := activityMarker(g, a, frame)
	if !acting {
		m = pluginMarker(g, p)
	}
	return row{
		key: p.Name, name: p.Name, version: p.InstalledVersion, repo: repoShortName(p.Repo), desc: p.Desc,
		symbol: m.symbol, symbolRole: m.role, badge: m.badge, plugin: &p,
	}
}

func availableRow(g glyphs, s SearchResult, a rowActivity, frame int) row {
	m, acting := activityMarker(g, a, frame)
	if !acting {
		m = marker{symbol: g.available, role: Info}
		switch {
		case s.LatestVersion != "":
			m.badge = badge{text: s.LatestVersion, role: Info}
		case s.Builtin:
			m.badge = badge{badgeBuiltIn, Info, true}
		}
	}
	return row{
		key: s.Repo + "/" + s.Name, name: s.Name, repo: repoShortName(s.Repo), desc: s.ShortDescription,
		symbol: m.symbol, symbolRole: m.role, badge: m.badge, found: &s,
	}
}

func repoMarker(g glyphs, r Repo) marker {
	switch {
	case r.Cache.Status == cacheError:
		return marker{g.broken, Danger, badge{text: badgeError, role: Danger}}
	case r.Cache.Status == cacheNone:
		return marker{g.stale, Warning, badge{text: badgeNeverFetched, role: Warning}}
	case r.Cache.Stale:
		return marker{g.stale, Warning, badge{text: badgeStale, role: Warning}}
	case r.Builtin:
		return marker{g.enabled, Info, badge{badgeBuiltIn, Info, true}}
	default:
		return marker{g.enabled, Muted, badge{text: badgeAdded, role: Muted}}
	}
}

func repoRow(g glyphs, r Repo, a rowActivity, frame int) row {
	m, acting := activityMarker(g, a, frame)
	if !acting {
		m = repoMarker(g, r)
	}
	return row{key: r.Repo, name: r.Repo, symbol: m.symbol, symbolRole: m.role, badge: m.badge, source: &r}
}

// filterText is what `/` matches a row against.
func (r row) filterText() string {
	if r.plugin != nil {
		return r.plugin.FilterValue()
	}
	if r.source != nil {
		return r.name + " " + strings.Join(r.source.Plugins, " ")
	}
	return r.name + " " + r.desc
}

func filterRows(rows []row, filter string) []row {
	if filter == "" {
		return rows
	}
	needle := strings.ToLower(filter)
	var kept []row
	for _, r := range rows {
		if strings.Contains(strings.ToLower(r.filterText()), needle) {
			kept = append(kept, r)
		}
	}
	return kept
}

// columns are the widths the rows of one tab share.
type columns struct {
	name, version, repo, badge int
	desc                       bool
}

func badgeWidth(t theme, b badge) int {
	w := ansi.StringWidth(b.text)
	if w > 0 && b.pill && !t.coloured() {
		w += borderCells // the brackets
	}
	return w
}

// columnsFor sizes the columns for rows drawn inner cells wide in a frame
// total columns wide.
func columnsFor(t theme, rows []row, inner, total int) columns {
	var c columns
	longestName, longestRepo, nameCap := 0, 0, maxNameColumn
	for _, r := range rows {
		longestName = max(longestName, ansi.StringWidth(r.name))
		longestRepo = max(longestRepo, ansi.StringWidth(r.repo))
		c.version = max(c.version, min(maxVersionColumn, ansi.StringWidth(r.version)))
		c.badge = max(c.badge, badgeWidth(t, r.badge))
		if r.source != nil {
			nameCap = maxRepoNameWidth
		}
	}
	used := rowLead + spaced(c.version) + spaced(c.badge)
	c.name = min(nameCap, longestName, max(minNameColumn, inner-used))
	if total >= repoColumn {
		rest := inner - used - c.name - 1
		if rest >= minRepoColumn {
			c.repo = min(maxRepoColumn, longestRepo, rest)
		}
	}
	c.desc = total >= descColumn
	return c
}

// spaced is a column with the space before it, nothing for an empty column.
func spaced(width int) int {
	if width == 0 {
		return 0
	}
	return width + 1
}

// renderRow draws r inner cells wide.
func renderRow(t theme, r row, c columns, inner int, selected, marked bool) string {
	g := t.glyphs()
	paint := func(role Role, text string) string {
		s := t.fg(role)
		if selected {
			s = t.selected(s)
		}
		return s.Render(text)
	}
	bar, mark := " ", " "
	textRole := SubText
	if selected {
		bar, textRole = g.bar, Text
	}
	if marked {
		mark = g.marked
	}
	line := paint(Brand, bar) + paint(Brand, mark) + paint(r.symbolRole, r.symbol) +
		paint(textRole, " "+fit(r.name, c.name, g.ellipsis))
	if c.version > 0 {
		line += paint(textRole, " "+fit(r.version, c.version, g.ellipsis))
	}
	if c.repo > 0 {
		line += paint(Info, " "+fit(r.repo, c.repo, g.ellipsis))
	}
	if c.badge > 0 {
		line += paint(textRole, " ") + renderBadge(t, r.badge, c.badge, selected, paint)
	}
	if rest := inner - ansi.StringWidth(line) - 1; c.desc && rest > 0 {
		line += paint(Muted, " "+fit(r.desc, rest, g.ellipsis))
	}
	if pad := inner - ansi.StringWidth(line); pad > 0 {
		line += paint(textRole, strings.Repeat(" ", pad))
	}
	return line
}

// renderBadge draws the badge padded to width. A pill keeps its own colours
// on the selected row.
func renderBadge(t theme, b badge, width int, selected bool, paint func(Role, string) string) string {
	drawn := ""
	switch {
	case b.text == "":
	case b.pill && t.coloured():
		drawn = t.pill(b.role, b.text)
	case b.pill:
		drawn = paint(b.role, t.pill(b.role, b.text))
	default:
		drawn = paint(b.role, b.text)
	}
	pad := width - ansi.StringWidth(drawn)
	if pad <= 0 {
		return drawn
	}
	fill := strings.Repeat(" ", pad)
	if selected {
		fill = paint(Text, fill)
	}
	return drawn + fill
}
