package generators

// AllGenerators returns the canonical, ordered superset of every init-wizard
// generator. It is the single source of truth consumed by both the
// interactive wizard (wizard.go) and the non-interactive init flow
// (cmd/init.go), as well as the `gol generate` command registry. Keeping
// the list here prevents the wizard and the CLI from silently drifting.
//
// The order is the dependency/display order used when running generators.
func AllGenerators(ctx *WizardContext) []Generator {
	return []Generator{
		NewCIOrchestratorGenerator(ctx),
		NewBuildProjectsGenerator(ctx),
		NewDockerWorkflowGenerator(ctx),
		NewHelmWorkflowGenerator(ctx),
		NewGHPagesWorkflowGenerator(ctx),
		NewDocsGenerator(),
		NewTaskfileGenerator(ctx),
		NewSonarGenerator(ctx),
		NewGitignoreGenerator(ctx),
	}
}
