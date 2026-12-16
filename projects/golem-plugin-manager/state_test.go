package main

import (
	"fmt"
	"os/exec"
	"strings"
	"testing"
)

func stubExecCommand(t *testing.T, fn func() *exec.Cmd) {
	t.Helper()
	old := execCommandFn
	execCommandFn = fn
	t.Cleanup(func() { execCommandFn = old })
}

func TestFetchInstalled(t *testing.T) {
	tests := []struct {
		name      string
		output    string
		exitCode  int
		wantCount int
		wantErr   bool
	}{
		{"valid_single_plugin", `[{"name":"foo","version":"1.0.0","enabled":true}]`, 0, 1, false},
		{"valid_multiple_plugins", `[{"name":"a","version":"1.0"},{"name":"b","version":"2.0"}]`, 0, 2, false},
		{"empty_output", "", 0, 0, false},
		{"null_output", "null", 0, 0, false},
		{"empty_array", "[]", 0, 0, false},
		{"invalid_json", "not json", 0, 0, true},
		{"command_failure", "something went wrong", 1, 0, true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if tc.exitCode == 0 {
				stubExecCommand(t, func() *exec.Cmd {
					return exec.Command("echo", tc.output)
				})
			} else {
				stubExecCommand(t, func() *exec.Cmd {
					return exec.Command("sh", "-c", fmt.Sprintf("echo '%s' && exit %d", tc.output, tc.exitCode))
				})
			}

			plugins, err := FetchInstalled()
			if tc.wantErr {
				if err == nil {
					t.Fatal("expected error, got nil")
				}
				if tc.exitCode != 0 && !strings.Contains(err.Error(), "running gol plugin list") {
					t.Errorf("error = %q, want it to contain 'running gol plugin list'", err.Error())
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if len(plugins) != tc.wantCount {
				t.Errorf("plugin count = %d, want %d", len(plugins), tc.wantCount)
			}
		})
	}
}

func TestFetchInstalled_ErrNotFound(t *testing.T) {
	stubExecCommand(t, func() *exec.Cmd {
		return exec.Command("nonexistent-binary-that-does-not-exist-xyz")
	})

	plugins, err := FetchInstalled()
	if err != nil {
		t.Fatalf("expected nil error for ErrNotFound, got: %v", err)
	}
	if plugins != nil {
		t.Errorf("expected nil plugins for ErrNotFound, got: %v", plugins)
	}
}

func TestFetchInstalled_FieldMapping(t *testing.T) {
	jsonOutput := `[{"name":"test-plugin","version":"2.5.1","shortDescription":"A test","enabled":true,"path":"/usr/local","source":"github.com/test","sourceType":"release","parent":"core","command":"run"}]`
	stubExecCommand(t, func() *exec.Cmd {
		return exec.Command("echo", jsonOutput)
	})

	plugins, err := FetchInstalled()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(plugins) != 1 {
		t.Fatalf("expected 1 plugin, got %d", len(plugins))
	}
	p := plugins[0]
	if p.Name != "test-plugin" {
		t.Errorf("Name = %q, want %q", p.Name, "test-plugin")
	}
	if p.Version != "2.5.1" {
		t.Errorf("Version = %q, want %q", p.Version, "2.5.1")
	}
	if p.ShortDescription != "A test" {
		t.Errorf("ShortDescription = %q, want %q", p.ShortDescription, "A test")
	}
	if !p.Enabled {
		t.Error("Enabled should be true")
	}
	if p.SourceType != "release" {
		t.Errorf("SourceType = %q, want %q", p.SourceType, "release")
	}
	if p.Parent != "core" {
		t.Errorf("Parent = %q, want %q", p.Parent, "core")
	}
}

func TestMergeState(t *testing.T) {
	tests := []struct {
		name      string
		installed []InstalledPlugin
		wantCount int
		checks    func(t *testing.T, items []PluginItem)
	}{
		{
			name:      "installed_only",
			installed: []InstalledPlugin{{Name: "foo", Version: "1.0.0", ShortDescription: "Foo", Enabled: true}},
			wantCount: 1,
			checks: func(t *testing.T, items []PluginItem) {
				t.Helper()
				if !items[0].Installed {
					t.Error("should be installed")
				}
				if items[0].UpdateAvailable {
					t.Error("no update expected")
				}
			},
		},
		{
			name:      "disabled_plugin",
			installed: []InstalledPlugin{{Name: "foo", Version: "1.0.0", ShortDescription: "Foo", Enabled: false}},
			wantCount: 1,
			checks: func(t *testing.T, items []PluginItem) {
				t.Helper()
				if items[0].Enabled {
					t.Error("should be disabled")
				}
			},
		},
		{
			name:      "source_type_propagated",
			installed: []InstalledPlugin{{Name: "foo", Version: "1.0.0", Enabled: true, SourceType: "release"}},
			wantCount: 1,
			checks: func(t *testing.T, items []PluginItem) {
				t.Helper()
				if items[0].SourceType != "release" {
					t.Errorf("SourceType = %q, want %q", items[0].SourceType, "release")
				}
			},
		},
		{
			name:      "nil_installed",
			installed: nil,
			wantCount: 0,
		},
		{
			name: "installed_sorted_alphabetically",
			installed: []InstalledPlugin{
				{Name: "zebra", Version: "1.0.0", Enabled: true},
				{Name: "aardvark", Version: "1.0.0", Enabled: true},
			},
			wantCount: 2,
			checks: func(t *testing.T, items []PluginItem) {
				t.Helper()
				if items[0].Name != "aardvark" {
					t.Errorf("first = %q, want aardvark", items[0].Name)
				}
				if items[1].Name != "zebra" {
					t.Errorf("second = %q, want zebra", items[1].Name)
				}
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			items := MergeState(tc.installed)
			if len(items) != tc.wantCount {
				t.Fatalf("count = %d, want %d", len(items), tc.wantCount)
			}
			if tc.checks != nil {
				tc.checks(t, items)
			}
		})
	}
}

func TestPluginItem_Description(t *testing.T) {
	tests := []struct {
		name     string
		item     PluginItem
		wantSubs []string
	}{
		{
			name: "installed_enabled",
			item: PluginItem{
				Desc: "A plugin", Installed: true, Enabled: true,
				InstalledVersion: "1.0.0",
			},
			wantSubs: []string{"A plugin", "installed v1.0.0"},
		},
		{
			name: "installed_disabled",
			item: PluginItem{
				Desc: "A plugin", Installed: true, Enabled: false,
				InstalledVersion: "1.0.0",
			},
			wantSubs: []string{"installed v1.0.0", "(disabled)"},
		},
		{
			name: "installed_from_release",
			item: PluginItem{
				Desc: "A plugin", Installed: true, Enabled: true,
				InstalledVersion: "1.0.0", SourceType: "release",
			},
			wantSubs: []string{"installed v1.0.0", "(release)"},
		},
		{
			name: "installed_from_git_no_release_tag",
			item: PluginItem{
				Desc: "A plugin", Installed: true, Enabled: true,
				InstalledVersion: "1.0.0", SourceType: "git",
			},
			wantSubs: []string{"installed v1.0.0"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := tc.item.Description()
			for _, sub := range tc.wantSubs {
				if !strings.Contains(got, sub) {
					t.Errorf("Description() = %q, missing %q", got, sub)
				}
			}
		})
	}
}

func TestPluginItem_FilterValue(t *testing.T) {
	pi := PluginItem{Name: "test-plugin"}
	if got := pi.FilterValue(); got != "test-plugin" {
		t.Errorf("FilterValue() = %q, want %q", got, "test-plugin")
	}
}

func TestPluginItem_Title(t *testing.T) {
	pi := PluginItem{Name: "my-plugin"}
	if got := pi.Title(); got != "my-plugin" {
		t.Errorf("Title() = %q, want %q", got, "my-plugin")
	}
}

func TestPluginIcon(t *testing.T) {
	tests := []struct {
		name string
		item PluginItem
		want string
	}{
		{
			name: "installed_enabled",
			item: PluginItem{Installed: true, Enabled: true},
			want: enabledIcon,
		},
		{
			name: "installed_disabled",
			item: PluginItem{Installed: true, Enabled: false},
			want: disabledIcon,
		},
		{
			name: "not_installed",
			item: PluginItem{Installed: false},
			want: availableIcon,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := pluginIcon(tc.item)
			if got != tc.want {
				t.Errorf("pluginIcon() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestCompareSemver(t *testing.T) {
	tests := []struct {
		name string
		a, b string
		want bool
	}{
		{"major_greater", "2.0.0", "1.0.0", true},
		{"major_less", "1.0.0", "2.0.0", false},
		{"minor_greater", "1.2.0", "1.1.0", true},
		{"minor_less", "1.1.0", "1.2.0", false},
		{"patch_greater", "1.0.2", "1.0.1", true},
		{"patch_less", "1.0.1", "1.0.2", false},
		{"equal", "1.0.0", "1.0.0", false},
		{"v_prefix", "v2.0.0", "v1.0.0", true},
		{"mixed_prefix", "v2.0.0", "1.0.0", true},
		{"prerelease_stripped", "1.0.1-alpha", "1.0.0", true},
		{"single_segment", "2", "1", true},
		{"two_segments", "1.2", "1.1", true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := compareSemver(tc.a, tc.b)
			if got != tc.want {
				t.Errorf("compareSemver(%q, %q) = %v, want %v", tc.a, tc.b, got, tc.want)
			}
		})
	}
}
