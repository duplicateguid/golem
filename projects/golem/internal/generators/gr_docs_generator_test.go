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

// TestGrExtractADRCSS covers the two branches of extractADRCSS: the sentinel is
// found (returns the tail from the marker) or absent (returns "").
func TestGrExtractADRCSS(t *testing.T) {
	t.Run("marker absent returns empty", func(t *testing.T) {
		if got := extractADRCSS("body { color: red; }"); got != "" {
			t.Errorf("expected empty string, got %q", got)
		}
	})

	t.Run("marker present returns tail", func(t *testing.T) {
		marker := "/* ============================================\n   " + adrCSSSentinel
		full := "preamble\n" + marker + "\n.timeline{}\n"
		got := extractADRCSS(full)
		if !strings.HasPrefix(got, "/* ") || !strings.Contains(got, adrCSSSentinel) {
			t.Errorf("expected the ADR block starting at the marker, got %q", got)
		}
		if strings.Contains(got, "preamble") {
			t.Errorf("extracted block should not include content before the marker, got %q", got)
		}
	})
}

// TestGrEnsureADRCSSNoBlock covers the early return when the custom.css template
// carries no ADR sentinel: ensureADRCSS must do nothing and touch no file. We
// temporarily blank the package-level template and restore it.
func TestGrEnsureADRCSSNoBlock(t *testing.T) {
	orig := customCSSTmpl
	customCSSTmpl = "/* plain css, no adr marker */\n"
	t.Cleanup(func() { customCSSTmpl = orig })

	root := t.TempDir()
	gen := NewDocsGenerator()
	if err := gen.ensureADRCSS(root); err != nil {
		t.Fatalf("ensureADRCSS should no-op when there is no ADR block, got %v", err)
	}
	cssPath := filepath.Join(root, "docs", "assets", "css", "custom.css")
	if _, err := os.Stat(cssPath); err == nil {
		t.Error("ensureADRCSS should not create custom.css when there is no ADR block")
	}
}

// TestGrEnsureADRCSSDeclineOverwrite covers the branch where an existing
// custom.css lacks the sentinel but the user declines the overwrite (offline
// confirm fails closed). ensureADRCSS must leave the file byte-for-byte intact.
func TestGrEnsureADRCSSDeclineOverwrite(t *testing.T) {
	grSetAutoOverwrite(t, false)
	root := t.TempDir()
	cssPath := filepath.Join(root, "docs", "assets", "css", "custom.css")
	if err := os.MkdirAll(filepath.Dir(cssPath), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	original := "body { color: rebeccapurple; }\n"
	if err := os.WriteFile(cssPath, []byte(original), 0o644); err != nil {
		t.Fatalf("seed css: %v", err)
	}

	gen := NewDocsGenerator()
	if err := gen.ensureADRCSS(root); err != nil {
		t.Fatalf("ensureADRCSS should return nil when the user declines, got %v", err)
	}
	got, err := os.ReadFile(cssPath)
	if err != nil {
		t.Fatalf("read back: %v", err)
	}
	if string(got) != original {
		t.Errorf("declined overwrite must leave the file untouched, got %q", got)
	}
	if strings.Contains(string(got), adrCSSSentinel) {
		t.Error("ADR block should not have been appended after decline")
	}
}

// TestGrEnsureADRCSSReadError covers the read-failure branch: when custom.css is
// actually a directory, os.ReadFile fails and ensureADRCSS returns a wrapped
// error.
func TestGrEnsureADRCSSReadError(t *testing.T) {
	root := t.TempDir()
	cssPath := filepath.Join(root, "docs", "assets", "css", "custom.css")
	if err := os.MkdirAll(cssPath, 0o755); err != nil {
		t.Fatalf("mkdir css-as-dir: %v", err)
	}

	gen := NewDocsGenerator()
	err := gen.ensureADRCSS(root)
	if err == nil {
		t.Fatal("expected a read error when custom.css is a directory")
	}
	if !strings.Contains(err.Error(), "reading") {
		t.Errorf("error should describe the failed read, got %v", err)
	}
}

// TestGrUpdateManagedDocsPropagatesADRError drives updateManagedDocs far enough
// to invoke ensureADRCSS and propagate its error. The managed layout writes
// succeed first (docs/ exists), then the custom.css-as-directory makes
// ensureADRCSS fail, which updateManagedDocs returns.
func TestGrUpdateManagedDocsPropagatesADRError(t *testing.T) {
	root := t.TempDir()
	cssPath := filepath.Join(root, "docs", "assets", "css", "custom.css")
	if err := os.MkdirAll(cssPath, 0o755); err != nil {
		t.Fatalf("mkdir css-as-dir: %v", err)
	}

	gen := NewDocsGenerator()
	err := gen.updateManagedDocs(root)
	if err == nil {
		t.Fatal("expected updateManagedDocs to propagate the ADR CSS read error")
	}
	if !strings.Contains(err.Error(), "reading") {
		t.Errorf("error should originate from ensureADRCSS, got %v", err)
	}
	// The managed layout refresh runs before ensureADRCSS, so its files exist.
	if _, statErr := os.Stat(filepath.Join(root, "docs", "layouts", "index.html")); statErr != nil {
		t.Errorf("managed layout files should be written before the failure: %v", statErr)
	}
}

// TestGrScaffoldDocsWriteError covers the scaffold-only write-failure branch:
// staging docs/content as a regular file makes every content/*/_index.md write
// fail with ENOTDIR while the managed layout writes still succeed.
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
	// The managed layouts live outside content/ and are written successfully.
	if _, statErr := os.Stat(filepath.Join(docsDir, "layouts", "index.html")); statErr != nil {
		t.Errorf("managed layout should still be scaffolded: %v", statErr)
	}
}
