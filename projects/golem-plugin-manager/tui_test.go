package main

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func TestBuildInstallArgs(t *testing.T) {
	tests := []struct {
		name string
		pi   PluginItem
		want []string
	}{
		{
			name: "direct_install",
			pi:   PluginItem{Name: "my-plugin", Source: "org/my-plugin"},
			want: []string{"plugin", "install", "org/my-plugin"},
		},
		{
			name: "from_source",
			pi:   PluginItem{Name: "setup-dev", Source: "duplicateguid/golem", FromSource: true},
			want: []string{"plugin", "install", "setup-dev", "--from-source", "duplicateguid/golem"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := buildInstallArgs(tc.pi)
			if len(got) != len(tc.want) {
				t.Fatalf("buildInstallArgs() = %v, want %v", got, tc.want)
			}
			for i := range got {
				if got[i] != tc.want[i] {
					t.Errorf("arg[%d] = %q, want %q", i, got[i], tc.want[i])
				}
			}
		})
	}
}

func TestBuildActionArgs(t *testing.T) {
	tests := []struct {
		name   string
		action string
		plugin string
		want   []string
	}{
		{"update", "update", "foo", []string{"plugin", "update", "foo"}},
		{"remove", "remove", "foo", []string{"plugin", "remove", "foo", "--yes"}},
		{"enable", "enable", "foo", []string{"plugin", "enable", "foo"}},
		{"disable", "disable", "foo", []string{"plugin", "disable", "foo"}},
		{"unknown", "custom", "foo", []string{"plugin", "custom", "foo"}},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := buildActionArgs(tc.action, tc.plugin)
			if len(got) != len(tc.want) {
				t.Fatalf("buildActionArgs(%q, %q) = %v, want %v", tc.action, tc.plugin, got, tc.want)
			}
			for i := range got {
				if got[i] != tc.want[i] {
					t.Errorf("arg[%d] = %q, want %q", i, got[i], tc.want[i])
				}
			}
		})
	}
}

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
			got := capitalize(tc.input)
			if got != tc.want {
				t.Errorf("capitalize(%q) = %q, want %q", tc.input, got, tc.want)
			}
		})
	}
}

func TestDetailHelp(t *testing.T) {
	m := model{}

	tests := []struct {
		name     string
		pi       PluginItem
		wantSubs []string
		wantNot  []string
	}{
		{
			name:     "not_installed",
			pi:       PluginItem{Name: "foo", Installed: false},
			wantSubs: []string{"i install", "Esc back"},
			wantNot:  []string{"enable", "disable", "remove", "update"},
		},
		{
			name:     "installed_enabled",
			pi:       PluginItem{Name: "foo", Installed: true, Enabled: true},
			wantSubs: []string{"e disable", "x remove", "Esc back"},
			wantNot:  []string{"i install", "enable", "u update"},
		},
		{
			name:     "installed_disabled",
			pi:       PluginItem{Name: "foo", Installed: true, Enabled: false},
			wantSubs: []string{"e enable", "x remove", "Esc back"},
			wantNot:  []string{"i install", "disable"},
		},
		{
			name:     "installed_with_update",
			pi:       PluginItem{Name: "foo", Installed: true, Enabled: true, UpdateAvailable: true},
			wantSubs: []string{"e disable", "u update", "x remove"},
			wantNot:  []string{"i install"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := m.detailHelp(tc.pi)
			for _, sub := range tc.wantSubs {
				if !strings.Contains(got, sub) {
					t.Errorf("detailHelp() missing %q in %q", sub, got)
				}
			}
			for _, not := range tc.wantNot {
				if strings.Contains(got, not) {
					t.Errorf("detailHelp() should not contain %q in %q", not, got)
				}
			}
		})
	}
}

func TestDetailVersion(t *testing.T) {
	m := model{}

	tests := []struct {
		name string
		pi   PluginItem
		want string
	}{
		{
			name: "installed_up_to_date",
			pi:   PluginItem{Installed: true, InstalledVersion: "1.0.0"},
			want: "1.0.0",
		},
		{
			name: "installed_with_update",
			pi:   PluginItem{Installed: true, InstalledVersion: "1.0.0", AvailableVersion: "2.0.0", UpdateAvailable: true},
			want: "1.0.0 → 2.0.0",
		},
		{
			name: "not_installed",
			pi:   PluginItem{Installed: false},
			want: "unknown",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := m.detailVersion(tc.pi)
			if got != tc.want {
				t.Errorf("detailVersion() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestDetailStatus(t *testing.T) {
	m := model{}

	tests := []struct {
		name string
		pi   PluginItem
		want string
	}{
		{
			name: "not_installed",
			pi:   PluginItem{Installed: false},
			want: "◇ Not installed",
		},
		{
			name: "installed_enabled",
			pi:   PluginItem{Installed: true, Enabled: true},
			want: "● Installed, Enabled",
		},
		{
			name: "installed_disabled",
			pi:   PluginItem{Installed: true, Enabled: false},
			want: "○ Installed, Disabled",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := m.detailStatus(tc.pi)
			if got != tc.want {
				t.Errorf("detailStatus() = %q, want %q", got, tc.want)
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
	}

	for _, tc := range tests {
		t.Run(tc.input, func(t *testing.T) {
			got := gerund(tc.input)
			if got != tc.want {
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

func TestAdaptiveReturnsColor(t *testing.T) {
	if adaptive(colorPurple, colorLavender) == nil {
		t.Error("expected a colour")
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
			gotQuit := false
			if cmd != nil {
				_, gotQuit = cmd().(tea.QuitMsg)
			}
			if gotQuit != tt.wantQuit {
				t.Errorf("quit = %v, want %v", gotQuit, tt.wantQuit)
			}
		})
	}
}
