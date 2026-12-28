//go:build integration && linux

package integration

import (
	"os"
	"path/filepath"
	"testing"
)

// readRepoText returns the text of a file in the repository, given its path
// relative to root.
func readRepoText(t *testing.T, root, rel string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, rel)) //nolint:gosec // repo-owned file
	if err != nil {
		t.Fatalf("reading %s: %v", rel, err)
	}
	return string(data)
}
