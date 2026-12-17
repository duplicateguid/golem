package main

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

const (
	golemRepo = "duplicateguid/golem"

	hooksDocAllow = `{"schema":1,"repo":"acme/golem-extras","hooks":"allow","coveredPlugins":["notes","lint"]}`
)

// onRepo is the fixture on the Repos tab with the added repo selected.
func onRepo(t *testing.T, width int) model {
	t.Helper()
	m, _ := press(t, fixtureModel(t, width, 30), "4", "end")
	return m
}

// both draws m in light and in dark and checks the frame and the colours.
func both(t *testing.T, m model, wants ...string) {
	t.Helper()
	for _, dark := range []bool{true, false} {
		m.theme.dark = dark
		view := m.render()
		checkFrame(t, view, m.width, m.height)
		checkContains(t, plain(view), wants...)
		own, other := brandDark, brandLight
		if !dark {
			own, other = brandLight, brandDark
		}
		if !strings.Contains(view, own) || strings.Contains(view, other) {
			t.Errorf("dark=%v should draw with %s only", dark, own)
		}
	}
}

func typeText(t *testing.T, m model, text string) model {
	t.Helper()
	for _, r := range text {
		m, _ = press(t, m, string(r))
	}
	return m
}

func TestAddRepo(t *testing.T) {
	args := stubCommandResult(t, contract(t, "repo-add.json"), "", 0)
	m, cmd := press(t, onRepo(t, 100), "a")
	if cmd != nil || m.adding == nil {
		t.Fatal("a should open the input")
	}
	// Keys that act elsewhere are text here.
	m = typeText(t, m, "q4R")
	m, _ = press(t, m, "ctrl+u")
	m = typeText(t, m, "acme/golem-extrasz")
	m, _ = press(t, m, "backspace")
	both(t, m, textAddPrompt, "acme/golem-extras_", "enter add")

	m, cmd = press(t, m, "enter")
	if cmd != nil || m.adding != nil || m.overlay == nil || len(m.jobs) != 0 {
		t.Fatal("enter should open a preview, not run")
	}
	both(t, m, "Add repo acme/golem-extras?", "is not trusted", "gol plugin repo add --json", textConfirm)
	if early, _ := press(t, m, "enter"); len(early.jobs) != 0 {
		t.Fatal("a second enter straight away confirmed the preview")
	}
	m, cmd = press(t, settle(m), "enter")
	m, _ = finish(t, m, cmd)
	if want := []string{"plugin", "repo", "add", "--json", "--", extrasRepo}; !slices.Equal(*args, want) {
		t.Errorf("args = %v, want %v", *args, want)
	}
	checkContains(t, m.status.text, "Added acme/golem-extras; it offers: lint, notes")
}

func TestAddRepoRefusesBadInput(t *testing.T) {
	for _, text := range []string{"", "acme", "-x/y", "a/-b", "../x", "a/..", "a/b/c", "a b/c", "--all"} {
		m, _ := press(t, onRepo(t, 80), "a")
		m = typeText(t, m, strings.ReplaceAll(text, " ", ""))
		if strings.Contains(text, " ") {
			m.adding.text = text
		}
		m, _ = press(t, m, "enter")
		if m.adding == nil || m.overlay != nil || m.adding.err == "" {
			t.Errorf("%q was accepted", text)
			continue
		}
		both(t, m, "not a repo of the")
		if m, _ = press(t, m, "esc"); m.adding != nil {
			t.Errorf("esc should close the input")
		}
	}
}

func TestAddInputTakesPasteAndKeepsTheScreen(t *testing.T) {
	m, _ := press(t, onRepo(t, 80), "a")
	m, _ = send(m, tea.PasteMsg{Content: "acme/a-very-long-repository-name-that-does-not-fit\n"})
	both(t, m, "not-fit_")
	m.consents = []consentReq{{consent: sampleConsent()}}
	m, _ = send(m, actionRequestMsg{action: verbRemove, targets: []target{{name: "cluster"}}})
	if m.overlay != nil {
		t.Error("a dialog opened over the input")
	}
	if _, cmd := press(t, m, "ctrl+c"); !quits(cmd) {
		t.Error("ctrl+c should quit from the input")
	}
	idle, _ := send(onRepo(t, 80), tea.PasteMsg{Content: "x"})
	if idle.adding != nil {
		t.Error("a paste opened the input")
	}
}

