package main

import tea "charm.land/bubbletea/v2"

const (
	helpKeyColumn = 14
	helpMinColumn = 34 // the narrowest column that still reads
	keysScroll    = "up down"
)

// helpOverlay is the full list of keys. It scrolls when they do not fit.
type helpOverlay struct{ scroll int }

type helpSection struct {
	title string
	keys  []hint
}

var helpSections = []helpSection{
	{"Everywhere", []hint{
		{"1-4 ] [", "switch tab"}, {keyTab, "list or detail"}, {"up down k j", "move"},
		{"pgup pgdn", "page"}, {"home end g G", "first, last"}, {keyFilter, "filter, esc clears"},
		{keyEnter, "open or act"}, {keySpace, "mark or unmark"}, {keyAll, "mark all, again clears"},
		{keyReload, "reload"}, {keyRefresh, labelRefreshRepos}, {keyLog, "open or close the log"},
		{keyHelp, "this help"}, {keyQuit, labelQuit},
	}},
	{"Log", []hint{{keysScroll, "scroll"}, {keyClearLog, "clear"}, {"l esc", "close"}}},
	{"Preview", []hint{{"enter y", "confirm"}, {"esc n", "cancel"}, {keysScroll, "scroll"}}},
	{"Hook consent", []hint{
		{keyAlways, "allow always"}, {keyOnce, "allow once"}, {keyNo, "cancel"},
		{keysScroll, "scroll; read to the end to allow"},
	}},
}

func (h helpOverlay) handleKey(m model, msg tea.KeyPressMsg) (model, tea.Cmd) {
	switch msg.String() {
	case keyHelp, keyEsc:
		m.overlay = nil
	case keyQuit:
		m.overlay = nil
		return m.quit()
	case keyUp, "k":
		h.scroll = max(0, h.scroll-1)
		m.overlay = h
	case keyDown, "j":
		rows, height := h.rows(m, m.layout().width-borderCells)
		h.scroll = min(h.scroll+1, max(0, len(rows)-height))
		m.overlay = h
	}
	return m, nil
}

// helpKeys lists every section, with the keys of each tab from the bindings.
func helpKeys() []helpSection {
	sections := append([]helpSection{}, helpSections...)
	for id := range tabCount {
		section := helpSection{title: tabNames[id]}
		seen := map[string]bool{}
		for _, b := range bindings {
			if b.tab == id && !seen[b.key] {
				seen[b.key] = true
				section.keys = append(section.keys, hint{b.key, helpLabel(b)})
			}
		}
		if len(section.keys) > 0 {
			sections = append(sections, section)
		}
	}
	return sections
}

// helpLabel names both halves of a key that toggles.
func helpLabel(b binding) string {
	if b.action == verbDisable {
		return verbDisable + " or " + verbEnable
	}
	return b.label
}

// rows lays the sections out in as many columns as the width takes, and says
// how many rows the pane shows.
func (helpOverlay) rows(m model, width int) (rows []string, height int) {
	var all []string
	for _, s := range helpKeys() {
		all = append(all, m.theme.fg(Brand).Bold(true).Render(s.title))
		for _, k := range s.keys {
			all = append(all, "  "+m.theme.fg(Brand).Render(fit(k.key, helpKeyColumn, ""))+
				m.theme.fg(Muted).Render(k.label))
		}
	}
	height = max(1, m.layout().paneH-borderCells)
	columns := min((len(all)+height-1)/height, max(1, width/helpMinColumn))
	perColumn := max(height, (len(all)+columns-1)/columns)
	rows = make([]string, min(perColumn, len(all)))
	for i, line := range all {
		rows[i%perColumn] += " " + fit(line, width/columns-1, m.theme.glyphs().ellipsis)
	}
	return rows, height
}

func (h helpOverlay) lines(m model, width int) []string {
	rows, height := h.rows(m, width)
	return rows[min(h.scroll, max(0, len(rows)-height)):]
}
