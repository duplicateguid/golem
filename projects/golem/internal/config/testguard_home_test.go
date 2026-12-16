package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestGuard_HomeFallback: the ~/.config/golem fallback must be guarded like the
// primary directory, and nothing may be created there.
func TestGuard_HomeFallback(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	blocker := filepath.Join(root, "tmp", "file")
	if err := os.MkdirAll(filepath.Dir(blocker), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(blocker, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	unusable := filepath.Join(blocker, xdgDirName)
	oldRoot, oldGoos, oldDir := tempRootFn, goosFn, configDir
	t.Cleanup(func() { tempRootFn, goosFn, configDir = oldRoot, oldGoos, oldDir })
	tempRootFn = func() string { return filepath.Dir(blocker) }
	goosFn = func() string { return "linux" }
	t.Setenv(envHome, home)
	t.Setenv(EnvConfigDir, "")

	tests := []struct {
		name string
		call func()
	}{
		{name: "withUsableFallback", call: func() { withUsableFallback(unusable) }},
		{name: "ensureConfigDir", call: func() { configDir = unusable; _ = ensureConfigDir() }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			defer func() {
				msg, _ := recover().(string)
				if !strings.Contains(msg, "gol test isolation") || !strings.Contains(msg, "RunIsolated") {
					t.Errorf("panic = %q, want the isolation guard naming RunIsolated", msg)
				}
				if _, err := os.Lstat(home); err == nil {
					t.Error("the fallback was created outside the temp dir")
				}
			}()
			tt.call()
		})
	}
}
