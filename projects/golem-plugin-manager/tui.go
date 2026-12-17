package main

import (
	"maps"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
)

const (
	infoDelay    = 150 * time.Millisecond
	spinInterval = 100 * time.Millisecond

	keyQuit   = "q"
	keyCtrlC  = "ctrl+c"
	keyEsc    = "esc"
	keyEnter  = "enter"
	keyHelp   = "?"
	keyFilter = "/"
	keyReload = "r"
	keyTab    = "tab"
	keyUp     = "up"
	keyDown   = "down"
	keySpace  = "space"
	keyAll    = "ctrl+a"
)

// Messages. Each load carries the epoch it was started in, so that an answer
// from before a reload is ignored.

type pluginsLoadedMsg struct {
	epoch int
	items []PluginItem
	err   error
}

type searchLoadedMsg struct {
	epoch int
	doc   SearchDoc
	err   error
}

type reposLoadedMsg struct {
	epoch int
	doc   RepoListDoc
	err   error
}

// infoDueMsg says the selection has rested long enough to ask about it.
type infoDueMsg struct {
	seq  int
	name string
}

type infoLoadedMsg struct {
	epoch int
	name  string
	info  infoState
}

type tickMsg struct{}

// actionRequestMsg is a key asking for a change. Nothing is run from it
// without a preview.
type actionRequestMsg struct {
	action, label string
	targets       []target
}

// overlay takes the keys and the panes while it is open.
type overlay interface {
	handleKey(m model, msg tea.KeyPressMsg) (model, tea.Cmd)
	lines(m model, width int) []string
}

// statusLine is the last thing worth saying.
type statusLine struct {
	text string
	role Role
}

// Model

// markRef is a marked row. A mark belongs to the tab it was made on: the same
// plugin on another tab is another row.
type markRef struct {
	tab tabID
	key string
}

type model struct {
	theme         theme
	now           func() time.Time
	width, height int

	items           []PluginItem
	search          *SearchDoc
	repos           *RepoListDoc
	listed          bool // the list has been read once
	loading         bool // the list is being read
	err             error
	epoch           int
	frame           int
	ticking         bool
	status          statusLine
	overlay         overlay
	tab             tabID
	cursor          [tabCount]int
	focusDetail     bool
	detailScroll    int
	filter          string
	filtering       bool
	adding          *addInput // the input of `a`, while it is open
	autoChecked     bool      // the cache was checked for staleness once
	marked          map[markRef]bool
	activity        map[string]rowActivity
	info            map[string]infoState
	infoSeq         int
	selectedWaiting string // the name an infoDueMsg is on its way for

	jobs        []job // the first is running when busy
	busy        bool
	proc        *process
	consents    []consentReq // waiting for the consent overlay
	confirmQuit bool
	logs        []logEntry
	drawer      bool
	focusLog    bool
	logScroll   int // lines up from the newest
	unseen      int // entries logged while the drawer was closed
}

func newModel() model {
	return model{
		theme:    newTheme(lookupEnv),
		now:      time.Now,
		loading:  true,
		ticking:  true,
		marked:   map[markRef]bool{},
		activity: map[string]rowActivity{},
		info:     map[string]infoState{},
		proc:     &process{},
	}
}

// Init reads the local state and asks the terminal for its background.
func (m model) Init() tea.Cmd {
	return tea.Batch(tea.RequestBackgroundColor, loadCmd(m.epoch), tick())
}

// loadCmd reads the list, the search results and the repos, each on its own,
// so that the screen fills as they arrive. None of them uses the network.
func loadCmd(epoch int) tea.Cmd {
	return tea.Batch(
		func() tea.Msg {
			installed, err := FetchInstalled()
			return pluginsLoadedMsg{epoch: epoch, items: MergeState(installed), err: err}
		},
		func() tea.Msg {
			doc, err := FetchSearch()
			return searchLoadedMsg{epoch: epoch, doc: doc, err: err}
		},
		func() tea.Msg {
			doc, err := FetchRepos()
			return reposLoadedMsg{epoch: epoch, doc: doc, err: err}
		},
	)
}

func tick() tea.Cmd {
	return tea.Tick(spinInterval, func(time.Time) tea.Msg { return tickMsg{} })
}

