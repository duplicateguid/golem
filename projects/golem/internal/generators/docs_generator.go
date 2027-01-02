package generators

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"charm.land/huh/v2"
)

const (
	dirContent   = "content"
	indexFile    = "_index.md"
	hugoTomlFile = "hugo.toml"
	goModFile    = "go.mod"
)

// The docs site tools golem pins in a new repository's mise.toml. They match the
// hugo-version default and the Dart Sass version of the golem-docs.yaml
// reusable workflow, so a local build and CI agree.
const (
	docsHugoVersion     = "0.173.2"
	docsDartSassVersion = "1.83.0"
)

// convertDocsNote tells the owner of a docs site built on another theme how to
// move it. golem never converts a site itself.
const convertDocsNote = "docs/ does not import " + arcaneDocsModule + ". golem does not convert a site; " +
	"to move it, see https://duplicateguid.github.io/golem/docs/cli-reference/generate/" +
	"#moving-an-existing-docs-site-to-arcane-docs"

// DocsGenerator scaffolds a Hugo documentation site under docs/, unless the
// repository keeps its site elsewhere (see externalDocsSite).
type DocsGenerator struct {
	confirmed bool
	update    bool
}

// NewDocsGenerator creates a DocsGenerator.
func NewDocsGenerator() *DocsGenerator {
	return &DocsGenerator{}
}

func (g *DocsGenerator) Name() string { return "Documentation" }

func (g *DocsGenerator) Description() string {
	return "Scaffolds a docs/ directory with a Hugo site that uses the arcane-docs theme."
}

func (g *DocsGenerator) Requires() []string { return nil }

func (g *DocsGenerator) Detect(root string) bool { return externalDocsSite(root) == "" }

func (g *DocsGenerator) SetConfirmed(v bool) { g.confirmed = v }

// SetUpdate enables update mode. In update mode, when docs/ already exists,
// Generate raises the go directive of docs/go.mod and, for a site on another
// theme, upgrades its Hugo module dependencies. It implements Updater.
func (g *DocsGenerator) SetUpdate(v bool) { g.update = v }

func (g *DocsGenerator) Prompt() error {
	if g.confirmed {
		return nil
	}
	return huh.NewConfirm().
		Title("Set up documentation?").
		Description("Scaffolds docs/ directory if missing.").
		Affirmative("Yes").
		Negative("Skip").
		Value(&g.confirmed).
		WithTheme(GolemTheme()).
		Run()
}

func (g *DocsGenerator) Generate(root string) error {
	if !g.confirmed {
		return nil
	}
	if dir := externalDocsSite(root); dir != "" {
		reportExternalDocsSite(dir)
		return nil
	}

	if !DirExists(filepath.Join(root, docsDirName)) {
		PrintInfo("Scaffolding docs/ directory")
		return g.scaffoldDocs(root)
	}

	return g.updateDocsSite(root)
}

// Render renders the docs scaffold to memory without writing. Every file is
// create-only, so it is the repository's own once written; golem owns no layout,
// archetype or stylesheet of a docs site. The Hugo module upgrade and the go.mod
// bump are write-time side effects of Generate and are not part of the plan.
//
// A new site also gets a root mise.toml, unless the repository already has a
// mise configuration. An established site is not given the starter content
// pages, nor a hugo.toml beside a Hugo configuration of another name, which
// would convert it.
func (g *DocsGenerator) Render(root string) ([]RenderedFile, error) {
	if externalDocsSite(root) != "" {
		return nil, nil
	}
	existingSite := docsSiteExists(root)
	var files []RenderedFile
	for path, content := range g.scaffoldFiles(docsDirName) {
		if existingSite && omittedForExistingSite(root, path) {
			continue
		}
		files = append(files, newRenderedFile(path, []byte(content), WriteModeCreate, KindDocs))
	}
	if !existingSite && miseConfig(root) == "" {
		files = append(files, newRenderedFile(miseTomlFile, []byte(renderMiseToml()), WriteModeCreate, KindDocs))
	}
	sortRenderedFiles(files)
	return files, nil
}

// omittedForExistingSite reports whether the scaffold file at path is left out
// of the plan of a repository that already has a docs site.
func omittedForExistingSite(root, path string) bool {
	if isStarterDocsPage(path) {
		return true
	}
	return filepath.Base(path) == hugoTomlFile && hasOtherHugoConfig(filepath.Join(root, docsDirName))
}

// starterDocsSections are the scaffold's placeholder content sections, written
// only when golem creates a docs site from scratch.
var starterDocsSections = []string{"getting-started", "configuration", "contributing", "adrs"}

// isStarterDocsPage reports whether path (as produced by scaffoldFiles) is one
// of the scaffold's placeholder content pages.
func isStarterDocsPage(path string) bool {
	for _, section := range starterDocsSections {
		if filepath.Base(filepath.Dir(path)) == section && filepath.Base(path) == indexFile {
			return true
		}
	}
	return false
}

// docsSiteExists reports whether root already has a Hugo docs site: a docs/
// directory carrying a site config or a content tree.
func docsSiteExists(root string) bool {
	if root == "" {
		return false
	}
	docsDir := filepath.Join(root, docsDirName)
	return FileExists(filepath.Join(docsDir, hugoTomlFile)) ||
		hasOtherHugoConfig(docsDir) ||
		DirExists(filepath.Join(docsDir, dirContent))
}

// ---------- docs scaffold (loaded from embedded templates) ----------

