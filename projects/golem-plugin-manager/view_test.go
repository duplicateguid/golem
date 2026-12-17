package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/ansi"
)

var fixtureNow = time.Date(2026, 12, 17, 9, 30, 0, 0, time.UTC)

// Escape parameters of Brand as a foreground, one per background.
const (
	brandDark  = "38;2;157;144;255"
	brandLight = "38;2;90;70;224"
)

func plain(s string) string { return ansi.Strip(s) }

func fixture[T any](t *testing.T, name string) T {
	t.Helper()
	var v T
	if err := json.Unmarshal([]byte(contract(t, name)), &v); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	sanitize(&v)
	return v
}

// The rows the list fixture does not have.
func fixtureList(t *testing.T) []InstalledPlugin {
	t.Helper()
	list := fixture[[]InstalledPlugin](t, "list.json")
	return append(list, InstalledPlugin{Name: "report", Version: "1.0.0", SourceType: sourceLocal,
		Source: "/src/report", Facts: Facts{Status: "disabled", Health: "ok"}})
}

// fixtureModel is a loaded screen of the given size, in the dark, with the
// info of cluster known. Its rows are cluster, notes, report and semver.
func fixtureModel(t *testing.T, width, height int) model {
	t.Helper()
	m := newModel()
	m.theme = theme{profile: colorprofile.TrueColor, dark: true}
	m.now = func() time.Time { return fixtureNow }
	search := fixture[SearchDoc](t, "search.json")
	repos := fixture[RepoListDoc](t, "repo-list.json")
	info := fixture[InfoDoc](t, "info.json")
	m.width, m.height = width, height
	m.items, m.listed, m.loading = MergeState(fixtureList(t)), true, false
	m.search, m.repos = &search, &repos
	m.info["cluster"] = infoState{doc: &info}
	m.autoChecked = true
	return m
}

// checkFrame fails unless the frame fits the terminal it was drawn for.
func checkFrame(t *testing.T, view string, width, height int) {
	t.Helper()
	lines := strings.Split(view, "\n")
	if len(lines) != height {
		t.Errorf("height = %d, want %d", len(lines), height)
	}
	for i, line := range lines {
		if got := ansi.StringWidth(line); got > width {
			t.Errorf("line %d is %d wide, want at most %d: %q", i, got, width, plain(line))
		}
	}
}

type viewCase struct {
	name string
	keys []string
	edit func(*model)
	want map[int][]string // by width
}

