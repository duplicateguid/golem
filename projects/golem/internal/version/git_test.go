package version

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// ---------------------------------------------------------------------------
// GitClient tests — the slimmed OCI-label helpers (FullSHA, RemoteURL) and the
// shared run() error path. Version-resolution git helpers live in the semver plugin.
// ---------------------------------------------------------------------------

func TestFullSHA(t *testing.T) {
	git := initTestRepo(t)
	sha, err := git.FullSHA()
	if err != nil {
		t.Fatalf("FullSHA() error: %v", err)
	}
	if len(sha) != 40 {
		t.Errorf("expected 40-char SHA, got %d chars: %q", len(sha), sha)
	}
}

func TestRemoteURL(t *testing.T) {
	tests := []struct {
		name      string
		remoteURL string // "" means don't add a remote
		want      string
	}{
		{name: "no remote", remoteURL: "", want: ""},
		{name: "strips .git suffix", remoteURL: "https://github.com/test/repo.git", want: "https://github.com/test/repo"},
		{name: "without .git suffix", remoteURL: "https://github.com/test/repo", want: "https://github.com/test/repo"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			git := initTestRepo(t)
			if tt.remoteURL != "" {
				gitTestRun(t, git.WorkDir, "remote", "add", "origin", tt.remoteURL)
			}

			url, err := git.RemoteURL()
			if err != nil {
				t.Fatalf("RemoteURL() error: %v", err)
			}
			if url != tt.want {
				t.Errorf("RemoteURL() = %q, want %q", url, tt.want)
			}
		})
	}
}

// TestGitClient_Run_ExitError exercises the ExitError branch of run(): a
// rev-parse of a nonexistent ref exits non-zero with stderr.
func TestGitClient_Run_ExitError(t *testing.T) {
	git := initTestRepo(t)

	_, err := git.run("rev-parse", "--verify", "refs/heads/nonexistent-branch-xyz")
	if err == nil {
		t.Fatal("expected error for nonexistent ref, got nil")
	}
	if !strings.Contains(err.Error(), "failed") {
		t.Errorf("error = %v, want to contain 'failed'", err)
	}
}

// TestGitClient_FullSHA_NonGitDir exercises the non-ExitError branch of run().
func TestGitClient_FullSHA_NonGitDir(t *testing.T) {
	git := NewGitClient(t.TempDir())
	_, err := git.FullSHA()
	if err == nil {
		t.Fatal("expected error in non-git dir, got nil")
	}
}

// ── Test helpers ───────────────────────────────────────────────────────────

func gitTestRun(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v failed: %s\n%s", args, err, out)
	}
}

// initTestRepo creates a temporary git repo with one commit and returns the GitClient.
func initTestRepo(t *testing.T) *GitClient {
	t.Helper()
	dir := t.TempDir()

	for _, args := range [][]string{
		{"init"},
		{"config", "user.email", "test@test.com"},
		{"config", "user.name", "Test"},
	} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %s", args, out)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"add", "."},
		{"-c", "commit.gpgSign=false", "commit", "-m", "initial"},
	} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %s", args, out)
		}
	}
	return NewGitClient(dir)
}

// TestGitClient_MemoisesSuccessfulLookups pins the per-process memo: once a
// lookup has succeeded, later callers get the cached value without a new git
// subprocess, while a failed lookup is retried.
func TestGitClient_MemoisesSuccessfulLookups(t *testing.T) {
	tests := []struct {
		name   string
		call   func(*GitClient) (string, error)
		mutate func(t *testing.T, dir string)
	}{
		{
			name: "FullSHA ignores a later commit",
			call: func(g *GitClient) (string, error) { return g.FullSHA() },
			mutate: func(t *testing.T, dir string) {
				t.Helper()
				gitTestRun(t, dir, "-c", "commit.gpgSign=false", "commit", "--allow-empty", "-m", "second")
			},
		},
		{
			name: "RemoteURL ignores a later remote change",
			call: func(g *GitClient) (string, error) { return g.RemoteURL() },
			mutate: func(t *testing.T, dir string) {
				t.Helper()
				gitTestRun(t, dir, "remote", "set-url", "origin", "https://example.com/other.git")
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resetGitResultCache()
			t.Cleanup(resetGitResultCache)
			git := initTestRepo(t)
			gitTestRun(t, git.WorkDir, "remote", "add", "origin", "https://example.com/repo.git")

			first, err := tt.call(git)
			if err != nil {
				t.Fatalf("first lookup: %v", err)
			}
			tt.mutate(t, git.WorkDir)

			second, err := tt.call(NewGitClient(git.WorkDir))
			if err != nil {
				t.Fatalf("cached lookup: %v", err)
			}
			if second != first {
				t.Errorf("cached lookup = %q, want memoised %q", second, first)
			}

			resetGitResultCache()
			fresh, err := tt.call(git)
			if err != nil {
				t.Fatalf("fresh lookup: %v", err)
			}
			if fresh == first {
				t.Errorf("fresh lookup after reset = %q, want a new value", fresh)
			}
		})
	}
}

// TestGitClient_DoesNotMemoiseFailures confirms a failed lookup is retried:
// once the directory becomes a repository, FullSHA succeeds.
func TestGitClient_DoesNotMemoiseFailures(t *testing.T) {
	resetGitResultCache()
	t.Cleanup(resetGitResultCache)
	dir := t.TempDir()
	if _, err := NewGitClient(dir).FullSHA(); err == nil {
		t.Fatal("expected an error outside a repository")
	}

	repo := initTestRepo(t)
	if err := os.Rename(filepath.Join(repo.WorkDir, ".git"), filepath.Join(dir, ".git")); err != nil {
		t.Fatal(err)
	}
	sha, err := NewGitClient(dir).FullSHA()
	if err != nil {
		t.Fatalf("FullSHA after the directory became a repository: %v", err)
	}
	if len(sha) != 40 {
		t.Errorf("expected a 40-char SHA, got %q", sha)
	}
}
