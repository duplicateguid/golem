package main

import (
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"
)

// The plain-text fallback (spec §11.8): the tabs as tables, for a pipe, a dumb
// terminal or --plain. It only reads the local state, never asks anything and
// draws no colour, box or symbol. Every cell goes through oneLine, so that
// remote text can neither drive what reads it nor break a table.

const (
	cellEmpty   = "-"
	cellNever   = "never"
	cellBuiltIn = "built in"

	wordEnabled = "enabled"

	columnGap = "  "

	headName        = "NAME"
	headVersion     = "VERSION"
	headRepo        = "REPO"
	timeLayout      = "2006-01-02 15:04"
	fmtHeading      = "%s (%d)\n"
	fmtUnknown      = "%s (unknown)\n%s\n"
	textUnreadable  = "Could not be read; the error is on stderr."
	textPlainEmpty  = "No plugins installed. Run `gol plugin install <name>`."
	textPlainNoData = "No repo data yet. Run `gol plugin repo refresh` (needs network and gh)."
	textPlainAll    = "Everything available is installed."
	textPlainNoRepo = "No repos."
	textPlainUpDate = "Everything is up to date."
)

// plainTable is one section of the plain output.
type plainTable struct {
	title  string
	header []string
	rows   [][]string
	empty  string   // said instead of the table when there are no rows
	notes  []string // said under the table
	err    error    // why the section could not be read
}

// write adds the section to b.
func (t plainTable) write(b *strings.Builder) {
	if t.err != nil {
		_, _ = fmt.Fprintf(b, fmtUnknown, t.title, textUnreadable)
		return
	}
	_, _ = fmt.Fprintf(b, fmtHeading, t.title, len(t.rows))
	if len(t.rows) == 0 {
		_, _ = fmt.Fprintln(b, t.empty)
	} else {
		writeColumns(b, append([][]string{t.header}, t.rows...))
	}
	for _, note := range t.notes {
		_, _ = fmt.Fprintln(b, note)
	}
}

// writeColumns writes lines with their cells aligned by the cells they take on
// a terminal, without trailing spaces.
func writeColumns(b *strings.Builder, lines [][]string) {
	widths := make([]int, len(lines[0]))
	for _, line := range lines {
		for i, cell := range line {
			widths[i] = max(widths[i], ansi.StringWidth(oneLine(cell)))
		}
	}
	for _, line := range lines {
		var out strings.Builder
		for i, cell := range line {
			cell = oneLine(cell)
			out.WriteString(cell)
			out.WriteString(strings.Repeat(" ", widths[i]-ansi.StringWidth(cell)))
			out.WriteString(columnGap)
		}
		_, _ = fmt.Fprintln(b, strings.TrimRight(out.String(), " "))
	}
}

// plainData reads what the sections need, each command once.
type plainData struct {
	installed func() ([]PluginItem, error)
	search    func() (SearchDoc, error)
	repos     func() (RepoListDoc, error)
}

// once calls read the first time it is asked and keeps the answer.
func once[T any](read func() (T, error)) func() (T, error) {
	var (
		done  bool
		value T
		err   error
	)
	return func() (T, error) {
		if !done {
			value, err = read()
			done = true
		}
		return value, err
	}
}

func newPlainData() plainData {
	return plainData{
		installed: once(func() ([]PluginItem, error) {
			installed, err := FetchInstalled()
			return MergeState(installed), err
		}),
		search: once(FetchSearch),
		repos:  once(FetchRepos),
	}
}

func (d plainData) table(tab tabID) plainTable {
	switch tab {
	case tabAvailable:
		return availableTable(d.search())
	case tabUpdates:
		return updatesTable(d.installed())
	case tabRepos:
		return reposTable(d.repos())
	case tabInstalled, tabCount:
	}
	return installedTable(d.installed())
}

// printPlain writes the sections of tabs. A section that cannot be read says
// so and its error goes to errOut. The exit code is 1 when the list of
// installed plugins could not be read, or nothing could be written.
func printPlain(out, errOut io.Writer, tabs []tabID) int {
	data := newPlainData()
	var b strings.Builder
	var reported []string
	code := exitOK
	for i, tab := range tabs {
		if i > 0 {
			_, _ = fmt.Fprintln(&b)
		}
		t := data.table(tab)
		t.write(&b)
		if t.err == nil {
			continue
		}
		if tab == tabInstalled || tab == tabUpdates {
			code = exitFailed
		}
		if msg := oneLine(t.err.Error()); !slices.Contains(reported, msg) {
			reported = append(reported, msg)
			_, _ = fmt.Fprintf(errOut, fmtError, msg)
		}
	}
	if _, err := io.WriteString(out, b.String()); err != nil {
		return exitFailed
	}
	return code
}