// reload reads the local state again, keeping what is shown until it arrives,
// and forgets the failures of earlier actions.
func (m model) reload() (model, tea.Cmd) {
	m.status = statusLine{}
	if m.err != nil {
		m.detailScroll = 0
	}
	for name, a := range m.activity {
		if a.Failed {
			delete(m.activity, name)
		}
	}
	return m.reloadData()
}

// reloadData reads the local state again and keeps the status line and the
// failed badges, as it does after an action.
func (m model) reloadData() (model, tea.Cmd) {
	m.epoch++
	m.loading = true
	m.err = nil
	m.info = map[string]infoState{}
	m.selectedWaiting = ""
	if m.ticking {
		return m, loadCmd(m.epoch)
	}
	m.ticking = true
	return m, tea.Batch(loadCmd(m.epoch), tick())
}

// spinning reports whether anything on screen is animated.
func (m model) spinning() bool {
	if m.loading {
		return true
	}
	for _, a := range m.activity {
		if a.Action != "" && !a.Queued {
			return true
		}
	}
	return false
}

// Update dispatches messages to helpers, then shows a hook waiting for
// consent once nothing else is open.
func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	next, cmd := m.update(msg)
	if !next.filtering && next.adding == nil {
		next = next.openConsent()
	}
	return next, cmd
}

func (m model) update(msg tea.Msg) (model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		hidden := m.tooSmallNow()
		m.width, m.height = msg.Width, msg.Height
		if hidden && !m.tooSmallNow() {
			// A dialog that was not on screen starts its quiet period now.
			m = m.restartQuiet()
		}
		return m, nil
	case tea.BackgroundColorMsg:
		m.theme.dark = msg.IsDark()
		return m, nil
	case tea.ColorProfileMsg:
		m.theme.profile = msg.Profile
		return m, nil
	case tea.KeyPressMsg:
		return m.handleKeyMsg(msg)
	case tea.PasteMsg:
		if m.tooSmallNow() || m.overlay != nil || m.confirmQuit {
			return m, nil
		}
		return m.typeAdd(msg.Content), nil
	case actionRequestMsg:
		// The request of a key arrives later than the key: a dialog or input
		// that opened meanwhile keeps the screen.
		if m.overlay == nil && m.adding == nil {
			m.overlay = previewOverlay{action: msg.action, label: msg.label, targets: msg.targets, since: m.now()}
		}
		return m, nil
	case actionDoneMsg:
		return m.handleActionDone(msg)
	default:
		return m.handleData(msg)
	}
}

// handleData takes in what the commands brought back.
func (m model) handleData(msg tea.Msg) (model, tea.Cmd) {
	switch msg := msg.(type) {
	case pluginsLoadedMsg:
		return m.handlePluginsLoaded(msg)
	case searchLoadedMsg:
		return m.handleSearchLoaded(msg)
	case reposLoadedMsg:
		return m.handleReposLoaded(msg)
	case infoDueMsg:
		return m.handleInfoDue(msg)
	case infoLoadedMsg:
		if msg.epoch == m.epoch {
			m.info[msg.name] = msg.info
		}
		return m, nil
	case tickMsg:
		m.frame++
		m.ticking = m.spinning()
		if !m.ticking {
			return m, nil
		}
		return m, tick()
	default:
		return m, nil
	}
}

func (m model) handlePluginsLoaded(msg pluginsLoadedMsg) (model, tea.Cmd) {
	if msg.epoch != m.epoch {
		return m, nil
	}
	m.loading = false
	if msg.err != nil {
		m.err = msg.err
		return m, nil
	}
	selected := m.selectedKey()
	m.items, m.listed, m.err = msg.items, true, nil
	return m.reselect(selected)
}

func (m model) handleSearchLoaded(msg searchLoadedMsg) (model, tea.Cmd) {
	if msg.epoch != m.epoch {
		return m, nil
	}
	if msg.err != nil {
		m.status = statusLine{oneLine(msg.err.Error()), Danger}
		return m, nil
	}
	selected := m.selectedKey()
	m.search = &msg.doc
	return m.reselect(selected)
}