func TestRemoveRepo(t *testing.T) {
	args := stubCommandResult(t, contract(t, "repo-remove.json"), "", 0)
	m := onRepo(t, 100)
	m.items = append(m.items, PluginItem{Name: "notes", Installed: true, Facts: Facts{Repo: extrasRepo}})
	m = request(t, m, "x")
	both(t, m, "Remove repo acme/golem-extras?", "Installed from it: notes", "stay installed")
	m, cmd := press(t, m, "enter")
	both(t, m, "removing…")
	m, _ = finish(t, m, cmd)
	if want := []string{"plugin", "repo", "remove", "--json", "--", extrasRepo}; !slices.Equal(*args, want) {
		t.Errorf("args = %v", *args)
	}
	checkContains(t, m.status.text, "Removed acme/golem-extras; still installed from it: notes")
}

func TestBuiltInReposHaveNoChanges(t *testing.T) {
	m, _ := press(t, fixtureModel(t, 100, 30), "4")
	for _, key := range []string{"x", "h"} {
		if _, cmd := press(t, m, key); cmd != nil {
			t.Errorf("%s applied to a built-in repo", key)
		}
	}
	view := plain(m.render())
	checkContains(t, view, "a add repo", "R refresh")
	checkLacks(t, view, "remove repo", "hook consent")
}

func TestAllowHooksShowsCoveredNamesAndWarning(t *testing.T) {
	args := stubCommandResult(t, hooksDocAllow, "", 0)
	m := request(t, onRepo(t, 100), "h")
	both(t, m, "Allow the hooks of acme/golem-extras?", "Hooks: ask → allow", "Covers: lint, notes",
		"This runs code from acme/golem-extras", "gol plugin repo hooks --plugin=lint")

	// The quiet period is the consent's, not the shorter preview one.
	early := m
	early.overlay = early.overlay.(quietOverlay).restarted(early.now().Add(-previewArm))
	if early, _ = press(t, early, "enter"); len(early.jobs) != 0 {
		t.Fatal("confirmed within the consent quiet period")
	}
	m, cmd := press(t, m, "enter")
	m, _ = finish(t, m, cmd)
	// Exactly the names the preview showed are covered.
	want := []string{"plugin", "repo", "hooks", "--plugin=lint", "--plugin=notes", "--json", "--", extrasRepo, "allow"}
	if !slices.Equal(*args, want) {
		t.Errorf("args = %v, want %v", *args, want)
	}
	checkContains(t, m.status.text, "Hooks of acme/golem-extras: allow. Covers: notes, lint")
}

func TestAllowHooksMustBeRead(t *testing.T) {
	m, _ := press(t, fixtureModel(t, minWidth, minHeight), "4", "end")
	m = request(t, m, "h")
	both(t, m, "scroll down to read")
	if blocked, _ := press(t, m, "enter"); len(blocked.jobs) != 0 {
		t.Fatal("confirmed before the warning was shown")
	}
	m, _ = press(t, m, "end")
	both(t, settle(m), "not only", textConfirm[:13])
	if m, _ = press(t, settle(m), "enter"); len(m.jobs) != 1 {
		t.Error("not confirmed once read")
	}
}

func TestAllowCoveringAnUnlistedPluginWarns(t *testing.T) {
	stubCommandResult(t, `{"schema":1,"repo":"acme/golem-extras","hooks":"allow",`+
		`"coveredPlugins":["notes","lint","sneaky"]}`, "", 0)
	m := request(t, onRepo(t, 140), "h")
	m, cmd := press(t, m, "enter")
	m, _ = finish(t, m, cmd)
	if m.status.role != Warning {
		t.Fatalf("status = %+v", m.status)
	}
	checkContains(t, m.status.text, "allow also covers sneaky")
}

