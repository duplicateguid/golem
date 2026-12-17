//go:build integration && linux

package integration

import (
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
)

// createdBelow lists everything under root, relative to it.
func createdBelow(t *testing.T, root string) []string {
	t.Helper()
	var created []string
	err := filepath.WalkDir(root, func(path string, _ fs.DirEntry, err error) error {
		if err != nil || path == root {
			return err
		}
		rel, err := filepath.Rel(root, path)
		created = append(created, rel)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return created
}

// defaultConfigEnv leaves the config directory to its default below home, with
// the preflight running as it would for a user.
func defaultConfigEnv(home string) []string {
	return []string{"HOME=" + home, "XDG_CONFIG_HOME=", "GOLEM_CONFIG_DIR=", "GOLEM_SKIP_PREFLIGHT="}
}

func TestReadOnlyCommandsCreateNothing(t *testing.T) {
	commands := []string{
		"--help", "help", "--version", "version",
		"completion bash", "__complete build ",
		"build images --help", "build --plan", "preflight", "ci detect",
		"config remote list", "deploy profiles list",
		"plugin list", "repo-version --help",
		"config remote", "ci", "eject", "plugin",
	}
	for _, command := range commands {
		t.Run(command, func(t *testing.T) {
			home := t.TempDir()
			out, _ := runGolemEnv(t, t.TempDir(), defaultConfigEnv(home), strings.Split(command, " ")...)
			if created := createdBelow(t, home); len(created) != 0 {
				t.Errorf("created %v\n%s", created, out)
			}
		})
	}
}
