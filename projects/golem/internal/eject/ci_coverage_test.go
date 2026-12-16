package eject

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestEjectCI_StatError covers the default (non-NotExist) stat branch: reading
// ci.yaml fails because .github/workflows is a regular file (ENOTDIR).
func TestEjectCI_StatError(t *testing.T) {
	dir := t.TempDir()
	mkdirs(t, dir, ".github")
	writeFile(t, dir, ".github/workflows", "not a dir")

	res, err := EjectCI(CIOptions{RepoRoot: dir, Content: []byte(fatCIContent), AssumeYes: true})
	if err == nil {
		t.Fatalf("expected stat error, got result %+v", res)
	}
	if res != nil {
		t.Errorf("expected nil result, got %+v", res)
	}
	if !strings.Contains(err.Error(), "eject ci: stat") {
		t.Errorf("error %q missing 'eject ci: stat'", err.Error())
	}
}

// TestEjectCI_MkdirError covers the MkdirAll failure branch: ci.yaml stats as
// not-exist (so Created is set) but the workflows directory is a dangling
// symlink that cannot be materialised.
func TestEjectCI_MkdirError(t *testing.T) {
	dir := t.TempDir()
	mkdirs(t, dir, ".github")
	if err := os.Symlink(filepath.Join(dir, "nonexistent"), filepath.Join(dir, ".github", "workflows")); err != nil {
		t.Fatalf("symlink: %v", err)
	}

	res, err := EjectCI(CIOptions{RepoRoot: dir, Content: []byte(fatCIContent), AssumeYes: true})
	if err == nil {
		t.Fatalf("expected mkdir error, got result %+v", res)
	}
	if res != nil {
		t.Errorf("expected nil result, got %+v", res)
	}
	if !strings.Contains(err.Error(), "creating workflow directory") {
		t.Errorf("error %q missing 'creating workflow directory'", err.Error())
	}
}