var hugoTomlTmpl = MustLoadTemplate("templates/docs/hugo.toml.tmpl")
var goModTmpl = MustLoadTemplate("templates/docs/go.mod.tmpl")
var miseTomlTmpl = MustLoadTemplate("templates/docs/mise.toml.tmpl")
var docsIndexTmpl = MustLoadTemplate("templates/docs/docs_index.md.tmpl")
var gettingStartedTmpl = MustLoadTemplate("templates/docs/getting-started.md.tmpl")
var configurationTmpl = MustLoadTemplate("templates/docs/configuration.md.tmpl")
var contributingTmpl = MustLoadTemplate("templates/docs/contributing.md.tmpl")
var adrsIndexTmpl = MustLoadTemplate("templates/docs/adrs_index.md.tmpl")

// scaffoldDocs writes a new docs site and the repository's mise.toml.
func (g *DocsGenerator) scaffoldDocs(root string) error {
	files := g.scaffoldFiles(filepath.Join(root, docsDirName))
	for _, path := range slices.Sorted(maps.Keys(files)) {
		if err := WriteFileWithPrompt(path, files[path]); err != nil {
			return err
		}
	}
	return writeMiseConfig(root)
}

// writeMiseConfig writes the root mise.toml, or prints what to add to the
// repository's own mise configuration, which golem never edits.
func writeMiseConfig(root string) error {
	if note := miseNote(root); note != "" {
		PrintInfo(note)
		return nil
	}
	return WriteFileWithPrompt(filepath.Join(root, miseTomlFile), renderMiseToml())
}

// updateDocsSite brings an existing docs site up to date. golem owns none of its
// files, so in update mode the only file it edits is docs/go.mod; it deletes
// nothing and never rewrites hugo.toml.
func (g *DocsGenerator) updateDocsSite(root string) error {
	if !g.update {
		PrintSkip("docs/ already exists — left as it is")
		return nil
	}
	docsDir := filepath.Join(root, docsDirName)
	bumpDocsGoVersion(docsDir)
	if importsArcaneDocs(docsDir) {
		// `hugo mod get` or `tidy` would pin the theme and write go.sum.
		reportOverridingDocsFiles(root)
		return nil
	}
	PrintInfo(convertDocsNote)
	return updateHugoModules(docsDir)
}

// reportOverridingDocsFiles lists the files golem wrote for its earlier theme
// that the repository has not edited: each one overrides the arcane-docs theme.
func reportOverridingDocsFiles(root string) {
	for _, rel := range unchangedGolemDocsFiles(root) {
		PrintWarn(rel + " is an unedited golem file; it overrides the theme and can be deleted")
	}
}

// execLookPathFn is a package-level indirection over exec.LookPath so tests
// can simulate the presence or absence of an external binary. It backs both
// the hugo lookup here and the go lookup in localGoVersion (go_version.go).
var execLookPathFn = exec.LookPath

// hugoModUpdateFn runs the Hugo module upgrade commands in dir. It is a
// package-level variable so tests can stub it without spawning Hugo or
// hitting the network.
var hugoModUpdateFn = runHugoModUpdate

// updateHugoModules upgrades the docs site's Hugo module dependencies by
// running `hugo mod get -u` followed by `hugo mod tidy` in the docs
// directory. Both failure modes are non-fatal: a missing hugo binary or a
// failing mod command only produces a warning. This keeps `generate docs
// --update` composable (it returns non-zero only for genuine write failures).
func updateHugoModules(docsDir string) error {
	if _, err := execLookPathFn("hugo"); err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			PrintWarn("hugo not found on PATH — skipping Hugo module update (hugo mod get -u && hugo mod tidy)")
			return nil
		}
		PrintWarn(fmt.Sprintf("could not run hugo: %v — skipping Hugo module update (hugo mod get -u && hugo mod tidy)", err))
		return nil
	}
	PrintInfo("Updating Hugo modules (hugo mod get -u && hugo mod tidy)")
	if err := hugoModUpdateFn(docsDir); err != nil {
		PrintWarn(fmt.Sprintf("Hugo module update failed: %v", err))
		return nil
	}
	PrintStatus("Updated Hugo module dependencies")
	return nil
}

// runHugoModUpdate executes `hugo mod get -u` then `hugo mod tidy` in dir.
func runHugoModUpdate(dir string) error {
	for _, args := range [][]string{{"mod", "get", "-u"}, {"mod", "tidy"}} {
		cmd := exec.Command("hugo", args...)
		cmd.Dir = dir
		var buf bytes.Buffer
		cmd.Stdout = &buf
		cmd.Stderr = &buf
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("hugo %s failed: %w\n%s",
				strings.Join(args, " "), err, strings.TrimSpace(buf.String()))
		}
	}
	return nil
}

// scaffoldFiles returns the content and config files of a new docs site. They
// are written once and are the repository's own from then on.
func (g *DocsGenerator) scaffoldFiles(docsDir string) map[string]string {
	return map[string]string{
		filepath.Join(docsDir, hugoTomlFile):                                               hugoTomlTmpl,
		filepath.Join(docsDir, goModFile):                                                  renderGoMod(),
		filepath.Join(docsDir, dirContent, docsDirName, indexFile):                         docsIndexTmpl,
		filepath.Join(docsDir, dirContent, docsDirName, starterDocsSections[0], indexFile): gettingStartedTmpl,
		filepath.Join(docsDir, dirContent, docsDirName, starterDocsSections[1], indexFile): configurationTmpl,
		filepath.Join(docsDir, dirContent, docsDirName, starterDocsSections[2], indexFile): contributingTmpl,
		filepath.Join(docsDir, dirContent, docsDirName, starterDocsSections[3], indexFile): adrsIndexTmpl,
	}
}