// A name that is not a plugin's is neither shown as covered nor passed.
func TestAllowCoversOnlyPluginNames(t *testing.T) {
	tests := []struct {
		name    string
		plugins []string
		note    string
		args    []string
	}{
		{name: "none", note: textCoversNone},
		{name: "none usable", plugins: []string{"--exec=sh", "A b"}, note: textCoversNone},
		{name: "some", plugins: []string{"-x", "lint", "../up", "notes"}, note: "Covers: lint, notes",
			args: []string{"--plugin=lint", "--plugin=notes"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := hooksTarget(nil, Repo{Repo: extrasRepo, Hooks: hooksAsk, Plugins: tc.plugins})
			if got.notes[0] != tc.note {
				t.Errorf("note = %q, want %q", got.notes[0], tc.note)
			}
			args, err := buildRepoArgs(verbRepoHooks, got)
			want := append(append([]string{"plugin", "repo", "hooks"}, tc.args...), "--", extrasRepo, "allow")
			if err != nil || !slices.Equal(args, want) {
				t.Errorf("args = %v, %v", args, err)
			}
		})
	}
	bad := target{name: extrasRepo, to: hooksAllow, covered: []string{"--exec=sh"}}
	if args, err := buildRepoArgs(verbRepoHooks, bad); !errors.Is(err, errBadName) {
		t.Errorf("args = %v, %v", args, err)
	}
	deny := target{name: extrasRepo, to: hooksDeny, covered: []string{"lint"}}
	if args, _ := buildRepoArgs(verbRepoHooks, deny); slices.Contains(args, "--plugin=lint") {
		t.Errorf("args = %v", args)
	}
}

// A name the repo no longer offers stores nothing, and the screen says so.
func TestAllowOfAnUnofferedPluginFails(t *testing.T) {
	stubCommandResult(t, `{"schema":1,"error":{"code":"unknown-plugin",`+
		`"message":"acme/golem-extras does not offer notes"}}`, "", 1)
	m := request(t, onRepo(t, 140), "h")
	m, cmd := press(t, m, "enter")
	m, _ = finish(t, m, cmd)
	if m.status.role != Danger {
		t.Fatalf("status = %+v", m.status)
	}
	checkContains(t, m.status.text, "set hooks of acme/golem-extras failed", "does not offer notes")
}

func TestLayerWarnings(t *testing.T) {
	const reason = "entries of a built-in repo were ignored"
	m, _ := press(t, fixtureModel(t, 140, 30), "4")
	m.repos.Layers = []Layer{
		{Layer: "seed", Status: layerOK},
		{Layer: "manager", Status: layerWarning, Error: reason},
		{Layer: "user", Status: cacheError, Error: "bad\nfile"},
		{Layer: "later", Status: "quarantined"},
	}
	// In the banner and in the detail pane.
	view := plain(m.render())
	checkFrame(t, m.render(), 140, 30)
	for _, want := range []string{"manager index: warning: " + reason, "user index: error: bad file",
		"later index: quarantined"} {
		if got := strings.Count(view, want); got != 2 {
			t.Errorf("%q shown %d times:\n%s", want, got, view)
		}
	}
	checkLacks(t, view, "seed index")
	notices := layerNotices(m.repos.Layers)
	roles := []Role{notices[0].role, notices[1].role}
	if !slices.Equal(roles, []Role{Warning, Danger}) {
		t.Errorf("roles = %v", roles)
	}
	table := reposTable(*m.repos, nil)
	if len(table.notes) != 3 || table.notes[0] != "manager index: warning: "+reason {
		t.Errorf("notes = %q", table.notes)
	}
	var out strings.Builder
	table.write(&out)
	checkContains(t, out.String(), "manager index: warning: "+reason)
}

