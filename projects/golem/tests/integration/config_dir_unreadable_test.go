//go:build integration && linux

package integration

import (
	"os"
	"path/filepath"
	"testing"
)

// A root run in the golem-runner image leaves a root-owned 0700
// /opt/config/golem; for the next, non-root uid it is neither listable nor
// traversable. Golem must treat it as unusable and fall back to
// ~/.config/golem instead of failing to read the configuration there.
// chmod 0000 on the XDG dir stands in for that layout.
func TestUnreadableDefaultConfigDirFallsBackToHome(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("chmod does not restrict root")
	}
	dir := t.TempDir()
	xdg := filepath.Join(dir, "xdg")
	locked := filepath.Join(xdg, "golem")
	if err := os.MkdirAll(locked, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(locked, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o700) })

	// Only a command that writes the config creates the fallback.
	out, exitCode := runGolemEnv(t, dir, []string{
		"XDG_CONFIG_HOME=" + xdg,
		"GOLEM_CONFIG_DIR=",
		"EDITOR=true",
	}, "config", "edit")
	if exitCode != 0 {
		t.Fatalf("exit code = %d, want 0:\n%s", exitCode, out)
	}
	if _, err := os.Stat(filepath.Join(dir, ".config", "golem", "config.yaml")); err != nil {
		t.Errorf("config not seeded in the ~/.config/golem fallback: %v\n%s", err, out)
	}
}
