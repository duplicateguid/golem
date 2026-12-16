package plugin

import (
	"bytes"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/config"
	pluginpkg "github.com/duplicateguid/golem/projects/golem/internal/plugin"
	"github.com/spf13/cobra"
)

func TestFormatSource(t *testing.T) {
	tests := []struct {
		name   string
		source *pluginpkg.SourceInfo
		want   string
	}{
		{
			name:   "nil_source",
			source: nil,
			want:   "",
		},
		{
			name:   "type_only",
			source: &pluginpkg.SourceInfo{Type: "git"},
			want:   "git",
		},
		{
			name:   "type_and_url",
			source: &pluginpkg.SourceInfo{Type: "git", URL: "https://github.com/example/plugin.git"},
			want:   "git https://github.com/example/plugin.git",
		},
		{
			name:   "type_url_and_ref",
			source: &pluginpkg.SourceInfo{Type: "git", URL: "https://github.com/example/plugin.git", Ref: "v1.0"},
			want:   "git https://github.com/example/plugin.git @v1.0",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := formatSource(tt.source)
			if got != tt.want {
				t.Errorf("formatSource() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestFormatPlatforms(t *testing.T) {
	tests := []struct {
		name      string
		platforms []pluginpkg.Platform
		want      string
	}{
		{
			name:      "nil_platforms",
			platforms: nil,
			want:      "",
		},
		{
			name:      "empty_platforms",
			platforms: []pluginpkg.Platform{},
			want:      "",
		},
		{
			name: "single_platform",
			platforms: []pluginpkg.Platform{
				{OS: "linux", Arch: "amd64"},
			},
			want: "linux/amd64",
		},
		{
			name: "multiple_platforms",
			platforms: []pluginpkg.Platform{
				{OS: "linux", Arch: "amd64"},
				{OS: "darwin", Arch: "arm64"},
			},
			want: "linux/amd64, darwin/arm64",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := formatPlatforms(tt.platforms)
			if got != tt.want {
				t.Errorf("formatPlatforms() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestPrintField(t *testing.T) {
	tests := []struct {
		name         string
		label        string
		value        string
		wantContains string
		wantEmpty    bool
	}{
		{
			name:      "empty_value_produces_no_output",
			label:     "Name",
			value:     "",
			wantEmpty: true,
		},
		{
			name:         "non_empty_value",
			label:        "Version",
			value:        "1.2.3",
			wantContains: "Version:",
		},
		{
			name:         "value_is_present_in_output",
			label:        "Author",
			value:        "alice",
			wantContains: "alice",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			printField(&buf, tt.label, tt.value)
			output := buf.String()

			if tt.wantEmpty {
				if output != "" {
					t.Errorf("expected no output, got %q", output)
				}
				return
			}

			if tt.wantContains != "" && !containsString(output, tt.wantContains) {
				t.Errorf("output %q does not contain %q", output, tt.wantContains)
			}
		})
	}
}

func TestNewInfoCmd(t *testing.T) {
	cmd := newInfoCmd()

	if cmd.Use != "info <name>" {
		t.Errorf("Use = %q, want %q", cmd.Use, "info <name>")
	}
	if cmd.Short == "" {
		t.Error("Short should not be empty")
	}
	if cmd.Args == nil {
		t.Fatal("Args should not be nil")
	}
}

func TestRunInfo_Success(t *testing.T) {
	pluginDir := setupTestPlugin(t, "info-plugin", true)
	restore := config.OverrideConfigDir(filepath.Dir(pluginDir))
	t.Cleanup(restore)

	var buf bytes.Buffer
	cmd := &cobra.Command{}
	cmd.SetOut(&buf)

	if err := runInfo(cmd, "info-plugin"); err != nil {
		t.Fatalf("runInfo() error = %v", err)
	}

	output := buf.String()
	for _, want := range []string{"info-plugin", "1.0.0", "Test plugin"} {
		if !strings.Contains(output, want) {
			t.Errorf("output missing %q\ngot:\n%s", want, output)
		}
	}
}

func TestInfoCmd_Execute(t *testing.T) {
	pluginDir := setupTestPlugin(t, "cmd-info", true)
	restore := config.OverrideConfigDir(filepath.Dir(pluginDir))
	t.Cleanup(restore)

	cmd := newInfoCmd()
	cmd.SetArgs([]string{"cmd-info"})
	cmd.SetOut(&bytes.Buffer{})

	if err := cmd.Execute(); err != nil {
		t.Fatalf("cmd.Execute() error = %v", err)
	}
}

func TestRunInfo_NonexistentPlugin(t *testing.T) {
	tmp := t.TempDir()
	restore := config.OverrideConfigDir(tmp)
	t.Cleanup(restore)

	cmd := &cobra.Command{}
	cmd.SetOut(&bytes.Buffer{})

	err := runInfo(cmd, "missing-plugin")
	if err == nil {
		t.Fatal("expected error for nonexistent plugin")
	}
	if !strings.Contains(err.Error(), "missing-plugin") {
		t.Errorf("error %q should mention plugin name", err.Error())
	}
}

func TestPrintInfoFields(t *testing.T) {
	tests := []struct {
		name         string
		manifest     *pluginpkg.PluginManifest
		dir          string
		wantContains []string
		wantAbsent   []string
	}{
		{
			name: "basic_enabled_plugin",
			manifest: &pluginpkg.PluginManifest{
				Name:             "my-plugin",
				Version:          "2.0.0",
				ShortDescription: "My description",
				Command:          "my-plugin",
			},
			dir: "/tmp/plugins/my-plugin",
			wantContains: []string{
				"my-plugin", "2.0.0", "My description", "enabled",
				"/tmp/plugins/my-plugin",
			},
		},
		{
			name: "disabled_plugin",
			manifest: &pluginpkg.PluginManifest{
				Name:             "off-plugin",
				Version:          "1.0.0",
				ShortDescription: "Disabled one",
				Command:          "off-plugin",
				Enabled:          boolPtr(false),
			},
			dir:          "/tmp/plugins/off-plugin",
			wantContains: []string{"disabled"},
		},
		{
			name: "plugin_with_parent",
			manifest: &pluginpkg.PluginManifest{
				Name:             "sub-cmd",
				Version:          "1.0.0",
				ShortDescription: "Sub command",
				Command:          "sub-cmd",
				Parent:           "deploy",
			},
			dir: "/tmp/plugins/sub-cmd",
			wantContains: []string{
				"Parent:", "deploy",
				"Usage:", "gol deploy sub-cmd",
			},
		},
		{
			name: "plugin_with_all_fields",
			manifest: &pluginpkg.PluginManifest{
				Name:             "full-plugin",
				Version:          "3.0.0",
				ShortDescription: "Full plugin",
				Command:          "full-plugin",
				Author:           "alice",
				Homepage:         "https://example.com",
				GolemMajor:       5,
				Source: &pluginpkg.SourceInfo{
					Type: "git",
					URL:  "https://github.com/example/full-plugin.git",
					Ref:  "v3.0.0",
				},
				Platforms: []pluginpkg.Platform{
					{OS: "linux", Arch: "amd64"},
					{OS: "darwin", Arch: "arm64"},
				},
				Examples: []string{"golem full-plugin run", "golem full-plugin check"},
			},
			dir: "/tmp/plugins/full-plugin",
			wantContains: []string{
				"alice", "https://example.com", "Golem Major",
				"git", "linux/amd64", "darwin/arm64",
				"Examples:", "golem full-plugin run",
			},
		},
		{
			name: "release_install_shows_the_recorded_asset",
			manifest: &pluginpkg.PluginManifest{
				Name:             "rel-plugin",
				Version:          "1.0.0",
				ShortDescription: "Release plugin",
				Command:          "rel-plugin",
				Source: &pluginpkg.SourceInfo{
					Type:     "release",
					URL:      "https://github.com/example/rel.git",
					AssetURL: "https://github.com/example/rel/releases/download/v1.0.0/a.tar.gz",
					SHA256:   "abc123",
				},
			},
			dir: "/tmp/plugins/rel-plugin",
			wantContains: []string{
				"Asset:", "releases/download/v1.0.0/a.tar.gz",
				"Asset SHA-256:", "sha256:abc123",
				"Asset release:", "v1.0.0 for " + runtime.GOOS + "/" + runtime.GOARCH,
				"(inferred from the asset URL; recorded on the next update)",
			},
		},
		{
			name: "release_install_shows_the_recorded_release_slot",
			manifest: &pluginpkg.PluginManifest{
				Name:             "rel-plugin",
				Version:          "1.0.0",
				ShortDescription: "Release plugin",
				Command:          "rel-plugin",
				Source: &pluginpkg.SourceInfo{
					Type:       "release",
					URL:        "https://github.com/example/rel.git",
					AssetURL:   "https://github.com/example/rel/releases/download/plugins/rel/1.0.0/a.tar.gz",
					SHA256:     "abc123",
					ReleaseTag: "plugins/rel/1.0.0",
					Platform:   "darwin/arm64",
				},
			},
			dir:          "/tmp/plugins/rel-plugin",
			wantContains: []string{"Asset release:", "plugins/rel/1.0.0 for darwin/arm64"},
			wantAbsent:   []string{"inferred"},
		},
		{
			name: "install_without_a_record_shows_no_asset_fields",
			manifest: &pluginpkg.PluginManifest{
				Name:             "old-rel",
				Version:          "1.0.0",
				ShortDescription: "Pre-record release plugin",
				Command:          "old-rel",
				Source:           &pluginpkg.SourceInfo{Type: "release", URL: "https://github.com/example/rel.git"},
			},
			dir:        "/tmp/plugins/old-rel",
			wantAbsent: []string{"Asset:", "Asset SHA-256:", "Asset release:"},
		},
		{
			name: "empty_optional_fields_skipped",
			manifest: &pluginpkg.PluginManifest{
				Name:             "minimal",
				Version:          "1.0.0",
				ShortDescription: "Minimal",
				Command:          "minimal",
			},
			dir:        "/tmp/plugins/minimal",
			wantAbsent: []string{"Author:", "Homepage:", "Golem Major:", "Parent:", "Asset:"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			status := pluginpkg.StatusEnabled
			if !tt.manifest.IsEnabled() {
				status = pluginpkg.StatusDisabled
			}
			printInfoFields(&buf, tt.manifest, tt.dir, status, "")
			output := buf.String()

			for _, want := range tt.wantContains {
				if !strings.Contains(output, want) {
					t.Errorf("output missing %q\ngot:\n%s", want, output)
				}
			}
			for _, absent := range tt.wantAbsent {
				if strings.Contains(output, absent) {
					t.Errorf("output should not contain %q\ngot:\n%s", absent, output)
				}
			}
		})
	}
}

func containsString(s, substr string) bool {
	return len(s) >= len(substr) && (s == substr || len(substr) == 0 || findSubstring(s, substr))
}

func findSubstring(s, substr string) bool {
	for i := 0; i <= len(s)-len(substr); i++ {
		if s[i:i+len(substr)] == substr {
			return true
		}
	}
	return false
}
