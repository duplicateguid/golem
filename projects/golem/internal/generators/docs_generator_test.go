package generators

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// newSiteFiles are the files golem writes for a new docs site, besides the
// root mise.toml.
var newSiteFiles = []string{
	"docs/content/docs/_index.md",
	"docs/content/docs/adrs/_index.md",
	"docs/content/docs/configuration/_index.md",
	"docs/content/docs/contributing/_index.md",
	"docs/content/docs/getting-started/_index.md",
	"docs/go.mod",
	"docs/hugo.toml",
}

// oldIndexLayout is the redirect golem wrote to docs/layouts/index.html before
// it moved to the arcane-docs theme.
const oldIndexLayout = "<!-- Remove this file to use a landing page instead. -->\n" +
	"<!DOCTYPE html>\n<html>\n<head>\n" +
	"    <meta http-equiv=\"refresh\" content=\"0; url={{ \"docs/\" | relLangURL }}\" />\n" +
	"</head>\n<body>\n</body>\n</html>\n"

// arcaneSiteConfig is the smallest hugo.toml of a site on the arcane-docs theme.
const arcaneSiteConfig = "title = 'x'\n[module]\n[[module.imports]]\npath = \"udit.ca/arcane-docs\"\n"

// generateDocs runs the docs generator against root, confirmed, in update mode
// when update is set, and returns what it printed.
func generateDocs(t *testing.T, root string, update bool) string {
	t.Helper()
	gen := NewDocsGenerator()
	gen.SetConfirmed(true)
	gen.SetUpdate(update)
	return captureOutput(t, func() {
		if err := gen.Generate(root); err != nil {
			t.Fatalf("Generate: %v", err)
		}
	})
}

// stubHugo makes hugo look installed and counts the module updates run.
func stubHugo(t *testing.T) *int {
	t.Helper()
	origLook, origRun := execLookPathFn, hugoModUpdateFn
	calls := 0
	execLookPathFn = func(string) (string, error) { return "/usr/bin/hugo", nil }
	hugoModUpdateFn = func(string) error { calls++; return nil }
	t.Cleanup(func() { execLookPathFn, hugoModUpdateFn = origLook, origRun })
	return &calls
}

// regularFiles returns the sorted slash-separated paths of the files under root.
func regularFiles(t *testing.T, root string) []string {
	t.Helper()
	var files []string
	for rel, content := range snapshotTree(t, root) {
		if content != dirMarker {
			files = append(files, filepath.ToSlash(rel))
		}
	}
	slices.Sort(files)
	return files
}

func TestDocsGeneratorMetadata(t *testing.T) {
	gen := NewDocsGenerator()
	if gen.Name() != "Documentation" {
		t.Errorf("Name() = %q", gen.Name())
	}
	assertContains(t, gen.Description(), "arcane-docs")
	if gen.Requires() != nil {
		t.Errorf("Requires() = %v, want nil", gen.Requires())
	}
	if !gen.Detect(t.TempDir()) {
		t.Error("Detect should always return true")
	}
	gen.SetConfirmed(true)
	if !gen.confirmed {
		t.Error("SetConfirmed(true) should set confirmed")
	}
}

func TestDocsGeneratorSkipsWhenNotConfirmed(t *testing.T) {
	root := t.TempDir()
	if err := NewDocsGenerator().Generate(root); err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if got := regularFiles(t, root); len(got) != 0 {
		t.Errorf("unconfirmed generate wrote %v", got)
	}
}

func TestDocsGeneratorScaffoldsTheSmallestSite(t *testing.T) {
	root := t.TempDir()
	generateDocs(t, root, false)

	want := append(slices.Clone(newSiteFiles), miseTomlFile)
	slices.Sort(want)
	if got := regularFiles(t, root); !slices.Equal(got, want) {
		t.Errorf("scaffolded %v, want %v", got, want)
	}
}

func TestDocsGeneratorScaffoldImportsArcaneDocs(t *testing.T) {
	root := t.TempDir()
	generateDocs(t, root, false)

	if !importsArcaneDocs(filepath.Join(root, docsDirName)) {
		t.Error("the scaffolded site does not import arcane-docs")
	}
	config := readRepoFile(t, root, "docs/hugo.toml")
	assertContains(t, config, `_merge = "deep"`)
	assertContains(t, config, `proxy = "https://proxy.golang.org,direct"`)
	for _, commented := range []string{"# github = ", "# editPage = true", "# repoURL = ", "# repoBranch = "} {
		assertContains(t, config, commented)
	}
	// The theme decides these; a logo or a blog link would lead nowhere.
	for _, unwanted := range []string{"lotusdocs\"", "errorLevel", "logo", "blog", "Overview"} {
		assertNotContains(t, config, unwanted)
	}
}

