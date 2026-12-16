package eject

import (
	"bufio"
	"fmt"
	"os"
	"strings"

	"github.com/duplicateguid/golem/projects/golem/internal/eject"
	"github.com/duplicateguid/golem/projects/golem/internal/generators"

	"github.com/spf13/cobra"
)

// This file wires `gol eject ci` (F7 / decisions D1a-D1b, T4). It is a
// distinct subcommand from `eject workflow <name>`: rather than stamping a
// generated workflow with the golem:keep marker in place, it EXPANDS the thin
// single-entry ci.yaml wrapper into the full inline six-job orchestration (the
// fat template) that the repo then owns outright. The fat render is produced by
// the CI orchestrator generator's RenderEject; the write/overwrite policy lives
// in the internal/eject.EjectCI engine.

// newCIEjectCmd builds the `gol eject ci` command.
func newCIEjectCmd(d Deps) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "ci",
		Short: "Expand the thin ci.yaml into the full inline orchestration you own",
		Long: `Expand the thin ci.yaml wrapper into the full inline six-job orchestration.

By default ` + "`gol generate ci`" + ` emits a THIN ci.yaml that calls the
orion-workflows CI meta-workflow, so org-wide CI improvements arrive via a
Renovate pin bump with no regeneration. ` + "`gol eject ci`" + ` is the escape
hatch: it replaces that wrapper with the full inline set_version / build /
publish / release jobs, which your repository then owns outright — ` + "`generate`" + `
and ` + "`update`" + ` stop managing it and it is excluded from drift.

Because the thin default is already golem:keep-marked, this is a deliberate
in-place replacement. When ci.yaml exists and differs from the fat output the
overwrite is confirmed first; pass ` + "`--yes`" + ` to skip the prompt
(non-interactive use), or it fails closed when there is no terminal. Re-running
on a repo that already holds the fat output is an idempotent no-op.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runCIEject(cmd, d)
		},
	}
	cmd.Flags().Bool("yes", false,
		"Assume yes for the destructive overwrite confirmation prompt (non-interactive use)")
	return cmd
}

// runCIEject renders the fat orchestrator ci.yaml from the detected repo and
// writes it through the eject-ci engine, then prints the summary.
func runCIEject(cmd *cobra.Command, d Deps) error {
	root, err := getwdFn()
	if err != nil {
		return fmt.Errorf("failed to get working directory: %w", err)
	}

	content, err := renderFatCI(root, d)
	if err != nil {
		return err
	}

	assumeYes, _ := cmd.Flags().GetBool("yes")
	res, err := eject.EjectCI(eject.CIOptions{
		RepoRoot:  root,
		Content:   content,
		AssumeYes: assumeYes,
		Confirm:   confirmCIOverwrite,
	})
	if err != nil {
		return err
	}
	_, _ = fmt.Fprint(cmd.OutOrStdout(), eject.RenderCIResult(res))
	return nil
}

// renderFatCI renders the fat orchestrator ci.yaml for the repo at root. It
// mirrors the non-interactive generate path (NewWizardContext detects the
// repo's projects/containers/charts; the major version stamps the runner image)
// and asks the CI generator for its eject expansion.
func renderFatCI(root string, d Deps) ([]byte, error) {
	ctx := generators.NewWizardContext(root)
	ctx.MajorVersion = generators.ParseMajorVersion(version(d))
	ctx.CLIVersion = version(d)
	files, err := generators.NewCIOrchestratorGenerator(ctx).RenderEject(root)
	if err != nil {
		return nil, fmt.Errorf("rendering fat ci.yaml: %w", err)
	}
	if len(files) != 1 {
		return nil, fmt.Errorf("eject ci: expected 1 rendered file, got %d", len(files))
	}
	return files[0].Content, nil
}

// confirmCIOverwrite prompts on stderr before discarding an existing ci.yaml
// that differs from the fat output. It fails closed (returns false) when stdin
// is not a terminal; callers pass --yes for non-interactive use. It is a package
// variable so tests can stub it.
var confirmCIOverwrite = func() (bool, error) {
	if !isTerminal() {
		return false, nil
	}
	_, _ = fmt.Fprintln(os.Stderr,
		"The existing .github/workflows/ci.yaml will be overwritten with the full inline orchestration and its current content lost.")
	_, _ = fmt.Fprint(os.Stderr, "Proceed? [y/N]: ")
	line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
	switch strings.TrimSpace(strings.ToLower(line)) {
	case "y", "yes":
		return true, nil
	default:
		return false, nil
	}
}
