// Package generators — previous_name.go holds the name this tool had before it
// became Golem. This file and testdata/previous_name_workspace.txtar are the
// only places that spell it: `gol update workspace` migrates a repository
// generated under that name (name_migration.go), and nothing else reads it.
package generators

const (
	// PreviousName is the tool's name before Golem, as its files and commands
	// spelled it.
	PreviousName = "sirius"
	// previousTitleName is PreviousName as its prose headings spelled it.
	previousTitleName = "Sirius"
	// previousRunnerImageTag is the previous tool's current runner image
	// series. Golem's own series restarted, so the migration moves a runner
	// reference of this series to GolemVersionLine.
	previousRunnerImageTag = "5-latest"
	// previousVersionTool is the external binary the previous tool took versions
	// from. Golem takes them from the semver plugin, so the migration moves its
	// `repo-version` calls to `gol repo-version`.
	previousVersionTool = "mintaka"
)
