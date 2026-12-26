package generators

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestDocsGeneratorName(t *testing.T) {
	gen := NewDocsGenerator()
	if gen.Name() != "Documentation" {
		t.Errorf("expected %q, got %q", "Documentation", gen.Name())
	}
}

func TestDocsGeneratorDescription(t *testing.T) {
	gen := NewDocsGenerator()
	desc := gen.Description()
	if !strings.Contains(desc, "docs") {
		t.Error("Description should mention docs")
	}
}

func TestDocsGeneratorRequiresNil(t *testing.T) {
	gen := NewDocsGenerator()
	if reqs := gen.Requires(); reqs != nil {
		t.Errorf("expected nil, got %v", reqs)
	}
}

func TestDocsGeneratorDetectAlwaysTrue(t *testing.T) {
	gen := NewDocsGenerator()
	if !gen.Detect(t.TempDir()) {
		t.Error("Detect should always return true")
	}
}

func TestDocsGeneratorSetConfirmed(t *testing.T) {
	gen := NewDocsGenerator()
	gen.SetConfirmed(true)
	if !gen.confirmed {
		t.Error("SetConfirmed(true) should set confirmed")
	}
}

func TestDocsGeneratorSkipsWhenNotConfirmed(t *testing.T) {
	tempDir := t.TempDir()
	gen := NewDocsGenerator()

	if err := gen.Generate(tempDir); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if DirExists(filepath.Join(tempDir, "docs")) {
		t.Error("should not create docs/ when not confirmed")
	}
}

func TestDocsGeneratorScaffoldFiles(t *testing.T) {
	tempDir := t.TempDir()
	gen := NewDocsGenerator()
	gen.confirmed = true

	if err := gen.Generate(tempDir); err != nil {
		t.Fatalf("Generate failed: %v", err)
	}

	expectedFiles := []string{
		filepath.Join(tempDir, "docs", "hugo.toml"),
		filepath.Join(tempDir, "docs", "go.mod"),
		filepath.Join(tempDir, "docs", "content", "_index.md"),
		filepath.Join(tempDir, "docs", "content", "docs", "_index.md"),
		filepath.Join(tempDir, "docs", "content", "docs", "getting-started", "_index.md"),
		filepath.Join(tempDir, "docs", "content", "docs", "configuration", "_index.md"),
		filepath.Join(tempDir, "docs", "content", "docs", "contributing", "_index.md"),
		filepath.Join(tempDir, "docs", "layouts", "index.html"),
		filepath.Join(tempDir, "docs", "layouts", "partials", "docs", "sidebar.html"),
		filepath.Join(tempDir, "docs", "assets", "css", "custom.css"),
		// Layout overrides for Lotus Docs theme
		filepath.Join(tempDir, "docs", "layouts", "_default", "baseof.html"),
		filepath.Join(tempDir, "docs", "layouts", "docs", "baseof.html"),
		filepath.Join(tempDir, "docs", "layouts", "docs", "list.html"),
		filepath.Join(tempDir, "docs", "layouts", "partials", "head.html"),
		filepath.Join(tempDir, "docs", "layouts", "partials", "header.html"),
		filepath.Join(tempDir, "docs", "layouts", "partials", "docs", "head.html"),
		filepath.Join(tempDir, "docs", "layouts", "partials", "docs", "top-header.html"),
		// ADR support
		filepath.Join(tempDir, "docs", "layouts", "docs", "adr-list.html"),
		filepath.Join(tempDir, "docs", "archetypes", "adr.md"),
		filepath.Join(tempDir, "docs", "archetypes", "default.md"),
		filepath.Join(tempDir, "docs", "content", "docs", "adrs", "_index.md"),
	}
	for _, f := range expectedFiles {
		assertFileExists(t, f)
	}
}

func TestDocsGeneratorScaffoldContainsHugoTheme(t *testing.T) {
	tempDir := t.TempDir()
	gen := NewDocsGenerator()
	gen.confirmed = true

	if err := gen.Generate(tempDir); err != nil {
		t.Fatalf("Generate failed: %v", err)
	}

	hugoToml := readFileStr(t, filepath.Join(tempDir, "docs", "hugo.toml"))
	assertContains(t, hugoToml, "lotusdocs")

	goMod := readFileStr(t, filepath.Join(tempDir, "docs", "go.mod"))
	assertContains(t, goMod, "lotusdocs")
}

