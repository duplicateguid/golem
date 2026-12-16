package config

import (
	"testing"

	"github.com/spf13/cobra"
)

// --- helpers ---------------------------------------------------------------

func newTestCmd() *cobra.Command {
	return NewConfigCmd()
}

func findSubcommand(parent *cobra.Command, name string) *cobra.Command {
	for _, sub := range parent.Commands() {
		if len(sub.Use) >= len(name) && sub.Use[:len(name)] == name {
			return sub
		}
	}
	return nil
}

// --- command tree tests ---------------------------------------------------

func TestConfigCmd_Exists(t *testing.T) {
	cmd := newTestCmd()
	if cmd == nil {
		t.Fatal("NewConfigCmd() returned nil")
	}
}

func TestConfigCmd_UseField(t *testing.T) {
	cmd := newTestCmd()
	if cmd.Use != "config" {
		t.Errorf("Use = %q, want %q", cmd.Use, "config")
	}
}

func TestConfigCmd_HasEditSubcommand(t *testing.T) {
	cmd := newTestCmd()
	edit := findSubcommand(cmd, "edit")
	if edit == nil {
		t.Fatal("edit sub-command not found")
	}
}

func TestConfigCmd_NoGetSubcommand(t *testing.T) {
	cmd := newTestCmd()
	if get := findSubcommand(cmd, "get"); get != nil {
		t.Error("get sub-command should have been removed")
	}
}

func TestConfigCmd_NoSetSubcommand(t *testing.T) {
	cmd := newTestCmd()
	if set := findSubcommand(cmd, "set"); set != nil {
		t.Error("set sub-command should have been removed")
	}
}

func TestConfigCmd_NoRefreshIDPConfigSubcommand(t *testing.T) {
	cmd := newTestCmd()
	if sub := findSubcommand(cmd, "refresh-idp-config"); sub != nil {
		t.Error("refresh-idp-config sub-command should have been removed")
	}
}