func TestDocsGeneratorScaffoldGoModRequiresNothing(t *testing.T) {
	pinGoVersions(t, "go1.27.5", "go1.27.5")
	root := t.TempDir()
	generateDocs(t, root, false)

	if got, want := readRepoFile(t, root, "docs/go.mod"), "module docs\n\ngo 1.27.5\n"; got != want {
		t.Errorf("go.mod = %q, want %q", got, want)
	}
}

func TestDocsGeneratorScaffoldWritesMiseToml(t *testing.T) {
	pinGoVersions(t, "go1.27.5", "go1.27.5")
	root := t.TempDir()
	generateDocs(t, root, false)

	got := readRepoFile(t, root, miseTomlFile)
	assertContains(t, got, "[tools]\n"+strings.Join(miseTools(), "\n")+"\n")
	assertContains(t, got, `go = "1.27.5"`)
	assertContains(t, got, `hugo = "`+docsHugoVersion+`"`)
	assertContains(t, got, `"github:sass/dart-sass" = "`+docsDartSassVersion+`"`)
}

func TestDocsGeneratorKeepsAnExistingMiseConfig(t *testing.T) {
	const own = "[tools]\nnode = \"24\"\n"
	for _, config := range miseConfigFiles {
		t.Run(config, func(t *testing.T) {
			pinGoVersions(t, "go1.27.5", "go1.27.5")
			root := t.TempDir()
			writeRepoFile(t, root, config, own)

			out := generateDocs(t, root, false)

			if got := readRepoFile(t, root, config); got != own {
				t.Errorf("%s was changed to %q", config, got)
			}
			if config != miseTomlFile && FileExists(filepath.Join(root, miseTomlFile)) {
				t.Error("a second mise config was written beside " + config)
			}
			if config == toolVersionsFile {
				assertContains(t, out, "`"+config+"` already sets")
				assertContains(t, out, "add a "+miseTomlFile+" with:")
				assertContains(t, out, "[tools]")
			} else {
				assertContains(t, out, config+" already exists")
			}
			for _, line := range miseTools() {
				assertContains(t, out, line)
			}
			assertFileExists(t, filepath.Join(root, "docs", "hugo.toml"))
		})
	}
}

// TestDocsUpdateOfArcaneSite is the row of the update table for a site that
// imports arcane-docs: the go directive is raised, no module command runs, and
// the unedited golem files left behind are listed and not deleted.
func TestDocsUpdateOfArcaneSite(t *testing.T) {
	pinGoVersions(t, "go1.27.5", "go1.27.5")
	calls := stubHugo(t)
	root := t.TempDir()
	writeRepoFile(t, root, "docs/hugo.toml", arcaneSiteConfig)
	writeRepoFile(t, root, "docs/go.mod", "module docs\n\ngo 1.20\n")
	writeRepoFile(t, root, "docs/layouts/index.html", oldIndexLayout)
	writeRepoFile(t, root, "docs/layouts/partials/docs/sidebar.html", "<nav>mine</nav>\n")
	before := regularFiles(t, root)

	out := generateDocs(t, root, true)

	assertContains(t, out, "docs/layouts/index.html is an unedited golem file")
	assertContains(t, out, "can be deleted")
	assertNotContains(t, out, "sidebar.html")
	assertNotContains(t, out, convertDocsNote)
	if *calls != 0 {
		t.Errorf("hugo mod ran %d times on an arcane site", *calls)
	}
	if got := regularFiles(t, root); !slices.Equal(got, before) {
		t.Errorf("files = %v, want %v", got, before)
	}
	assertContains(t, readRepoFile(t, root, "docs/go.mod"), "go 1.27.5")
	if got := readRepoFile(t, root, "docs/hugo.toml"); got != arcaneSiteConfig {
		t.Errorf("hugo.toml was rewritten: %q", got)
	}
}