func TestDocsGeneratorUpdatesLayoutsWhenDocsExists(t *testing.T) {
	tempDir := t.TempDir()
	mkdirs(t, filepath.Join(tempDir, "docs"))
	if err := os.WriteFile(filepath.Join(tempDir, "docs", "existing.txt"), []byte("keep"), 0644); err != nil {
		t.Fatal(err)
	}

	origAO := AutoOverwrite
	AutoOverwrite = true
	defer func() { AutoOverwrite = origAO }()

	gen := NewDocsGenerator()
	gen.confirmed = true

	if err := gen.Generate(tempDir); err != nil {
		t.Fatalf("Generate failed: %v", err)
	}

	// Existing files should remain untouched
	content := readFileStr(t, filepath.Join(tempDir, "docs", "existing.txt"))
	if content != "keep" {
		t.Error("existing file should be preserved")
	}

	// Hugo config should NOT be created since docs/ already existed
	if FileExists(filepath.Join(tempDir, "docs", "hugo.toml")) {
		t.Error("should not scaffold hugo.toml when docs/ already exists")
	}

	// But managed layout files should be created
	managedFiles := []string{
		filepath.Join(tempDir, "docs", "layouts", "_default", "baseof.html"),
		filepath.Join(tempDir, "docs", "layouts", "docs", "baseof.html"),
		filepath.Join(tempDir, "docs", "layouts", "docs", "list.html"),
		filepath.Join(tempDir, "docs", "layouts", "partials", "head.html"),
		filepath.Join(tempDir, "docs", "layouts", "partials", "header.html"),
		filepath.Join(tempDir, "docs", "layouts", "partials", "docs", "head.html"),
		filepath.Join(tempDir, "docs", "layouts", "partials", "docs", "top-header.html"),
		filepath.Join(tempDir, "docs", "layouts", "partials", "docs", "sidebar.html"),
		filepath.Join(tempDir, "docs", "layouts", "index.html"),
		filepath.Join(tempDir, "docs", "layouts", "docs", "adr-list.html"),
		filepath.Join(tempDir, "docs", "archetypes", "adr.md"),
		filepath.Join(tempDir, "docs", "archetypes", "default.md"),
	}
	for _, f := range managedFiles {
		assertFileExists(t, f)
	}
}

func TestDocsGeneratorUpdateSkipsKeepMarkedManagedFile(t *testing.T) {
	tempDir := t.TempDir()
	// A managed layout file the user has protected with the keep marker.
	keepPath := filepath.Join(tempDir, "docs", "layouts", "index.html")
	mkdirs(t, filepath.Dir(keepPath))
	const userContent = GolemKeepMarker + "\n<html>user-owned layout</html>\n"
	if err := os.WriteFile(keepPath, []byte(userContent), 0644); err != nil {
		t.Fatal(err)
	}

	// Update mode with AutoOverwrite would otherwise clobber the file.
	origAO := AutoOverwrite
	AutoOverwrite = true
	defer func() { AutoOverwrite = origAO }()

	gen := NewDocsGenerator()
	gen.confirmed = true

	if err := gen.Generate(tempDir); err != nil {
		t.Fatalf("Generate failed: %v", err)
	}

	// The keep-marked managed file must be left byte-for-byte untouched.
	if got := readFileStr(t, keepPath); got != userContent {
		t.Errorf("keep-marked managed file was overwritten:\ngot:\n%s\nwant:\n%s", got, userContent)
	}

	// A non-protected managed file should still be (re)written.
	assertFileExists(t, filepath.Join(tempDir, "docs", "archetypes", "default.md"))
}

func TestDocsGeneratorDoesNotCreateWorkflow(t *testing.T) {
	tempDir := t.TempDir()
	gen := NewDocsGenerator()
	gen.confirmed = true

	if err := gen.Generate(tempDir); err != nil {
		t.Fatalf("Generate failed: %v", err)
	}

	wfPath := filepath.Join(tempDir, ".github", "workflows", "documentation.yaml")
	if FileExists(wfPath) {
		t.Error("DocsGenerator should not create workflow files — that's GHPagesWorkflowGenerator's job")
	}
}

func TestDocsGeneratorScaffoldReadOnlyRoot(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("cannot test permission errors as root")
	}
	roDir := filepath.Join(t.TempDir(), "ro")
	if err := os.MkdirAll(roDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(roDir, 0555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(roDir, 0755) })

	gen := NewDocsGenerator()
	gen.confirmed = true

	origAO := AutoOverwrite
	AutoOverwrite = true
	defer func() { AutoOverwrite = origAO }()

	err := gen.Generate(roDir)
	if err == nil {
		t.Fatal("expected error for read-only root directory")
	}
}

