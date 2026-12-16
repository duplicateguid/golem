// Package generate implements the `gol generate` command tree. Each
// subcommand maps to exactly one init-wizard generator and runs it directly,
// non-interactively. An --update flag opts into refreshing / upgrading
// existing generated files.
package generate

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/duplicateguid/golem/projects/golem/internal/chartprofile"
	"github.com/duplicateguid/golem/projects/golem/internal/generators"

	"github.com/charmbracelet/log"
	"github.com/spf13/cobra"
)

// Deps holds functions injected from the parent cmd package to avoid circular
// imports.
type Deps struct {
	// Version returns the CLI semantic version (used to tag generated files).
	Version func() string
	// Verbose reports whether verbose output is enabled.
	Verbose func() bool
}

// getwdFn indirects os.Getwd for testability.
var getwdFn = os.Getwd

// UpdateMode classifies how a subcommand's --update flag changes behavior.
type UpdateMode int

const (
	// updateMergeOnly: the generator is always a non-destructive merge, so
	// --update has no extra effect (a notice is printed).
	updateMergeOnly UpdateMode = iota
	// updateOverwriteGuarded: the generator overwrites a single output file.
	// Without --update an existing file is left untouched; --update overwrites.
	updateOverwriteGuarded
	// updateDocsManaged: the docs generator. Without --update an existing
	// docs/ tree is left untouched; --update refreshes managed templates and
	// upgrades Hugo modules.
	updateDocsManaged
)

// GeneratorSpec describes one `gol generate` subcommand.
type GeneratorSpec struct {
	// Sub is the subcommand name (e.g. "taskfile").
	Sub string
	// Name is the underlying generators.Generator Name().
	Name string
	// Short is the cobra short help.
	Short string
	// New constructs the generator from a wizard context.
	New func(ctx *generators.WizardContext) generators.Generator
	// Mode selects the --update behavior.
	Mode UpdateMode
	// guardTarget returns the primary output path guarded against accidental
	// overwrite (absolute). A nil func or empty result disables the guard.
	guardTarget func(root string) string
	// existsHint completes the "re-run with --update to ..." guard message.
	existsHint string
	// noOpHint completes the "--update has no extra effect yet — ..." notice.
	noOpHint string
	// skipReason completes the "skipped — ..." message when Detect is false.
	skipReason string
}

// GeneratorSpecs returns the ordered list of exposed `generate` subcommands.
// Build-marker generators (Build Projects/Containers/Helm) are intentionally
// not exposed: their Generate is a no-op and ci.yaml is produced wholly by the
// CI Orchestrator from detected context, so `gol generate ci` covers them.
func GeneratorSpecs() []GeneratorSpec {
	wfPath := func(name string) func(string) string {
		return func(root string) string {
			return filepath.Join(root, ".github", "workflows", name)
		}
	}
	return []GeneratorSpec{
		{
			Sub: "taskfile", Name: "Taskfile Generation",
			Short:      "Create or merge required tasks into taskfile.yml",
			New:        func(ctx *generators.WizardContext) generators.Generator { return generators.NewTaskfileGenerator(ctx) },
			Mode:       updateMergeOnly,
			noOpHint:   "the task merge is already non-destructive",
			skipReason: "no projects, charts, or containers detected",
		},
		{
			Sub: "sonar", Name: "SonarQube Properties",
			Short:      "Create or merge sonar-project.properties",
			New:        func(ctx *generators.WizardContext) generators.Generator { return generators.NewSonarGenerator(ctx) },
			Mode:       updateMergeOnly,
			noOpHint:   "managed keys are already merged non-destructively",
			skipReason: "no projects detected under projects/",
		},
		{
			Sub: "gitignore", Name: ".gitignore Updates",
			Short:    "Append required entries to .gitignore",
			New:      func(ctx *generators.WizardContext) generators.Generator { return generators.NewGitignoreGenerator(ctx) },
			Mode:     updateMergeOnly,
			noOpHint: "missing entries are already appended",
		},
		{
			Sub: "docs", Name: "Documentation",
			Short:       "Scaffold a Hugo docs site (or refresh managed templates with --update)",
			New:         func(_ *generators.WizardContext) generators.Generator { return generators.NewDocsGenerator() },
			Mode:        updateDocsManaged,
			guardTarget: func(root string) string { return filepath.Join(root, "docs") },
			existsHint:  "refresh managed templates and update Hugo modules",
		},
		{
			Sub: "ci", Name: "CI Orchestrator",
			Short: "Generate the ci.yaml orchestrator workflow",
			New: func(ctx *generators.WizardContext) generators.Generator {
				return generators.NewCIOrchestratorGenerator(ctx)
			},
			Mode:        updateOverwriteGuarded,
			guardTarget: wfPath("ci.yaml"),
			existsHint:  "refresh it from the latest template",
		},
		{
			Sub: "docs-workflow", Name: "GitHub Pages Workflow",
			Short: "Generate the documentation.yaml GitHub Pages deploy workflow",
			New: func(ctx *generators.WizardContext) generators.Generator {
				return generators.NewGHPagesWorkflowGenerator(ctx)
			},
			Mode:        updateOverwriteGuarded,
			guardTarget: wfPath("documentation.yaml"),
			existsHint:  "refresh it from the latest template",
		},
	}
}

