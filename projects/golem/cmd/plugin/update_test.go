package plugin

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/config"
	pluginpkg "github.com/duplicateguid/golem/projects/golem/internal/plugin"
	"github.com/spf13/cobra"
)

func TestNewUpdateCmd(t *testing.T) {
	cmd := newUpdateCmd(func() string { return "" })

	if cmd.Use != "update [name]" {
		t.Errorf("Use = %q, want %q", cmd.Use, "update [name]")
	}
	if cmd.Short == "" {
		t.Error("Short should not be empty")
	}
	if cmd.Long == "" {
		t.Error("Long should not be empty")
	}
	if cmd.Args == nil {
		t.Fatal("Args should not be nil")
	}
}

func TestUpdateCmd_Execute_Single_NonexistentPlugin(t *testing.T) {
	tmp := t.TempDir()
	restore := config.OverrideConfigDir(tmp)
	t.Cleanup(restore)

	cmd := newUpdateCmd(func() string { return "" })
	cmd.SetArgs([]string{"no-such-plugin"})
	cmd.SetOut(&bytes.Buffer{})
	cmd.SilenceUsage = true
	cmd.SilenceErrors = true

	err := cmd.Execute()
	if err == nil {
		t.Fatal("expected error for nonexistent plugin")
	}
}

func TestUpdateCmd_Execute_All_NoPlugins(t *testing.T) {
	tmp := t.TempDir()
	// Create empty plugins directory.
	if mkErr := os.MkdirAll(filepath.Join(tmp, "plugins"), 0755); mkErr != nil {
		t.Fatalf("creating plugins dir: %v", mkErr)
	}
	restore := config.OverrideConfigDir(tmp)
	t.Cleanup(restore)

	cmd := newUpdateCmd(func() string { return "" })
	cmd.SetArgs([]string{})
	var buf bytes.Buffer
	cmd.SetOut(&buf)

	if err := cmd.Execute(); err != nil {
		t.Fatalf("cmd.Execute() error = %v", err)
	}

	if !strings.Contains(buf.String(), "No plugins installed") {
		t.Errorf("expected 'No plugins installed', got %q", buf.String())
	}
}

func TestRunUpdateAll_NoPlugins(t *testing.T) {
	tmp := t.TempDir()
	if mkErr := os.MkdirAll(filepath.Join(tmp, "plugins"), 0755); mkErr != nil {
		t.Fatalf("creating plugins dir: %v", mkErr)
	}
	restore := config.OverrideConfigDir(tmp)
	t.Cleanup(restore)

	cmd := &cobra.Command{}
	var buf bytes.Buffer
	cmd.SetOut(&buf)

	if err := runUpdateAll(cmd, pluginpkg.UpdateOpts{}); err != nil {
		t.Fatalf("runUpdateAll() error = %v", err)
	}

	if !strings.Contains(buf.String(), "No plugins installed") {
		t.Errorf("expected 'No plugins installed', got %q", buf.String())
	}
}

// createTestPluginDir sets up a minimal valid plugin in pluginsDir/name with
// an executable stub and a plugin.yaml manifest. It returns the plugin directory path.
func createTestPluginDir(t *testing.T, pluginsDir, name string) string {
	t.Helper()
	pluginDir := filepath.Join(pluginsDir, name)
	if err := os.MkdirAll(pluginDir, 0755); err != nil {
		t.Fatalf("creating plugin dir: %v", err)
	}

	manifest := []byte("apiVersion: golem.udit.ca/v2\ngolemMajor: 1\nname: " + name +
		"\nversion: 1.0.0\nshortDescription: Test plugin\ncommand: " + name +
		"\nexamples:\n  - \"gol " + name + "\"\n")
	if err := os.WriteFile(filepath.Join(pluginDir, "plugin.yaml"), manifest, 0644); err != nil {
		t.Fatalf("writing plugin.yaml: %v", err)
	}

	if err := os.WriteFile(filepath.Join(pluginDir, name), []byte("#!/bin/sh\nexit 0\n"), 0755); err != nil {
		t.Fatalf("writing binary: %v", err)
	}

	return pluginDir
}

