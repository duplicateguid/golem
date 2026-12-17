package main

import (
	"errors"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"
)

func TestCapitalize(t *testing.T) {
	tests := []struct {
		input string
		want  string
	}{
		{"enable", "Enable"},
		{"disable", "Disable"},
		{"", ""},
		{"a", "A"},
	}

	for _, tc := range tests {
		t.Run(tc.input, func(t *testing.T) {
			if got := capitalize(tc.input); got != tc.want {
				t.Errorf("capitalize(%q) = %q, want %q", tc.input, got, tc.want)
			}
		})
	}
}

func TestGerund(t *testing.T) {
	tests := []struct {
		input string
		want  string
	}{
		{"update", "Updating"},
		{"remove", "Removing"},
		{"enable", "Enabling"},
		{"disable", "Disabling"},
		{"install", "Installing"},
		{"rollback", "Rolling back"},
		{"sync", "Syncing"},
		{"reinstall", "Reinstalling"},
	}

	for _, tc := range tests {
		t.Run(tc.input, func(t *testing.T) {
			if got := gerund(tc.input); got != tc.want {
				t.Errorf("gerund(%q) = %q, want %q", tc.input, got, tc.want)
			}
		})
	}
}

func TestViewSetsAltScreen(t *testing.T) {
	m := newModel()
	m.loading = false
	v := m.View()
	if !v.AltScreen {
		t.Error("expected AltScreen to be enabled")
	}
	if v.Content == "" {
		t.Error("expected non-empty content")
	}
}

func TestHandleKeyPress(t *testing.T) {
	tests := []struct {
		name     string
		key      tea.KeyPressMsg
		wantQuit bool
	}{
		{"quit q", tea.KeyPressMsg{Code: 'q', Text: "q"}, true},
		{"ctrl+c", tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl}, true},
		{"other key", tea.KeyPressMsg{Code: 'z', Text: "z"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := newModel()
			m.loading = false
			_, cmd := m.handleKeyMsg(tt.key)
			if got := quits(cmd); got != tt.wantQuit {
				t.Errorf("quit = %v, want %v", got, tt.wantQuit)
			}
		})
	}
}

func quits(cmd tea.Cmd) bool {
	if cmd == nil {
		return false
	}
	_, ok := cmd().(tea.QuitMsg)
	return ok
}

// press sends keys to m and returns it with the last command.
func press(t *testing.T, m model, keys ...string) (model, tea.Cmd) {
	t.Helper()
	var cmd tea.Cmd
	for _, k := range keys {
		m, cmd = m.handleKeyMsg(keyPress(k))
	}
	return m, cmd
}

func keyPress(k string) tea.KeyPressMsg {
	named := map[string]rune{
		"enter": tea.KeyEnter, "esc": tea.KeyEscape, "tab": tea.KeyTab, "backspace": tea.KeyBackspace,
		"up": tea.KeyUp, "down": tea.KeyDown, "pgup": tea.KeyPgUp, "pgdown": tea.KeyPgDown,
		"home": tea.KeyHome, "end": tea.KeyEnd, "space": tea.KeySpace,
	}
	if code, ok := named[k]; ok {
		return tea.KeyPressMsg{Code: code}
	}
	if rest, ok := strings.CutPrefix(k, "ctrl+"); ok {
		return tea.KeyPressMsg{Code: []rune(rest)[0], Mod: tea.ModCtrl}
	}
	return tea.KeyPressMsg{Code: []rune(k)[0], Text: k}
}

// requested is the change a key asked for, nil when it asked for none.
func requested(cmd tea.Cmd) *actionRequestMsg {
	if cmd == nil {
		return nil
	}
	if r, ok := cmd().(actionRequestMsg); ok {
		return &r
	}
	return nil
}