// NewGenerateCmd builds the `gol generate` command tree.
func NewGenerateCmd(d Deps) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "generate",
		Short: "Generate project files — interactively (no args) or non-interactively (subcommands)",
		Long: `Generate project files for the current repository.

Run with no subcommand to launch the interactive wizard:

  gol generate                Interactive wizard (presets + generator/keep select)

Run every generator at once, non-interactively:

  gol generate all            Render and write all applicable generators

Or target one generator at a time:

  gol generate taskfile       Create or merge taskfile.yml
  gol generate sonar          Create or merge sonar-project.properties
  gol generate gitignore      Append required .gitignore entries
  gol generate docs           Scaffold a Hugo docs site
  gol generate ci             Generate the ci.yaml orchestrator workflow
  gol generate docs-workflow  Generate the documentation.yaml deploy workflow

The wizard walks you through a preset (or a custom generator pick) and a
per-file "keep" selection: deselected workflow files are removed before
regeneration and selected files gain the "# golem:keep" marker so they are
never overwritten. It is generation-only — tool installation and environment
checks are handled separately (gol preflight), not by this wizard. The wizard
requires an interactive terminal; in a non-interactive context it exits with a
message pointing at "gol generate all".

By default a generator is non-destructive: merge-style generators add only
what's missing, and overwrite-style generators (ci, docs-workflow, docs) leave
an existing file/tree untouched. Pass --update to refresh existing files from
the latest templates (and, for docs, run "hugo mod get -u && hugo mod tidy").
Files carrying the "# golem:keep" marker are never overwritten.

` + chartprofile.OwnershipHelp,
		Args: cobra.NoArgs,
		PersistentPreRun: func(_ *cobra.Command, _ []string) {
			if d.Verbose == nil || !d.Verbose() {
				log.SetLevel(log.ErrorLevel)
			}
		},
		RunE: func(_ *cobra.Command, _ []string) error {
			return runGenerateWizard(d)
		},
	}
	cmd.PersistentFlags().Bool("update", false,
		"Refresh existing overwrite-guarded files (workflows, managed docs) from the current templates. "+
			"Never rewrites `golem:keep` files or create-mode scaffolds you own. "+
			"To reconcile managed sections in place instead, see `gol update workspace`")

	cmd.AddCommand(newAllSubcommand(d))
	for _, spec := range GeneratorSpecs() {
		cmd.AddCommand(newSubcommand(d, spec))
	}
	return cmd
}

