package generators

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// grStubBin points PATH at a fresh temp dir containing only the supplied
// /bin/sh scripts, so exec-backed helpers run deterministically regardless of
// which tools exist on the host or in the CI build container. The name avoids
// colliding with any sibling helper in this package.
func grStubBin(t *testing.T, scripts map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, body := range scripts {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body), 0o755); err != nil {
			t.Fatalf("writing fake %s: %v", name, err)
		}
	}
	t.Setenv("PATH", dir)
	return dir
}

// TestGrRunHugoModUpdate exercises both outcomes of the hugo module upgrade
// shell-out. A hugo stub that logs its args and exits 0 makes both
// `hugo mod get -u` and `hugo mod tidy` succeed; a stub that prints to stderr
// and exits 1 makes the first command fail with the captured output.
func TestGrRunHugoModUpdate(t *testing.T) {
	t.Run("success runs both commands", func(t *testing.T) {
		base := t.TempDir()
		log := filepath.Join(base, "calls.log")
		grStubBin(t, map[string]string{
			"hugo": "echo \"$@\" >> " + log + "\nexit 0\n",
		})
		dir := t.TempDir()

		if err := runHugoModUpdate(dir); err != nil {
			t.Fatalf("expected success, got %v", err)
		}
		data, err := os.ReadFile(log)
		if err != nil {
			t.Fatalf("read call log: %v", err)
		}
		got := string(data)
		if !strings.Contains(got, "mod get -u") {
			t.Errorf("hugo mod get -u was not invoked, log=%q", got)
		}
		if !strings.Contains(got, "mod tidy") {
			t.Errorf("hugo mod tidy was not invoked, log=%q", got)
		}
	})

	t.Run("failure surfaces command and output", func(t *testing.T) {
		grStubBin(t, map[string]string{
			"hugo": "echo 'boom' 1>&2\nexit 1\n",
		})
		dir := t.TempDir()

		err := runHugoModUpdate(dir)
		if err == nil {
			t.Fatal("expected an error when hugo exits non-zero")
		}
		if !strings.Contains(err.Error(), "mod get -u failed") {
			t.Errorf("error should name the failing command, got %v", err)
		}
		if !strings.Contains(err.Error(), "boom") {
			t.Errorf("error should include the captured output, got %v", err)
		}
	})
}

// TestGrScaffoldDocsWriteError covers the scaffold write-failure branch:
// staging docs/content as a regular file makes every content/*/_index.md write
// fail with ENOTDIR.
func TestGrScaffoldDocsWriteError(t *testing.T) {
	grSetAutoOverwrite(t, true)
	root := t.TempDir()
	docsDir := filepath.Join(root, "docs")
	if err := os.MkdirAll(docsDir, 0o755); err != nil {
		t.Fatalf("mkdir docs: %v", err)
	}
	// content is a FILE, so scaffoldOnly paths nested under it cannot be created.
	if err := os.WriteFile(filepath.Join(docsDir, dirContent), []byte("x"), 0o644); err != nil {
		t.Fatalf("seed content-as-file: %v", err)
	}

	gen := NewDocsGenerator()
	err := gen.scaffoldDocs(root)
	if err == nil {
		t.Fatal("expected scaffoldDocs to fail writing under content/")
	}
	if FileExists(filepath.Join(root, miseTomlFile)) {
		t.Error("mise.toml was written after the site failed to scaffold")
	}
}