func TestRunUpdateSingle_Success(t *testing.T) {
	tmp := t.TempDir()
	pluginsDir := filepath.Join(tmp, "plugins")
	createTestPluginDir(t, pluginsDir, "my-plugin")

	restore := config.OverrideConfigDir(tmp)
	t.Cleanup(restore)

	cmd := &cobra.Command{}
	var buf bytes.Buffer
	cmd.SetOut(&buf)

	if err := runUpdateSingle(cmd, "my-plugin", pluginpkg.UpdateOpts{}); err != nil {
		t.Fatalf("runUpdateSingle() error = %v", err)
	}

	if !strings.Contains(buf.String(), "my-plugin") {
		t.Errorf("expected output to contain plugin name, got %q", buf.String())
	}
	if !strings.Contains(buf.String(), "skipped") {
		t.Errorf("expected output to contain 'skipped' (no source), got %q", buf.String())
	}
}

func TestRunUpdateAll_WithSuccessfulPlugins(t *testing.T) {
	tmp := t.TempDir()
	pluginsDir := filepath.Join(tmp, "plugins")
	createTestPluginDir(t, pluginsDir, "alpha-plugin")
	createTestPluginDir(t, pluginsDir, "beta-plugin")

	restore := config.OverrideConfigDir(tmp)
	t.Cleanup(restore)

	cmd := &cobra.Command{}
	var buf bytes.Buffer
	cmd.SetOut(&buf)

	if err := runUpdateAll(cmd, pluginpkg.UpdateOpts{}); err != nil {
		t.Fatalf("runUpdateAll() error = %v", err)
	}

	out := buf.String()
	if !strings.Contains(out, "alpha-plugin") {
		t.Errorf("expected output to contain 'alpha-plugin', got %q", out)
	}
	if !strings.Contains(out, "beta-plugin") {
		t.Errorf("expected output to contain 'beta-plugin', got %q", out)
	}
	if !strings.Contains(out, "skipped") {
		t.Errorf("expected output to contain 'skipped', got %q", out)
	}
}

func TestRunUpdateAll_WithErrors(t *testing.T) {
	tmp := t.TempDir()
	pluginsDir := filepath.Join(tmp, "plugins")

	// Create a valid plugin that will succeed (no source → skipped).
	createTestPluginDir(t, pluginsDir, "good-plugin")

	// Create a plugin whose manifest references a git source so Update()
	// will fail (no actual git repo on disk).
	badDir := createTestPluginDir(t, pluginsDir, "bad-plugin")
	manifest := []byte("apiVersion: golem.udit.ca/v2\ngolemMajor: 1\nname: bad-plugin" +
		"\nversion: 1.0.0\nshortDescription: Bad plugin\ncommand: bad-plugin" +
		"\nexamples:\n  - \"golem bad-plugin\"" +
		"\nsource:\n  type: git\n  url: https://example.com/fake.git\n")
	if err := os.WriteFile(filepath.Join(badDir, "plugin.yaml"), manifest, 0644); err != nil {
		t.Fatalf("writing bad plugin.yaml: %v", err)
	}

	restore := config.OverrideConfigDir(tmp)
	t.Cleanup(restore)

	cmd := &cobra.Command{}
	var stdout, stderr bytes.Buffer
	cmd.SetOut(&stdout)
	cmd.SetErr(&stderr)

	err := runUpdateAll(cmd, pluginpkg.UpdateOpts{})
	if err == nil {
		t.Fatal("expected error when a plugin fails to update")
	}
	if !strings.Contains(err.Error(), "one or more plugins failed to update") {
		t.Errorf("unexpected error message: %v", err)
	}
	if !strings.Contains(stderr.String(), "bad-plugin") {
		t.Errorf("expected stderr to mention 'bad-plugin', got %q", stderr.String())
	}
	// The good plugin should still appear in stdout.
	if !strings.Contains(stdout.String(), "good-plugin") {
		t.Errorf("expected stdout to mention 'good-plugin', got %q", stdout.String())
	}
}

