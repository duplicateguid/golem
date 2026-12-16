package plugin

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"

	pluginpkg "github.com/duplicateguid/golem/projects/golem/internal/plugin"
	"github.com/spf13/cobra"
)

// captureStdout is used by other test files in this package (e.g. disable_test.go, enable_test.go).
func captureStdout(t *testing.T, fn func()) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("creating pipe: %v", err)
	}
	origStdout := os.Stdout
	os.Stdout = w
	t.Cleanup(func() { os.Stdout = origStdout })

	fn()
	w.Close()

	var buf bytes.Buffer
	_, _ = buf.ReadFrom(r)
	_ = r.Close()
	return buf.String()
}

func boolPtr(b bool) *bool { return &b }

func TestPluginSource(t *testing.T) {
	tests := []struct {
		name     string
		manifest *pluginpkg.PluginManifest
		want     string
	}{
		{
			name:     "nil_source",
			manifest: &pluginpkg.PluginManifest{},
			want:     "(local)",
		},
		{
			name: "source_with_url",
			manifest: &pluginpkg.PluginManifest{
				Source: &pluginpkg.SourceInfo{
					Type: "git",
					URL:  "https://github.com/example/plugin.git",
				},
			},
			want: "https://github.com/example/plugin.git",
		},
		{
			name: "source_without_url",
			manifest: &pluginpkg.PluginManifest{
				Source: &pluginpkg.SourceInfo{
					Type: "git",
				},
			},
			want: "(local)",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := pluginSource(tt.manifest)
			if got != tt.want {
				t.Errorf("pluginSource() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestPluginSourceType(t *testing.T) {
	tests := []struct {
		name     string
		manifest *pluginpkg.PluginManifest
		want     string
	}{
		{
			name:     "nil_source",
			manifest: &pluginpkg.PluginManifest{},
			want:     "local",
		},
		{
			name: "git_source",
			manifest: &pluginpkg.PluginManifest{
				Source: &pluginpkg.SourceInfo{Type: "git", URL: "https://github.com/example/plugin.git"},
			},
			want: "git",
		},
		{
			name: "release_source",
			manifest: &pluginpkg.PluginManifest{
				Source: &pluginpkg.SourceInfo{Type: "release", URL: "https://github.com/example/plugin.git"},
			},
			want: "release",
		},
		{
			name: "local_source",
			manifest: &pluginpkg.PluginManifest{
				Source: &pluginpkg.SourceInfo{Type: "local", LocalPath: "/some/path"},
			},
			want: "local",
		},
		{
			name: "empty_type",
			manifest: &pluginpkg.PluginManifest{
				Source: &pluginpkg.SourceInfo{},
			},
			want: "local",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := pluginSourceType(tt.manifest)
			if got != tt.want {
				t.Errorf("pluginSourceType() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestPrintPluginsTable(t *testing.T) {
	tests := []struct {
		name         string
		plugins      []*pluginpkg.DiscoveredPlugin
		wantContains []string
	}{
		{
			name: "single_enabled_plugin",
			plugins: []*pluginpkg.DiscoveredPlugin{
				{
					Manifest: &pluginpkg.PluginManifest{
						Name:             "hello",
						Version:          "1.0.0",
						ShortDescription: "A hello plugin",
					},
					Dir: "/tmp/plugins/hello",
				},
			},
			wantContains: []string{
				"NAME", "VERSION", "STATUS", "DESCRIPTION", "SOURCE",
				"hello", "1.0.0", "enabled", "A hello plugin", "(local)",
			},
		},
		{
			name: "disabled_plugin",
			plugins: []*pluginpkg.DiscoveredPlugin{
				{
					Manifest: &pluginpkg.PluginManifest{
						Name:    "disabled-plugin",
						Version: "0.5.0",
						Enabled: boolPtr(false),
					},
					Dir: "/tmp/plugins/disabled-plugin",
				},
			},
			wantContains: []string{
				"disabled-plugin", "0.5.0", "disabled",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			rows := buildPluginRows(&cobra.Command{Use: "gol"}, tt.plugins, nil)
			if err := printPluginsTable(&buf, rows); err != nil {
				t.Fatalf("printPluginsTable() error = %v", err)
			}
			output := buf.String()

			for _, want := range tt.wantContains {
				if !bytes.Contains([]byte(output), []byte(want)) {
					t.Errorf("output missing %q\ngot:\n%s", want, output)
				}
			}
		})
	}
}

func TestNewListCmd(t *testing.T) {
	cmd := newListCmd()

	if cmd.Use != "list" {
		t.Errorf("Use = %q, want %q", cmd.Use, "list")
	}
	if cmd.Short == "" {
		t.Error("Short should not be empty")
	}

	jsonFlag := cmd.Flags().Lookup("json")
	if jsonFlag == nil {
		t.Fatal("expected --json flag")
	}
	if jsonFlag.DefValue != "false" {
		t.Errorf("--json default = %q, want %q", jsonFlag.DefValue, "false")
	}
}

func TestListCmd_Execute(t *testing.T) {
	stubDiscoverPlugins(t, func() ([]*pluginpkg.DiscoveredPlugin, error) {
		return nil, nil
	})

	var buf bytes.Buffer
	cmd := newListCmd()
	cmd.SetArgs([]string{})
	cmd.SetOut(&buf)

	if err := cmd.Execute(); err != nil {
		t.Fatalf("cmd.Execute() error = %v", err)
	}

	output := buf.String()
	if !strings.Contains(output, "No plugins installed") {
		t.Errorf("expected 'No plugins installed', got %q", output)
	}
}

func TestListCmd_Execute_JSON(t *testing.T) {
	stubDiscoverPlugins(t, func() ([]*pluginpkg.DiscoveredPlugin, error) {
		return nil, nil
	})

	var buf bytes.Buffer
	cmd := newListCmd()
	cmd.SetArgs([]string{"--json"})
	cmd.SetOut(&buf)

	if err := cmd.Execute(); err != nil {
		t.Fatalf("cmd.Execute() error = %v", err)
	}

	output := buf.String()
	if strings.TrimSpace(output) != "[]" {
		t.Errorf("expected empty JSON array, got %q", output)
	}
}

func TestRunList_EmptyText(t *testing.T) {
	stubDiscoverPlugins(t, func() ([]*pluginpkg.DiscoveredPlugin, error) {
		return nil, nil
	})

	var buf bytes.Buffer
	cmd := &cobra.Command{}
	cmd.SetOut(&buf)

	if err := runList(cmd, false); err != nil {
		t.Fatalf("runList(false) error = %v", err)
	}

	output := buf.String()
	if !strings.Contains(output, "No plugins installed") {
		t.Errorf("expected 'No plugins installed', got %q", output)
	}
}

func TestRunList_Error(t *testing.T) {
	stubDiscoverPlugins(t, func() ([]*pluginpkg.DiscoveredPlugin, error) {
		return nil, fmt.Errorf("discovery failed")
	})

	cmd := &cobra.Command{}
	cmd.SetOut(&bytes.Buffer{})

	err := runList(cmd, false)
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "discovering plugins") {
		t.Errorf("error %q should mention discovering plugins", err.Error())
	}
}

func TestRunList_WithPlugins_Text(t *testing.T) {
	stubDiscoverPlugins(t, func() ([]*pluginpkg.DiscoveredPlugin, error) {
		return []*pluginpkg.DiscoveredPlugin{
			{
				Manifest: &pluginpkg.PluginManifest{
					Name:             "table-test",
					Version:          "1.0.0",
					ShortDescription: "Table plugin",
				},
				Dir: "/tmp/plugins/table-test",
			},
		}, nil
	})

	var buf bytes.Buffer
	cmd := &cobra.Command{}
	cmd.SetOut(&buf)

	if err := runList(cmd, false); err != nil {
		t.Fatalf("runList(false) error = %v", err)
	}

	output := buf.String()
	if !strings.Contains(output, "table-test") {
		t.Errorf("output should contain plugin name, got %q", output)
	}
}

func TestRunList_WithPlugins_JSON(t *testing.T) {
	stubDiscoverPlugins(t, func() ([]*pluginpkg.DiscoveredPlugin, error) {
		return []*pluginpkg.DiscoveredPlugin{
			{
				Manifest: &pluginpkg.PluginManifest{
					Name:             "json-list",
					Version:          "1.0.0",
					ShortDescription: "JSON list plugin",
				},
				Dir: "/tmp/plugins/json-list",
			},
		}, nil
	})

	var buf bytes.Buffer
	cmd := &cobra.Command{}
	cmd.SetOut(&buf)

	if err := runList(cmd, true); err != nil {
		t.Fatalf("runList(true) error = %v", err)
	}

	output := buf.String()
	var entries []pluginEntry
	if err := json.Unmarshal([]byte(output), &entries); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	if len(entries) != 1 {
		t.Errorf("got %d entries, want 1", len(entries))
	}
}

func TestPluginCommand(t *testing.T) {
	tests := []struct {
		name     string
		manifest *pluginpkg.PluginManifest
		want     string
	}{
		{
			name:     "no_parent",
			manifest: &pluginpkg.PluginManifest{Name: "simple"},
			want:     "simple",
		},
		{
			name:     "with_parent",
			manifest: &pluginpkg.PluginManifest{Name: "sub-cmd", Parent: "deploy"},
			want:     "deploy sub-cmd",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := pluginCommand(tt.manifest)
			if got != tt.want {
				t.Errorf("pluginCommand() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestRunList_EmptyJSON(t *testing.T) {
	stubDiscoverPlugins(t, func() ([]*pluginpkg.DiscoveredPlugin, error) {
		return nil, nil
	})

	var buf bytes.Buffer
	cmd := &cobra.Command{}
	cmd.SetOut(&buf)

	if err := runList(cmd, true); err != nil {
		t.Fatalf("runList(true) error = %v", err)
	}

	trimmed := strings.TrimSpace(buf.String())
	if trimmed != "[]" {
		t.Errorf("expected empty JSON array, got %q", trimmed)
	}
}

func TestPrintPluginsJSON(t *testing.T) {
	tests := []struct {
		name    string
		plugins []*pluginpkg.DiscoveredPlugin
		count   int
	}{
		{
			name: "single_plugin",
			plugins: []*pluginpkg.DiscoveredPlugin{
				{
					Manifest: &pluginpkg.PluginManifest{
						Name:             "json-test",
						Version:          "2.0.0",
						ShortDescription: "JSON test plugin",
					},
					Dir: "/tmp/plugins/json-test",
				},
			},
			count: 1,
		},
		{
			name: "multiple_plugins",
			plugins: []*pluginpkg.DiscoveredPlugin{
				{
					Manifest: &pluginpkg.PluginManifest{
						Name:    "alpha",
						Version: "1.0.0",
					},
					Dir: "/tmp/plugins/alpha",
				},
				{
					Manifest: &pluginpkg.PluginManifest{
						Name:    "beta",
						Version: "3.0.0",
						Source: &pluginpkg.SourceInfo{
							Type: "git",
							URL:  "https://example.com/beta.git",
						},
					},
					Dir: "/tmp/plugins/beta",
				},
			},
			count: 2,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			rows := buildPluginRows(&cobra.Command{Use: "gol"}, tt.plugins, nil)
			if err := printPluginsJSON(&buf, rows); err != nil {
				t.Fatalf("printPluginsJSON() error = %v", err)
			}
			output := buf.String()

			var entries []pluginEntry
			if err := json.Unmarshal([]byte(output), &entries); err != nil {
				t.Fatalf("invalid JSON output: %v\ngot:\n%s", err, output)
			}

			if len(entries) != tt.count {
				t.Errorf("got %d entries, want %d", len(entries), tt.count)
			}

			// Verify first plugin fields match input.
			first := entries[0]
			wantName := tt.plugins[0].Manifest.Name
			if first.Name != wantName {
				t.Errorf("Name = %q, want %q", first.Name, wantName)
			}
			wantVersion := tt.plugins[0].Manifest.Version
			if first.Version != wantVersion {
				t.Errorf("Version = %q, want %q", first.Version, wantVersion)
			}

			// Verify sourceType field is present.
			wantType := pluginSourceType(tt.plugins[0].Manifest)
			if first.SourceType != wantType {
				t.Errorf("SourceType = %q, want %q", first.SourceType, wantType)
			}
		})
	}
}
