package generators

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"charm.land/huh/v2"
)

const (
	dirContent = "content"
	indexFile  = "_index.md"
)

// adrCSSSentinel is the comment string used to detect whether the ADR
// timeline CSS block has already been added to custom.css.
const adrCSSSentinel = "ADR Timeline View"

// DocsGenerator scaffolds a Hugo documentation site under docs/.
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
	return "Scaffolds a docs/ directory with a Hugo site structure."
}

func (g *DocsGenerator) Requires() []string { return nil }

func (g *DocsGenerator) Detect(_ string) bool { return true }

func (g *DocsGenerator) SetConfirmed(v bool) { g.confirmed = v }

// SetUpdate enables update mode. In update mode, when docs/ already exists,
// Generate refreshes the golem-managed Hugo templates/layouts and then
// upgrades the site's Hugo module dependencies. It implements Updater.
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

	docsDir := filepath.Join(root, "docs")
	if !DirExists(docsDir) {
		PrintInfo("Scaffolding docs/ directory")
		return g.scaffoldDocs(root)
	}

	PrintInfo("Updating managed docs files")
	return g.updateManagedDocs(root)
}

// Render renders the docs scaffold to memory without writing. It returns both
// the golem-managed layout/archetype files (overwrite-guarded) and the
// user-owned scaffold files (create-only), keyed by repo-relative path. The
// Hugo module upgrade and ADR-CSS reconciliation are write-time side effects of
// Generate and are intentionally not part of the read-only plan.
//
// The starter content pages (getting-started, configuration, contributing) are
// placeholders for a brand-new site; they are omitted when root already has a
// docs site so an established site never gains generic placeholder pages.
func (g *DocsGenerator) Render(root string) ([]RenderedFile, error) {
	existingSite := docsSiteExists(root)
	var files []RenderedFile
	for path, content := range g.managedFiles("docs") {
		files = append(files, newRenderedFile(path, []byte(content), WriteModeOverwriteGuarded, KindDocs))
	}
	for path, content := range g.scaffoldOnlyFiles("docs") {
		if existingSite && isStarterDocsPage(path) {
			continue
		}
		files = append(files, newRenderedFile(path, []byte(content), WriteModeCreate, KindDocs))
	}
	sortRenderedFiles(files)
	return files, nil
}

// starterDocsSections are the scaffold's placeholder content sections, written
// only when golem creates a docs site from scratch.
var starterDocsSections = []string{"getting-started", "configuration", "contributing"}

// isStarterDocsPage reports whether path (as produced by scaffoldOnlyFiles) is
// one of the scaffold's placeholder content pages.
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
	return FileExists(filepath.Join(root, docsDirName, "hugo.toml")) ||
		DirExists(filepath.Join(root, docsDirName, dirContent))
}

// ---------- docs scaffold (loaded from embedded templates) ----------

var hugoTomlTmpl = MustLoadTemplate("templates/docs/hugo.toml.tmpl")
var goModTmpl = MustLoadTemplate("templates/docs/go.mod.tmpl")
var indexMdTmpl = MustLoadTemplate("templates/docs/_index.md.tmpl")
var docsIndexTmpl = MustLoadTemplate("templates/docs/docs_index.md.tmpl")
var gettingStartedTmpl = MustLoadTemplate("templates/docs/getting-started.md.tmpl")
var configurationTmpl = MustLoadTemplate("templates/docs/configuration.md.tmpl")
var contributingTmpl = MustLoadTemplate("templates/docs/contributing.md.tmpl")
var indexHTMLTmpl = MustLoadTemplate("templates/docs/index.html.tmpl")
var sidebarHTMLTmpl = MustLoadTemplate("templates/docs/sidebar.html.tmpl")
var customCSSTmpl = MustLoadTemplate("templates/docs/custom.css.tmpl")

// Layout overrides for Lotus Docs theme (navbar clickable sections, etc.)
var baseofHTMLTmpl = MustLoadTemplate("templates/docs/baseof.html.tmpl")
var docsBaseofHTMLTmpl = MustLoadTemplate("templates/docs/docs-baseof.html.tmpl")
var listHTMLTmpl = MustLoadTemplate("templates/docs/list.html.tmpl")
var headHTMLTmpl = MustLoadTemplate("templates/docs/head.html.tmpl")
var headerHTMLTmpl = MustLoadTemplate("templates/docs/header.html.tmpl")
var docsHeadHTMLTmpl = MustLoadTemplate("templates/docs/docs-head.html.tmpl")
var topHeaderHTMLTmpl = MustLoadTemplate("templates/docs/top-header.html.tmpl")

// ADR (Architecture Decision Records) support
var adrListHTMLTmpl = MustLoadTemplate("templates/docs/adr-list.html.tmpl")
var adrArchetypeTmpl = MustLoadTemplate("templates/docs/adr-archetype.md.tmpl")
var defaultArchetypeTmpl = MustLoadTemplate("templates/docs/default-archetype.md.tmpl")
var adrsIndexTmpl = MustLoadTemplate("templates/docs/adrs_index.md.tmpl")

func (g *DocsGenerator) scaffoldDocs(root string) error {
	docsDir := filepath.Join(root, "docs")

	for path, content := range g.managedFiles(docsDir) {
		if err := WriteFileWithPrompt(path, content); err != nil {
			return err
		}
	}
	for path, content := range g.scaffoldOnlyFiles(docsDir) {
		if err := WriteFileWithPrompt(path, content); err != nil {
			return err
		}
	}
	return nil
}

