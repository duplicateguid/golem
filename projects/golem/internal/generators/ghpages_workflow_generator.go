package generators

import (
	"path/filepath"

	"charm.land/huh/v2"
)

// GHPagesWorkflowGenerator creates the GitHub Pages deployment workflow
// (documentation.yaml) for Hugo-based documentation.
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

	content, err := renderHugoWorkflow()
	if err != nil {
		return err
	}
	path := filepath.Join(root, ghWorkflowsDir, docsWorkflowFile)
	PrintInfo("Generating documentation.yaml workflow")
	return WriteFileSkipKept(path, content)
}

// Render renders the documentation.yaml GitHub Pages workflow to memory without
// writing.
func (g *GHPagesWorkflowGenerator) Render(_ string) ([]RenderedFile, error) {
	content, err := renderHugoWorkflow()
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

// renderHugoWorkflow renders the documentation.yaml workflow content without
// touching the filesystem.
func renderHugoWorkflow() (string, error) {
	data := struct {
		ReusableWorkflowsVersion string
	}{
		ReusableWorkflowsVersion: ReusableWorkflowsVersion,
	}
	return RenderTemplate(docsWorkflowFile, hugoWorkflowTmpl, data)
}