func TestUpdateCmd_Execute_Single_Success(t *testing.T) {
	tmp := t.TempDir()
	pluginsDir := filepath.Join(tmp, "plugins")
	createTestPluginDir(t, pluginsDir, "exec-plugin")

	restore := config.OverrideConfigDir(tmp)
	t.Cleanup(restore)

	cmd := newUpdateCmd(func() string { return "" })
	cmd.SetArgs([]string{"exec-plugin"})
	var buf bytes.Buffer
	cmd.SetOut(&buf)
	cmd.SilenceUsage = true
	cmd.SilenceErrors = true

	if err := cmd.Execute(); err != nil {
		t.Fatalf("cmd.Execute() error = %v", err)
	}

	if !strings.Contains(buf.String(), "exec-plugin") {
		t.Errorf("expected output to contain 'exec-plugin', got %q", buf.String())
	}
}

func TestPrintUpdateResult(t *testing.T) {
	tests := []struct {
		name         string
		result       *pluginpkg.UpdateResult
		wantContains string
	}{
		{
			name:         "skipped",
			result:       &pluginpkg.UpdateResult{Name: "foo", Skipped: true},
			wantContains: "skipped",
		},
		{
			name:         "up_to_date",
			result:       &pluginpkg.UpdateResult{Name: "foo", UpToDate: true, OldVersion: "1.0.0"},
			wantContains: "up-to-date",
		},
		{
			name:         "updated",
			result:       &pluginpkg.UpdateResult{Name: "bar", OldVersion: "1.0.0", NewVersion: "2.0.0"},
			wantContains: "updated",
		},
		{
			// An accepted asset change must be reported with both digests,
			// even at an unchanged version: it is the only trace the user gets
			// of which bytes replaced which.
			name: "accepted_asset_change",
			result: &pluginpkg.UpdateResult{
				Name: "baz", OldVersion: "1.0.0", NewVersion: "1.0.0",
				AssetChanged: true, PreviousSHA256: "aaaa", NewSHA256: "bbbb",
			},
			wantContains: "changed release asset (sha256 aaaa → bbbb)",
		},
		{
			// A rename within the release keeps its bytes, so the digests
			// alone would read as "nothing changed"; the URLs say what did.
			name: "accepted_asset_rename",
			result: &pluginpkg.UpdateResult{
				Name: "baz", OldVersion: "1.0.0", NewVersion: "1.0.0",
				AssetChanged: true, PreviousSHA256: "aaaa", NewSHA256: "aaaa",
				PreviousAssetURL: "https://x/releases/download/v1/a.tar.gz",
				NewAssetURL:      "https://x/releases/download/v1/b.tar.gz",
			},
			wantContains: "(sha256 aaaa → aaaa; asset https://x/releases/download/v1/a.tar.gz → " +
				"https://x/releases/download/v1/b.tar.gz)",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			printUpdateResult(&buf, tt.result)

			if !strings.Contains(buf.String(), tt.wantContains) {
				t.Errorf("output %q does not contain %q", buf.String(), tt.wantContains)
			}

			if !strings.Contains(buf.String(), tt.result.Name) {
				t.Errorf("output %q does not contain plugin name %q", buf.String(), tt.result.Name)
			}
		})
	}
}

// TestUpdateCmd_AcceptAssetChangeRequiresName asserts the escape hatch for a
// changed release asset cannot be applied to every plugin at once. Accepting
// a change is a judgement about one plugin's re-release; accepting them all
// would disable the check rather than make an exception to it.
func TestUpdateCmd_AcceptAssetChangeRequiresName(t *testing.T) {
	tmp := t.TempDir()
	restore := config.OverrideConfigDir(tmp)
	t.Cleanup(restore)

	cmd := newUpdateCmd(func() string { return "" })
	cmd.SetArgs([]string{"--accept-asset-change"})
	cmd.SetOut(&bytes.Buffer{})
	cmd.SilenceUsage = true
	cmd.SilenceErrors = true

	err := cmd.Execute()
	if err == nil {
		t.Fatal("Execute() = nil, want --accept-asset-change without a plugin name refused")
	}
	if !strings.Contains(err.Error(), "must name the plugin") {
		t.Errorf("Execute() error = %q, want it to ask for a plugin name", err)
	}
}