func TestHooksCycle(t *testing.T) {
	tests := []struct{ from, to, note string }{
		{hooksAsk, hooksAllow, textCoversNone},
		{hooksAllow, hooksDeny, textDenyHooks},
		{hooksDeny, hooksAsk, textForgetHooks},
		{"something", hooksAsk, textForgetHooks},
	}
	for _, tc := range tests {
		got := hooksTarget(nil, Repo{Repo: extrasRepo, Hooks: tc.from})
		if got.to != tc.to || !slices.Contains(got.notes, tc.note) || (got.warning != "") != (tc.to == hooksAllow) {
			t.Errorf("%s: %+v", tc.from, got)
		}
	}
	lines := hooksLines(unicodeGlyphs, target{name: extrasRepo}, RepoDoc{Hooks: hooksDeny})
	if len(lines) != 1 || !strings.Contains(lines[0].text, ": deny") {
		t.Errorf("lines = %+v", lines)
	}
	lines = hooksLines(unicodeGlyphs, target{name: extrasRepo}, RepoDoc{Hooks: hooksAllow})
	checkContains(t, lines[0].text, textCoversNone)
}

func TestRepoArgs(t *testing.T) {
	tests := []struct {
		action string
		target target
		want   string
		err    error
	}{
		{verbRepoRefresh, target{}, "plugin repo refresh", nil},
		{verbRepoRefresh, target{ifStale: true}, "plugin repo refresh --if-stale", nil},
		{verbRepoRefresh, target{name: golemRepo}, "plugin repo refresh -- " + golemRepo, nil},
		{verbRepoRefresh, target{name: "--x"}, "", errBadRepo},
		{verbRepoAdd, target{name: "-a/b"}, "", errBadRepo},
		{verbRepoRemove, target{name: "a/b"}, "plugin repo remove -- a/b", nil},
		{verbRepoHooks, target{name: "a/b", to: "--allow"}, "", errUnknownVerb},
	}
	for _, tc := range tests {
		args, err := buildActionArgs(tc.action, tc.target)
		if strings.Join(args, " ") != tc.want || !errors.Is(err, tc.err) {
			t.Errorf("%s %+v = %v, %v", tc.action, tc.target, args, err)
		}
	}
}

func TestRefreshRepos(t *testing.T) {
	args := stubCommandResult(t, contract(t, "repo-refresh.json"), "warning\n", 5)
	m := onRepo(t, 100)
	m, cmd := press(t, m, "enter")
	if cmd == nil || m.overlay != nil || !m.refreshing() {
		t.Fatal("enter should refresh the selected repo at once")
	}
	if again, cmd := press(t, m, "R", "enter"); cmd != nil || len(again.jobs) != 1 {
		t.Error("the same refresh was queued twice")
	}
	both(t, m, "refreshing…", "⟳⠋")
	narrow := m
	narrow.width = 80
	both(t, narrow, "⟳⠋", "Repos")
	m, _ = finish(t, m, cmd)
	want := []string{"plugin", "repo", "refresh", "--json", "--", extrasRepo}
	if !slices.Equal(*args, want) {
		t.Errorf("args = %v", *args)
	}
	checkContains(t, m.status.text, "refresh duplicateguid/golem-plugins failed", "HTTP 403")
	both(t, m, "failed")
}

func TestRefreshEverything(t *testing.T) {
	args := stubCommandResult(t, `{"schema":1,"results":[{"repo":"a/b","status":"ok","plugins":2}],`+
		`"managerIndex":{"status":"error","error":"offline"}}`, "", 0)
	m, cmd := press(t, fixtureModel(t, 100, 30), "R")
	if cmd == nil || !m.refreshing() {
		t.Fatal("R should refresh")
	}
	for _, r := range mustRows(m, tabRepos) {
		if r.badge.text != "refreshing…" {
			t.Errorf("row %s badge = %q", r.name, r.badge.text)
		}
	}
	// A refresh changes only the cache: quitting does not ask.
	other := m
	other.proc = &process{}
	if _, quit := press(t, other, "q"); !quits(quit) {
		t.Error("q should quit during a refresh")
	}
	m, _ = finish(t, m, cmd)
	if want := []string{"plugin", "repo", "refresh", "--json"}; !slices.Equal(*args, want) {
		t.Errorf("args = %v", *args)
	}
	checkContains(t, m.status.text, "plugin manager index: offline")
	if _, failed := m.activity[""]; failed {
		t.Error("a refresh of every repo marked a row")
	}
}

