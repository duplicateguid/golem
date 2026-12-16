//go:build integration && linux

package integration

import (
	"fmt"
	"strings"
	"testing"
)

func TestCommandTree(t *testing.T) {
	// Map of parent command → expected child commands.
	// Empty string key means root-level commands.
	commands := map[string][]string{
		"":         {"build", "deploy", "test", "validate", "publish", "config", "version", "update", "completion"},
		"build":    {"dotnet", "go", "haul", "images", "charts", "java", "projects"},
		"deploy":   {"images", "charts", "chart", "s3-assets"},
		"test":     {"charts", "chart"},
		"validate": {"charts", "security"},
		"publish":  {"images"},
		"config":   {"edit", "remote"},
	}

	for parent, children := range commands {
		for _, child := range children {
			// Build the test name
			name := child
			if parent != "" {
				name = parent + " " + child
			}

			// Build args
			var args []string
			if parent != "" {
				args = append(args, parent)
			}
			args = append(args, child, "--help")

			t.Run(name, func(t *testing.T) {
				t.Parallel()
				// Use TempDir since some commands check cwd.
				// No git repo needed, --help should always work.
				dir := t.TempDir()
				_, exitCode := runGolemWithExit(t, dir, args...)
				assertExitCode(t, exitCode, 0)
			})
		}
	}
}

// TestRemovedPublishSubcommands asserts the removed publishers fail as unknown
// subcommands, with no stub behind them.
func TestRemovedPublishSubcommands(t *testing.T) {
	for _, name := range []string{"charts", "projects", "haul"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			out, exitCode := runGolemWithExit(t, t.TempDir(), "publish", name)
			assertExitCode(t, exitCode, 1)
			want := fmt.Sprintf("unknown command %q for %q", name, "gol publish")
			if !strings.Contains(out, want) {
				t.Errorf("output does not contain %q:\n%s", want, out)
			}
		})
	}
}
