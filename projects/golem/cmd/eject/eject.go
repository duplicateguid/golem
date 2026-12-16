// Package eject implements the `gol eject` command tree. Per the ADR "Core and
// Plugin Boundary" (generate, update and eject are all core subcommands),
// eject is native in-process Cobra wiring — there is no plugin
// manifest, installer, or discovery/executor round-trip, so shell completion
// works natively.
//
// This package is the WIRING layer: it registers `eject task` and
// `eject workflow`, drives their argument validation and completion from the
// shared ownership/seed core API (internal/generators eject_core.go), and
// resolves a requested target to its seed via that same API. The actual
// seed/migrate write engines land in `eject task <step>` and
// `eject workflow <name>`; this layer resolves and previews the target
// and hands the write off to them via the ejectEngine seam.
package eject

import (
	"fmt"
	"os"
	"strings"

	"github.com/duplicateguid/golem/projects/golem/internal/chartprofile"
	"github.com/duplicateguid/golem/projects/golem/internal/cmdutil"
	"github.com/duplicateguid/golem/projects/golem/internal/eject"
	"github.com/duplicateguid/golem/projects/golem/internal/generators"

	"github.com/charmbracelet/log"
	"github.com/spf13/cobra"
)

// Deps holds functions injected from the parent cmd package to avoid circular
// imports. It mirrors generate.Deps so the two command trees stay consistent.
type Deps struct {
	// Version returns the CLI semantic version (used to tag rendered files).
	Version func() string
	// Verbose reports whether verbose output is enabled.
	Verbose func() bool
}

// errGetWd is the wrap format used whenever resolving the working directory
// fails. Every eject entry point resolves the repo root the same way, so the
// message is shared to keep the failure mode identical across them.
const errGetWd = "failed to get working directory: %w"

// getwdFn indirects os.Getwd for testability.
var getwdFn = os.Getwd

// planFn indirects the render-plan build so tests can inject a fixed plan
// without touching the filesystem. It resolves the working directory, stamps
// the major version, and renders every applicable generator to memory.
var planFn = func(d Deps) ([]generators.RenderedFile, error) {
	root, err := getwdFn()
	if err != nil {
		return nil, fmt.Errorf(errGetWd, err)
	}
	ctx := generators.NewWizardContext(root)
	ctx.MajorVersion = generators.ParseMajorVersion(version(d))
	ctx.CLIVersion = version(d)
	// RenderPlan is read-only and silent — it silences the shared printer for
	// its own duration — so eject keeps sole control of its stdout. That is
	// critical for shell-completion output, which must carry only candidate
	// names.
	return generators.RenderPlan(ctx)
}

// ejectSpec describes one `gol eject` subcommand generically over the render
// plan, so `task` and `workflow` share the same wiring, validation, completion
// and preview flow and differ only in how they name and resolve their targets.
type ejectSpec struct {
	// sub is the subcommand name ("task" | "workflow").
	sub string
	// short is the cobra short help.
	short string
	// long is the cobra long help.
	long string
	// noun names the target in messages ("task step" | "workflow").
	noun string
	// names returns the ordered ownership set of valid target names for a plan.
	names func(plan []generators.RenderedFile) []string
	// resolve returns the seed body and containing file for a target name,
	// with ok=false when the name is not part of the plan's ownership set.
	resolve func(plan []generators.RenderedFile, name string) (seed []byte, file string, ok bool)
}

// ejectSpecs returns the ordered list of exposed `eject` subcommands. Both are
// backed by the shared eject-core API: `task` by the taskfile ownership set,
// `workflow` by the workflow registry.
func ejectSpecs() []ejectSpec {
	return []ejectSpec{
		{
			sub:   "task",
			short: "Eject a golem-managed taskfile step so you own and customize it",
			long: `Eject a golem-managed taskfile step into a user-owned, overridable task.

With no argument, lists the task steps golem manages for this repository.
With a step name, resolves that step's seed from the render plan and ejects it
into a managed override taskfile (golem-tasks.yaml) that the root taskfile
includes with flatten: true, so the override wins at run time while the
` + "`gol <command>`" + ` entrypoint keeps working.

If the step is already customized in the root taskfile it is migrated verbatim
(comments and task-local vars preserved); otherwise the rendered default is
seeded with a "Managed by golem" banner. The operation is additive and
idempotent.

If the step is already present in both the root and the managed override
(a collision), eject aborts and writes nothing; re-run with --force to re-seed
the fresh default. A --force that would discard customized or migrated content
prompts for confirmation first; pass --yes to skip the prompt (non-interactive
use), or it fails closed when there is no terminal.`,
			noun: "task step",
			names: func(plan []generators.RenderedFile) []string {
				return generators.OwnershipSet(plan, generators.KindTaskfile)
			},
			resolve: resolveKindUnit(generators.KindTaskfile),
		},
		{
			sub:   "workflow",
			short: "Eject a golem-managed GitHub Actions workflow so you own and customize it",
			long: `Eject a golem-managed GitHub Actions workflow into a user-owned copy.

With no argument, lists the workflows golem manages for this repository
(ci.yaml, documentation.yaml, …). With a workflow name, ejects that workflow in
place: its rendered content is written to .github/workflows/ (when the file does
not already exist) and stamped with the file-level ` + "`# golem:keep`" + ` marker so
you own it. Once ejected, ` + "`generate`" + ` and ` + "`update`" + ` no longer manage the file.
The operation is additive and idempotent — re-ejecting an already-owned workflow
is a no-op.`,
			noun:    "workflow",
			names:   generators.WorkflowNames,
			resolve: resolveWorkflow,
		},
	}
}