func mustRows(m model, tab tabID) []row {
	rows, _ := m.tabRows(tab)
	return rows
}

func TestRepoFailures(t *testing.T) {
	tests := []struct {
		name, action, out, stderr string
		code                      int
		want                      string
		role                      Role
	}{
		{"refused", verbRepoRemove, `{"schema":1,"error":{"code":"builtin-repo","message":"it is built in"}}`, "", 1,
			"remove repo a/b failed: it is built in", Danger},
		{"no document", verbRepoHooks, "", "unknown command", 1, "set hooks of a/b failed: unknown command", Danger},
		{"added without data", verbRepoAdd, `{"schema":1,"repo":{"repo":"a/b"},"error":{"code":"refresh-failed",` +
			`"message":"offline"}}`, "", 5, "Added a/b, but: offline", Warning},
		{"already there", verbRepoAdd, `{"schema":1,"repo":{"repo":"a/b"},"alreadyPresent":true}`, "", 0,
			"a/b is already in the plugin index", Success},
		{"add refused", verbRepoAdd, `{"schema":1,"error":{"code":"invalid-repo"}}`, "bad name", 1,
			"add repo a/b failed", Danger},
		{"refresh cannot start", verbRepoRefresh, `{"schema":1,"results":[]}`, "gh not found", 1,
			"refresh a/b failed: gh not found", Danger},
		{"nothing stale", verbRepoRefresh, `{"schema":1,"results":[{"repo":"a/b","status":"skipped"}]}`, "", 0,
			"Repo data is up to date", Success},
		{"remove done", verbRepoRemove, `{"schema":1,"removed":"a/b"}`, "", 0, "Removed a/b", Success},
		{"garbled", verbRepoRemove, "not json", "", 0, "failed", Danger},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			stubCommandResult(t, tc.out, tc.stderr, tc.code)
			j := job{action: tc.action, target: target{name: "a/b"}, args: []string{cmdPlugin, cmdRepo}}
			got := headline(mustOutcome(runRepoJob(j, &process{})))
			if !strings.Contains(got.text, tc.want) || got.role != tc.role {
				t.Errorf("status = %+v, want %q", got, tc.want)
			}
		})
	}
}

func mustOutcome(msg actionDoneMsg) []statusLine {
	lines, _, _ := outcomeOf(unicodeGlyphs, msg)
	return lines
}

func TestAutoRefreshWhenStale(t *testing.T) {
	args := stubCommandResult(t, `{"schema":1,"results":[{"repo":"a/b","status":"ok","plugins":1}]}`, "", 0)
	stale := fixture[RepoListDoc](t, "repo-list.json")
	m := fixtureModel(t, 100, 30)
	m.autoChecked = false
	m.marked[markRef{tabInstalled, "cluster"}] = true
	m, cmd := send(m, reposLoadedMsg{doc: stale})
	if !m.refreshing() || len(m.marked) != 1 {
		t.Fatalf("jobs = %+v", m.jobs)
	}
	if again, _ := send(m, reposLoadedMsg{doc: stale}); len(again.jobs) != 1 {
		t.Error("asked twice")
	}
	done := runRepoJob(m.jobs[0], m.proc)
	_ = cmd
	m, _ = send(m, done)
	if want := []string{"plugin", "repo", "refresh", "--if-stale", "--json"}; !slices.Equal(*args, want) {
		t.Errorf("args = %v", *args)
	}
	if m.status.text != "" || m.unseen != 0 || len(m.logs) != 1 {
		t.Errorf("a good background refresh should only be logged: %+v", m.status)
	}

	fresh := fixtureModel(t, 100, 30)
	fresh.autoChecked = false
	fresh, _ = send(fresh, reposLoadedMsg{doc: RepoListDoc{Repos: []Repo{{Repo: "a/b", Cache: RepoCache{Status: "ok"}}}}})
	if len(fresh.jobs) != 0 {
		t.Error("a fresh cache was refreshed")
	}
}

