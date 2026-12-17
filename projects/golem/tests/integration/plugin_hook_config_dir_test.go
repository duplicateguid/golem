//go:build integration && linux

package integration

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const (
	hookProbeFile     = "hook-config-dir.txt"
	hookProbePlugin   = "hookprobe"
	hookProbeTimeout  = 2 * time.Minute
	hookProbeManifest = `apiVersion: golem.udit.ca/v2
name: hookprobe
version: 0.1.0
shortDescription: "Records the config directory its install hook runs with"
golemMajor: 1
examples:
    - "golem hookprobe"
command: ./bin/hookprobe
hooks:
    install: printf '%s' "$GOLEM_CONFIG_DIR" > ` + hookProbeFile + `
`
)

// TestPluginInstallHookInheritsFlagConfigDir is the regression test for this:
// --config is read from the host's argv only, so an install hook
// that shells back into golem (every shipped hook is `task build`) only keeps
// the selected directory, and only avoids migrating the real legacy
// configuration, if the host exports it. Unlike TestGoPluginsInstallFromLocalPath
// this selects the directory with --config alone; GOLEM_CONFIG_DIR is removed
// from the environment so the flag is the only source.
func TestPluginInstallHookInheritsFlagConfigDir(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	cfg := filepath.Join(root, "flag-config")
	src := filepath.Join(root, "src")
	for _, dir := range []string{home, src} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(src, "plugin.yaml"), []byte(hookProbeManifest), 0o644); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), hookProbeTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, golemBin, "plugin", "install", src, "--config", cfg)
	cmd.Dir = home
	cmd.Env = append(envWithout(os.Environ(), "GOLEM_CONFIG_DIR"),
		"NO_COLOR=1",
		"HOME="+home,
		"XDG_CONFIG_HOME="+filepath.Join(root, "xdg"),
		"GOLEM_SKIP_PREFLIGHT=1",
	)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("plugin install --config failed: %v\n%s", err, out)
	}

	got, err := os.ReadFile(filepath.Join(cfg, "plugin-store", hookProbePlugin, "0.1.0", hookProbeFile))
	if err != nil {
		t.Fatalf("install hook did not record its config directory: %v", err)
	}
	if string(got) != cfg {
		t.Errorf("hook GOLEM_CONFIG_DIR = %q, want the --config directory %q", got, cfg)
	}
}

// envWithout drops every entry for key, so the child sees none from the
// ambient environment.
func envWithout(env []string, key string) []string {
	out := make([]string, 0, len(env))
	for _, entry := range env {
		if !strings.HasPrefix(entry, key+"=") {
			out = append(out, entry)
		}
	}
	return out
}
