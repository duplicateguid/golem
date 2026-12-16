package cmd

import (
	"testing"
)

func TestDeployCmd_Exists(t *testing.T) {
	if deployCmd == nil {
		t.Error("deployCmd should be defined")
	}
}

func TestDeployCmd_RegisteredUnderRoot(t *testing.T) {
	found := false
	for _, cmd := range rootCmd.Commands() {
		if cmd.Use == "deploy" {
			found = true
			break
		}
	}
	if !found {
		t.Error("deployCmd should be registered under rootCmd")
	}
}

func TestDeployCmd_HasExpectedSubcommands(t *testing.T) {
	expected := map[string]bool{
		"images":    false,
		"charts":    false,
		"s3-assets": false,
	}

	for _, sub := range deployCmd.Commands() {
		for name := range expected {
			if len(sub.Use) >= len(name) && sub.Use[:len(name)] == name {
				expected[name] = true
			}
		}
	}

	for name, found := range expected {
		if !found {
			t.Errorf("deployCmd should have sub-command %q", name)
		}
	}
}

func TestDeployCmd_SubcommandCount(t *testing.T) {
	subs := deployCmd.Commands()
	if len(subs) == 0 {
		t.Error("deployCmd should have at least one sub-command")
	}
}

func TestDeployCmd_HasShortDescription(t *testing.T) {
	if deployCmd.Short == "" {
		t.Error("deployCmd should have a Short description")
	}
}

func TestDeployCmd_HasLongDescription(t *testing.T) {
	if deployCmd.Long == "" {
		t.Error("deployCmd should have a Long description")
	}
}
