package main

import (
	"slices"
	"strings"
	"testing"

	"github.com/charmbracelet/colorprofile"
)

func TestPluginMarker(t *testing.T) {
	installed := func(edit func(*PluginItem)) PluginItem {
		p := PluginItem{Name: "x", Installed: true, Enabled: true, Facts: Facts{Health: "ok"}}
		if edit != nil {
			edit(&p)
		}
		return p
	}
	tests := []struct {
		name   string
		item   PluginItem
		act    rowActivity
		symbol string
		badge  string
	}{
		{name: "enabled", item: installed(nil), symbol: "●"},
		{name: "disabled", item: installed(func(p *PluginItem) { p.Enabled = false }), symbol: "○",
			badge: badgeDisabled},
		{name: "missing", item: PluginItem{Facts: Facts{Required: true, Health: healthBroken}}, symbol: "✗",
			badge: badgeMissing},
		{name: "broken health", item: installed(func(p *PluginItem) { p.Health = healthBroken }), symbol: "✗",
			badge: badgeBroken},
		{name: "invalid status", item: installed(func(p *PluginItem) { p.Status = statusInvalid }), symbol: "✗",
			badge: badgeBroken},
		{name: "incompatible", item: installed(func(p *PluginItem) { p.Health = healthIncompatible }), symbol: "!",
			badge: badgeIncompatible},
		{name: "inert", item: installed(func(p *PluginItem) { p.Health = healthInert }), symbol: "!",
			badge: badgeInert},
		{name: "reserved name", item: installed(func(p *PluginItem) { p.Health = healthReserved }), symbol: "!",
			badge: badgeReserved},
		{name: "not offered", item: installed(func(p *PluginItem) { p.Health = healthUnoffered }), symbol: "!",
			badge: badgeNotOffered},
		{name: "lock missing", item: installed(func(p *PluginItem) { p.Lock.Status = lockMissing }), symbol: "!",
			badge: badgeNotSynced},
		{name: "lock mismatch", item: installed(func(p *PluginItem) { p.Lock.Status = lockMismatch }), symbol: "!",
			badge: badgeNotSynced},
		{name: "required", item: installed(func(p *PluginItem) { p.Required, p.UpdateAvailable = true, true }),
			symbol: "●", badge: badgeRequired},
		{name: "update", item: installed(func(p *PluginItem) { p.UpdateAvailable, p.AvailableVersion = true, "2.0.0" }),
			symbol: "●", badge: "↑ 2.0.0"},
		{name: "running", item: installed(nil), act: rowActivity{Action: verbInstall}, symbol: "⠙",
			badge: "installing…"},
		{name: "queued", item: installed(nil), act: rowActivity{Action: verbUpdate, Queued: true}, symbol: "…",
			badge: badgeQueued},
		{name: "failed", item: installed(nil), act: rowActivity{Failed: true}, symbol: "✗", badge: badgeFailed},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := pluginRow(unicodeGlyphs, tc.item, tc.act, 1)
			if r.symbol != tc.symbol || r.badge.text != tc.badge {
				t.Errorf("symbol %q badge %q, want %q %q", r.symbol, r.badge.text, tc.symbol, tc.badge)
			}
		})
	}
}

func TestAvailableMarker(t *testing.T) {
	tests := []struct {
		name  string
		found SearchResult
		act   rowActivity
		badge string
	}{
		{name: "version", found: SearchResult{LatestVersion: "1.0.0", Builtin: true}, badge: "1.0.0"},
		{name: "built in without version", found: SearchResult{Builtin: true}, badge: badgeBuiltIn},
		{name: "nothing known", found: SearchResult{}},
		{name: "installing", act: rowActivity{Action: verbInstall}, badge: "installing…"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if r := availableRow(unicodeGlyphs, tc.found, tc.act, 0); r.badge.text != tc.badge {
				t.Errorf("badge = %q, want %q", r.badge.text, tc.badge)
			}
		})
	}
}