func (m model) handleReposLoaded(msg reposLoadedMsg) (model, tea.Cmd) {
	if msg.epoch != m.epoch {
		return m, nil
	}
	if msg.err != nil {
		m.status = statusLine{oneLine(msg.err.Error()), Danger}
		return m, nil
	}
	selected := m.selectedKey()
	m.repos = &msg.doc
	m, info := m.reselect(selected)
	m, refresh := m.autoRefresh(msg.doc)
	return m, tea.Batch(info, refresh)
}

// Rows

func (m model) pluginRows(items []PluginItem, updatesOnly bool) []row {
	var rows []row
	for _, p := range items {
		if updatesOnly && !p.UpdateAvailable {
			continue
		}
		rows = append(rows, pluginRow(m.theme.glyphs(), p, m.activity[p.Name], m.frame))
	}
	return rows
}

// tabRows are every row of a tab, and whether its data has arrived.
func (m model) tabRows(tab tabID) ([]row, bool) {
	g := m.theme.glyphs()
	var rows []row
	switch tab {
	case tabInstalled:
		return m.pluginRows(m.items, false), m.listed
	case tabUpdates:
		return m.pluginRows(m.items, true), m.listed
	case tabAvailable:
		if m.search == nil {
			return nil, false
		}
		for _, s := range m.search.Results {
			if offered(s) {
				rows = append(rows, availableRow(g, s, m.activity[s.Name], m.frame))
			}
		}
	case tabRepos:
		if m.repos == nil {
			return nil, false
		}
		for _, r := range m.repos.Repos {
			rows = append(rows, repoRow(g, r, m.repoActivity(r.Repo), m.frame))
		}
	case tabCount:
		return nil, false
	}
	return rows, true
}

// visibleRows are the rows of the current tab that the filter lets through.
func (m model) visibleRows() []row {
	rows, _ := m.tabRows(m.tab)
	return filterRows(rows, m.filter)
}

func (m model) selectedRow() (row, bool) {
	rows := m.visibleRows()
	if len(rows) == 0 {
		return row{}, false
	}
	return rows[min(m.cursor[m.tab], len(rows)-1)], true
}

func (m model) selectedKey() string {
	r, _ := m.selectedRow()
	return r.key
}

// reselect puts the cursor back on the row it was on before the data changed.
func (m model) reselect(key string) (model, tea.Cmd) {
	rows := m.visibleRows()
	for i, r := range rows {
		if r.key == key {
			m.cursor[m.tab] = i
			return m.askInfo()
		}
	}
	m.cursor[m.tab] = max(0, min(m.cursor[m.tab], len(rows)-1))
	return m.askInfo()
}

// Info of the selected row

// infoName is the name to ask `plugin info` about for a row, "" for none. A
// shadowed offer is not asked: the answer would be about the winning repo.
func infoName(r row) string {
	switch {
	case r.plugin != nil:
		return r.plugin.Name
	case r.found != nil && r.found.ShadowedBy == "":
		return r.found.Name
	default:
		return ""
	}
}

// askInfo waits before asking about the selection, unless it is known.
func (m model) askInfo() (model, tea.Cmd) {
	r, _ := m.selectedRow()
	name := infoName(r)
	if _, known := m.info[name]; known || name == "" || name == m.selectedWaiting {
		return m, nil
	}
	m.infoSeq++
	m.selectedWaiting = name
	seq := m.infoSeq
	return m, tea.Tick(infoDelay, func(time.Time) tea.Msg { return infoDueMsg{seq: seq, name: name} })
}

func (m model) handleInfoDue(msg infoDueMsg) (model, tea.Cmd) {
	if msg.seq != m.infoSeq {
		return m, nil
	}
	m.selectedWaiting = ""
	return m, infoCmd(m.epoch, msg.name)
}

func infoCmd(epoch int, name string) tea.Cmd {
	return func() tea.Msg {
		doc, err := FetchInfo(name)
		if err != nil {
			return infoLoadedMsg{epoch: epoch, name: name, info: infoState{err: oneLine(err.Error())}}
		}
		return infoLoadedMsg{epoch: epoch, name: name, info: infoState{doc: &doc}}
	}
}

// Keys

