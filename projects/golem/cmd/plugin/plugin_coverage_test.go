package plugin

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/config"
	pluginpkg "github.com/duplicateguid/golem/projects/golem/internal/plugin"
	"github.com/spf13/cobra"
)

// failingReader always fails, standing in for a closed or broken stdin.
type failingReader struct{}

func (failingReader) Read([]byte) (int, error) {
	return 0, fmt.Errorf("stdin closed")
}

// TestRunRemove_UnreadableStdinDoesNotRemove covers the read-error path in
// confirmRemoval.
//
// `plugin remove` is destructive. The existing table test drives every
// *answer* a user can give, but never the case where the answer cannot be
// read at all. Silently treating an unreadable stdin as consent would delete
// a plugin nobody agreed to delete, so the command must fail loudly and leave
// the plugin on disk.
func TestRunRemove_UnreadableStdinDoesNotRemove(t *testing.T) {
	pluginsDir := setupTestPlugin(t, "unreadable-stdin", true)
	restore := config.OverrideConfigDir(filepath.Dir(pluginsDir))
	t.Cleanup(restore)

	cmd := &cobra.Command{}
	cmd.SetOut(&bytes.Buffer{})
	cmd.SetErr(&bytes.Buffer{})
	cmd.SetIn(failingReader{})

	err := runRemove(cmd, "unreadable-stdin", false)
	if err == nil {
		t.Fatal("expected an error when the confirmation cannot be read")
	}
	if !strings.Contains(err.Error(), "reading confirmation") {
		t.Errorf("unexpected error text: %v", err)
	}

	pluginPath := filepath.Join(pluginsDir, "unreadable-stdin")
	if _, statErr := os.Stat(pluginPath); statErr != nil {
		t.Errorf("plugin must survive an unreadable confirmation, stat err: %v", statErr)
	}
}

// TestConfirmRemoval_ReadErrorIsNotConsent asserts the same property at the
// unit level: a read failure must report (false, err), never (true, nil).
func TestConfirmRemoval_ReadErrorIsNotConsent(t *testing.T) {
	cmd := &cobra.Command{}
	cmd.SetErr(&bytes.Buffer{})
	cmd.SetIn(failingReader{})

	confirmed, err := confirmRemoval(cmd, "any-plugin")
	if err == nil {
		t.Fatal("expected the read failure to be reported")
	}
	if confirmed {
		t.Error("a failed read must never be treated as confirmation")
	}
}

// TestDiscoverPluginsFn_UsesConfiguredPluginDir covers the default body of the
// discoverPluginsFn seam, which every test replaces. It asserts the completion
// source is wired to the configured plugin directory rather than some other
// path.
func TestDiscoverPluginsFn_UsesConfiguredPluginDir(t *testing.T) {
	pluginsDir := setupTestPlugin(t, "wired-plugin", true)
	restore := config.OverrideConfigDir(filepath.Dir(pluginsDir))
	t.Cleanup(restore)

	// Discovery resolves the manifest's command, so the executable must exist.
	binPath := filepath.Join(pluginsDir, "wired-plugin", "wired-plugin")
	if err := os.WriteFile(binPath, []byte("#!/bin/sh\nexit 0\n"), 0755); err != nil {
		t.Fatal(err)
	}

	plugins, err := discoverPluginsFn()
	if err != nil {
		t.Fatalf("discoverPluginsFn() error = %v", err)
	}

	var names []string
	for _, p := range plugins {
		names = append(names, p.Manifest.Name)
	}
	if len(names) != 1 || names[0] != "wired-plugin" {
		t.Errorf("expected the configured plugin dir to be discovered, got %v", names)
	}
}

// TestRunUpdateAll_DiscoveryError asserts that a plugin directory that cannot
// be read is reported rather than silently treated as "no plugins installed",
// which would make `plugin update` claim success while updating nothing.
func TestRunUpdateAll_DiscoveryError(t *testing.T) {
	// A regular file where the plugin directory should be cannot be listed
	// (ENOTDIR) by any uid, unlike a mode-0000 directory, which root reads
	// anyway.
	tmp := t.TempDir()
	pluginsDir := filepath.Join(tmp, "plugins")
	if err := os.WriteFile(pluginsDir, []byte("not a directory"), 0644); err != nil {
		t.Fatal(err)
	}

	restore := config.OverrideConfigDir(tmp)
	t.Cleanup(restore)

	cmd := &cobra.Command{}
	var outBuf bytes.Buffer
	cmd.SetOut(&outBuf)
	cmd.SetErr(&bytes.Buffer{})

	err := runUpdateAll(cmd, pluginpkg.UpdateOpts{})
	if err == nil {
		t.Fatal("expected an unreadable plugin directory to be reported")
	}
	if !strings.Contains(err.Error(), "discovering plugins") {
		t.Errorf("unexpected error text: %v", err)
	}
	if strings.Contains(outBuf.String(), "No plugins installed") {
		t.Error("an unreadable directory must not be reported as an empty one")
	}
}
