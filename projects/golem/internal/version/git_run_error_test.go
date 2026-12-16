package version

import (
	"errors"
	"os/exec"
	"strings"
	"testing"
)

// TestGitClient_Run_NonExitError covers run()'s non-*exec.ExitError branch,
// which was the only uncovered block in this package.
//
// The two error paths in run() are NOT interchangeable, and the difference is
// observable: the *exec.ExitError branch formats git's stderr with %s and
// therefore discards the cause, while this branch wraps with %w so callers can
// still interrogate it. Asserting only on the message text would pass against
// either, so this asserts the wrapping directly via errors.Is.
//
// Reached by emptying PATH: exec.Command cannot resolve "git" at all, so
// Output() returns an *exec.Error (wrapping exec.ErrNotFound) rather than an
// exit status. That is a genuinely different failure from "git ran and said no",
// which TestGitClient_Run_ExitError already covers.
//
// Verified against MUTANT-RUN-NOWRAP (%w -> %v in the fallthrough return): the
// message is unchanged and every other test in the package still passes, but
// errors.Is stops matching and this test fails. A message-only assertion could
// not tell the two apart.
func TestGitClient_Run_NonExitError(t *testing.T) {
	tests := []struct {
		name string
		call func(g *GitClient) (string, error)
		// wantMsg is the command fragment the message must name, so a caller
		// can tell WHICH git invocation failed.
		wantMsg string
	}{
		{
			name:    "FullSHA",
			call:    func(g *GitClient) (string, error) { return g.FullSHA() },
			wantMsg: "git rev-parse HEAD failed:",
		},
		{
			name:    "RemoteURL via FullSHA's sibling invocation",
			call:    func(g *GitClient) (string, error) { return g.run("remote", "get-url", "origin") },
			wantMsg: "git remote get-url origin failed:",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// An empty dir as the entire PATH: no git anywhere.
			t.Setenv("PATH", t.TempDir())

			got, err := tt.call(NewGitClient(t.TempDir()))
			if err == nil {
				t.Fatalf("expected an error with git unresolvable, got %q", got)
			}
			if got != "" {
				t.Errorf("expected an empty result alongside the error, got %q", got)
			}
			if !strings.Contains(err.Error(), tt.wantMsg) {
				t.Errorf("error %q does not name the failing command (%q)", err, tt.wantMsg)
			}
			// The property the ExitError branch does NOT have.
			if !errors.Is(err, exec.ErrNotFound) {
				t.Errorf("error does not wrap exec.ErrNotFound (cause discarded): %v", err)
			}
		})
	}
}

// TestRemoteURL_SwallowsEveryError pins RemoteURL's fail-open, which is
// DELIBERATE but broader than its doc comment claims.
//
// The comment says "an empty string if no remote is configured", and the inline
// comment says "No remote configured is not fatal". But the implementation
// discards err unconditionally, so it cannot distinguish "no remote configured"
// from "git is not installed", "not a git repository", or any other failure —
// every one of them yields ("", nil).
//
// The pre-existing TestRemoteURL/no_remote already pins the case the doc
// DESCRIBES. What was unpinned is every case it does not: this test adds the
// two where the stated justification does not apply at all.
//
// Verified against MUTANT-REMOTEURL-AS-DOCUMENTED, which narrows the fail-open
// to the documented case alone:
//
//	if strings.Contains(err.Error(), "No such remote") { return "", nil }
//	return "", err
//
// That mutation makes the code match its own documentation, and ONLY this test
// objects — every pre-existing test in the package still passes. That is the
// measurement showing these two paths were previously unasserted.
//
// A blunter mutation (return "", err unconditionally) is NOT the right evidence
// here: TestRemoteURL/no_remote catches that one too, so it cannot show what
// this test adds. I initially cited it and the discriminating run disproved it.
//
// Flagged rather than fixed: RemoteURL feeds an OCI *source* label, so a
// silently-empty return publishes an image with no provenance instead of
// failing. Whether it should stay this broad is a call for the owners of the
// publish path, not for an audit.
func TestRemoteURL_SwallowsEveryError(t *testing.T) {
	tests := []struct {
		name  string
		setup func(t *testing.T) string
	}{
		{
			name: "git is not resolvable at all",
			setup: func(t *testing.T) string {
				t.Helper()
				t.Setenv("PATH", t.TempDir())
				return t.TempDir()
			},
		},
		{
			name: "dir is not a git repository",
			setup: func(t *testing.T) string {
				t.Helper()
				return t.TempDir()
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := tt.setup(t)
			got, err := NewGitClient(dir).RemoteURL()
			if err != nil {
				t.Fatalf("RemoteURL is fail-open by design; got error %v", err)
			}
			if got != "" {
				t.Errorf("expected an empty URL, got %q", got)
			}
		})
	}
}
