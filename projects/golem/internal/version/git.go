package version

import (
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
)

// GitClient provides the small set of git helpers Golem still needs in-core:
// the values used for OCI image labels (RemoteURL, FullSHA). Version
// resolution itself is delegated to the external `mintaka` CLI (see
// internal/mintaka) and no longer lives here.
type GitClient struct {
	WorkDir string
}

// NewGitClient creates a GitClient rooted at the given directory.
func NewGitClient(workDir string) *GitClient {
	return &GitClient{WorkDir: workDir}
}

// run executes a git command in the working directory and returns trimmed stdout.
func (g *GitClient) run(args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = g.WorkDir
	out, err := cmd.Output()
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return "", fmt.Errorf("git %s failed: %s", strings.Join(args, " "), string(exitErr.Stderr))
		}
		return "", fmt.Errorf("git %s failed: %w", strings.Join(args, " "), err)
	}
	return strings.TrimSpace(string(out)), nil
}

// gitResultCache memoises successful git lookups for the life of the process,
// keyed by the absolute working directory and the git arguments. One `golem
// build` reads HEAD for every Go project's build metadata and again for the
// container image labels, and `gol deploy` repeats the build in several
// phases; HEAD and the origin URL cannot change within one command, so each
// directory now spawns git once per lookup instead of once per caller.
// Failures are not cached, so a failed lookup is retried by the next caller.
var gitResultCache sync.Map

// resetGitResultCache clears the memoised git lookups. Tests use it to
// observe a fresh subprocess.
func resetGitResultCache() {
	gitResultCache.Clear()
}

// gitCacheKey identifies one git lookup in one working directory.
type gitCacheKey struct {
	dir  string
	args string
}

// cacheKey returns the memo key for running args in g's working directory.
func (g *GitClient) cacheKey(args []string) gitCacheKey {
	dir, err := filepath.Abs(g.WorkDir)
	if err != nil {
		dir = g.WorkDir
	}
	return gitCacheKey{dir: dir, args: strings.Join(args, " ")}
}

// cachedRun is run, memoised per process for successful results.
func (g *GitClient) cachedRun(args ...string) (string, error) {
	key := g.cacheKey(args)
	if cached, ok := gitResultCache.Load(key); ok {
		return cached.(string), nil
	}
	out, err := g.run(args...)
	if err != nil {
		return "", err
	}
	gitResultCache.Store(key, out)
	return out, nil
}

// FullSHA returns the full 40-character SHA of HEAD. Used for OCI image labels
// and Go build metadata. The result is memoised per process (see
// gitResultCache).
func (g *GitClient) FullSHA() (string, error) {
	return g.cachedRun("rev-parse", "HEAD")
}

// RemoteURL returns the URL of the "origin" remote, or an empty string
// if no remote is configured.  The returned URL has any trailing ".git"
// suffix stripped so it can be used directly as an OCI source label.
// A configured remote is memoised per process (see gitResultCache).
func (g *GitClient) RemoteURL() (string, error) {
	url, err := g.cachedRun("remote", "get-url", "origin")
	if err != nil {
		// No remote configured is not fatal — return empty string.
		return "", nil
	}
	return strings.TrimSuffix(url, ".git"), nil
}