func TestKeysAskForChanges(t *testing.T) {
	tests := []struct {
		name  string
		keys  []string
		want  string
		names []string
	}{
		{name: "update selected", keys: []string{"u"}, want: verbUpdate, names: []string{"cluster"}},
		{name: "update all", keys: []string{"U"}, want: verbUpdate, names: []string{"cluster", "semver"}},
		{name: "enter updates", keys: []string{"enter"}, want: verbUpdate, names: []string{"cluster"}},
		{name: "disable", keys: []string{"e"}, want: verbDisable, names: []string{"cluster"}},
		{name: "enable", keys: []string{"j", "j", "e"}, want: verbEnable, names: []string{"report"}},
		{name: "remove", keys: []string{"x"}, want: verbRemove, names: []string{"cluster"}},
		{name: "roll back", keys: []string{"b"}, want: verbRollback, names: []string{"cluster"}},
		{name: "reinstall", keys: []string{"f"}, want: verbReinstall, names: []string{"cluster"}},
		{name: "sync", keys: []string{"s"}, want: verbSync, names: []string{"/home/u/src/app"}},
		{name: "required cannot be disabled", keys: []string{"end", "e"}},
		{name: "required cannot be removed", keys: []string{"end", "x"}},
		{name: "broken cannot be toggled", keys: []string{"j", "e"}},
		{name: "nothing to roll back", keys: []string{"j", "j", "b"}},
		{name: "install from available", keys: []string{"2", "i"}, want: verbInstall, names: []string{"lint"}},
		{name: "enter installs", keys: []string{"2", "enter"}, want: verbInstall, names: []string{"lint"}},
		{name: "updates tab", keys: []string{"3", "u"}, want: verbUpdate, names: []string{"cluster"}},
		{name: "repos have no change yet", keys: []string{"4", "x"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, cmd := press(t, fixtureModel(t, 100, 30), tc.keys...)
			got := requested(cmd)
			if tc.want == "" {
				if got != nil {
					t.Fatalf("request = %+v, want none", got)
				}
				return
			}
			if got == nil || got.action != tc.want || !slices.Equal(targetNames(got.targets), tc.names) {
				t.Fatalf("request = %+v, want %s %v", got, tc.want, tc.names)
			}
		})
	}
}

func targetNames(targets []target) []string {
	var names []string
	for _, t := range targets {
		names = append(names, t.name)
	}
	return names
}

func TestNavigation(t *testing.T) {
	tests := []struct {
		name  string
		keys  []string
		tab   tabID
		index int
		focus bool
	}{
		{name: "down", keys: []string{"j", "down"}, index: 2},
		{name: "up stops at the top", keys: []string{"k", "up"}},
		{name: "end then home", keys: []string{"G", "g"}},
		{name: "end", keys: []string{"end"}, index: 3},
		{name: "page", keys: []string{"pgdown"}, index: 3},
		{name: "page back", keys: []string{"ctrl+d", "ctrl+u"}},
		{name: "tab by number", keys: []string{"3"}, tab: tabUpdates},
		{name: "next tab", keys: []string{"]"}, tab: tabAvailable},
		{name: "previous tab wraps", keys: []string{"["}, tab: tabRepos},
		{name: "focus detail", keys: []string{"tab"}, focus: true},
		{name: "esc leaves the detail", keys: []string{"tab", "esc"}},
		{name: "enter opens detail when nothing else applies", keys: []string{"end", "k", "enter"},
			index: 2, focus: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m, _ := press(t, fixtureModel(t, 100, 30), tc.keys...)
			if m.tab != tc.tab || m.cursor[m.tab] != tc.index || m.focusDetail != tc.focus {
				t.Errorf("tab %d cursor %d focus %v, want %d %d %v",
					m.tab, m.cursor[m.tab], m.focusDetail, tc.tab, tc.index, tc.focus)
			}
		})
	}
}