func TestDocsGeneratorScaffoldADRSupport(t *testing.T) {
	tempDir := t.TempDir()
	gen := NewDocsGenerator()
	gen.confirmed = true

	if err := gen.Generate(tempDir); err != nil {
		t.Fatalf("Generate failed: %v", err)
	}

	// ADR archetype should contain status front matter
	adrArchetype := readFileStr(t, filepath.Join(tempDir, "docs", "archetypes", "adr.md"))
	assertContains(t, adrArchetype, "status")
	assertContains(t, adrArchetype, "deciders")
	assertContains(t, adrArchetype, "Decision Outcome")

	// ADR index should use adr-list layout
	adrsIndex := readFileStr(t, filepath.Join(tempDir, "docs", "content", "docs", "adrs", "_index.md"))
	assertContains(t, adrsIndex, `layout = "adr-list"`)

	// ADR timeline layout should exist
	adrList := readFileStr(t, filepath.Join(tempDir, "docs", "layouts", "docs", "adr-list.html"))
	assertContains(t, adrList, "adr-timeline")

	// Custom CSS should contain ADR timeline styles
	css := readFileStr(t, filepath.Join(tempDir, "docs", "assets", "css", "custom.css"))
	assertContains(t, css, ".adr-timeline")
	assertContains(t, css, ".adr-badge-accepted")
}

func TestDocsGeneratorScaffoldLayoutOverrides(t *testing.T) {
	tempDir := t.TempDir()
	gen := NewDocsGenerator()
	gen.confirmed = true

	if err := gen.Generate(tempDir); err != nil {
		t.Fatalf("Generate failed: %v", err)
	}

	// docs/baseof.html should contain superseded status handling
	docsBaseof := readFileStr(t, filepath.Join(tempDir, "docs", "layouts", "docs", "baseof.html"))
	assertContains(t, docsBaseof, "Superseded")

	// sidebar should have clickable section links
	sidebar := readFileStr(t, filepath.Join(tempDir, "docs", "layouts", "partials", "docs", "sidebar.html"))
	assertContains(t, sidebar, `href="{{ .Permalink }}"`)

	// list.html should render child pages as cards
	list := readFileStr(t, filepath.Join(tempDir, "docs", "layouts", "docs", "list.html"))
	assertContains(t, list, "card")
}

