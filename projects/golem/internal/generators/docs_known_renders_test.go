package generators

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

const (
	sidebarRel  = "docs/layouts/partials/docs/sidebar.html"
	docsHeadRel = "docs/layouts/partials/docs/head.html"
)

// managedDocsRepoPaths returns every managed docs file as a repo-relative path,
// sorted.
func managedDocsRepoPaths() []string {
	var paths []string
	for rel := range managedDocsTemplates() {
		paths = append(paths, docsDirName+"/"+rel)
	}
	sort.Strings(paths)
	return paths
}

// TestPriorDocsRendersAreNotCustomised pins priorDocsRenders against renders
// golem wrote earlier: an unedited one must be recognised as golem's, including
// a CRLF checkout of it, so it keeps receiving upgrades.
func TestPriorDocsRendersAreNotCustomised(t *testing.T) {
	root := previousNameWorkspace(t)
	for _, rel := range managedDocsRepoPaths() {
		if isCustomisedDocsFile(root, rel) {
			t.Errorf("%s is treated as customised; record its hash in priorDocsRenders", rel)
		}
		crlf := strings.ReplaceAll(readRepoFile(t, root, rel), "\n", "\r\n")
		writeRepoFile(t, root, rel, crlf)
		if isCustomisedDocsFile(root, rel) {
			t.Errorf("a CRLF checkout of %s is treated as customised", rel)
		}
	}
}

func TestIsCustomisedDocsFile(t *testing.T) {
	cases := []struct {
		name    string
		rel     string
		content string
		write   bool
		want    bool
	}{
		{name: "missing managed file", rel: sidebarRel, want: false},
		{name: "current render", rel: sidebarRel, content: sidebarHTMLTmpl, write: true, want: false},
		{name: "customised layout", rel: sidebarRel, content: "{{ define \"x\" }}{{ end }}\n", write: true, want: true},
		{name: "customised archetype", rel: "docs/archetypes/adr.md", content: "---\nstatus: Accepted\n---\n", write: true, want: true},
		{name: "unmanaged docs file", rel: "docs/layouts/partials/custom.html", content: "mine\n", write: true, want: false},
		{name: "path outside docs", rel: "layouts/partials/docs/sidebar.html", content: "mine\n", write: true, want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			if tc.write {
				writeRepoFile(t, root, tc.rel, tc.content)
			}
			if got := isCustomisedDocsFile(root, tc.rel); got != tc.want {
				t.Errorf("isCustomisedDocsFile(%s) = %v, want %v", tc.rel, got, tc.want)
			}
		})
	}
}

func TestIsOwnedDerivesCustomisedDocs(t *testing.T) {
	root := t.TempDir()
	writeRepoFile(t, root, sidebarRel, "customised\n")
	if !IsOwned(OwnershipTarget{Root: root, Path: sidebarRel, Kind: KindDocs}) {
		t.Error("a customised docs layout must be owned")
	}
	if IsOwned(OwnershipTarget{Root: root, Path: sidebarRel, Kind: KindWorkflow}) {
		t.Error("docs evidence must not apply to another kind")
	}
}

// TestDocsRenderOmitsStarterPagesForExistingSite is the regression for the
// placeholder getting-started/configuration/contributing pages `update
// workspace` added to duplicateguid/ipsec-operator's established docs site.
func TestDocsRenderOmitsStarterPagesForExistingSite(t *testing.T) {
	cases := []struct {
		name      string
		setup     func(t *testing.T, root string)
		wantPages bool
	}{
		{name: "no docs site", setup: func(*testing.T, string) {}, wantPages: true},
		{name: "site config exists", setup: func(t *testing.T, root string) { writeRepoFile(t, root, "docs/hugo.toml", "title = 'x'\n") }, wantPages: false},
		{name: "content tree exists", setup: func(t *testing.T, root string) { writeRepoFile(t, root, "docs/content/docs/guide.md", "# guide\n") }, wantPages: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			tc.setup(t, root)
			files, err := NewDocsGenerator().Render(root)
			if err != nil {
				t.Fatalf("Render: %v", err)
			}
			got := 0
			for i := range files {
				if isStarterDocsPage(files[i].Path) {
					got++
				}
			}
			if want := map[bool]int{true: len(starterDocsSections), false: 0}[tc.wantPages]; got != want {
				t.Errorf("rendered %d starter pages, want %d", got, want)
			}
		})
	}
}