func TestDetailScrollsWithinItsLines(t *testing.T) {
	m, _ := press(t, fixtureModel(t, 80, minHeight), "end", "tab", "end")
	if m.detailScroll == 0 {
		t.Fatal("expected the detail to scroll")
	}
	bottom := plain(m.render())
	if m, _ = press(t, m, "j"); plain(m.render()) != bottom {
		t.Error("scrolled past the end")
	}
	if m, _ = press(t, m, "home"); m.detailScroll != 0 {
		t.Errorf("scroll = %d, want 0", m.detailScroll)
	}
}

func TestEnterOnOnePane(t *testing.T) {
	m, cmd := press(t, fixtureModel(t, 70, 30), "enter")
	if !m.focusDetail || requested(cmd) != nil {
		t.Fatalf("enter should open the detail first, focus %v", m.focusDetail)
	}
	view := plain(m.render())
	for _, want := range []string{"Manage local clusters", "esc back"} {
		if !strings.Contains(view, want) {
			t.Errorf("detail is missing %q:\n%s", want, view)
		}
	}
	if _, cmd = press(t, m, "enter"); requested(cmd) == nil {
		t.Error("enter in the detail should ask for the update")
	}
	if m, _ = press(t, m, "esc"); strings.Contains(plain(m.render()), "Manage local clusters") {
		t.Error("esc should return to the list")
	}
}

func TestFilter(t *testing.T) {
	m, _ := press(t, fixtureModel(t, 100, 30), "/", "c", "l", "u", "x", "backspace", "enter")
	if m.filtering || m.filter != "clu" || len(m.visibleRows()) != 1 {
		t.Fatalf("filter %q filtering %v rows %d", m.filter, m.filtering, len(m.visibleRows()))
	}
	if view := plain(m.render()); !strings.Contains(view, "/ clu") || strings.Contains(view, "report ") {
		t.Errorf("unexpected view:\n%s", view)
	}
	if m, _ = press(t, m, "esc"); m.filter != "" || len(m.visibleRows()) != 4 {
		t.Errorf("esc should clear the filter, got %q", m.filter)
	}
	// q is text while typing.
	m, cmd := press(t, m, "/", "q")
	if quits(cmd) || m.filter != "q" || !strings.Contains(plain(m.render()), textNoMatch) {
		t.Errorf("q should be typed into the filter, got %q", m.filter)
	}
	if m, _ = press(t, m, "esc"); m.filtering || m.filter != "" {
		t.Error("esc should stop filtering")
	}
}

func TestFilterReachesDescriptions(t *testing.T) {
	m, _ := press(t, fixtureModel(t, 100, 30), "2", "/", "n", "o", "t", "e")
	if len(m.visibleRows()) != 0 {
		t.Errorf("rows = %d, want none", len(m.visibleRows()))
	}
	m, _ = press(t, fixtureModel(t, 100, 30), "/", "d", "e", "t", "e", "r", "m")
	if rows := m.visibleRows(); len(rows) != 1 || rows[0].name != "semver" {
		t.Errorf("rows = %+v, want semver by its description", rows)
	}
	m, _ = press(t, fixtureModel(t, 100, 30), "4", "/", "l", "i", "n", "t")
	if rows := m.visibleRows(); len(rows) != 1 || rows[0].name != "acme/golem-extras" {
		t.Errorf("rows = %+v, want the repo offering lint", rows)
	}
}

func TestHelp(t *testing.T) {
	m, _ := press(t, fixtureModel(t, 100, 30), "?")
	view := plain(m.render())
	for _, want := range []string{"Everywhere", "switch tab", "disable or enable", "roll back", "Available", "install"} {
		if !strings.Contains(view, want) {
			t.Errorf("help is missing %q:\n%s", want, view)
		}
	}
	if m, cmd := press(t, m, "j"); m.overlay == nil || cmd != nil {
		t.Error("help should swallow other keys")
	}
	if _, cmd := press(t, m, "q"); !quits(cmd) {
		t.Error("q should quit from help")
	}
	if m, _ = press(t, m, "esc"); m.overlay != nil {
		t.Error("esc should close help")
	}
}

