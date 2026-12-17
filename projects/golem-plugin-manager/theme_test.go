package main

import (
	"strings"
	"testing"

	"github.com/charmbracelet/colorprofile"
)

func TestNewTheme(t *testing.T) {
	tests := []struct {
		name    string
		env     map[string]string
		noColor bool
		ascii   bool
	}{
		{name: "utf-8 lang", env: map[string]string{"LANG": "en_US.UTF-8"}},
		{name: "utf8 lc_ctype", env: map[string]string{"LC_CTYPE": "C.utf8", "LANG": "C"}},
		{name: "lc_all wins", env: map[string]string{"LC_ALL": "C", "LANG": "en_US.UTF-8"}, ascii: true},
		{name: "no locale", env: map[string]string{}, ascii: true},
		{name: "empty NO_COLOR", env: map[string]string{"NO_COLOR": "", "LANG": "x.UTF-8"}, noColor: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := newTheme(func(k string) (string, bool) { v, ok := tc.env[k]; return v, ok })
			if got.noColor != tc.noColor || got.ascii != tc.ascii || !got.dark {
				t.Errorf("theme = %+v", got)
			}
		})
	}
}

// The explicit 256 and 16 colour indexes are used, not converted ones.
func TestColourDepths(t *testing.T) {
	const word = "word"
	tests := []struct {
		name    string
		profile colorprofile.Profile
		dark    bool
		fg      string // of Brand
		pill    string
		tint    string
	}{
		{"256 dark", colorprofile.ANSI256, true, "38;5;141", "38;5;16", "48;5;237"},
		{"256 light", colorprofile.ANSI256, false, "38;5;62", "38;5;231", "48;5;255"},
		{"16 dark", colorprofile.ANSI, true, "\x1b[95m", "\x1b[30;", "\x1b[7"},
		{"16 light", colorprofile.ANSI, false, "\x1b[35m", "\x1b[97;", "\x1b[7"},
		{"true dark", colorprofile.TrueColor, true, brandDark, "38;2;0;0;0", "48;2;50;48;77"},
		{"true light", colorprofile.TrueColor, false, brandLight, "38;2;255;255;255", "48;2;235;233;251"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			th := theme{profile: tc.profile, dark: tc.dark}
			if got := th.fg(Brand).Render(word); !strings.Contains(got, tc.fg) {
				t.Errorf("fg = %q, want %q", got, tc.fg)
			}
			if got := th.pill(Brand, word); !strings.Contains(got, tc.pill) {
				t.Errorf("pill = %q, want %q", got, tc.pill)
			}
			if got := th.selected(th.fg(Text)).Render(word); !strings.Contains(got, tc.tint) {
				t.Errorf("selected = %q, want %q", got, tc.tint)
			}
			title := th.title("Golem plugins")
			if gradient := strings.Count(title, "38;2;") > 1; gradient != (tc.profile == colorprofile.TrueColor) {
				t.Errorf("title = %q", title)
			}
		})
	}
	if got := (theme{profile: colorprofile.ANSI}).fg(Warning).Render(word); !strings.Contains(got, "\x1b[1;") {
		t.Errorf("16-colour warning should be bold: %q", got)
	}
}

func TestNoColourHasSymbolsAndWordsOnly(t *testing.T) {
	for _, th := range []theme{
		{profile: colorprofile.TrueColor, noColor: true, dark: true},
		{profile: colorprofile.TrueColor, noColor: true},
		{profile: colorprofile.Ascii, dark: true},
	} {
		m := fixtureModel(t, 100, 30)
		m.theme = th
		view := m.render()
		checkFrame(t, view, 100, 30)
		if strings.Contains(view, "38;") || strings.Contains(view, "48;") {
			t.Errorf("colour in %q", view)
		}
		for _, want := range []string{"[required]", "[broken]", "Installed [8]", "▌ ● cluster", "[built in]"} {
			if !strings.Contains(plain(view), strings.Replace(want, "8", "4", 1)) {
				t.Errorf("missing %q:\n%s", want, plain(view))
			}
		}
	}
}

func TestASCII(t *testing.T) {
	for _, dark := range []bool{true, false} {
		m := fixtureModel(t, 100, 30)
		m.theme.ascii, m.theme.dark = true, dark
		m.activity["notes"] = rowActivity{Action: verbUpdate}
		for _, keys := range [][]string{{"1"}, {"4"}, {"?"}} {
			shown, _ := press(t, m, keys...)
			view := plain(shown.render())
			// The fixtures hold the only other non-ASCII characters.
			view = strings.ReplaceAll(view, "…", "")
			for _, r := range view {
				if r > 127 {
					t.Errorf("%v: %q is not ASCII:\n%s", keys, r, view)
					break
				}
			}
		}
		if view := plain(m.render()); !strings.Contains(view, "> * cluster") || !strings.Contains(view, "+--") {
			t.Errorf("view:\n%s", view)
		}
	}
}