// resolveKindUnit builds a resolver over the ejectable units of a single kind,
// matching a target by its ownership-set name and returning its seed content
// and containing file.
func resolveKindUnit(kind string) func([]generators.RenderedFile, string) ([]byte, string, bool) {
	return func(plan []generators.RenderedFile, name string) ([]byte, string, bool) {
		for _, u := range generators.UnitsForKind(plan, kind) {
			if u.Name == name {
				return u.Content, u.File, true
			}
		}
		return nil, "", false
	}
}

// resolveWorkflow resolves a workflow by its base name via the workflow
// registry, returning the whole-file seed and its repo-relative path.
func resolveWorkflow(plan []generators.RenderedFile, name string) ([]byte, string, bool) {
	rf, ok := generators.WorkflowRegistry(plan)[name]
	if !ok {
		return nil, "", false
	}
	return rf.Content, rf.Path, true
}

// NewEjectCmd builds the `gol eject` command tree.
func NewEjectCmd(d Deps) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "eject",
		Short: "Take ownership of golem-managed files so you can customize them",
		Long: `Eject golem-managed files into user-owned, overridable copies.

Each subcommand ejects one class of managed artifact:

  gol eject task [step]        Eject a managed taskfile step
  gol eject workflow [name]    Eject a managed GitHub Actions workflow
  gol eject ci                 Expand the thin ci.yaml into the full inline orchestration

Run a subcommand with no argument to list the targets golem manages for this
repository. Eject is a native core command: shell completion of the valid
step / workflow names works out of the box.

` + chartprofile.OwnershipHelp + `
There is nothing about them to eject.`,
		// eject only namespaces its subcommands (task, workflow, ci) and has no
		// action of its own. Without a RunE, a stray positional makes Cobra
		// print help and exit 0 — reporting success for a typo.
		// GroupCommandRunE keeps bare `gol eject` printing help while
		// rejecting an unknown subcommand.
		Args: cobra.ArbitraryArgs,
		RunE: cmdutil.GroupCommandRunE,
		PersistentPreRun: func(_ *cobra.Command, _ []string) {
			if d.Verbose == nil || !d.Verbose() {
				log.SetLevel(log.ErrorLevel)
			}
		},
	}
	for _, spec := range ejectSpecs() {
		cmd.AddCommand(newSubcommand(d, spec))
	}
	cmd.AddCommand(newCIEjectCmd(d))
	return cmd
}

// newSubcommand builds a single `eject <sub>` command, wiring native completion
// and argument validation from the spec's ownership set. The `--force` and
// `--yes` flags drive the shared conflict/re-seed policy (see runTaskEject).
func newSubcommand(d Deps, spec ejectSpec) *cobra.Command {
	cmd := &cobra.Command{
		Use:               spec.sub + " [name]",
		Short:             spec.short,
		Long:              spec.long,
		Args:              cobra.MaximumNArgs(1),
		ValidArgsFunction: completeNames(d, spec),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runEject(cmd, d, spec, args)
		},
	}
	fl := cmd.Flags()
	fl.Bool("force", false,
		"Re-seed the target to the fresh default, discarding customized or migrated content")
	fl.Bool("yes", false,
		"Assume yes for the destructive --force confirmation prompt (non-interactive use)")
	return cmd
}

