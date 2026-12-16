//go:build integration && linux

package integration

import "testing"

// TestUpdateCommand tests the update command error paths.
func TestUpdateCommand(t *testing.T) {
	t.Run("update flag conflict", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		_, exitCode := runGolemWithExit(t, dir, "update", "--latest-prerelease", "--version=1.0.0")
		// Cobra should reject mutually exclusive flags
		if exitCode == 0 {
			t.Errorf("expected non-zero exit code for --latest-prerelease + --version conflict")
		}
	})

	t.Run("update without gh cli", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		// Stub gh to a failing binary so the test is deterministic
		// regardless of whether gh is installed on the host.
		ghStub := stubTool(t, "gh", 127)
		out, exitCode := runGolemWithStubs(t, dir, []string{ghStub}, "update")
		// Should handle gracefully — either exit 0 (already up to date in dev)
		// or exit 1 if gh not found. Never a crash/panic.
		if exitCode != 0 && exitCode != 1 {
			t.Errorf("unexpected exit code %d; want 0 or 1", exitCode)
		}
		assertNoPanic(t, out)
	})
}
