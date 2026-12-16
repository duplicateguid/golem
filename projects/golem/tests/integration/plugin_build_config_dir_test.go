//go:build integration && linux

package integration

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

const (
	buildProbeFile    = "build-config-dir.txt"
	buildProbeTimeout = 2 * time.Minute
	buildProbeName    = "buildprobe"
	buildProbeTask    = `version: '3'
tasks:
  build:
    cmds:
      - printf '%s' "$GOLEM_CONFIG_DIR" > ` + buildProbeFile + `
`
	buildProbeManifest = `apiVersion: golem.udit.ca/v2
name: buildprobe
version: 0.0.0
shortDescription: "Records the config directory its build task runs with"
golemMajor: 1
examples:
    - "golem buildprobe"
command: ./bin/buildprobe
`
)

// TestPluginBuildTaskInheritsFlagConfigDir is the regression test for
// the plugin build path: --config is read from the host's argv only, so the
// Taskfile's own golem only keeps the selected directory if the host exports
// it. GOLEM_CONFIG_DIR is removed from the environment so the flag is the only
// source.
func TestPluginBuildTaskInheritsFlagConfigDir(t *testing.T) {
	if _, err := exec.LookPath("task"); err != nil {
		t.Fatalf("Task is required to run a plugin build task: %v", err)
	}
	root := t.TempDir()
	home := filepath.Join(root, "home")
	cfg := filepath.Join(root, "flag-config")
	project := filepath.Join(root, "projects", "golem-"+buildProbeName)
	for _, dir := range []string{home, project} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeFile(t, filepath.Join(project, "Taskfile.yml"), buildProbeTask)
	writeFile(t, filepath.Join(project, "plugin.yaml"), buildProbeManifest)
	writeFile(t, filepath.Join(project, "version.yaml"), "major: 0\nminor: 0\npatch: 0\n")

	ctx, cancel := context.WithTimeout(context.Background(), buildProbeTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, golemBin, "--config", cfg, "build", "plugin", buildProbeName,
		"--artifact-dir", filepath.Join(root, "artifacts", "out"))
	cmd.Dir = root
	cmd.Env = append(envWithout(os.Environ(), "GOLEM_CONFIG_DIR"),
		"NO_COLOR=1",
		"HOME="+home,
		"XDG_CONFIG_HOME="+filepath.Join(root, "xdg"),
		"GOLEM_SKIP_PREFLIGHT=1",
	)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build plugin --config failed: %v\n%s", err, out)
	}

	if got := readFile(t, filepath.Join(root, buildProbeFile)); got != cfg {
		t.Errorf("task GOLEM_CONFIG_DIR = %q, want the --config directory %q", got, cfg)
	}
}
