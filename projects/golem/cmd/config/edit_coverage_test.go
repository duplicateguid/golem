package config

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// TestRunEditor_Executes covers the real runEditor exec path with a benign
// command ("true" ignores its file argument and exits 0), so no seam is needed.
func TestRunEditor_Executes(t *testing.T) {
	if _, err := exec.LookPath("true"); err != nil {
		t.Skip("true binary not available; skipping real-subprocess test")
	}
	tmp := t.TempDir()
	cfgFile := filepath.Join(tmp, "config.yaml")
	if err := os.WriteFile(cfgFile, []byte("auto-update: false\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := runEditor("true", cfgFile); err != nil {
		t.Fatalf("runEditor() error: %v", err)
	}
}
