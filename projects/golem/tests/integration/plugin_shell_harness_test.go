//go:build integration && linux

package integration

import (
	"os"
	"path/filepath"
	"testing"
)

// repoRootForPlugins returns the repository root that holds projects/.
//
// It FAILS rather than skips when the root cannot be found, for the same
// reason guard_scripts_test.go does: these tests cover checks whose failure
// mode is passing while nothing is verified, and a test that quietly skips
// itself is indistinguishable from one of those.
func repoRootForPlugins(t *testing.T) string {
	t.Helper()

	candidates := []string{os.Getenv("GOLEM_REPO_ROOT")}
	// Host runs from projects/golem/tests/integration; four levels up.
	if fallback, err := filepath.Abs(filepath.Join("..", "..", "..", "..")); err == nil {
		candidates = append(candidates, fallback)
	}

	for _, candidate := range candidates {
		if candidate == "" {
			continue
		}
		marker := filepath.Join(candidate, "projects", "golem-plugin-manager", "plugin.yaml")
		if info, err := os.Stat(marker); err == nil && !info.IsDir() {
			return candidate
		}
	}

	t.Fatalf("cannot locate a repository root containing projects/golem-plugin-manager "+
		"(tried %v); set GOLEM_REPO_ROOT, or mount the repository root into the "+
		"container. This fails instead of skipping on purpose.", candidates)
	return ""
}

// writeScript writes a shell script into dir and returns its path.
func writeScript(t *testing.T, dir, name, body string) string {
	t.Helper()

	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
		t.Fatalf("write script %s: %v", name, err)
	}
	return path
}
