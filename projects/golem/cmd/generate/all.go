package generate

import (
	"fmt"

	"udit.ca/golem/internal/generators"

	"github.com/spf13/cobra"
)

// newAllSubcommand builds the `gol generate all` command: a non-interactive
// batch that renders every applicable generator and writes the result. It is
// the aggregate entry point that replaces the file-generation half of the
// removed init wizard — driven entirely by flags/config, never a prompt.
func newAllSubcommand(d Deps) *cobra.Command {
	return &cobra.Command{
		Use:   "all",
		Short: "Render and write every applicable generator non-interactively",
		Long: `Run every applicable generator in one non-interactive batch.

"generate all" builds the workspace context from the detected repository
(projects, containers, charts, docs), renders every generator whose Detect is
true, and writes each rendered file according to its write mode:

  create             written once; an existing file is left in place
  merge              merged non-destructively (only missing pieces added)
  overwrite-guarded  refreshed from the latest template unless the file exists

Files carrying the "# golem:keep" marker are never overwritten, and neither are
create-mode scaffolds you have written into — golem seeds those once and leaves
them alone. Pass --update to refresh existing overwrite-guarded files (workflows)
from the current templates. A new docs site also gets a mise.toml; when the
repository already configures mise, the lines to add are printed.

To reconcile golem-managed SECTIONS inside files you also own — with review,
section by section — use ` + "`gol update workspace`" + ` instead. The two differ in
scope, not in how much of your own content they discard: neither rewrites a
keep-marked or user-owned file.

The command exits non-zero if any generator fails.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			update, err := cmd.Flags().GetBool("update")
			if err != nil {
				return fmt.Errorf("failed to read --update flag: %w", err)
			}
			return runAll(d, update)
		},
	}
}

// runAll renders the full plan and applies its write half. Rendering and
// writing are the two halves of the render/write split (RenderPlan + WritePlan);
// generate all never re-renders or forks a generator.
func runAll(d Deps, update bool) error {
	root, err := getwdFn()
	if err != nil {
		return fmt.Errorf("failed to get working directory: %w", err)
	}

	ctx := generators.NewWizardContext(root)
	ctx.MajorVersion = generators.ParseMajorVersion(version(d))
	ctx.CLIVersion = version(d)

	plan, err := generators.RenderPlan(ctx)
	if err != nil {
		return fmt.Errorf("rendering generators: %w", err)
	}

	// Asked before writing, while a new docs site does not yet exist.
	miseNote := generators.NewDocsSiteMiseNote(root)

	res, err := generators.WritePlan(root, plan, update)
	if err != nil {
		return err
	}

	reportAll(res)
	if miseNote != "" {
		generators.PrintInfo(miseNote)
	}
	return nil
}

// reportAll prints a concise summary of what the batch wrote and skipped.
func reportAll(res generators.WritePlanResult) {
	for _, path := range res.Created {
		generators.PrintStatus(fmt.Sprintf("Wrote %s", path))
	}
	for _, path := range res.Skipped {
		generators.PrintSkip(fmt.Sprintf("Skipped %s (preserved)", path))
	}
	generators.PrintInfo(fmt.Sprintf("generate all: %d written, %d preserved",
		len(res.Created), len(res.Skipped)))
}
