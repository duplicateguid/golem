package builder

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestCopyBuildArtifacts_CopyDirFailurePropagates covers the branch in
// copyBuildArtifacts that wraps a copyDir failure. A dangling symlink in the
// source makes the inner copyFile fail regardless of the running uid (unlike
// chmod-based injection, which no-ops as root).
func TestCopyBuildArtifacts_CopyDirFailurePropagates(t *testing.T) {
	src := t.TempDir()
	dangling := filepath.Join(src, "dangling")
	if err := os.Symlink(filepath.Join(src, "absent-target"), dangling); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}

	dst := filepath.Join(t.TempDir(), "artifacts")
	err := copyBuildArtifacts(src, dst)
	if err == nil {
		t.Fatal("copyBuildArtifacts() error = nil, want the copyDir failure to propagate")
	}
	if !strings.Contains(err.Error(), "copying artifacts") {
		t.Errorf("copyBuildArtifacts() error = %v, want it to mention copying artifacts", err)
	}
}
