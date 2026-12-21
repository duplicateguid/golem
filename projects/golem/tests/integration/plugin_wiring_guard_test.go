//go:build integration && linux

package integration

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestPluginReadmesDocumentRealCommands covers what plugin READMEs tell users.
func TestPluginReadmesDocumentRealCommands(t *testing.T) {
	t.Run("README paths do not claim XDG defaults", func(t *testing.T) {
		for _, readme := range pluginReadmes(t) {
			data, err := os.ReadFile(readme)
			if err != nil {
				t.Fatalf("read %s: %v", readme, err)
			}
			for _, stale := range []string{
				"${XDG_CONFIG_HOME:-$HOME/.config}/golem/plugins",
				"~/.config/golem/plugins",
			} {
				if strings.Contains(string(data), stale) {
					t.Errorf("%s documents unsupported default plugin path %q",
						filepath.Base(filepath.Dir(readme)), stale)
				}
			}
		}
	})
}

// pluginReadmes returns every plugin README in the repository, so a new plugin
// cannot reintroduce the wrong install path unnoticed.
func pluginReadmes(t *testing.T) []string {
	t.Helper()

	pattern := filepath.Join(repoRootForPlugins(t), "projects", "golem-*", "README.md")
	matches, err := filepath.Glob(pattern)
	if err != nil {
		t.Fatalf("glob %s: %v", pattern, err)
	}
	// Four plugin READMEs exist today (cluster, plugin-manager, report,
	// tools). Fail rather than pass over an empty glob.
	if len(matches) < 4 {
		t.Fatalf("found %d plugin READMEs at %s; expected at least 4. A glob that "+
			"matches nothing makes this guard pass unconditionally.",
			len(matches), pattern)
	}
	return matches
}
