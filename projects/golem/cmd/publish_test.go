package cmd

import (
	"testing"
)

func TestPublishCmd_Exists(t *testing.T) {
	if publishCmd == nil {
		t.Error("publishCmd should be defined")
	}
}

func TestPublishCmd_RegisteredUnderRoot(t *testing.T) {
	found := false
	for _, cmd := range rootCmd.Commands() {
		if cmd.Use == "publish" {
			found = true
			break
		}
	}
	if !found {
		t.Error("publishCmd should be registered under rootCmd")
	}
}

func TestPushCmd_NotRegisteredUnderRoot(t *testing.T) {
	for _, cmd := range rootCmd.Commands() {
		if cmd.Use == "push" {
			t.Error("pushCmd should NOT be registered under rootCmd — it has been removed")
		}
	}
}

func TestPublishCmd_HasExpectedSubcommands(t *testing.T) {
	expected := map[string]bool{
		"images": false,
	}

	for _, sub := range publishCmd.Commands() {
		for name := range expected {
			if len(sub.Use) >= len(name) && sub.Use[:len(name)] == name {
				expected[name] = true
			}
		}
	}

	for name, found := range expected {
		if !found {
			t.Errorf("publishCmd should have sub-command %q", name)
		}
	}
}

func TestPublishCmd_SubcommandCount(t *testing.T) {
	subs := publishCmd.Commands()
	if len(subs) == 0 {
		t.Error("publishCmd should have at least one sub-command")
	}
}

func TestPublishCmd_HasShortDescription(t *testing.T) {
	if publishCmd.Short == "" {
		t.Error("publishCmd should have a Short description")
	}
}

func TestPublishCmd_HasLongDescription(t *testing.T) {
	if publishCmd.Long == "" {
		t.Error("publishCmd should have a Long description")
	}
}
