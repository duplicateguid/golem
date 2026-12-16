package builder

import (
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// unixSocket creates a unix-domain socket file at dir/name and returns its
// path. A socket is an irregular file that archive/tar cannot represent, so it
// forces tar.FileInfoHeader to fail — a deterministic, uid-independent way to
// break the plugin tar walk. The listener is closed via t.Cleanup.
func unixSocket(t *testing.T, dir, name string) string {
	t.Helper()
	sockPath := filepath.Join(dir, name)
	l, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Skipf("unix sockets unavailable: %v", err)
	}
	t.Cleanup(func() { _ = l.Close() })
	return sockPath
}

// TestAddToTar_HeaderError covers the tar.FileInfoHeader failure branch using a
// unix socket, which archive/tar refuses to represent.
func TestAddToTar_HeaderError(t *testing.T) {
	dir := t.TempDir()
	unixSocket(t, dir, "svc.sock")

	tarPath := filepath.Join(t.TempDir(), "out.tar.gz")
	if err := createPackageTarGz(dir, tarPath, nil); err == nil {
		t.Fatal("createPackageTarGz() error = nil, want a tar header failure")
	}
}

// TestBuildPlugin_TarCreationFailure covers the BuildPlugin branch that wraps a
// createPackageTarGz failure. A socket in the project directory breaks the tar
// walk after the version stamp and artifact dir have been prepared.
func TestBuildPlugin_TarCreationFailure(t *testing.T) {
	dir := t.TempDir()
	projectDir := filepath.Join(dir, "project")
	setupTestPluginProject(t, projectDir)
	unixSocket(t, projectDir, "svc.sock")

	stubReadVersionYAML(t, func(_ string) (string, error) { return "1.2.3", nil })
	stubRunPluginBuildTask(t, func(_ string, _ bool) error { return nil })

	err := BuildPlugin(PluginBuildOptions{
		ProjectDir:  projectDir,
		PluginName:  "test-plugin",
		ArtifactDir: filepath.Join(dir, "artifacts"),
		SkipBuild:   true,
	})
	if err == nil {
		t.Fatal("BuildPlugin() error = nil, want a tar creation failure")
	}
	if !strings.Contains(err.Error(), "creating tar.gz") {
		t.Errorf("BuildPlugin() error = %v, want it to mention creating tar.gz", err)
	}
}

// TestCopyTestResults_ReadDirError covers the ReadDir failure branch: the
// source test-results path exists but is a regular file, so listing it fails.
func TestCopyTestResults_ReadDirError(t *testing.T) {
	projectDir := t.TempDir()
	// test-results is a regular file, so os.Stat succeeds but os.ReadDir fails.
	if err := os.WriteFile(filepath.Join(projectDir, dirTestResults), []byte("x"), 0600); err != nil {
		t.Fatalf("setup: %v", err)
	}
	// Should return without panicking; the warning path is exercised.
	copyTestResults(projectDir, t.TempDir())
}

// TestCopyTestResults_ReadFileError covers the per-file ReadFile failure
// branch, reached via a dangling symlink entry inside the source dir.
func TestCopyTestResults_ReadFileError(t *testing.T) {
	projectDir := t.TempDir()
	srcDir := filepath.Join(projectDir, dirTestResults)
	if err := os.MkdirAll(srcDir, 0755); err != nil {
		t.Fatalf("setup: %v", err)
	}
	// A dangling symlink is not a dir, so it reaches os.ReadFile, which fails.
	if err := os.Symlink(filepath.Join(srcDir, "absent"), filepath.Join(srcDir, "broken")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	// A valid file so the write path also runs for a sibling entry.
	if err := os.WriteFile(filepath.Join(srcDir, "coverage.out"), []byte("mode: set\n"), 0644); err != nil {
		t.Fatalf("setup: %v", err)
	}

	artifactDir := t.TempDir()
	copyTestResults(projectDir, artifactDir)

	if _, err := os.Stat(filepath.Join(artifactDir, dirTestResults, "coverage.out")); err != nil {
		t.Errorf("expected the readable file to be copied despite the broken entry: %v", err)
	}
}
