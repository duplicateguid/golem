package generators

import (
	"path/filepath"

	"charm.land/huh/v2"
)

// GHPagesWorkflowGenerator creates the GitHub Pages deployment workflow
// (documentation.yaml) for Hugo-based documentation. It plans nothing in a
// repository whose docs workflow has another name (see ownDocsWorkflow).
type GHPagesWorkflowGenerator struct {
	confirmed bool
}

// NewGHPagesWorkflowGenerator creates a GHPagesWorkflowGenerator.
func NewGHPagesWorkflowGenerator(_ *WizardContext) *GHPagesWorkflowGenerator {
	return &GHPagesWorkflowGenerator{}
}

func (g *GHPagesWorkflowGenerator) Name() string { return "GitHub Pages Workflow" }

func (g *GHPagesWorkflowGenerator) Description() string {
	return "Creates the GitHub Pages deployment workflow for documentation."
}

func (g *GHPagesWorkflowGenerator) Requires() []string { return nil }

func (g *GHPagesWorkflowGenerator) Detect(_ string) bool { return true }

func (g *GHPagesWorkflowGenerator) SetConfirmed(v bool) { g.confirmed = v }

func (g *GHPagesWorkflowGenerator) Prompt() error {
	if g.confirmed {
		return nil
	}
	return huh.NewConfirm().
		Title("Set up GitHub Pages workflow?").
		Description("Creates the GitHub Pages deployment workflow for documentation.").
		Affirmative("Yes").
		Negative("Skip").
		Value(&g.confirmed).
		WithTheme(GolemTheme()).
		Run()
}

func (g *GHPagesWorkflowGenerator) Generate(root string) error {
	if !g.confirmed {
		return nil
	}
	if own := ownDocsWorkflow(root); own != "" {
		PrintSkip(own + " already publishes the docs — no " + docsWorkflowFile)
		return nil
	}

	content, err := renderHugoWorkflowFor(root)
	if err != nil {
		return err
	}
	path := filepath.Join(root, ghWorkflowsDir, docsWorkflowFile)
	reportDefaultBranch(root)
	PrintInfo("Generating documentation.yaml workflow")
	return WriteFileSkipKept(path, content)
}

// Render renders the documentation.yaml GitHub Pages workflow to memory without
// writing.
func (g *GHPagesWorkflowGenerator) Render(root string) ([]RenderedFile, error) {
	if ownDocsWorkflow(root) != "" {
		return nil, nil
	}
	content, err := renderHugoWorkflowFor(root)
	if err != nil {
		return nil, err
	}
	path := filepath.Join(ghWorkflowsDir, docsWorkflowFile)
	return []RenderedFile{
		newRenderedFile(path, []byte(content), WriteModeOverwriteGuarded, KindWorkflow),
	}, nil
}

// ---------- documentation.yaml workflow (loaded from embedded template) ----------

var hugoWorkflowTmpl = MustLoadTemplate("templates/docs/documentation.yaml.tmpl")

// renderHugoWorkflow renders documentation.yaml for a repository whose default
// branch is unknown.
func renderHugoWorkflow() (string, error) {
	return renderHugoWorkflowOn(fallbackDefaultBranch)
}

// renderHugoWorkflowFor renders documentation.yaml for the repository at root,
// deploying from its default branch.
func renderHugoWorkflowFor(root string) (string, error) {
	return renderHugoWorkflowOn(DetectDefaultBranch(root))
}

// renderHugoWorkflowOn renders documentation.yaml deploying from defaultBranch,
// without writing anything.
func renderHugoWorkflowOn(defaultBranch string) (string, error) {
	data := struct {
		DefaultBranch string
		ReusableCIRef string
	}{
		DefaultBranch: yamlScalar(defaultBranch),
		ReusableCIRef: ReusableCIRef,
	}
	return RenderTemplate(docsWorkflowFile, hugoWorkflowTmpl, data)
}