var viewCases = []viewCase{
	{name: "installed", want: map[int][]string{
		80: {"Golem plugins", "▌Installed  4 ", "⟳ 2d", "▌ ● cluster", "✗ notes", "broken", "○ report", "disabled",
			"required", "cluster 1.2.0 → 1.3.0", "built in", "release v1.4.0, sha256 verified",
			"up · down · status", "✓ compatible", "1.2.0 active · 1.1.0 previous", "not in a locked workspace",
			"u update", "b roll back", "? help"},
		100: {"⟳ refreshed 2d ago", "release v1.4.0 · linux/amd64 · sha256 9b2e", "gol cluster up | down | status",
			"compatible with 1.5.0", "extras"},
		140: {"Asset", "https://github.com/duplicateguid/golem/releases", "SHA-256", "Examples",
			"Manage local clusters"},
	}},
	{name: "required and locked", keys: []string{"end"}, want: map[int][]string{
		80: {"semver 1.0.2 → 1.0.3", "Required", "be disabled or removed", "✓ locked 1.0.3", "1.0.2 active"},
	}},
	{name: "broken", keys: []string{"j"}, want: map[int][]string{
		80: {"Problem", "invalid manifest: plugin", "extras"}}},
	{name: "disabled local", keys: []string{"j", "j"}, want: map[int][]string{
		80: {"Status", "disabled", "local path /src/report", "e enable", "unknown"},
	}},
	{name: "available", keys: []string{"2"}, want: map[int][]string{
		80: {"▌Available  1 ", "◇ lint", "lint-v0.4.0", "acme/golem-extras", "(user", "linux/amd64 · darwin/arm64",
			"compatibility unknown", "i install"},
	}},
	{name: "updates", keys: []string{"3"}, want: map[int][]string{
		80: {"▌Updates  2 ", "● cluster", "↑ 1.3.0", "semver", "u update", "U update all"},
	}},
	{name: "repos", keys: []string{"4"}, want: map[int][]string{
		80: {"▌Repos  3 ", "duplicateguid/golem", "built in", "✗ duplicateguid/gole…", "error", "added",
			"Track", "core", "Hooks", "trusted", "2026-12-17T09:12:44Z"},
	}},
	{name: "repo error", keys: []string{"4", "j"}, want: map[int][]string{
		80: {"Error", "HTTP 403"}}},
	{name: "help", keys: []string{"?"}, want: map[int][]string{
		80: {"Everywhere", "Installed", "roll back"}}},
	{name: "loading", edit: func(m *model) {
		m.listed, m.loading, m.items, m.search, m.repos = false, true, nil, nil, nil
	}, want: map[int][]string{80: {"Installed  – ", "Reading plugins…", "q quit"}}},
	{name: "list failed", edit: func(m *model) {
		m.err = &CoreError{Command: "plugin list", Stderr: "boom", err: fmt.Errorf("exit status 1")}
	}, want: map[int][]string{80: {textFatal, "running gol plugin list: boom", "r retry · q quit"}}},
	{name: "empty", keys: []string{"3"}, edit: func(m *model) { m.items = nil }, want: map[int][]string{
		80: {"Everything is up to date (repo", "data from 2d ago)", "/ filter"}}},
	{name: "actions", edit: func(m *model) {
		m.activity["cluster"] = rowActivity{Action: verbUpdate}
		m.activity["notes"] = rowActivity{Action: verbRemove, Queued: true}
		m.activity["report"] = rowActivity{Failed: true}
		m.marked[markRef{tabInstalled, "cluster"}] = true
	}, want: map[int][]string{80: {"▌◆⠋ cluster", "updating…", "queued", "failed", "Updating cluster… (l for log)"}}},
	{name: "preview", edit: func(m *model) {
		m.overlay = previewOverlay{action: verbUpdate, label: labelUpdateAll, targets: []target{
			{name: "cluster", repo: "duplicateguid/golem", from: "1.2.0", to: "1.3.0", how: howPrebuilt},
			{name: "semver", from: "1.0.2", to: "1.0.3", how: howSource}}}
	}, want: map[int][]string{
		80:  {"Update all 2", "cluster  1.2.0 → 1.3.0", "prebuilt release", textConfirm, "● cluster"},
		140: {"How: builds from source: runs hooks", "$ gol plugin update --json -- semver"},
	}},
	{name: "consent", edit: func(m *model) {
		m.overlay = consentOverlay{req: consentReq{job: job{action: verbUpdate, target: target{name: notesPlugin}},
			consent: sampleConsent()}, since: fixtureNow}
	}, want: map[int][]string{
		100: {"Allow hooks from acme/golem-extras?", "update:", hookText, "was:", hookOld, "in:",
			"is not a built-in repo.", "This runs code from acme/golem-extras", textConsentKeys},
	}},
	{name: "log drawer", edit: func(m *model) {
		m.drawer, m.focusLog = true, true
		m.logs = []logEntry{{command: "gol plugin update --json -- cluster", stderr: []string{"downloading"},
			results: []statusLine{{"✗ update cluster failed: boom", Danger}}}}
	}, want: map[int][]string{80: {"$ gol plugin update --json -- cluster", "downloading", "failed: boom"}}},
	{name: "quit prompt", edit: func(m *model) {
		m.jobs, m.busy, m.confirmQuit = []job{{action: verbUpdate}}, true, true
		m.unseen = 2
	}, want: map[int][]string{80: {"1 action running: quit anyway? y/N", "l log (2 new)"}}},
}

func TestViews(t *testing.T) {
	for _, tc := range viewCases {
		for _, dark := range []bool{true, false} {
			for width, wants := range tc.want {
				t.Run(fmt.Sprintf("%s_%d_dark=%v", tc.name, width, dark), func(t *testing.T) {
					checkView(t, tc, width, dark, wants)
				})
			}
		}
	}
}