func (m model) handleKeyMsg(msg tea.KeyPressMsg) (model, tea.Cmd) {
	key := msg.String()
	switch {
	case m.tooSmallNow():
		return m.handleTooSmallKey(key)
	case m.confirmQuit:
		return m.handleQuitKey(key)
	case key == keyCtrlC:
		return m.quit()
	case m.overlay != nil:
		return m.overlay.handleKey(m, msg)
	case m.err != nil:
		return m.handleErrorKey(key)
	case m.adding != nil:
		return m.handleAddKey(msg)
	case m.filtering:
		return m.handleFilterKey(msg)
	case key == keyQuit:
		return m.quit()
	case key == keyLog:
		return m.toggleDrawer()
	case m.focusLog:
		if next, ok := m.handleLogKey(key); ok {
			return next, nil
		}
		return m.handleNavigation(key)
	case key == keyReload:
		return m.reload()
	case key == keyHelp:
		m.overlay = helpOverlay{}
		return m, nil
	case key == keyRefresh && m.tab != tabRepos:
		return m.refresh(target{})
	default:
		return m.handleNavigation(key)
	}
}

// handleErrorKey takes the keys of the failed list: q, r and scrolling.
func (m model) handleErrorKey(key string) (model, tea.Cmd) {
	switch key {
	case keyQuit:
		return m.quit()
	case keyReload:
		return m.reload()
	}
	next, _ := m.handleFatalKey(key)
	return next, nil
}

// tooSmallNow holds when the terminal is too small to show the screen, or its
// size is not yet known: nothing may act on what has not been seen.
func (m model) tooSmallNow() bool { return m.layout().tooSmall }

// handleTooSmallKey takes only the keys that quit (spec §11.6): nothing they
// would act on can be seen. A second one answers the quit question.
func (m model) handleTooSmallKey(key string) (model, tea.Cmd) {
	if key == keyQuit || key == keyCtrlC {
		return m.quit()
	}
	return m, nil
}

func (m model) handleFilterKey(msg tea.KeyPressMsg) (model, tea.Cmd) {
	switch msg.String() {
	case keyEnter:
		m.filtering = false
	case keyEsc:
		m.filtering, m.filter = false, ""
	case "backspace":
		if r := []rune(m.filter); len(r) > 0 {
			m.filter = string(r[:len(r)-1])
		}
	default:
		m.filter += cleanText(msg.Text)
	}
	m.cursor[m.tab] = 0
	return m.askInfo()
}

// handleNavigation moves between tabs, panes and rows; anything else may be
// a binding.
func (m model) handleNavigation(key string) (model, tea.Cmd) {
	switch key {
	case "1", "2", "3", "4":
		return m.switchTab(tabID(key[0] - '1'))
	case "]":
		return m.switchTab((m.tab + 1) % tabCount)
	case "[":
		return m.switchTab((m.tab + tabCount - 1) % tabCount)
	case keyTab:
		return m.cycleFocus(), nil
	case keyFilter:
		m.filtering, m.focusDetail, m.focusLog = true, false, false
		return m, nil
	case keySpace:
		return m.toggleMark(), nil
	case keyAll:
		return m.markAll(), nil
	case keyEsc:
		return m.back()
	case keyEnter:
		return m.enter()
	}
	if delta, ok := m.movement(key); ok {
		return m.move(delta)
	}
	return m.act(key)
}

func (m model) switchTab(tab tabID) (model, tea.Cmd) {
	m.tab, m.focusDetail, m.detailScroll, m.filter = tab, false, 0, ""
	return m.askInfo()
}

// back leaves the detail pane, then clears the filter.
func (m model) back() (model, tea.Cmd) {
	if m.focusDetail {
		m.focusDetail = false
		return m, nil
	}
	m.filter = ""
	return m.askInfo()
}

// farEnough is a movement past either end of any list.
const farEnough = 1 << 20

// movement is how far a key moves, in rows.
func (m model) movement(key string) (int, bool) {
	page := max(1, m.layout().paneH-borderCells)
	switch key {
	case keyUp, "k":
		return -1, true
	case keyDown, "j":
		return 1, true
	case "pgup", "ctrl+u":
		return -page, true
	case "pgdown", "ctrl+d":
		return page, true
	case "home", "g":
		return -farEnough, true
	case "end", "G":
		return farEnough, true
	default:
		return 0, false
	}
}

