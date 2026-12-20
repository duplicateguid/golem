package main

import (
	"strings"
	"testing"
)

// TestLockedWorkspace_OffersSyncForAMissingPlugin: a plugin the lock names and
// the store does not hold is a row whose lock status is "missing"; the sync
// key must still offer to sync its workspace.
func TestLockedWorkspace_OffersSyncForAMissingPlugin(t *testing.T) {
	const ws = "/home/u/src/app"
	ghost := PluginItem{Name: "ghost", Facts: Facts{Lock: Lock{Status: "missing", Workspace: ws, Version: "1.0.0"}}}
	plain := PluginItem{Name: "plain", Facts: Facts{Lock: Lock{Status: lockUnlocked}}}

	got := lockedWorkspace([]PluginItem{plain, ghost}, nil)
	if len(got) != 1 || got[0].name != ws {
		t.Fatalf("targets = %+v, want the workspace", got)
	}
	if len(got[0].notes) != 1 || !strings.Contains(got[0].notes[0], "ghost locked 1.0.0 (missing)") {
		t.Errorf("notes = %v", got[0].notes)
	}
	if got := lockedWorkspace([]PluginItem{plain}, nil); got != nil {
		t.Errorf("targets = %+v, want none outside a workspace", got)
	}
}