func TestDocsUpdateOfArcaneSiteWithoutLeftovers(t *testing.T) {
	calls := stubHugo(t)
	root := t.TempDir()
	writeRepoFile(t, root, "docs/hugo.toml", arcaneSiteConfig)

	out := generateDocs(t, root, true)

	assertNotContains(t, out, "unedited golem file")
	if *calls != 0 {
		t.Errorf("hugo mod ran %d times on an arcane site", *calls)
	}
}

// TestDocsUpdateOfAnotherThemeSite is the other row: the layouts stay, one line
// says how to convert, and the go directive and the modules are updated.
func TestDocsUpdateOfAnotherThemeSite(t *testing.T) {
	pinGoVersions(t, "go1.27.5", "go1.27.5")
	calls := stubHugo(t)
	root := t.TempDir()
	const config = "title = 'x'\n[[module.imports]]\npath = \"github.com/colinwilson/lotusdocs\"\n"
	writeRepoFile(t, root, "docs/hugo.toml", config)
	writeRepoFile(t, root, "docs/go.mod", "module docs\n\ngo 1.20\n")
	writeRepoFile(t, root, "docs/layouts/index.html", oldIndexLayout)
	before := regularFiles(t, root)

	out := generateDocs(t, root, true)

	assertContains(t, out, convertDocsNote)
	if strings.Count(out, "moving-an-existing-docs-site-to-arcane-docs") != 1 {
		t.Errorf("want one line on converting, got:\n%s", out)
	}
	assertNotContains(t, out, "unedited golem file")
	if *calls != 1 {
		t.Errorf("hugo mod ran %d times, want 1", *calls)
	}
	if got := regularFiles(t, root); !slices.Equal(got, before) {
		t.Errorf("files = %v, want %v", got, before)
	}
	if got := readRepoFile(t, root, "docs/layouts/index.html"); got != oldIndexLayout {
		t.Error("a layout was changed")
	}
	if got := readRepoFile(t, root, "docs/hugo.toml"); got != config {
		t.Errorf("hugo.toml was rewritten: %q", got)
	}
	assertContains(t, readRepoFile(t, root, "docs/go.mod"), "go 1.27.5")
}

func TestDocsGeneratorWritesNothingToAnExistingSiteWithoutUpdate(t *testing.T) {
	calls := stubHugo(t)
	root := t.TempDir()
	writeRepoFile(t, root, "docs/existing.txt", "keep")
	before := snapshotTree(t, root)

	generateDocs(t, root, false)

	assertSnapshotsEqual(t, before, snapshotTree(t, root))
	if *calls != 0 {
		t.Errorf("hugo mod ran %d times without --update", *calls)
	}
}

func TestDocsGeneratorDoesNotCreateWorkflow(t *testing.T) {
	root := t.TempDir()
	generateDocs(t, root, false)
	if FileExists(filepath.Join(root, ".github", "workflows", "documentation.yaml")) {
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
	if err := gen.Generate(roDir); err == nil {
		t.Fatal("expected error for read-only root directory")
	}
}

// renderedDocsPaths returns the sorted paths the docs generator plans for root.
func renderedDocsPaths(t *testing.T, root string) []string {
	t.Helper()
	files, err := NewDocsGenerator().Render(root)
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	var paths []string
	for i := range files {
		if files[i].Mode != WriteModeCreate || files[i].Kind != KindDocs {
			t.Errorf("%s: mode %v kind %q, want a create-mode docs file", files[i].Path, files[i].Mode, files[i].Kind)
		}
		paths = append(paths, filepath.ToSlash(files[i].Path))
	}
	return paths
}

func TestDocsRenderPlan(t *testing.T) {
	// established is the plan of a site that exists: no starter pages, no mise.toml.
	established := []string{
		"docs/content/docs/_index.md",
		"docs/content/docs/adrs/_index.md",
		"docs/go.mod",
		"docs/hugo.toml",
	}
	withoutHugoToml := slices.DeleteFunc(slices.Clone(established), func(p string) bool { return p == "docs/hugo.toml" })
	newSite := append(slices.Clone(newSiteFiles), miseTomlFile)
	slices.Sort(newSite)

	cases := []struct {
		name  string
		files map[string]string
		want  []string
	}{
		{name: "new site", want: newSite},
		{name: "new site with its own mise config", files: map[string]string{miseTomlFile: "[tools]\n"}, want: newSiteFiles},
		{name: "existing hugo.toml", files: map[string]string{"docs/hugo.toml": "x = 1\n"}, want: established},
		{name: "existing content tree", files: map[string]string{"docs/content/a.md": "a\n"}, want: established},
		{name: "configured by config.toml", files: map[string]string{"docs/config.toml": "x = 1\n"}, want: withoutHugoToml},
		{name: "configured by hugo.yaml", files: map[string]string{"docs/hugo.yaml": "x: 1\n"}, want: withoutHugoToml},
		{name: "configured by a config directory", files: map[string]string{"docs/config/_default/hugo.toml": "x = 1\n"}, want: withoutHugoToml},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			for rel, content := range tc.files {
				writeRepoFile(t, root, rel, content)
			}
			got := renderedDocsPaths(t, root)
			if !slices.Equal(got, tc.want) {
				t.Errorf("planned %v, want %v", got, tc.want)
			}
		})
	}
}

