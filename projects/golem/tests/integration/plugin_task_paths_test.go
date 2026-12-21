//go:build integration && linux

package integration

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestPluginTaskPreservesExecutablePath(t *testing.T) {
	task, err := exec.LookPath("task")
	if err != nil {
		t.Fatalf("Task is required to verify plugin task execution: %v", err)
	}
	for _, plugin := range []string{"cluster", "plugin-manager", "report", "tools"} {
		t.Run(plugin, func(t *testing.T) {
			for _, explicit := range []bool{false, true} {
				name := "PATH fallback"
				if explicit {
					name = "explicit path with spaces"
				}
				t.Run(name, func(t *testing.T) {
					runPluginTaskPathCase(t, task, plugin, explicit)
				})
			}
		})
	}
}

func runPluginTaskPathCase(t *testing.T, task, plugin string, explicit bool) {
	t.Helper()
	root := t.TempDir()
	project := "golem-" + plugin
	raw, err := os.ReadFile(filepath.Join(repoRootForGuards(t), "projects", project, "Taskfile.yml"))
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(root, "Taskfile.yml"), string(raw))
	tools := filepath.Join(root, "tools with spaces")
	if err := os.Mkdir(tools, 0o755); err != nil {
		t.Fatal(err)
	}
	binary := filepath.Join(tools, "gol")
	// The stub honours --artifact-dir the way the real builder does in a
	// container build: a world-writable dir holding the binary and coverage.
	stub := "#!/bin/sh\nset -eu\nprintf '%s\\n' \"$@\" > \"$ARGV_LOG\"\nwhile [ $# -gt 0 ]; do\n  if [ \"$1\" = --artifact-dir ]; then out=$2; fi\n  if [ \"$1\" = --binary-name ]; then name=$2; fi\n  shift\ndone\nmkdir -p \"$out/test-results\"\nchmod 0777 \"$out\"\nprintf 'built\\n' > \"$out/$name\"\nprintf 'cov\\n' > \"$out/test-results/coverage.out\"\n"
	if err := os.WriteFile(binary, []byte(stub), 0o755); err != nil {
		t.Fatal(err)
	}
	override := ""
	if explicit {
		override = binary
	}
	log := filepath.Join(root, "argv")
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, task, "--taskfile", filepath.Join(root, "Taskfile.yml"), "--dir", root, "build")
	command.Env = append(os.Environ(),
		"GOLEM_BIN="+override,
		"PATH="+tools+string(os.PathListSeparator)+os.Getenv("PATH"),
		"ARGV_LOG="+log,
		"GOLEM_BUILD_GO_ARGS=--build-image example.test/build:1 --pull-policy missing",
		"SKIP_VALIDATION_ARG=--skip-validation",
		"VERBOSE_ARG=--verbose",
	)
	if out, err := command.CombinedOutput(); err != nil {
		t.Fatalf("plugin task failed: %v\n%s", err, out)
	}
	args := strings.Split(strings.TrimSpace(readFile(t, log)), "\n")
	want := []string{
		"build", "go",
		"--project-dir", root,
		"--binary-name", project,
		"--artifact-dir", filepath.Join(root, ".build"),
		"--coverage-path-prefix", "projects/" + project,
		"--build-image", "example.test/build:1", "--pull-policy", "missing",
		"--skip-validation", "--verbose",
	}
	if !slices.Equal(args, want) {
		t.Fatalf("Golem argv = %q, want %q", args, want)
	}
	if got := readFile(t, filepath.Join(root, "bin", project)); got != "built\n" {
		t.Fatalf("plugin artifact = %q, want built output", got)
	}
	assertInstalledPluginLayout(t, root, project)
}

// assertInstalledPluginLayout checks the installed bin is not writable by
// other users, coverage is staged for "gol build plugin" and the scratch
// build dir is gone.
func assertInstalledPluginLayout(t *testing.T, root, project string) {
	t.Helper()
	assertNotGroupOrOtherWritable(t, filepath.Join(root, "bin"), filepath.Join(root, "bin", project))
	if got := readFile(t, filepath.Join(root, "test-results", "coverage.out")); got != "cov\n" {
		t.Errorf("staged coverage = %q, want stub coverage", got)
	}
	if _, err := os.Stat(filepath.Join(root, ".build")); !os.IsNotExist(err) {
		t.Errorf("scratch build dir still present: %v", err)
	}
}