func TestBanners(t *testing.T) {
	const (
		stale = "Repo data is 2 days old · R refresh"
		named = "1 repo could not be refreshed (duplicateguid/golem-plugins)"
	)
	for width, failed := range map[int]string{80: named + " · see Repos", 140: named + ": gh: HTTP 403"} {
		for _, tab := range []string{"2", "3"} {
			t.Run(fmt.Sprintf("tab %s at %d", tab, width), func(t *testing.T) {
				m, _ := press(t, fixtureModel(t, width, 30), tab)
				both(t, m, stale, failed, "see Repos")
			})
		}
	}
	m := fixtureModel(t, 100, 30)
	checkLacks(t, plain(m.render()), "could not be refreshed", "days old")
	m, _ = press(t, fixtureModel(t, minWidth, minHeight), "2", "l")
	view := m.render()
	checkFrame(t, view, minWidth, minHeight)
	checkContains(t, plain(view), "see Repos", "R refresh")
	m.repos, m.search = nil, nil
	if got := m.banners(); len(got) != 0 {
		t.Errorf("banners = %v", got)
	}
}

func TestSmallerPaths(t *testing.T) {
	for verb, want := range map[string]string{
		verbRepoAdd: "Adding", verbRepoRemove: "Removing", verbRepoHooks: "Saving", verbRepoRefresh: "Refreshing",
	} {
		if got := gerund(verb); got != want {
			t.Errorf("gerund(%s) = %q", verb, got)
		}
	}
	m, cmd := fixtureModel(t, 100, 30).refresh(target{name: "-bad"})
	if cmd != nil || m.status.role != Danger || len(m.jobs) != 0 {
		t.Errorf("a refused refresh: %+v", m.status)
	}
	if next, _ := send(m, searchLoadedMsg{doc: SearchDoc{}}); next.search.Schema != 0 || len(next.search.Results) != 0 {
		t.Error("the search results were not taken")
	}
}

func TestLongAge(t *testing.T) {
	for d, want := range map[time.Duration]string{
		72 * time.Hour: "3 days", time.Hour: "1 hour", 5 * time.Minute: "5 minutes", -time.Hour: "0 minutes",
	} {
		if got := longAge(d); got != want {
			t.Errorf("longAge(%v) = %q, want %q", d, got, want)
		}
	}
}

func TestEmptyStates(t *testing.T) {
	noData := func(m *model) { m.search.Cache = SearchCache{}; m.search.Results = nil; m.items = nil }
	tests := []struct {
		name, key string
		edit      func(*model)
		want      []string
	}{
		{"installed", "1", func(m *model) { m.items = nil }, []string{"No plugins installed.", "available plugins"}},
		{"all installed", "2", func(m *model) { m.search.Results = nil }, []string{textAllInstalled[:21]}},
		{"available without data", "2", noData, []string{"No repo data yet.", "refresh"}},
		{"updates without data", "3", noData, []string{"No repo data yet."}},
		{"up to date", "3", func(m *model) { m.items = nil }, []string{"Everything is up to", "check now."}},
		{"repos", "4", func(m *model) { m.repos = &RepoListDoc{} }, []string{textNoRows}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m := fixtureModel(t, 80, 30)
			tc.edit(&m)
			m, _ = press(t, m, tc.key)
			both(t, m, tc.want...)
		})
	}
}

