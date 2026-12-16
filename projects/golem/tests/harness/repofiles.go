package harness

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// EnvRepoRoot names the environment variable that points the guard tests at the
// repository root when it is not an ancestor of the working directory, as in
// the build container where only projects/golem is mounted at /app.
const EnvRepoRoot = "GOLEM_REPO_ROOT"

// repoRootSentinel is a directory that exists only at the repository root. It
// identifies the root rather than any directory that happens to hold a go.mod.
var repoRootSentinel = filepath.Join(".github", "scripts")

// FindRepoRoot returns the repository root: envValue when it names a directory
// holding .github/scripts, otherwise the nearest ancestor of start (inclusive)
// that does. It is the pure core of RepoRoot, taking its inputs as arguments so
// every branch is testable without touching the process environment.
func FindRepoRoot(envValue, start string) (string, error) {
	if envValue != "" {
		if isRepoRoot(envValue) {
			return envValue, nil
		}
		return "", fmt.Errorf("%s=%q does not contain %s", EnvRepoRoot, envValue, repoRootSentinel)
	}

	dir, err := filepath.Abs(start)
	if err != nil {
		return "", fmt.Errorf("resolving %q: %w", start, err)
	}
	for {
		if isRepoRoot(dir) {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", errors.New("no ancestor of " + start + " contains " + repoRootSentinel)
		}
		dir = parent
	}
}

func isRepoRoot(dir string) bool {
	info, err := os.Stat(filepath.Join(dir, repoRootSentinel))
	return err == nil && info.IsDir()
}

// RepoRoot returns the repository root for a guard test, or fails the test.
//
// It fails rather than skips when the root cannot be found: a guard that
// quietly skips itself is indistinguishable from a guard that passes, which is
// the defect such guards exist to prevent.
func RepoRoot(t testing.TB) string {
	t.Helper()

	root, err := FindRepoRoot(os.Getenv(EnvRepoRoot), ".")
	if err != nil {
		t.Fatalf("cannot locate the repository root: %v; set %s, or mount the repository "+
			"root into the container. This test fails instead of skipping on purpose: a guard "+
			"test that skips itself is indistinguishable from a guard that passes.", err, EnvRepoRoot)
	}
	return root
}

// ContainsWholeToken reports whether haystack contains want as a complete
// token rather than as a prefix of something longer.
//
// This exists because plain strings.Contains is the wrong test for a guard and
// was used twice. `strings.Contains(page, "v3.16.3")` is satisfied by a page
// saying **v3.16.30**, and `strings.Contains(page, "task helm-equiv")` is
// satisfied by `task helm-equivalence`. In both cases the guard reports
// agreement between two things that disagree — which is the exact failure the
// guard exists to detect, so the bug is invisible in the direction that matters.
//
// A match is rejected when the next character could extend the token: an
// identifier character, or a dot followed by a digit (so "v3.16.3" does not
// accept "v3.16.3.1", while an ordinary sentence-ending "v3.16.3." is fine).
//
// Every occurrence must be whole: one extended occurrence anywhere in haystack
// rejects the match, so a page that names both the pin and a longer lookalike
// is reported rather than accepted on the strength of the first.
func ContainsWholeToken(haystack, want string) bool {
	if want == "" {
		return false
	}
	if !strings.Contains(haystack, want) {
		return false
	}
	extended := regexp.MustCompile(regexp.QuoteMeta(want) + `(?:\.[0-9]|[0-9A-Za-z_-])`)
	return !extended.MatchString(haystack)
}

// helmEquivalenceTaskRe extracts the task command from the const declaration in
// internal/chartprofile/helm_equivalence_test.go.
var helmEquivalenceTaskRe = regexp.MustCompile(`helmEquivalenceTask\s*=\s*"([^"]+)"`)

// HelmEquivalenceTask returns the command named by the helmEquivalenceTask
// const in internal/chartprofile/helm_equivalence_test.go, e.g.
// "task helm-equivalence".
//
// It is shared because several guards need the name and none may restate it:
// the skip-message guard checks it against taskfile.yml, and the docs guard
// checks it against the deploy reference page. Each reading the const keeps one
// authority; each hard-coding the string would recreate the very defect the
// const was introduced to end.
func HelmEquivalenceTask(t testing.TB, root string) string {
	t.Helper()

	srcPath := filepath.Join(root, "projects", "golem", "internal", "chartprofile", "helm_equivalence_test.go")
	src, err := os.ReadFile(srcPath) //nolint:gosec // path derived from the repo root
	if err != nil {
		t.Fatalf("reading %s: %v", srcPath, err)
	}

	match := helmEquivalenceTaskRe.FindSubmatch(src)
	if match == nil {
		t.Fatal("no helmEquivalenceTask const in helm_equivalence_test.go; " +
			"the skip message must name its task through that const so this guard can check it")
	}
	return string(match[1])
}