// move scrolls the log or the detail pane when it has the focus, else the
// selection.
func (m model) move(delta int) (model, tea.Cmd) {
	if m.focusLog {
		return m.scrollLog(delta), nil
	}
	if m.focusDetail {
		limit := max(0, len(m.detailLines(m.layout()))-(m.layout().paneH-borderCells))
		m.detailScroll = max(0, min(m.detailScroll+delta, limit))
		return m, nil
	}
	m.cursor[m.tab] = max(0, min(m.cursor[m.tab]+delta, len(m.visibleRows())-1))
	m.detailScroll = 0
	return m.askInfo()
}

// enter opens the detail where only one pane shows, and otherwise asks for
// the tab's primary action.
func (m model) enter() (model, tea.Cmd) {
	selected, ok := m.selectedRow()
	if !ok {
		return m, nil
	}
	if m.layout().single && !m.focusDetail {
		m.focusDetail = true
		return m, nil
	}
	for _, key := range []string{"u", "i", keyRefresh} {
		if key == keyRefresh && m.tab != tabRepos {
			continue
		}
		if next, cmd := m.act(key); cmd != nil {
			return next, cmd
		}
	}
	if selected.found == nil {
		m.focusDetail = true
	}
	return m, nil
}

// act asks for the change a key is bound to, when it applies.
func (m model) act(key string) (model, tea.Cmd) {
	rows := m.actionRows()
	for _, b := range bindings {
		if b.tab != m.tab || b.key != key {
			continue
		}
		if targets := b.targets(m.items, rows); len(targets) > 0 {
			switch b.action {
			case verbRepoAdd:
				m.adding, m.filtering, m.focusDetail = &addInput{}, false, false
				return m, nil
			case verbRepoRefresh:
				return m.refresh(targets[0])
			}
			request := actionRequestMsg{action: b.action, label: b.label, targets: targets}
			return m, func() tea.Msg { return request }
		}
	}
	return m, nil
}

// actionRows are the marked rows the tab shows, or else the selected row.
func (m model) actionRows() []row {
	var marked []row
	for _, r := range m.visibleRows() {
		if m.isMarked(r.key) {
			marked = append(marked, r)
		}
	}
	if len(marked) > 0 {
		return marked
	}
	if r, ok := m.selectedRow(); ok {
		return []row{r}
	}
	return nil
}

// cycleFocus moves the focus from the list to the detail, to the log when it
// is open, and back.
func (m model) cycleFocus() model {
	switch {
	case m.focusLog:
		m.focusLog = false
	case m.focusDetail:
		m.focusDetail, m.focusLog = false, m.drawer
	default:
		m.focusDetail = true
	}
	return m
}

// isMarked holds when the row of the current tab is marked.
func (m model) isMarked(key string) bool { return m.marked[markRef{m.tab, key}] }

// toggleMark marks or unmarks the selected row.
func (m model) toggleMark() model {
	r, ok := m.selectedRow()
	if !ok || !markable(m.tab) {
		return m
	}
	if m.isMarked(r.key) {
		delete(m.marked, markRef{m.tab, r.key})
	} else {
		m.marked[markRef{m.tab, r.key}] = true
	}
	return m
}

// markAll marks every visible row, or clears them when all are marked.
func (m model) markAll() model {
	rows := m.visibleRows()
	if !markable(m.tab) || len(rows) == 0 {
		return m
	}
	all := true
	for _, r := range rows {
		all = all && m.isMarked(r.key)
	}
	marked := maps.Clone(m.marked)
	for _, r := range rows {
		if all {
			delete(marked, markRef{m.tab, r.key})
		} else {
			marked[markRef{m.tab, r.key}] = true
		}
	}
	m.marked = marked
	return m
}

func capitalize(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// gerund returns the "-ing" form of an action verb.
func gerund(action string) string {
	known := map[string]string{
		verbInstall: "Installing",
		verbUpdate:  "Updating",
		verbRemove:  "Removing",
		verbEnable:  "Enabling",
		verbDisable: "Disabling",
	}
	if g, ok := known[action]; ok {
		return g
	}
	switch action {
	case verbRollback:
		return "Rolling back"
	case verbSync:
		return "Syncing"
	case verbRepoAdd:
		return "Adding"
	case verbRepoRemove:
		return "Removing"
	case verbRepoHooks:
		return "Saving"
	case verbRepoRefresh:
		return "Refreshing"
	}
	return capitalize(action) + "ing"
}