func TestHelpScrollsWhenItDoesNotFit(t *testing.T) {
	m, _ := press(t, fixtureModel(t, minWidth, minHeight), "?")
	top := plain(m.render())
	for range 40 {
		m, _ = press(t, m, "j")
	}
	end := plain(m.render())
	if !strings.Contains(top, "Everywhere") || strings.Contains(end, "Everywhere") || !strings.Contains(end, "Updates\n") &&
		!strings.Contains(end, "update all") {
		t.Errorf("help did not scroll:\n%s\n%s", top, end)
	}
	if m, _ = press(t, m, "k"); plain(m.render()) == end {
		t.Error("k should scroll back")
	}
}

func TestReload(t *testing.T) {
	m := fixtureModel(t, 100, 30)
	m.activity["cluster"] = rowActivity{Failed: true}
	m.activity["report"] = rowActivity{Action: verbUpdate}
	m.ticking = false
	m, cmd := press(t, m, "r")
	if cmd == nil || !m.loading || !m.ticking || m.epoch != 1 || len(m.info) != 0 {
		t.Fatalf("reload: loading %v ticking %v epoch %d info %d", m.loading, m.ticking, m.epoch, len(m.info))
	}
	if _, failed := m.activity["cluster"]; failed || m.activity["report"].Action == "" {
		t.Errorf("activity = %+v, want only the failed one cleared", m.activity)
	}
	if view := plain(m.render()); !strings.Contains(view, "cluster") {
		t.Errorf("data should stay while reloading:\n%s", view)
	}
	if again, cmd := m.reload(); cmd == nil || again.epoch != 2 {
		t.Errorf("epoch = %d, want 2", again.epoch)
	}
}

func TestStaleAnswersAreIgnored(t *testing.T) {
	m := fixtureModel(t, 100, 30)
	m.epoch = 3
	boom := errors.New("boom")
	for _, msg := range []tea.Msg{
		pluginsLoadedMsg{epoch: 2, err: boom},
		searchLoadedMsg{epoch: 2, err: boom},
		reposLoadedMsg{epoch: 2, err: boom},
		infoLoadedMsg{epoch: 2, name: "tools"},
		infoDueMsg{seq: -1, name: "tools"},
		"something else",
	} {
		next, cmd := m.Update(msg)
		got := next.(model)
		if cmd != nil || got.err != nil || got.status.text != "" || len(got.info) != len(m.info) {
			t.Errorf("%T changed the model", msg)
		}
	}
}

func TestLoadFailures(t *testing.T) {
	boom := errors.New("running gol plugin search: boom")
	tests := []struct {
		name string
		msg  tea.Msg
		want []string
	}{
		{name: "list", msg: pluginsLoadedMsg{err: boom}, want: []string{textFatal, "boom", "r retry · q quit"}},
		{name: "search", msg: searchLoadedMsg{err: boom}, want: []string{"boom", "cluster"}},
		{name: "repos", msg: reposLoadedMsg{err: boom}, want: []string{"boom", "cluster"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			next, _ := fixtureModel(t, 100, 30).Update(tc.msg)
			view := plain(next.(model).render())
			for _, want := range tc.want {
				if !strings.Contains(view, want) {
					t.Errorf("missing %q:\n%s", want, view)
				}
			}
		})
	}
}

func TestSelectionSurvivesReload(t *testing.T) {
	m, _ := press(t, fixtureModel(t, 100, 30), "j", "j")
	items := append([]PluginItem{{Name: "aaa", Installed: true}}, m.items...)
	next, _ := m.Update(pluginsLoadedMsg{items: items})
	if got := next.(model).selectedKey(); got != "report" {
		t.Errorf("selected = %q, want report", got)
	}
	next, _ = m.Update(pluginsLoadedMsg{items: items[:1]})
	if got := next.(model).selectedKey(); got != "aaa" {
		t.Errorf("selected = %q, want the row that is left", got)
	}
}