func TestDocsGeneratorUpdateManagedFiles(t *testing.T) {
	tempDir := t.TempDir()
	docsDir := filepath.Join(tempDir, "docs")

	// Simulate existing repo: create docs/ with user content and config
	mkdirs(t, filepath.Join(docsDir, "content", "docs", "getting-started"))
	mkdirs(t, filepath.Join(docsDir, "layouts", "docs"))
	if err := os.WriteFile(filepath.Join(docsDir, "hugo.toml"), []byte("title = 'My Docs'"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(docsDir, "content", "docs", "getting-started", "_index.md"), []byte("# Custom Guide"), 0644); err != nil {
		t.Fatal(err)
	}
	// An unedited render from an earlier release must be upgraded; a layout
	// the repo customised must survive untouched.
	stale := previousNameFiles(t)[sidebarRel]
	mkdirs(t, filepath.Join(docsDir, "layouts", "partials", "docs"))
	if err := os.WriteFile(filepath.Join(docsDir, "layouts", "partials", "docs", "sidebar.html"), []byte(stale), 0644); err != nil {
		t.Fatal(err)
	}
	const customList = "{{ define \"main\" }}repo-specific list{{ end }}\n"
	if err := os.WriteFile(filepath.Join(docsDir, "layouts", "docs", "list.html"), []byte(customList), 0644); err != nil {
		t.Fatal(err)
	}

	origAO := AutoOverwrite
	AutoOverwrite = true
	defer func() { AutoOverwrite = origAO }()

	gen := NewDocsGenerator()
	gen.confirmed = true
	if err := gen.Generate(tempDir); err != nil {
		t.Fatalf("Generate failed: %v", err)
	}

	// User content should be untouched
	got := readFileStr(t, filepath.Join(docsDir, "content", "docs", "getting-started", "_index.md"))
	if got != "# Custom Guide" {
		t.Errorf("user content was modified: %q", got)
	}
	// hugo.toml should be untouched
	got = readFileStr(t, filepath.Join(docsDir, "hugo.toml"))
	if got != "title = 'My Docs'" {
		t.Errorf("hugo.toml was modified: %q", got)
	}
	// Stale layout should be overwritten with new content
	baseof := readFileStr(t, filepath.Join(docsDir, "layouts", "docs", "baseof.html"))
	assertContains(t, baseof, "Superseded")
	if got := readFileStr(t, filepath.Join(docsDir, "layouts", "partials", "docs", "sidebar.html")); got != sidebarHTMLTmpl {
		t.Error("the prior release's sidebar was not upgraded to the current template")
	}
	if got := readFileStr(t, filepath.Join(docsDir, "layouts", "docs", "list.html")); got != customList {
		t.Errorf("customised layout was overwritten: %q", got)
	}
}

func TestDocsGeneratorEnsureADRCSS(t *testing.T) {
	t.Run("appends to existing CSS", func(t *testing.T) {
		tempDir := t.TempDir()
		cssDir := filepath.Join(tempDir, "docs", "assets", "css")
		mkdirs(t, cssDir)

		userCSS := ".my-class { color: red; }\n"
		if err := os.WriteFile(filepath.Join(cssDir, "custom.css"), []byte(userCSS), 0644); err != nil {
			t.Fatal(err)
		}

		origAO := AutoOverwrite
		AutoOverwrite = true
		defer func() { AutoOverwrite = origAO }()

		gen := NewDocsGenerator()
		gen.confirmed = true
		if err := gen.ensureADRCSS(tempDir); err != nil {
			t.Fatalf("ensureADRCSS failed: %v", err)
		}

		result := readFileStr(t, filepath.Join(cssDir, "custom.css"))
		assertContains(t, result, ".my-class")
		assertContains(t, result, ".adr-timeline")
	})

	t.Run("idempotent on repeated calls", func(t *testing.T) {
		tempDir := t.TempDir()
		cssDir := filepath.Join(tempDir, "docs", "assets", "css")
		mkdirs(t, cssDir)

		if err := os.WriteFile(filepath.Join(cssDir, "custom.css"), []byte("body{}\n"), 0644); err != nil {
			t.Fatal(err)
		}

		origAO := AutoOverwrite
		AutoOverwrite = true
		defer func() { AutoOverwrite = origAO }()

		gen := NewDocsGenerator()
		gen.confirmed = true

		// Run twice
		if err := gen.ensureADRCSS(tempDir); err != nil {
			t.Fatalf("first ensureADRCSS: %v", err)
		}
		first := readFileStr(t, filepath.Join(cssDir, "custom.css"))

		if err := gen.ensureADRCSS(tempDir); err != nil {
			t.Fatalf("second ensureADRCSS: %v", err)
		}
		second := readFileStr(t, filepath.Join(cssDir, "custom.css"))

		if first != second {
			t.Error("ensureADRCSS is not idempotent — content changed on second call")
		}
	})

	t.Run("creates file when missing", func(t *testing.T) {
		tempDir := t.TempDir()

		origAO := AutoOverwrite
		AutoOverwrite = true
		defer func() { AutoOverwrite = origAO }()

		gen := NewDocsGenerator()
		gen.confirmed = true
		if err := gen.ensureADRCSS(tempDir); err != nil {
			t.Fatalf("ensureADRCSS failed: %v", err)
		}

		result := readFileStr(t, filepath.Join(tempDir, "docs", "assets", "css", "custom.css"))
		assertContains(t, result, ".adr-timeline")
	})
}

func TestDocsGeneratorUpdateDoesNotCreateContentFiles(t *testing.T) {
	tempDir := t.TempDir()
	docsDir := filepath.Join(tempDir, "docs")
	mkdirs(t, docsDir)

	origAO := AutoOverwrite
	AutoOverwrite = true
	defer func() { AutoOverwrite = origAO }()

	gen := NewDocsGenerator()
	gen.confirmed = true
	if err := gen.Generate(tempDir); err != nil {
		t.Fatalf("Generate failed: %v", err)
	}

	contentFiles := []string{
		filepath.Join(docsDir, "hugo.toml"),
		filepath.Join(docsDir, "go.mod"),
		filepath.Join(docsDir, "content", "_index.md"),
		filepath.Join(docsDir, "content", "docs", "_index.md"),
		filepath.Join(docsDir, "content", "docs", "getting-started", "_index.md"),
		filepath.Join(docsDir, "content", "docs", "configuration", "_index.md"),
		filepath.Join(docsDir, "content", "docs", "contributing", "_index.md"),
		filepath.Join(docsDir, "content", "docs", "adrs", "_index.md"),
	}
	for _, f := range contentFiles {
		if FileExists(f) {
			t.Errorf("scaffold-only file should not be created on update: %s", f)
		}
	}
}

func TestExtractADRCSS(t *testing.T) {
	block := extractADRCSS(customCSSTmpl)
	if block == "" {
		t.Fatal("extractADRCSS returned empty string")
	}
	if !strings.Contains(block, ".adr-timeline") {
		t.Error("extracted block should contain .adr-timeline")
	}
	if strings.Contains(block, ".sidebar-section-link") {
		t.Error("extracted block should not contain sidebar CSS")
	}
}

func TestDocsGeneratorUpdateRunsHugoModWhenSet(t *testing.T) {
	tempDir := t.TempDir()
	mkdirs(t, filepath.Join(tempDir, "docs"))

	origAO := AutoOverwrite
	AutoOverwrite = true
	t.Cleanup(func() { AutoOverwrite = origAO })

	origLook := execLookPathFn
	execLookPathFn = func(string) (string, error) { return "/usr/bin/hugo", nil }
	t.Cleanup(func() { execLookPathFn = origLook })

	var gotDir string
	calls := 0
	origRun := hugoModUpdateFn
	hugoModUpdateFn = func(dir string) error { gotDir = dir; calls++; return nil }
	t.Cleanup(func() { hugoModUpdateFn = origRun })

	gen := NewDocsGenerator()
	gen.SetConfirmed(true)
	gen.SetUpdate(true)

	if err := gen.Generate(tempDir); err != nil {
		t.Fatalf("Generate failed: %v", err)
	}
	if calls != 1 {
		t.Fatalf("hugoModUpdateFn called %d times, want 1", calls)
	}
	if gotDir != filepath.Join(tempDir, "docs") {
		t.Errorf("hugo mod ran in %q, want docs dir", gotDir)
	}
}

func TestDocsGeneratorUpdateSkipsHugoModWhenUnset(t *testing.T) {
	tempDir := t.TempDir()
	mkdirs(t, filepath.Join(tempDir, "docs"))

	origAO := AutoOverwrite
	AutoOverwrite = true
	t.Cleanup(func() { AutoOverwrite = origAO })

	origRun := hugoModUpdateFn
	hugoModUpdateFn = func(string) error { t.Fatal("hugo mod must not run without SetUpdate(true)"); return nil }
	t.Cleanup(func() { hugoModUpdateFn = origRun })

	gen := NewDocsGenerator()
	gen.SetConfirmed(true) // update not set: init re-run path

	if err := gen.Generate(tempDir); err != nil {
		t.Fatalf("Generate failed: %v", err)
	}
}

func TestUpdateHugoModulesSkipsWhenHugoUnavailable(t *testing.T) {
	tests := []struct {
		name    string
		lookErr error
	}{
		{
			name:    "not found",
			lookErr: &exec.Error{Name: "hugo", Err: exec.ErrNotFound},
		},
		{
			name:    "other error",
			lookErr: errors.New("permission denied"),
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			origLook := execLookPathFn
			execLookPathFn = func(string) (string, error) { return "", tc.lookErr }
			t.Cleanup(func() { execLookPathFn = origLook })

			origRun := hugoModUpdateFn
			hugoModUpdateFn = func(string) error { t.Fatal("must not run hugo mod when binary unavailable"); return nil }
			t.Cleanup(func() { hugoModUpdateFn = origRun })

			if err := updateHugoModules(t.TempDir()); err != nil {
				t.Errorf("expected non-fatal skip, got error: %v", err)
			}
		})
	}
}

