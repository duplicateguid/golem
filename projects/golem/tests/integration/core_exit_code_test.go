//go:build integration && linux

package integration

import (
	"strings"
	"testing"
)

// Golem relays a plugin's exit code to its own caller rather than reporting 1
// for every failure, so that a taskfile-backed plugin's "a check failed" (1),
// "bad flag" (2) and "unknown subcommand" (3) remain three observable states.
//
// That relay sits on the path *every* command takes. The risk it carries is
// therefore not the plugin codes but the core tree: a core command failure
// silently acquiring a different exit code. This exercises the real binary,
// because the unit test for pluginAwareExitCode can only prove the function —
// not that the value reaches the shell.
func TestCoreCommandFailuresStillExitOne(t *testing.T) {
	tests := []struct {
		name string
		args []string
		// wantOutput anchors the case to the failure actually intended, so a
		// command that starts failing for some unrelated reason is not quietly
		// accepted as evidence.
		wantOutput string
	}{
		{
			name:       "unknown command",
			args:       []string{"definitely-not-a-real-command"},
			wantOutput: "unknown command",
		},
		{
			name:       "unknown flag on a core command",
			args:       []string{"version", "--definitely-not-a-real-flag"},
			wantOutput: "unknown flag",
		},
		{
			name:       "unknown flag on a core subcommand",
			args:       []string{"config", "edit", "--definitely-not-a-real-flag"},
			wantOutput: "unknown flag",
		},
		{
			// A runnable group command used to run its whole pipeline, or
			// print a plan for it, on a mistyped subcommand.
			name:       "unknown subcommand on a runnable group under --plan",
			args:       []string{"build", "bogus-sub", "--plan"},
			wantOutput: `unknown command "bogus-sub" for "gol build"`,
		},
		{
			name:       "unknown subcommand on deploy under --plan",
			args:       []string{"deploy", "bogus-sub", "--plan"},
			wantOutput: `unknown command "bogus-sub" for "gol deploy"`,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			out, code := runGolemWithExit(t, dir, tc.args...)

			if code != 1 {
				t.Errorf("exit code = %d, want 1 — a core command failure must not "+
					"acquire a plugin's exit code\noutput:\n%s", code, out)
			}
			if !strings.Contains(strings.ToLower(out), tc.wantOutput) {
				t.Errorf("output does not contain %q, so this case is no longer "+
					"exercising the failure it names:\n%s", tc.wantOutput, out)
			}
		})
	}
}

// TestCoreCommandSuccessStillExitsZero is the control. Without it, "core
// failures exit 1" would be satisfied by a binary that failed at everything.
func TestCoreCommandSuccessStillExitsZero(t *testing.T) {
	dir := t.TempDir()
	out, code := runGolemWithExit(t, dir, "version")

	if code != 0 {
		t.Fatalf("`gol version` exit code = %d, want 0\noutput:\n%s", code, out)
	}
}