func TestUpdateHugoModulesSkipsWhenHugoUnavailable(t *testing.T) {
	tests := []struct {
		name    string
		lookErr error
	}{
		{name: "not found", lookErr: &exec.Error{Name: "hugo", Err: exec.ErrNotFound}},
		{name: "other error", lookErr: errors.New("permission denied")},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			calls := stubHugo(t)
			execLookPathFn = func(string) (string, error) { return "", tc.lookErr }

			if err := updateHugoModules(t.TempDir()); err != nil {
				t.Errorf("expected non-fatal skip, got error: %v", err)
			}
			if *calls != 0 {
				t.Error("must not run hugo mod when the binary is unavailable")
			}
		})
	}
}

func TestUpdateHugoModulesNonFatalOnRunError(t *testing.T) {
	stubHugo(t)
	hugoModUpdateFn = func(string) error { return os.ErrPermission }

	if err := updateHugoModules(t.TempDir()); err != nil {
		t.Errorf("hugo mod failure must be non-fatal, got: %v", err)
	}
}

// A generated site may be published under a sub-path, so no scaffolded link
// may be anchored at the host root.
func TestDocsGeneratorScaffoldHasNoRootRelativeLinks(t *testing.T) {
	root := t.TempDir()
	generateDocs(t, root, false)

	for _, rel := range newSiteFiles {
		got := readRepoFile(t, root, rel)
		for _, forbidden := range []string{"](/", "url = \"/docs", "logoLinkURL"} {
			if strings.Contains(got, forbidden) {
				t.Errorf("%s contains %q", rel, forbidden)
			}
		}
	}
}

// The files golem no longer writes must stay gone from a new site.
func TestDocsGeneratorScaffoldHasNoLayoutsArchetypesOrStylesheet(t *testing.T) {
	root := t.TempDir()
	generateDocs(t, root, false)

	for rel := range priorDocsRenders {
		if FileExists(filepath.Join(root, docsDirName, filepath.FromSlash(rel))) {
			t.Errorf("golem wrote %s, which the theme provides", rel)
		}
	}
}

// homePageRel is the content file of the site's home page. The theme redirects
// / to /docs/, so golem no longer writes it, and an existing site keeps its own.
const homePageRel = "docs/content/_index.md"

// TestDocsGeneratorLeavesExistingHomePageAlone checks that generating docs on an
// existing site neither plans nor rewrites docs/content/_index.md, in both the
// plain and the update mode.
func TestDocsGeneratorLeavesExistingHomePageAlone(t *testing.T) {
	const homePage = "---\ntitle: mine\n---\n\nedited by the repository\n"
	fixtures := []struct {
		name  string
		files map[string]string
	}{
		{name: "existing content tree", files: map[string]string{"docs/content/a.md": "a\n"}},
		{name: "existing hugo.toml", files: map[string]string{"docs/hugo.toml": "x = 1\n"}},
	}
	for _, fx := range fixtures {
		t.Run(fx.name, func(t *testing.T) {
			for _, update := range []bool{false, true} {
				root := t.TempDir()
				stubHugo(t)
				for rel, content := range fx.files {
					writeRepoFile(t, root, rel, content)
				}
				writeRepoFile(t, root, homePageRel, homePage)

				if got := renderedDocsPaths(t, root); slices.Contains(got, homePageRel) {
					t.Errorf("update=%v: plan includes %s: %v", update, homePageRel, got)
				}
				generateDocs(t, root, update)
				if got := readRepoFile(t, root, homePageRel); got != homePage {
					t.Errorf("update=%v: %s changed to %q", update, homePageRel, got)
				}
			}
		})
	}
}
