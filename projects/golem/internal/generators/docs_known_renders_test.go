package generators

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const sidebarRel = "docs/layouts/partials/docs/sidebar.html"

// previousNameDocsFiles returns the repo-relative paths of the docs files of the
// previous-name fixture that golem has ever recorded a render of, sorted.
func previousNameDocsFiles(t *testing.T) []string {
	t.Helper()
	var paths []string
	for rel := range previousNameFiles(t) {
		if inDocs, ok := strings.CutPrefix(rel, docsDirName+"/"); ok && priorDocsRenders[inDocs] != nil {
			paths = append(paths, rel)
		}
	}
	slices.Sort(paths)
	return paths
}

// TestUnchangedGolemDocsFiles pins priorDocsRenders against renders golem wrote
// earlier: an unedited one must be recognised as golem's, including a CRLF
// checkout of it, and an edited one must not be.
func TestUnchangedGolemDocsFiles(t *testing.T) {
	root := previousNameWorkspace(t)
	want := previousNameDocsFiles(t)
	if len(want) < 10 {
		t.Fatalf("the fixture holds only %d golem docs files: %v", len(want), want)
	}
	if got := unchangedGolemDocsFiles(root); !slices.Equal(got, want) {
		t.Errorf("recognised %v, want %v", got, want)
	}

	for _, rel := range want {
		writeRepoFile(t, root, rel, strings.ReplaceAll(readRepoFile(t, root, rel), "\n", "\r\n"))
	}
	if got := unchangedGolemDocsFiles(root); !slices.Equal(got, want) {
		t.Errorf("recognised of a CRLF checkout %v, want %v", got, want)
	}

	appendRepoFile(t, root, sidebarRel, "<!-- mine -->\n")
	if got := unchangedGolemDocsFiles(root); slices.Contains(got, sidebarRel) {
		t.Errorf("an edited sidebar is recognised as golem's: %v", got)
	}
}

// The render golem wrote last must be recorded too, not only the older ones.
func TestLastRendersAreRecorded(t *testing.T) {
	root := t.TempDir()
	writeRepoFile(t, root, "docs/layouts/index.html", oldIndexLayout)
	want := []string{"docs/layouts/index.html"}
	if got := unchangedGolemDocsFiles(root); !slices.Equal(got, want) {
		t.Errorf("recognised %v, want %v", got, want)
	}
}

// TestDocsFilesAreNotManaged holds drift, update workspace and eject to what
// generate does: golem owns no layout, archetype or stylesheet of a docs site,
// so none is planned and none is rewritten.
func TestDocsFilesAreNotManaged(t *testing.T) {
	root := previousNameWorkspace(t)
	before := map[string]string{}
	for _, rel := range previousNameDocsFiles(t) {
		before[rel] = readRepoFile(t, root, rel)
	}

	report, err := DetectDrift(root, updateCLIVersion)
	if err != nil {
		t.Fatalf("DetectDrift: %v", err)
	}
	for rel := range before {
		if fd, ok := findDrift(report, rel); ok {
			t.Errorf("%s is reported as %v", rel, fd.State)
		}
	}

	if _, err := UpdateWorkspace(root, updateCLIVersion, UpdateWorkspaceOptions{AssumeYes: true, Out: &strings.Builder{}}); err != nil {
		t.Fatalf("UpdateWorkspace: %v", err)
	}
	for rel, content := range before {
		if got := readRepoFile(t, root, rel); got != content {
			t.Errorf("%s was rewritten:\n%s", rel, changedLines(got, content))
		}
	}
	for _, section := range starterDocsSections {
		if err := os.RemoveAll(filepath.Join(root, "docs", "content", "docs", section)); err != nil {
			t.Fatalf("removing %s: %v", section, err)
		}
	}
	if _, err := UpdateWorkspace(root, updateCLIVersion, UpdateWorkspaceOptions{AssumeYes: true, Out: &strings.Builder{}}); err != nil {
		t.Fatalf("UpdateWorkspace: %v", err)
	}
	for _, section := range starterDocsSections {
		if _, err := os.Stat(filepath.Join(root, "docs", "content", "docs", section)); !os.IsNotExist(err) {
			t.Errorf("placeholder page %s was added to the existing site (err %v)", section, err)
		}
	}
	if FileExists(filepath.Join(root, miseTomlFile)) {
		t.Error("an existing site was given a mise.toml")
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
