package generators

import (
	"path/filepath"

	"charm.land/huh/v2"

	"github.com/duplicateguid/golem/projects/golem/internal/layout"
)

// HelmWorkflowGenerator configures Helm chart jobs for the CI orchestrator.
type HelmWorkflowGenerator struct {
	ctx       *WizardContext
	confirmed bool
}

// NewHelmWorkflowGenerator creates a HelmWorkflowGenerator.
func NewHelmWorkflowGenerator(ctx *WizardContext) *HelmWorkflowGenerator {
	return &HelmWorkflowGenerator{ctx: ctx}
}

func (g *HelmWorkflowGenerator) Name() string { return "Build Helm Charts" }

func (g *HelmWorkflowGenerator) Description() string {
	return "Configures ci.yaml to validate, package, and publish Helm\ncharts."
}

func (g *HelmWorkflowGenerator) Requires() []string {
	return []string{"Taskfile Generation", "CI Orchestrator"}
}

func (g *HelmWorkflowGenerator) Detect(root string) bool {
	return DirExists(filepath.Join(root, layout.For(root).HelmCharts)) && len(g.ctx.Charts) > 0
}

func (g *HelmWorkflowGenerator) SetConfirmed(v bool) { g.confirmed = v }

func (g *HelmWorkflowGenerator) Prompt() error {
	if g.confirmed {
		return nil
	}
	return huh.NewConfirm().
		Title("Generate Helm chart build workflow?").
		Description("Configures ci.yaml for chart validation, packaging, and publishing.").
		Affirmative("Yes").
		Negative("Skip").
		Value(&g.confirmed).
		WithTheme(GolemTheme()).
		Run()
}

func (g *HelmWorkflowGenerator) Generate(root string) error {
	return nil
}