func TestUpdateHugoModulesNonFatalOnRunError(t *testing.T) {
	origLook := execLookPathFn
	execLookPathFn = func(string) (string, error) { return "/usr/bin/hugo", nil }
	t.Cleanup(func() { execLookPathFn = origLook })

	origRun := hugoModUpdateFn
	hugoModUpdateFn = func(string) error { return os.ErrPermission }
	t.Cleanup(func() { hugoModUpdateFn = origRun })

	if err := updateHugoModules(t.TempDir()); err != nil {
		t.Errorf("hugo mod failure must be non-fatal, got: %v", err)
	}
}

// A generated site may be published under a sub-path, so no scaffolded link
// may be anchored at the host root.
func TestDocsGeneratorScaffoldHasNoRootRelativeLinks(t *testing.T) {
	root := t.TempDir()
	gen := NewDocsGenerator()
	gen.confirmed = true
	if err := gen.Generate(root); err != nil {
		t.Fatalf("Generate failed: %v", err)
	}

	cases := []struct {
		name, file, forbidden string
	}{
		{name: "logo link falls back to the base URL", file: "hugo.toml", forbidden: "logoLinkURL"},
		{name: "home redirect stays under the base URL", file: filepath.Join("layouts", "index.html"), forbidden: "url=/"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := readFileStr(t, filepath.Join(root, docsDirName, tc.file))
			if strings.Contains(got, tc.forbidden) {
				t.Errorf("%s contains %q:\n%s", tc.file, tc.forbidden, got)
			}
		})
	}
}
