//go:build integration && linux

package integration

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Helpers shared by the guards that read .github/renovate.json the way
// Renovate does.

const renovateConfigRelPath = ".github/renovate.json"

// anyPatternMatches reports whether one of Renovate's /regex/ file patterns
// matches path.
func anyPatternMatches(t *testing.T, patterns []string, path string) bool {
	t.Helper()
	for _, p := range patterns {
		if !strings.HasPrefix(p, "/") || !strings.HasSuffix(p, "/") {
			continue
		}
		re, err := regexp.Compile(strings.TrimSuffix(strings.TrimPrefix(p, "/"), "/"))
		if err != nil {
			t.Fatalf("compiling managerFilePattern %q: %v", p, err)
		}
		if re.MatchString(path) {
			return true
		}
	}
	return false
}

func readRepoText(t *testing.T, root, rel string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, rel)) //nolint:gosec // repo-owned file
	if err != nil {
		t.Fatalf("reading %s: %v", rel, err)
	}
	return string(data)
}
