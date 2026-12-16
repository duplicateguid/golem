package plugin

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/config"
	"github.com/spf13/cobra"
)

func TestNewDisableCmd(t *testing.T) {
	cmd := newDisableCmd()

	if cmd.Use != "disable <name>" {
		t.Errorf("Use = %q, want %q", cmd.Use, "disable <name>")
	}
	if cmd.Short == "" {
		t.Error("Short should not be empty")
	}
	if cmd.Args == nil {
		t.Fatal("Args should not be nil")
	}
}

func TestDisableCmd_Execute(t *testing.T) {
	pluginDir := setupTestPlugin(t, "cmd-disable", true)
	restore := config.OverrideConfigDir(filepath.Dir(pluginDir))
	t.Cleanup(restore)

	cmd := newDisableCmd()
	cmd.SetArgs([]string{"cmd-disable"})
	cmd.SetOut(&bytes.Buffer{})

	if err := cmd.Execute(); err != nil {
		t.Fatalf("cmd.Execute() error = %v", err)
	}

	m := readTestManifest(t, pluginDir, "cmd-disable")
	if m.IsEnabled() {
		t.Error("plugin should be disabled after command execution")
	}
}

func TestRunDisable_Success(t *testing.T) {
	pluginDir := setupTestPlugin(t, "dis-plugin", true)
	restore := config.OverrideConfigDir(filepath.Dir(pluginDir))
	t.Cleanup(restore)

	cmd := &cobra.Command{}
	var buf bytes.Buffer
	cmd.SetOut(&buf)

	if err := runDisable(cmd, "dis-plugin"); err != nil {
		t.Fatalf("runDisable() error = %v", err)
	}

	output := buf.String()
	if !strings.Contains(output, "dis-plugin") {
		t.Errorf("output %q should contain plugin name", output)
	}
	if !strings.Contains(output, "disabled") {
		t.Errorf("output %q should contain 'disabled'", output)
	}

	// Verify plugin.yaml was updated.
	m := readTestManifest(t, pluginDir, "dis-plugin")
	if m.IsEnabled() {
		t.Error("plugin should be disabled after runDisable")
	}
}

func TestRunDisable_NonexistentPlugin(t *testing.T) {
	tmp := t.TempDir()
	restore := config.OverrideConfigDir(tmp)
	t.Cleanup(restore)

	cmd := &cobra.Command{}
	cmd.SetOut(&bytes.Buffer{})

	err := runDisable(cmd, "ghost-plugin")
	if err == nil {
		t.Fatal("expected error for nonexistent plugin")
	}
	if !strings.Contains(err.Error(), "ghost-plugin") {
		t.Errorf("error %q should mention plugin name", err.Error())
	}
}