func TestInfoIsAskedOnceTheSelectionRests(t *testing.T) {
	m := fixtureModel(t, 100, 30)
	m.info = map[string]infoState{}
	m, cmd := press(t, m, "j")
	if cmd == nil || m.selectedWaiting != "notes" {
		t.Fatalf("waiting for %q", m.selectedWaiting)
	}
	due, ok := cmd().(infoDueMsg)
	if !ok || due.name != "notes" {
		t.Fatalf("message = %+v", due)
	}
	if _, again := m.askInfo(); again != nil {
		t.Error("asked twice while waiting")
	}
	stubCommand(t, `{"schema":1,"installed":true,"plugin":{"name":"notes"}}`)
	next, cmd := m.Update(due)
	loaded, ok := cmd().(infoLoadedMsg)
	if !ok || loaded.info.doc == nil {
		t.Fatalf("message = %+v", loaded)
	}
	next, _ = next.(model).Update(loaded)
	if _, known := next.(model).info["notes"]; !known {
		t.Error("answer was not kept")
	}
	stubCommandResult(t, "", "no such plugin", 1)
	failed, ok := infoCmd(0, "notes")().(infoLoadedMsg)
	if !ok || !strings.Contains(failed.info.err, "no such plugin") {
		t.Errorf("failure = %+v", failed)
	}
}

func TestShadowedOffersAreNotAsked(t *testing.T) {
	found := SearchResult{Name: "cluster", ShadowedBy: "duplicateguid/golem"}
	if got := infoName(row{found: &found}); got != "" {
		t.Errorf("infoName = %q, want none", got)
	}
	if got := infoName(row{source: &Repo{}}); got != "" {
		t.Errorf("infoName = %q, want none for a repo", got)
	}
}

func TestInitAndLoad(t *testing.T) {
	m := newModel()
	if m.Init() == nil {
		t.Fatal("Init should return commands")
	}
	stubStreams(t, "[]", "", 0)
	stubCommand(t, `{"schema":1}`)
	batch, ok := loadCmd(7)().(tea.BatchMsg)
	if !ok || len(batch) != 3 {
		t.Fatalf("load = %#v", batch)
	}
	for _, cmd := range batch {
		msg := cmd()
		if epoch, err := loaded(msg); epoch != 7 || err != nil {
			t.Errorf("%T: epoch %d, %v", msg, epoch, err)
		}
	}
}

// loaded is the epoch and failure of a load's answer.
func loaded(msg tea.Msg) (int, error) {
	switch m := msg.(type) {
	case pluginsLoadedMsg:
		return m.epoch, m.err
	case searchLoadedMsg:
		return m.epoch, m.err
	case reposLoadedMsg:
		return m.epoch, m.err
	}
	return 0, errors.New("unexpected message")
}

func TestSpinnerStopsWhenNothingSpins(t *testing.T) {
	m := newModel()
	next, cmd := m.Update(tickMsg{})
	if cmd == nil || next.(model).frame != 1 {
		t.Fatal("loading should keep ticking")
	}
	m = fixtureModel(t, 100, 30)
	if next, cmd = m.Update(tickMsg{}); cmd != nil || next.(model).ticking {
		t.Error("an idle screen should stop ticking")
	}
	m.activity["cluster"] = rowActivity{Action: verbUpdate, Queued: true}
	if m.spinning() {
		t.Error("a queued action does not spin")
	}
	m.activity["report"] = rowActivity{Action: verbUpdate}
	if !m.spinning() {
		t.Error("a running action spins")
	}
}

func TestTerminalReports(t *testing.T) {
	m := newModel()
	next, _ := m.Update(tea.ColorProfileMsg{Profile: colorprofile.ANSI256})
	next, _ = next.(model).Update(tea.BackgroundColorMsg{Color: Surface.Color(false)})
	got := next.(model).theme
	if got.profile != colorprofile.ANSI256 || got.dark {
		t.Errorf("theme = %+v", got)
	}
}