// updateManagedDocs writes only managed layout and archetype files,
// ensures the ADR CSS block is present in custom.css, and — when running in
// update mode — upgrades the site's Hugo module dependencies.
func (g *DocsGenerator) updateManagedDocs(root string) error {
	docsDir := filepath.Join(root, "docs")

	for path, content := range g.managedFiles(docsDir) {
		if rel, err := filepath.Rel(root, path); err == nil && isCustomisedDocsFile(root, rel) {
			PrintSkip(fmt.Sprintf("Skipped %s (customised)", rel))
			continue
		}
		if err := WriteFileSkipKept(path, content); err != nil {
			return err
		}
	}
	if err := g.ensureADRCSS(root); err != nil {
		return err
	}
	if g.update {
		bumpDocsGoVersion(docsDir)
		return updateHugoModules(docsDir)
	}
	return nil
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
// directory. Both failure modes are non-fatal: the managed-file refresh has
// already succeeded, so a missing hugo binary or a failing mod command only
// produces a warning. This keeps `generate docs --update` composable (it
// returns non-zero only for genuine write failures).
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
		PrintWarn(fmt.Sprintf("Hugo module update failed (managed templates were still refreshed): %v", err))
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

// ensureADRCSS appends the ADR timeline CSS block to custom.css if it is
// not already present. The function is idempotent.
func (g *DocsGenerator) ensureADRCSS(root string) error {
	cssPath := filepath.Join(root, "docs", "assets", "css", "custom.css")
	adrBlock := extractADRCSS(customCSSTmpl)
	if adrBlock == "" {
		return nil
	}

	exists, err := PathExists(cssPath)
	if err != nil {
		return err
	}
	if !exists {
		return WriteFileWithPrompt(cssPath, customCSSTmpl)
	}

	data, err := os.ReadFile(cssPath)
	if err != nil {
		return fmt.Errorf("reading %s: %w", cssPath, err)
	}

	if strings.Contains(string(data), adrCSSSentinel) {
		return nil
	}

	if !ConfirmOverwrite(cssPath) {
		PrintSkip(fmt.Sprintf("Skipped %s (user chose not to overwrite)", cssPath))
		return nil
	}

	// Preserve original file permissions.
	mode := os.FileMode(0644)
	if info, statErr := os.Stat(cssPath); statErr == nil {
		mode = info.Mode()
	}

	content := strings.TrimRight(string(data), "\n") + "\n\n" + adrBlock
	if err := os.WriteFile(cssPath, []byte(content), mode); err != nil {
		return fmt.Errorf("writing %s: %w", cssPath, err)
	}
	PrintStatus(fmt.Sprintf("Updated %s with ADR timeline styles", cssPath))
	return nil
}

// extractADRCSS returns the ADR timeline CSS portion of the full custom.css
// template, starting from the sentinel comment block.
func extractADRCSS(fullCSS string) string {
	marker := "/* ============================================\n   " + adrCSSSentinel
	idx := strings.Index(fullCSS, marker)
	if idx < 0 {
		return ""
	}
	return fullCSS[idx:]
}

// managedFiles returns the file map for golem-owned layout and archetype
// files that are always overwritten on re-runs.
func (g *DocsGenerator) managedFiles(docsDir string) map[string]string {
	return map[string]string{
		// Layout overrides for Lotus Docs theme
		filepath.Join(docsDir, "layouts", "index.html"):                          indexHTMLTmpl,
		filepath.Join(docsDir, "layouts", "partials", "docs", "sidebar.html"):    sidebarHTMLTmpl,
		filepath.Join(docsDir, "layouts", "_default", "baseof.html"):             baseofHTMLTmpl,
		filepath.Join(docsDir, "layouts", "docs", "baseof.html"):                 docsBaseofHTMLTmpl,
		filepath.Join(docsDir, "layouts", "docs", "list.html"):                   listHTMLTmpl,
		filepath.Join(docsDir, "layouts", "partials", "head.html"):               headHTMLTmpl,
		filepath.Join(docsDir, "layouts", "partials", "header.html"):             headerHTMLTmpl,
		filepath.Join(docsDir, "layouts", "partials", "docs", "head.html"):       docsHeadHTMLTmpl,
		filepath.Join(docsDir, "layouts", "partials", "docs", "top-header.html"): topHeaderHTMLTmpl,
		// ADR support
		filepath.Join(docsDir, "layouts", "docs", "adr-list.html"): adrListHTMLTmpl,
		filepath.Join(docsDir, "archetypes", "adr.md"):             adrArchetypeTmpl,
		filepath.Join(docsDir, "archetypes", "default.md"):         defaultArchetypeTmpl,
	}
}

// scaffoldOnlyFiles returns the file map for user-owned content and config
// files that are only written during the initial scaffold.
func (g *DocsGenerator) scaffoldOnlyFiles(docsDir string) map[string]string {
	return map[string]string{
		filepath.Join(docsDir, "hugo.toml"):                                           hugoTomlTmpl,
		filepath.Join(docsDir, "go.mod"):                                              renderGoMod(),
		filepath.Join(docsDir, dirContent, indexFile):                                 indexMdTmpl,
		filepath.Join(docsDir, dirContent, "docs", indexFile):                         docsIndexTmpl,
		filepath.Join(docsDir, dirContent, "docs", starterDocsSections[0], indexFile): gettingStartedTmpl,
		filepath.Join(docsDir, dirContent, "docs", starterDocsSections[1], indexFile): configurationTmpl,
		filepath.Join(docsDir, dirContent, "docs", starterDocsSections[2], indexFile): contributingTmpl,
		filepath.Join(docsDir, dirContent, "docs", "adrs", indexFile):                 adrsIndexTmpl,
		filepath.Join(docsDir, "assets", "css", "custom.css"):                         customCSSTmpl,
	}
}
