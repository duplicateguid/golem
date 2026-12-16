package plugin

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/config"
	"github.com/spf13/cobra"
)

func TestNewRemoveCmd(t *testing.T) {
	cmd := newRemoveCmd()

	if cmd.Use != "remove <name>" {
		t.Errorf("Use = %q, want %q", cmd.Use, "remove <name>")
	}
	if cmd.Short == "" {
		t.Error("Short should not be empty")
	}
	if cmd.Args == nil {
		t.Fatal("Args should not be nil")
	}

	// Verify --yes flag exists.
	yesFlag := cmd.Flags().Lookup("yes")
	if yesFlag == nil {
		t.Fatal("expected --yes flag")
	}
	if yesFlag.DefValue != "false" {
		t.Errorf("--yes default = %q, want %q", yesFlag.DefValue, "false")
	}
}

func TestRemoveCmd_Execute_WithYes(t *testing.T) {
	pluginDir := setupTestPlugin(t, "cmd-rm", true)
	restore := config.OverrideConfigDir(filepath.Dir(pluginDir))
	t.Cleanup(restore)

	cmd := newRemoveCmd()
	cmd.SetArgs([]string{"cmd-rm", "--yes"})
	var buf bytes.Buffer
	cmd.SetOut(&buf)

	if err := cmd.Execute(); err != nil {
		t.Fatalf("cmd.Execute() error = %v", err)
	}

	pluginPath := filepath.Join(pluginDir, "cmd-rm")
	if _, statErr := os.Stat(pluginPath); !os.IsNotExist(statErr) {
		t.Error("plugin directory should not exist after remove command")
	}
}

func TestRunRemove_WithYes_Success(t *testing.T) {
	pluginDir := setupTestPlugin(t, "rm-plugin", true)
	restore := config.OverrideConfigDir(filepath.Dir(pluginDir))
	t.Cleanup(restore)

	cmd := &cobra.Command{}
	var buf bytes.Buffer
	cmd.SetOut(&buf)

	if err := runRemove(cmd, "rm-plugin", true); err != nil {
		t.Fatalf("runRemove() error = %v", err)
	}

	if !strings.Contains(buf.String(), "rm-plugin") {
		t.Errorf("output %q should contain plugin name", buf.String())
	}
	if !strings.Contains(buf.String(), "removed") {
		t.Errorf("output %q should contain 'removed'", buf.String())
	}

	// Verify plugin directory was deleted.
	pluginPath := filepath.Join(pluginDir, "rm-plugin")
	if _, err := os.Stat(pluginPath); !os.IsNotExist(err) {
		t.Errorf("plugin directory should not exist after remove, stat err = %v", err)
	}
}

func TestRunRemove_WithYes_NonexistentPlugin(t *testing.T) {
	tmp := t.TempDir()
	restore := config.OverrideConfigDir(tmp)
	t.Cleanup(restore)

	cmd := &cobra.Command{}
	cmd.SetOut(&bytes.Buffer{})

	err := runRemove(cmd, "nonexistent", true)
	if err == nil {
		t.Fatal("expected error for nonexistent plugin")
	}
	if !strings.Contains(err.Error(), "nonexistent") {
		t.Errorf("error %q should mention plugin name", err.Error())
	}
}

func TestRunRemove_WithoutYes_Declined(t *testing.T) {
	pluginDir := setupTestPlugin(t, "keep-plugin", true)
	restore := config.OverrideConfigDir(filepath.Dir(pluginDir))
	t.Cleanup(restore)

	cmd := &cobra.Command{}
	var errBuf bytes.Buffer
	cmd.SetOut(&bytes.Buffer{})
	cmd.SetErr(&errBuf)
	cmd.SetIn(strings.NewReader("n\n"))

	if err := runRemove(cmd, "keep-plugin", false); err != nil {
		t.Fatalf("runRemove() error = %v", err)
	}

	if !strings.Contains(errBuf.String(), "Aborted") {
		t.Errorf("stderr %q should contain 'Aborted'", errBuf.String())
	}

	// Plugin should still exist.
	pluginPath := filepath.Join(pluginDir, "keep-plugin")
	if _, statErr := os.Stat(pluginPath); statErr != nil {
		t.Errorf("plugin directory should still exist after decline, err = %v", statErr)
	}
}

func TestRunRemove_WithoutYes_Confirmed(t *testing.T) {
	pluginDir := setupTestPlugin(t, "confirm-rm", true)
	restore := config.OverrideConfigDir(filepath.Dir(pluginDir))
	t.Cleanup(restore)

	cmd := &cobra.Command{}
	var outBuf bytes.Buffer
	cmd.SetOut(&outBuf)
	cmd.SetErr(&bytes.Buffer{})
	cmd.SetIn(strings.NewReader("y\n"))

	if err := runRemove(cmd, "confirm-rm", false); err != nil {
		t.Fatalf("runRemove() error = %v", err)
	}

	if !strings.Contains(outBuf.String(), "removed") {
		t.Errorf("output %q should contain 'removed'", outBuf.String())
	}

	// Verify plugin directory was deleted.
	pluginPath := filepath.Join(pluginDir, "confirm-rm")
	if _, statErr := os.Stat(pluginPath); !os.IsNotExist(statErr) {
		t.Errorf("plugin directory should not exist after confirmed remove")
	}
}

func TestConfirmRemoval(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  bool
	}{
		{name: "yes_lowercase", input: "y\n", want: true},
		{name: "yes_uppercase", input: "Y\n", want: true},
		{name: "yes_full", input: "yes\n", want: true},
		{name: "no", input: "n\n", want: false},
		{name: "empty", input: "\n", want: false},
		{name: "other_input", input: "maybe\n", want: false},
		{name: "eof_no_newline", input: "", want: false},
		{name: "eof_with_yes", input: "y", want: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cmd := &cobra.Command{}
			var errBuf bytes.Buffer
			cmd.SetErr(&errBuf)
			cmd.SetIn(strings.NewReader(tt.input))

			got, cErr := confirmRemoval(cmd, "test-plugin")
			if cErr != nil {
				t.Fatalf("confirmRemoval() error = %v", cErr)
			}
			if got != tt.want {
				t.Errorf("confirmRemoval() = %v, want %v", got, tt.want)
			}

			// Verify prompt was shown.
			if !strings.Contains(errBuf.String(), "test-plugin") {
				t.Errorf("prompt %q should contain plugin name", errBuf.String())
			}
		})
	}
}
