package plugin

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestSetEnabled_ErrorPaths covers SetEnabled's structural error branches:
// unparseable YAML, an empty document, and a non-mapping root.
func TestSetEnabled_ErrorPaths(t *testing.T) {
	tests := []struct {
		name    string
		content string
		wantSub string
	}{
		// The plugin is left behind by the migration (§7.6 step 2a), with the
		// reason it gave.
		{"invalid yaml", "name: [unterminated\n", "parsing manifest"},
		{"empty document", "", "missing required field: apiVersion"},
		{"non-mapping root", "- just\n- a\n- list\n", "cannot unmarshal !!seq"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			pluginDir := t.TempDir()
			name := "plg"
			dir := filepath.Join(pluginDir, name)
			if err := os.MkdirAll(dir, 0755); err != nil {
				t.Fatalf("creating plugin dir: %v", err)
			}
			if err := os.WriteFile(filepath.Join(dir, ManifestFileName), []byte(tc.content), 0644); err != nil {
				t.Fatalf("writing manifest: %v", err)
			}

			err := SetEnabled(pluginDir, name, false)
			if err == nil {
				t.Fatalf("expected error for %s, got nil", tc.name)
			}
			if !strings.Contains(err.Error(), tc.wantSub) {
				t.Errorf("error %q should contain %q", err.Error(), tc.wantSub)
			}
		})
	}
}

// TestSetEnabled_ReadError covers the read failure when the manifest is absent.
func TestSetEnabled_ReadError(t *testing.T) {
	pluginDir := t.TempDir()
	err := SetEnabled(pluginDir, "does-not-exist", true)
	if err == nil {
		t.Fatal("expected error for missing manifest, got nil")
	}
	if !strings.Contains(err.Error(), "reading plugin") {
		t.Errorf("error %q should contain 'reading plugin'", err.Error())
	}
}