func TestDocsSiteExistsEmptyRoot(t *testing.T) {
	if docsSiteExists("") {
		t.Error("an empty root has no docs site")
	}
}

// TestDocsTemplatesRenderNestedSectionsAndMermaid pins the generic Lotus Docs
// needs the ipsec-operator migration lost: the sidebar recurses into sections
// at any depth, and a section page loads Mermaid when its content has a
// diagram, as Lotus Docs' own single-page layout does.
func TestDocsTemplatesRenderNestedSectionsAndMermaid(t *testing.T) {
	const partial = `partial "inline/sidebar-pages.html"`
	define := strings.Index(sidebarHTMLTmpl, `{{ define "partials/inline/sidebar-pages.html" }}`)
	if define < 0 {
		t.Fatal("sidebar defines no recursive section partial")
	}
	if !strings.Contains(sidebarHTMLTmpl[define:], partial) {
		t.Error("the sidebar section partial does not recurse into nested sections")
	}
	if !strings.Contains(sidebarHTMLTmpl[:define], partial) {
		t.Error("the sidebar does not render top-level sections through the recursive partial")
	}
	for _, want := range []string{`.Page.Store.Get "hasMermaid"`, `"js/mermaid.min.js"`, "mermaid.initialize"} {
		assertContains(t, listHTMLTmpl, want)
	}
}

// TestUpdateWorkspacePreservesCustomisedDocs is the end-to-end regression for
// a reported bug: `update workspace --yes` on a repo whose docs
// site customises golem's layouts must leave them byte-identical, must not add
// placeholder pages, and must still upgrade the layouts it rendered unedited.
func TestUpdateWorkspacePreservesCustomisedDocs(t *testing.T) {
	root := previousNameWorkspace(t)
	customised := map[string]string{
		sidebarRel:                        "{{/* repo sidebar */}}\n<nav>{{ .Title }}</nav>\n",
		docsHeadRel:                       "{{/* repo head with mermaid */}}\n<script src=\"mermaid.js\"></script>\n",
		"docs/layouts/index.html":         "{{ define \"main\" }}{{ range site.Data.landing }}{{ end }}{{ end }}\n",
		"docs/layouts/partials/head.html": "<meta name=\"description\" content=\"repo\">\n",
	}
	for rel, content := range customised {
		writeRepoFile(t, root, rel, content)
	}
	for _, section := range starterDocsSections {
		if err := os.RemoveAll(filepath.Join(root, "docs", "content", "docs", section)); err != nil {
			t.Fatalf("removing %s: %v", section, err)
		}
	}

	if _, err := UpdateWorkspace(root, updateCLIVersion, UpdateWorkspaceOptions{AssumeYes: true, Out: &strings.Builder{}}); err != nil {
		t.Fatalf("UpdateWorkspace: %v", err)
	}

	for rel, content := range customised {
		if got := readRepoFile(t, root, rel); got != content {
			t.Errorf("%s was overwritten:\n%s", rel, changedLines(got, content))
		}
	}
	for _, section := range starterDocsSections {
		if _, err := os.Stat(filepath.Join(root, "docs", "content", "docs", section)); !os.IsNotExist(err) {
			t.Errorf("placeholder page %s was added to the existing site (err %v)", section, err)
		}
	}
	if got := readRepoFile(t, root, "docs/layouts/docs/list.html"); got != listHTMLTmpl {
		t.Errorf("the unedited list layout was not kept current:\n%s", changedLines(got, listHTMLTmpl))
	}
}