func TestFailedListTakesOnlyItsKeys(t *testing.T) {
	m := fixtureModel(t, 80, minHeight)
	m.err = &CoreError{Command: "plugin list", Stderr: strings.Repeat("line\n", 30) + "the end", err: errors.New("exit 1")}
	both(t, m, textFatal, "r retry · q quit", "r retry")
	for _, key := range []string{"2", "a", "x", "?", "l", "R"} {
		if next, cmd := press(t, m, key); cmd != nil || next.tab != tabInstalled || next.overlay != nil || next.drawer {
			t.Errorf("%s acted on the failed list", key)
		}
	}
	m, _ = press(t, m, "end")
	both(t, m, "the end", "r retry · q quit")
	if _, cmd := press(t, m, "q"); !quits(cmd) {
		t.Error("q should quit")
	}
	if m, _ = press(t, m, "r"); m.err != nil || m.detailScroll != 0 || !m.loading {
		t.Error("r should retry")
	}
}

func TestNothingActsBeforeTheSizeIsKnown(t *testing.T) {
	m := fixtureModel(t, 0, 0)
	for _, key := range []string{"x", "u", "R", "4", "?"} {
		next, cmd := press(t, m, key)
		if cmd != nil || next.tab != tabInstalled || next.overlay != nil || len(next.jobs) != 0 {
			t.Errorf("%s acted", key)
		}
	}
	if next, _ := send(m, tea.PasteMsg{Content: "x"}); next.adding != nil {
		t.Error("a paste acted")
	}
}

func TestVersionChangesInPreviews(t *testing.T) {
	m := request(t, fixtureModel(t, 100, 30), "b")
	both(t, m, "Roll back cluster?", "1.2.0 → 1.1.0")
	for _, key := range []string{"x", "e", "f"} {
		got := plain(request(t, fixtureModel(t, 100, 30), key).render())
		checkLacks(t, got, "1.2.0 → 1.3.0  ", "cluster  1.2.0 → 1.3.0")
	}
	locked := rollbacks(nil, []row{{plugin: &PluginItem{Name: "semver", Installed: true, InstalledVersion: "1.0.3",
		Facts: Facts{PreviousVersion: "1.0.1", ActiveVersion: "1.0.2",
			Lock: Lock{Status: lockSatisfied, Version: "1.0.3"}}}}})
	if len(locked) != 1 || locked[0].from != "1.0.2" || locked[0].to != "1.0.1" {
		t.Fatalf("targets = %+v", locked)
	}
	checkContains(t, locked[0].notes[0], "keeps running its locked version 1.0.3")
	both(t, request(t, fixtureModel(t, 100, 30), "s"), "Sync this workspace?", "semver locked 1.0.3 (satisfied)")

	incompatible := fixtureModel(t, 100, 30)
	for i := range incompatible.search.Results {
		incompatible.search.Results[i].Compatibility = compatNot
		incompatible.search.Results[i].GolemVersion = ">=9.0.0"
	}
	m, _ = press(t, incompatible, "2")
	both(t, request(t, m, "i"), "is not compatible with the running gol", ">=9.0.0")
}

func TestHelpListsRepoKeysAndQuitsSafely(t *testing.T) {
	m, _ := press(t, fixtureModel(t, 140, 40), "?")
	both(t, m, "refresh repos", "add repo", "remove repo", "hook consent")
	m.jobs, m.busy = []job{{action: verbUpdate}}, true
	m, cmd := press(t, m, "q")
	if quits(cmd) || !m.confirmQuit {
		t.Error("q in help should ask while an action runs")
	}
}

func TestRemoteTextInRepoViewsIsCleaned(t *testing.T) {
	// JSON escapes, spelled so that no control character is in this file.
	const esc = "\\" + "u"
	doc, err := decodeRepoDoc(verbRepoHooks, []byte(`{"hooks":"allow`+esc+`001b[2J",`+
		`"coveredPlugins":["a`+esc+`202eb"]}`))
	if err != nil || doc.Hooks != "allow[2J" || doc.CoveredPlugins[0] != "ab" {
		t.Errorf("doc = %+v, %v", doc, err)
	}
}
