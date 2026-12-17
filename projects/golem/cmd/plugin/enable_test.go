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

func TestNewEnableCmd(t *testing.T) {
	cmd := newEnableCmd()

	if cmd.Use != "enable <name>" {
		t.Errorf("Use = %q, want %q", cmd.Use, "enable <name>")
	}
	if cmd.Short == "" {
		t.Error("Short should not be empty")
	}
	if cmd.Args == nil {
		t.Fatal("Args should not be nil")
	}
}

func TestEnableCmd_Execute(t *testing.T) {
	pluginDir := setupTestPlugin(t, "cmd-enable", false)
	restore := config.OverrideConfigDir(filepath.Dir(pluginDir))
	t.Cleanup(restore)

	cmd := newEnableCmd()
	cmd.SetArgs([]string{"cmd-enable"})
	// Suppress output during test.
	cmd.SetOut(&bytes.Buffer{})

	if err := cmd.Execute(); err != nil {
		t.Fatalf("cmd.Execute() error = %v", err)
	}

	m := readTestManifest(t, pluginDir, "cmd-enable")
	if !m.IsEnabled() {
		t.Error("plugin should be enabled after command execution")
	}
}

func TestRunEnable_Success(t *testing.T) {
	pluginDir := setupTestPlugin(t, "my-plugin", false)
	restore := config.OverrideConfigDir(filepath.Dir(pluginDir))
	t.Cleanup(restore)

	cmd := &cobra.Command{}
	var buf bytes.Buffer
	cmd.SetOut(&buf)

	if err := runEnable(cmd, "my-plugin"); err != nil {
		t.Fatalf("runEnable() error = %v", err)
	}

	output := buf.String()
	if !strings.Contains(output, "my-plugin") {
		t.Errorf("output %q should contain plugin name", output)
	}
	if !strings.Contains(output, "enabled") {
		t.Errorf("output %q should contain 'enabled'", output)
	}

	// Verify plugin.yaml was updated.
	m := readTestManifest(t, pluginDir, "my-plugin")
	if !m.IsEnabled() {
		t.Error("plugin should be enabled after runEnable")
	}
}

func TestRunEnable_NonexistentPlugin(t *testing.T) {
	tmp := t.TempDir()
	restore := config.OverrideConfigDir(tmp)
	t.Cleanup(restore)

	cmd := &cobra.Command{}
	cmd.SetOut(&bytes.Buffer{})

	err := runEnable(cmd, "no-such-plugin")
	if err == nil {
		t.Fatal("expected error for nonexistent plugin")
	}
	if !strings.Contains(err.Error(), "no-such-plugin") {
		t.Errorf("error %q should mention plugin name", err.Error())
	}
}

// setupTestPlugin creates a plugin directory with a valid plugin.yaml inside
// t.TempDir()/plugins/<name>. Returns the plugins directory path.
func setupTestPlugin(t *testing.T, name string, enabled bool) string {
	t.Helper()
	tmp := t.TempDir()
	pluginsDir := filepath.Join(tmp, "plugins")
	pluginDir := filepath.Join(pluginsDir, name)
	if err := os.MkdirAll(pluginDir, 0755); err != nil {
		t.Fatalf("creating plugin dir: %v", err)
	}

	manifest := &pluginpkg.PluginManifest{
		APIVersion:       "golem.udit.ca/v2",
		GolemMajor:       5,
		Name:             name,
		Version:          "1.0.0",
		ShortDescription: "Test plugin",
		Command:          name,
		Enabled:          boolPtr(enabled),
		Examples:         []string{"gol " + name},
	}

	manifestPath := filepath.Join(pluginDir, pluginpkg.ManifestFileName)
	if err := pluginpkg.WriteManifest(manifestPath, manifest); err != nil {
		t.Fatalf("writing manifest: %v", err)
	}

	return pluginsDir
}

// readTestManifest reads back the plugin manifest from the plugins directory.
func readTestManifest(t *testing.T, pluginsDir, name string) *pluginpkg.PluginManifest {
	t.Helper()
	dir := installedDirOf(pluginsDir, name)
	if dir == "" {
		t.Fatalf("%s is not installed in %s", name, pluginsDir)
	}
	m, err := pluginpkg.ParseManifest(filepath.Join(dir, pluginpkg.ManifestFileName))
	if err != nil {
		t.Fatalf("reading manifest: %v", err)
	}
	return m
}

// installedDirOf is the store directory of the active version of name, which
// a legacy fixture is migrated into; "" when name is not installed. A copy
// that cannot be loaded still has one.
func installedDirOf(pluginsDir, name string) string {
	l, _ := pluginpkg.LocateIn(pluginsDir, name)
	if l.Version == "" {
		return ""
	}
	return l.Dir
}