// newSubcommand builds a single `generate <sub>` command.
func newSubcommand(d Deps, spec GeneratorSpec) *cobra.Command {
	return &cobra.Command{
		Use:   spec.Sub,
		Short: spec.Short,
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			update, err := cmd.Flags().GetBool("update")
			if err != nil {
				return fmt.Errorf("failed to read --update flag: %w", err)
			}
			return runGenerator(d, spec, update)
		},
	}
}

// runGenerator constructs the generator non-interactively and runs it,
// applying the spec's --update semantics.
func runGenerator(d Deps, spec GeneratorSpec, update bool) error {
	root, err := getwdFn()
	if err != nil {
		return fmt.Errorf("failed to get working directory: %w", err)
	}

	ctx := generators.NewWizardContext(root)
	ctx.MajorVersion = generators.ParseMajorVersion(version(d))
	ctx.CLIVersion = version(d)

	gen := spec.New(ctx)
	if !gen.Detect(root) {
		generators.PrintSkip(fmt.Sprintf("%s: skipped — %s", spec.Sub, reason(spec)))
		return nil
	}
	gen.SetConfirmed(true)

	if guardRefuses(spec, root, update) {
		generators.PrintSkip(guardMessage(spec, root))
		return nil
	}
	noticeIfNoOp(spec, update)

	if reset := prepareUpdate(spec, gen, update); reset != nil {
		defer reset()
	}
	return gen.Generate(root)
}

// prepareUpdate enables overwrite + generator update mode when --update is set
// for a non-merge generator. It returns a cleanup func to restore global state
// (or nil when nothing was changed).
func prepareUpdate(spec GeneratorSpec, gen generators.Generator, update bool) func() {
	if !update || spec.Mode == updateMergeOnly {
		return nil
	}
	prev := generators.AutoOverwrite
	generators.AutoOverwrite = true
	if u, ok := gen.(generators.Updater); ok {
		u.SetUpdate(true)
	}
	return func() { generators.AutoOverwrite = prev }
}

// guardRefuses reports whether an overwrite-guarded generator should refuse to
// run because its target already exists and --update was not passed.
func guardRefuses(spec GeneratorSpec, root string, update bool) bool {
	if update || spec.guardTarget == nil {
		return false
	}
	target := spec.guardTarget(root)
	if target == "" {
		return false
	}
	_, err := os.Stat(target)
	return err == nil
}

// guardMessage builds the guard message shown when an overwrite-guarded
// generator is asked to run without --update and its target already exists.
// A keep-marked file is protected even under --update, so the message points
// the user at the marker instead of suggesting --update.
func guardMessage(spec GeneratorSpec, root string) string {
	target := spec.guardTarget(root)
	display := target
	if rel, err := filepath.Rel(root, target); err == nil {
		display = rel
	}
	if generators.HasKeepMarker(target) {
		return fmt.Sprintf("%s: %s is protected by %q — remove that marker to let --update refresh it",
			spec.Sub, display, generators.GolemKeepMarker)
	}
	return fmt.Sprintf("%s: %s already exists — re-run with --update to %s",
		spec.Sub, display, spec.existsHint)
}

// noticeIfNoOp prints a clarifying notice for merge-only generators where
// --update has no additional effect.
func noticeIfNoOp(spec GeneratorSpec, update bool) {
	if update && spec.Mode == updateMergeOnly {
		hint := spec.noOpHint
		if hint == "" {
			hint = "the merge is already non-destructive"
		}
		generators.PrintInfo(fmt.Sprintf("%s: --update has no extra effect yet — %s", spec.Sub, hint))
	}
}

// reason returns the Detect-skip reason, defaulting to a generic message.
func reason(spec GeneratorSpec) string {
	if spec.skipReason != "" {
		return spec.skipReason
	}
	return "not applicable to this repository"
}

// version safely resolves the injected version function.
func version(d Deps) string {
	if d.Version == nil {
		return "dev"
	}
	return strings.TrimSpace(d.Version())
}