func checkView(t *testing.T, tc viewCase, width int, dark bool, wants []string) {
	t.Helper()
	m := fixtureModel(t, width, 30)
	m.theme.dark = dark
	if tc.edit != nil {
		tc.edit(&m)
	}
	m, _ = press(t, m, tc.keys...)
	view := m.render()
	checkFrame(t, view, width, 30)
	checkContains(t, plain(view), wants...)
	own, other := brandDark, brandLight
	if !dark {
		own, other = brandLight, brandDark
	}
	if !strings.Contains(view, own) || strings.Contains(view, other) {
		t.Errorf("dark=%v should draw with %s only", dark, own)
	}
}

func checkContains(t *testing.T, got string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q:\n%s", want, got)
		}
	}
}

func checkLacks(t *testing.T, got string, nots ...string) {
	t.Helper()
	for _, not := range nots {
		if strings.Contains(got, not) {
			t.Errorf("should not show %q:\n%s", not, got)
		}
	}
}

// Every state of the screen fits every size.
func TestViewsFit(t *testing.T) {
	for _, tc := range viewCases {
		for _, size := range [][2]int{{minWidth, minHeight}, {79, 20}, {99, 24}, {101, 24}, {200, 50}} {
			for _, keys := range [][]string{nil, {"tab"}} {
				t.Run(fmt.Sprintf("%s_%dx%d_%v", tc.name, size[0], size[1], keys), func(t *testing.T) {
					m := fixtureModel(t, size[0], size[1])
					if tc.edit != nil {
						tc.edit(&m)
					}
					m, _ = press(t, m, append(append([]string{}, tc.keys...), keys...)...)
					checkFrame(t, m.render(), size[0], size[1])
				})
			}
		}
	}
}

func TestTooSmall(t *testing.T) {
	for _, dark := range []bool{true, false} {
		for _, ascii := range []bool{true, false} {
			m := fixtureModel(t, 59, 20)
			m.theme.dark, m.theme.ascii = dark, ascii
			want := "Terminal too small: need 60×16, have 59×20"
			if ascii {
				want = "Terminal too small: need 60x16, have 59x20"
			}
			if view := plain(m.render()); !strings.Contains(view, want) || !strings.Contains(view, "q quit") {
				t.Errorf("view = %q", view)
			}
		}
	}
	m := fixtureModel(t, 80, 15)
	if view := plain(m.render()); !strings.Contains(view, "too small") {
		t.Errorf("view = %q", view)
	}
}

func TestLongListScrollsToTheSelection(t *testing.T) {
	m := fixtureModel(t, 80, minHeight)
	for i := range 40 {
		m.items = append(m.items, PluginItem{Name: fmt.Sprintf("zz%02d", i), Installed: true, Enabled: true})
	}
	m, _ = press(t, m, "end")
	if view := plain(m.render()); !strings.Contains(view, "▌ ● zz39") || strings.Contains(view, "● cluster") {
		t.Errorf("view does not follow the selection:\n%s", view)
	}
}

func TestLayout(t *testing.T) {
	tests := []struct {
		width, height        int
		drawer               bool
		list, detail, pane   int
		drawerH              int
		tooSmall, singlePane bool
	}{
		{width: 80, height: 30, list: 34, detail: 46, pane: 27},
		{width: 90, height: 30, list: 36, detail: 54, pane: 27},
		{width: 100, height: 30, list: 42, detail: 58, pane: 27},
		{width: 140, height: 30, list: 56, detail: 84, pane: 27},
		{width: 200, height: 30, list: 56, detail: 144, pane: 27},
		{width: 70, height: 30, list: 70, detail: 70, pane: 27, singlePane: true},
		{width: 80, height: 43, drawer: true, list: 34, detail: 46, pane: 26, drawerH: 14},
		{width: 80, height: 16, drawer: true, list: 34, detail: 46, pane: 7, drawerH: 6},
		{width: 59, height: 30, tooSmall: true},
		{width: 80, height: 15, tooSmall: true},
	}
	for _, tc := range tests {
		got := computeLayout(tc.width, tc.height, tc.drawer, 0)
		want := layout{width: tc.width, height: tc.height, tooSmall: tc.tooSmall, single: tc.singlePane,
			listW: tc.list, detailW: tc.detail, paneH: tc.pane, drawerH: tc.drawerH}
		if got != want {
			t.Errorf("layout(%d,%d,%v) = %+v, want %+v", tc.width, tc.height, tc.drawer, got, want)
		}
	}
}
