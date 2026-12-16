package generators

import (
	"charm.land/huh/v2"
)

// BuildProjectsGenerator configures project builds for the CI orchestrator.
type BuildProjectsGenerator struct {
	ctx       *WizardContext
	confirmed bool
}

// NewBuildProjectsGenerator creates a BuildProjectsGenerator.
func NewBuildProjectsGenerator(ctx *WizardContext) *BuildProjectsGenerator {
	return &BuildProjectsGenerator{ctx: ctx}
}

func (g *BuildProjectsGenerator) Name() string { return "Build Projects" }

func (g *BuildProjectsGenerator) Description() string {
	return "Configures ci.yaml so the CI pipeline builds all detected\nprojects."
}

func (g *BuildProjectsGenerator) Requires() []string {
	return []string{"Taskfile Generation", "CI Orchestrator"}
}

func (g *BuildProjectsGenerator) Detect(root string) bool {
	return len(g.ctx.Projects) > 0
}

func (g *BuildProjectsGenerator) SetConfirmed(v bool) { g.confirmed = v }

func (g *BuildProjectsGenerator) Prompt() error {
	if g.confirmed {
		return nil
	}
	return huh.NewConfirm().
		Title("Generate project build workflow?").
		Description("Configures ci.yaml to build all projects.").
		Affirmative("Yes").
		Negative("Skip").
		Value(&g.confirmed).
		WithTheme(GolemTheme()).
		Run()
}

func (g *BuildProjectsGenerator) Generate(root string) error {
	return nil
}