// statusWord is the state of an installed plugin in one word or two, the first
// condition of pluginMarker that holds. Required and update have their own
// columns.
func statusWord(p PluginItem) string {
	p.Required, p.UpdateAvailable = false, false
	if text := pluginMarker(glyphs{}, p).badge.text; text != "" {
		return text
	}
	return wordEnabled
}

// noteCell says that a plugin is required and what is wrong with it.
func noteCell(p PluginItem) string {
	var notes []string
	if p.Required {
		notes = append(notes, badgeRequired)
	}
	problem := p.HealthDetail
	if problem == "" {
		problem = p.Problem
	}
	if problem != "" {
		notes = append(notes, problem)
	}
	return strings.Join(notes, "; ")
}

func orEmpty(s string) string {
	if s == "" {
		return cellEmpty
	}
	return s
}

func installedTable(items []PluginItem, err error) plainTable {
	t := plainTable{
		title: "INSTALLED", empty: textPlainEmpty, err: err,
		header: []string{headName, headVersion, "STATUS", "UPDATE", headRepo, "NOTE"},
	}
	for _, p := range items {
		update := cellEmpty
		if p.UpdateAvailable {
			update = orEmpty(p.AvailableVersion)
		}
		t.rows = append(t.rows, []string{
			p.Name, orEmpty(p.InstalledVersion), statusWord(p), update, orEmpty(p.Repo), noteCell(p),
		})
	}
	return t
}

func updatesTable(items []PluginItem, err error) plainTable {
	t := plainTable{
		title: "UPDATES", empty: textPlainUpDate, err: err,
		header: []string{headName, "FROM", "TO", headRepo},
	}
	for _, p := range items {
		if p.UpdateAvailable {
			t.rows = append(t.rows, []string{
				p.Name, orEmpty(p.InstalledVersion), orEmpty(p.AvailableVersion), orEmpty(p.Repo),
			})
		}
	}
	return t
}

// offered reports a plugin the Available tab lists.
func offered(s SearchResult) bool { return !s.Installed && s.PlatformSupported }

func availableTable(doc SearchDoc, err error) plainTable {
	t := plainTable{
		title: "AVAILABLE", empty: textPlainAll, err: err,
		header: []string{headName, headVersion, headRepo, "DESCRIPTION"},
	}
	if doc.Cache.OldestFetchedAt == "" {
		t.empty = textPlainNoData
	}
	for _, s := range doc.Results {
		if !offered(s) {
			continue
		}
		version := s.LatestVersion
		if version == "" && s.Builtin {
			version = cellBuiltIn
		}
		t.rows = append(t.rows, []string{s.Name, orEmpty(version), s.Repo, s.ShortDescription})
	}
	return t
}

// refreshedCell says when a repo was last fetched and what is wrong with that.
func refreshedCell(c RepoCache) string {
	when := cellNever
	if at, err := time.Parse(time.RFC3339, c.FetchedAt); err == nil && c.Status != cacheNone {
		when = at.UTC().Format(timeLayout)
	}
	switch {
	case c.Status == cacheError && c.Error != "":
		return when + " (" + badgeFailed + ": " + c.Error + ")"
	case c.Status == cacheError:
		return when + " (" + badgeFailed + ")"
	case c.Stale && c.Status != cacheNone:
		return when + " (" + badgeStale + ")"
	default:
		return when
	}
}

func reposTable(doc RepoListDoc, err error) plainTable {
	t := plainTable{
		title: "REPOS", empty: textPlainNoRepo, err: err,
		header: []string{headRepo, "LAYER", "TRACK", "HOOKS", "REFRESHED"},
	}
	for _, r := range doc.Repos {
		t.rows = append(t.rows, []string{r.Repo, r.Layer, r.Track, r.Hooks, refreshedCell(r.Cache)})
	}
	for _, n := range layerNotices(doc.Layers) {
		t.notes = append(t.notes, n.text)
	}
	return t
}