// completeNames provides native shell completion of the valid target names for
// a subcommand, sourced from the render plan's ownership set. A second argument
// (or a failed render) yields no completions.
func completeNames(d Deps, spec ejectSpec) func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
	return func(_ *cobra.Command, args []string, _ string) ([]string, cobra.ShellCompDirective) {
		if len(args) != 0 {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		plan, err := planFn(d)
		if err != nil {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		return spec.names(plan), cobra.ShellCompDirectiveNoFileComp
	}
}

// runEject is the shared wiring body for both subcommands. It renders the plan,
// then either lists the managed targets (no argument) or resolves the requested
// target through the eject-core API and previews the ejection. The seed/migrate
// write is delegated to the ejectEngine seam; this wiring performs
// no filesystem writes.
func runEject(cmd *cobra.Command, d Deps, spec ejectSpec, args []string) error {
	plan, err := planFn(d)
	if err != nil {
		return fmt.Errorf("failed to render plan: %w", err)
	}
	names := spec.names(plan)

	if len(args) == 0 {
		printTargets(cmd, spec, names)
		return nil
	}

	name := args[0]
	seed, file, ok := spec.resolve(plan, name)
	if !ok {
		return unknownTargetError(spec, name, names)
	}
	return ejectEngine(cmd, spec, name, file, seed)
}

// printTargets lists the managed target names for a subcommand, or a "nothing
// to eject" notice when the plan has none for this repository.
func printTargets(cmd *cobra.Command, spec ejectSpec, names []string) {
	out := cmd.OutOrStdout()
	if len(names) == 0 {
		_, _ = fmt.Fprintf(out, "No ejectable %ss detected for this repository.\n", spec.noun)
		return
	}
	_, _ = fmt.Fprintf(out, "Ejectable %ss:\n", spec.noun)
	for _, n := range names {
		_, _ = fmt.Fprintf(out, "  %s\n", n)
	}
}

// unknownTargetError builds the error returned when a requested target name is
// not part of the plan's ownership set, listing the available names.
func unknownTargetError(spec ejectSpec, name string, names []string) error {
	if len(names) == 0 {
		return fmt.Errorf("no ejectable %ss detected for this repository", spec.noun)
	}
	return fmt.Errorf("unknown %s %q — available: %s", spec.noun, name, strings.Join(names, ", "))
}

// ejectEngine is the seam that routes a resolved target to its write engine.
// `task` runs the seed/migrate engine; `workflow` runs the in-place
// keep-marker engine. It is a package variable so tests can capture the
// resolution and the engines can evolve independently of this wiring.
var ejectEngine = func(cmd *cobra.Command, spec ejectSpec, name, file string, seed []byte) error {
	switch spec.sub {
	case "task":
		return runTaskEject(cmd, name, file, seed)
	case "workflow":
		return runWorkflowEject(cmd, name, file, seed)
	default:
		return previewEject(cmd, spec, name, file, seed)
	}
}

// runTaskEject ejects a resolved taskfile unit into the managed override
// taskfile and wires the flatten include, then prints the summary. The unit's
// seed and source file come from the render plan; the repo root is the working
// directory the plan was rendered against. The `--force`/`--yes` flags drive the
// engine's collision/re-seed policy: a collision without --force aborts writing
// nothing, --force re-seeds the fresh default, and a destructive re-seed prompts
// for confirmation unless --yes is set (or fails closed with no TTY).
func runTaskEject(cmd *cobra.Command, name, file string, seed []byte) error {
	root, err := getwdFn()
	if err != nil {
		return fmt.Errorf(errGetWd, err)
	}
	force, _ := cmd.Flags().GetBool("force")
	assumeYes, _ := cmd.Flags().GetBool("yes")
	res, err := eject.EjectUnit(eject.UnitOptions{
		RepoRoot:   root,
		Name:       name,
		Seed:       seed,
		SourceFile: file,
		Force:      force,
		AssumeYes:  assumeYes,
		Confirm:    confirmOverwrite,
	})
	if err != nil {
		return err
	}
	_, _ = fmt.Fprint(cmd.OutOrStdout(), eject.RenderResult(res))
	return nil
}

// previewEject reports the resolved target — the seed golem would write to
// eject it — without touching the filesystem. It is the placeholder path for
// subcommands whose write engine has not landed yet.
func previewEject(cmd *cobra.Command, spec ejectSpec, name, file string, seed []byte) error {
	_, _ = fmt.Fprintf(cmd.OutOrStdout(),
		"%s %q resolves to %s (%d bytes of seed content).\n",
		spec.noun, name, file, len(seed))
	return nil
}

// runWorkflowEject ejects a resolved workflow in place: it writes the rendered
// content when the file is absent and stamps the file-level golem:keep marker
// so generate/update stop managing it, then prints the summary. The workflow's
// rendered content and repo-relative path come from the render plan; the repo
// root is the working directory the plan was rendered against.
func runWorkflowEject(cmd *cobra.Command, name, file string, seed []byte) error {
	root, err := getwdFn()
	if err != nil {
		return fmt.Errorf(errGetWd, err)
	}
	res, err := eject.EjectWorkflow(eject.WorkflowOptions{
		RepoRoot: root,
		Name:     name,
		Path:     file,
		Content:  seed,
	})
	if err != nil {
		return err
	}
	_, _ = fmt.Fprint(cmd.OutOrStdout(), eject.RenderWorkflowResult(res))
	return nil
}

// version safely resolves the injected version function.
func version(d Deps) string {
	if d.Version == nil {
		return "dev"
	}
	return strings.TrimSpace(d.Version())
}
