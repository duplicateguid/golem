//go:build integration && linux

package integration

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

const (
	setupDevPlugin    = "golem-setup-dev"
	configDirScript   = "config-dir.sh"
	configDirEnvKey   = "GOLEM_CONFIG_DIR"
	xdgConfigEnvKey   = "XDG_CONFIG_HOME"
	completionPathEnd = "gol.completion"
	rootToken         = "@ROOT@"
)

// TestSetupDevConfigDirMatchesCore runs setup-dev's fallback resolution and
// asks the built golem for its completion path under the same environment, so
// the plugin cannot drift from the directory core uses.
func TestSetupDevConfigDirMatchesCore(t *testing.T) {
	script := pluginFile(t, setupDevPlugin, "lib", configDirScript)

	tests := []struct {
		name string
		// env values replace rootToken with the test's root.
		env  map[string]string
		want string
	}{
		{name: "the exported directory wins", env: map[string]string{configDirEnvKey: rootToken + "/picked", xdgConfigEnvKey: rootToken + "/xdg"}, want: "picked"},
		{name: "padding and trailing slashes are dropped", env: map[string]string{configDirEnvKey: " \t" + rootToken + "/picked//  "}, want: "picked"},
		{name: "a blank exported directory is ignored", env: map[string]string{configDirEnvKey: "  "}, want: filepath.Join("home", ".config", "golem")},
		{name: "XDG config home", env: map[string]string{xdgConfigEnvKey: rootToken + "/xdg"}, want: filepath.Join("xdg", "golem")},
		{name: "XDG config home with trailing slashes", env: map[string]string{xdgConfigEnvKey: rootToken + "/xdg//"}, want: filepath.Join("xdg", "golem")},
		{name: "no XDG config home", want: filepath.Join("home", ".config", "golem")},
		{name: "a relative XDG config home is ignored", env: map[string]string{xdgConfigEnvKey: "rel"}, want: filepath.Join("home", ".config", "golem")},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			home := filepath.Join(root, "home")
			if err := os.MkdirAll(home, 0o755); err != nil {
				t.Fatal(err)
			}
			env := envWithout(envWithout(os.Environ(), configDirEnvKey), xdgConfigEnvKey)
			env = append(env, "HOME="+home, "NO_COLOR=1", "GOLEM_SKIP_PREFLIGHT=1")
			for key, value := range tc.env {
				env = append(env, key+"="+strings.ReplaceAll(value, rootToken, root))
			}
			want := filepath.Join(root, tc.want)

			got := runInEnv(t, home, env, "sh", script)
			if got != want {
				t.Errorf("%s = %q, want %q", configDirScript, got, want)
			}
			core := runInEnv(t, home, env, golemBin, "completion", "bash", "--print-path")
			if core != filepath.Join(want, completionPathEnd) {
				t.Errorf("core completion path = %q, want it inside %q", core, want)
			}
		})
	}
}

// runInEnv runs a command with exactly env and returns its trimmed stdout.
func runInEnv(t *testing.T, dir string, env []string, name string, args ...string) string {
	t.Helper()
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	cmd.Env = env
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("%s %v: %v", name, args, err)
	}
	return strings.TrimSpace(string(out))
}

// TestSetupDevTaskfileUsesConfigDirScript guards the wiring: the behaviour
// test above covers nothing if the Taskfile resolves the directory itself, and
// nothing in this plugin may write outside the user's own directory.
func TestSetupDevTaskfileUsesConfigDirScript(t *testing.T) {
	taskfile := readPluginFile(t, setupDevPlugin, "Taskfile.yml")
	if !strings.Contains(taskfile, "lib/"+configDirScript) {
		t.Errorf("Taskfile.yml does not call lib/%s", configDirScript)
	}
	for _, banned := range []string{"/etc/golem", "sudo sh"} {
		if strings.Contains(taskfile, banned) {
			t.Errorf("Taskfile.yml contains %q", banned)
		}
	}
}

// TestSetupDevShellCompletionFollowsCompletionFileSetting runs the real task:
// the file it checks and tells the user to generate must be the one core
// refreshes, not merely gol.completion in the config directory.
func TestSetupDevShellCompletionFollowsCompletionFileSetting(t *testing.T) {
	if _, err := exec.LookPath("task"); err != nil {
		t.Skip("task is not installed")
	}
	taskfile := pluginFile(t, setupDevPlugin, "Taskfile.yml")
	custom := filepath.Join("my dir", "comp.sh")
	byDefault := filepath.Join("cfg", completionPathEnd)

	tests := []struct {
		name string
		// configured is the completion-file setting, empty for none.
		configured string
		golemBin   string
		// installed is a completion file that exists and is sourced.
		installed string
		// want is the path the task must name, below the test root.
		want string
		says string
	}{
		{name: "an installed custom file", configured: custom, golemBin: golemBin, installed: custom,
			want: custom, says: "Completion sourced in ~/.bashrc"},
		{name: "a missing custom file", configured: custom, golemBin: golemBin, installed: byDefault,
			want: custom, says: `"` + golemBin + `" completion bash > `},
		{name: "no setting", golemBin: golemBin, installed: byDefault,
			want: byDefault, says: "Completion sourced in ~/.bashrc"},
		{name: "gol cannot be run", configured: custom, golemBin: "golem-not-installed", installed: byDefault,
			want: byDefault, says: "Completion sourced in ~/.bashrc"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			config := ""
			if tc.configured != "" {
				config = "completion-file: " + filepath.Join(root, tc.configured) + "\n"
			}
			installed := filepath.Join(root, tc.installed)
			for path, content := range map[string]string{
				filepath.Join(root, "cfg", "config.yaml"): config,
				installed:                               "",
				filepath.Join(root, "home", bashrcName): "source " + installed + "\n",
			} {
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatal(err)
				}
				writeFile(t, path, content)
			}

			cmd := exec.Command("task", "--taskfile", taskfile, "--dir", root, "shell-completion")
			cmd.Env = append(os.Environ(),
				"HOME="+filepath.Join(root, "home"),
				"SHELL=/bin/bash",
				"GOLEM_BIN="+tc.golemBin,
				configDirEnvKey+"="+filepath.Join(root, "cfg"),
				"TASK_TEMP_DIR="+filepath.Join(root, "task-state"),
			)
			// Without a controlling terminal the task's prompt reads nothing,
			// so a developer's run cannot block on it.
			cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
			// The status of a run whose prompt could not be read is not under test.
			out, _ := cmd.CombinedOutput()

			for _, part := range []string{filepath.Join(root, tc.want), tc.says} {
				if !strings.Contains(string(out), part) {
					t.Errorf("output does not contain %q:\n%s", part, out)
				}
			}
		})
	}
}
