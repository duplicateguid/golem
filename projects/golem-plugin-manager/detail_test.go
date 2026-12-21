package main

import (
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/colorprofile"
)

func drawn(screen int, build func(*detail)) string {
	d := newDetail(theme{profile: colorprofile.TrueColor, dark: true}, 70, screen)
	build(d)
	return plain(strings.Join(d.lines, "\n"))
}

func TestPluginDetail(t *testing.T) {
	info := func(source VersionSource, verified bool) *infoState {
		return &infoState{doc: &InfoDoc{Plugin: InfoPlugin{Versions: []Version{
			{Version: "2.0.0", Active: true, Verified: verified, Source: source}}}}}
	}
	base := PluginItem{Name: "x", Installed: true, Enabled: true, InstalledVersion: "2.0.0"}
	tests := []struct {
		name    string
		edit    func(*PluginItem)
		info    *infoState
		want    []string
		wantNot []string
	}{
		{name: "installed_up_to_date", want: []string{"x 2.0.0", "Commands  …"}, wantNot: []string{"→", "Status"}},
		{name: "installed_with_update",
			edit: func(p *PluginItem) { p.UpdateAvailable, p.AvailableVersion = true, "3.0.0" },
			want: []string{"x 2.0.0 → 3.0.0"}},
		{name: "installed_disabled", edit: func(p *PluginItem) { p.Enabled = false },
			want: []string{"Status    disabled"}},
		{name: "not_installed", edit: func(p *PluginItem) { p.Installed = false },
			want: []string{"Status    not installed"}, wantNot: []string{"2.0.0"}},
		{name: "git source", info: info(VersionSource{Type: "git"}, true),
			edit: func(p *PluginItem) { p.Source = "https://example.com/x.git" },
			want: []string{"git https://example.com/x.git", "gol x"}},
		{name: "info failed", info: &infoState{err: "boom"}, want: []string{"unavailable: boom"}},
		{name: "unverified update", info: info(VersionSource{Type: sourceRelease}, false),
			edit: func(p *PluginItem) {
				p.PreviousVersion = "1.0.0"
				p.InstalledVersions = []string{"0.8.0", "1.0.0", "0.9.0", "2.0.0"}
			},
			want: []string{"2.0.0 active · 1.0.0 previous (kept until", "once) · 0.9.0 · 0.8.0"}},
		{name: "incompatible", edit: func(p *PluginItem) {
			p.Compatibility = Compatibility{Status: compatNot, GolemVersion: "<1.0.0", Running: "1.5.0"}
		}, want: []string{"<1.0.0  ✗ incompatible with 1.5.0"}},
		{name: "reserved name", edit: func(p *PluginItem) {
			p.Health, p.HealthDetail = healthReserved, "takes a reserved name from acme/extras"
		}, want: []string{"Warning   takes a reserved name from acme/extras"}},
		{name: "not offered", edit: func(p *PluginItem) {
			p.Health, p.HealthDetail = healthUnoffered, "no longer offered by duplicateguid/golem"
		}, want: []string{"Warning   no longer offered by duplicateguid/golem"}},
		{name: "lock missing", edit: func(p *PluginItem) {
			p.Lock = Lock{Status: lockMissing, Version: "1.0.0", Workspace: "/w"}
		}, want: []string{"locked 1.0.0 is not installed · /w"}},
		{name: "lock mismatch", edit: func(p *PluginItem) { p.Lock.Status = lockMismatch },
			want: []string{"installed bytes differ from the lock"}},
		{name: "lock state from a newer gol", edit: func(p *PluginItem) { p.Lock.Status = "drifted" },
			want: []string{"Lock      drifted"}},
		{name: "required without purpose", edit: func(p *PluginItem) { p.Required = true },
			want: []string{"Required  " + textProtected}},
		{name: "problem without health detail", edit: func(p *PluginItem) { p.Problem = "shadowed" },
			want: []string{"Problem   shadowed"}},
		{name: "command with a parent", edit: func(p *PluginItem) { p.Command = "parent x" }, info: info(VersionSource{}, true),
			want: []string{"gol parent x", "local path"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			p := base
			if tc.edit != nil {
				tc.edit(&p)
			}
			got := drawn(100, func(d *detail) { d.pluginDetail(p, tc.info, rowActivity{}) })
			checkContains(t, got, tc.want...)
			checkLacks(t, got, tc.wantNot...)
		})
	}
}

func TestAvailableDetail(t *testing.T) {
	s := SearchResult{Name: "cluster", Repo: "acme/x", Layer: "user", ShadowedBy: "duplicateguid/golem"}
	got := drawn(100, func(d *detail) { d.availableDetail(s, rowActivity{Action: verbInstall}) })
	for _, want := range []string{"Installing cluster…", "not installable by name: duplicateguid/golem", "--repo"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q:\n%s", want, got)
		}
	}
}

func TestShortHashAndAge(t *testing.T) {
	if got := shortHash("abcdefgh", 4, "…"); got != "abcd…" {
		t.Errorf("hash = %q", got)
	}
	for d, want := range map[time.Duration]string{
		-time.Minute: "0m", 5 * time.Minute: "5m", 3 * time.Hour: "3h", 72 * time.Hour: "3d",
	} {
		if got := age(d); got != want {
			t.Errorf("age(%v) = %q, want %q", d, got, want)
		}
	}
	th := theme{}
	if got := refreshIndicator(th, "", fixtureNow, 100); got != "" {
		t.Errorf("indicator = %q, want none", got)
	}
}
