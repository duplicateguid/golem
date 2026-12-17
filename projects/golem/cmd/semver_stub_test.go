package cmd

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/semverplugin"
)

// installStandInSemver installs a stand-in semver plugin reporting version
// under a new plugin directory and returns that directory.
func installStandInSemver(t *testing.T, version string) string {
	t.Helper()
	pluginDir := t.TempDir()
	root := filepath.Join(pluginDir, semverplugin.PluginName)
	if err := os.MkdirAll(filepath.Join(root, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := "apiVersion: golem.udit.ca/v2\nname: " + semverplugin.PluginName +
		"\nversion: " + version + "\ngolemMajor: 1\nshortDescription: stand-in semver plugin\n" +
		"examples:\n  - gol semver repo-version\ncommand: ./bin/golem-semver\n"
	if err := os.WriteFile(filepath.Join(root, "plugin.yaml"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "bin", "golem-semver"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return pluginDir
}