// Includes a repo never fetched, which has cache status "none".
func TestRepoMarker(t *testing.T) {
	tests := []struct {
		name   string
		repo   Repo
		symbol string
		badge  string
	}{
		{name: "error", repo: Repo{Cache: RepoCache{Status: cacheError, Stale: true}}, symbol: "✗", badge: badgeError},
		{name: "never fetched", repo: Repo{Builtin: true, Cache: RepoCache{Status: cacheNone, Stale: true}},
			symbol: "⚠", badge: badgeNeverFetched},
		{name: "stale", repo: Repo{Cache: RepoCache{Status: "ok", Stale: true}}, symbol: "⚠", badge: badgeStale},
		{name: "built in", repo: Repo{Builtin: true, Cache: RepoCache{Status: "ok"}}, symbol: "●", badge: badgeBuiltIn},
		{name: "added", repo: Repo{Cache: RepoCache{Status: "ok"}}, symbol: "●", badge: badgeAdded},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := repoRow(unicodeGlyphs, tc.repo, rowActivity{}, 0)
			if r.symbol != tc.symbol || r.badge.text != tc.badge {
				t.Errorf("symbol %q badge %q, want %q %q", r.symbol, r.badge.text, tc.symbol, tc.badge)
			}
		})
	}
}

func TestRowsInTheNewStates(t *testing.T) {
	m := fixtureModel(t, 100, 30)
	m.items = MergeState([]InstalledPlugin{{Name: "semver", Version: "-", Facts: Facts{
		Status: statusMissing, Required: true, Health: healthBroken,
		HealthDetail: "required by gol for versioning, and not installed"}}})
	view := plain(m.render())
	for _, want := range []string{"✗ semver", badgeMissing, "not installed", "i install"} {
		if !strings.Contains(view, want) {
			t.Errorf("missing %q:\n%s", want, view)
		}
	}
	for _, not := range []string{unicodeGlyphs.disabled, "x remove", "e enable"} {
		if strings.Contains(view, not) {
			t.Errorf("should not show %q:\n%s", not, view)
		}
	}
	_, cmd := press(t, m, "enter")
	if r := requested(cmd); r == nil || r.action != verbInstall {
		t.Errorf("enter on a missing plugin should ask to install it, got %+v", r)
	}
	m.repos.Repos[0].Cache = RepoCache{Status: cacheNone, Stale: true}
	m, _ = press(t, m, "4")
	if view := plain(m.render()); !strings.Contains(view, badgeNeverFetched) || !strings.Contains(view, "never") {
		t.Errorf("a repo never fetched should say so:\n%s", view)
	}
}

func TestHints(t *testing.T) {
	item := func(installed, enabled, update bool) PluginItem {
		return PluginItem{Name: "foo", Installed: installed, Enabled: enabled, UpdateAvailable: update}
	}
	tests := []struct {
		name    string
		item    PluginItem
		want    []string
		wantNot []string
	}{
		{name: "not_installed", item: item(false, false, false), want: []string{"i"},
			wantNot: []string{"e", "x", "u", "b", "f"}},
		{name: "installed_enabled", item: item(true, true, false), want: []string{"e disable", "x"},
			wantNot: []string{"i", "e enable", "u"}},
		{name: "installed_disabled", item: item(true, false, false), want: []string{"e enable", "x"},
			wantNot: []string{"i", "e disable"}},
		{name: "installed_with_update", item: item(true, true, true), want: []string{"e disable", "u", "U", "x"},
			wantNot: []string{"i"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			selected := pluginRow(unicodeGlyphs, tc.item, rowActivity{}, 0)
			var got []string
			for _, h := range hintsFor(tabInstalled, []PluginItem{tc.item}, []row{selected}) {
				got = append(got, h.key, h.key+" "+h.label)
			}
			checkHints(t, got, tc.want, true)
			checkHints(t, got, tc.wantNot, false)
		})
	}
}

func checkHints(t *testing.T, got, hints []string, present bool) {
	t.Helper()
	for _, h := range hints {
		if slices.Contains(got, h) != present {
			t.Errorf("hints %v: %q present should be %v", got, h, present)
		}
	}
}

func TestHintBarKeepsHelp(t *testing.T) {
	th := theme{profile: colorprofile.TrueColor, dark: true}
	long := []hint{{"a", strings.Repeat("x", 30)}, {"b", strings.Repeat("y", 30)}, {"c", "z"}}
	got := plain(hintBar(th, long, 50))
	if !strings.Contains(got, "a ") || strings.Contains(got, "b ") || !strings.HasSuffix(got, "c z  ? help") {
		t.Errorf("hint bar = %q", got)
	}
}

func TestFilterRows(t *testing.T) {
	rows := []row{{name: "Lint", found: &SearchResult{}, desc: "checks"}, {name: "other", found: &SearchResult{}}}
	if got := filterRows(rows, "CHECK"); len(got) != 1 {
		t.Errorf("rows = %d, want 1", len(got))
	}
	if got := filterRows(rows, ""); len(got) != 2 {
		t.Errorf("rows = %d, want 2", len(got))
	}
	if got := repoShortName("noslash"); got != "noslash" {
		t.Errorf("short name = %q", got)
	}
}
