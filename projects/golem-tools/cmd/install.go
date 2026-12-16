package cmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"charm.land/huh/v2"
	"github.com/spf13/cobra"

	"github.com/duplicateguid/golem/projects/golem-tools/internal/globalcfg"
	"github.com/duplicateguid/golem/projects/golem-tools/internal/install"
	"github.com/duplicateguid/golem/projects/golem-tools/internal/status"
	"github.com/duplicateguid/golem/projects/golem-tools/internal/ui"
	"github.com/duplicateguid/golem/projects/golem-tools/internal/wizard"
	"github.com/duplicateguid/golem/projects/golem-tools/manifest"
)

type installFlags struct {
	all, required, recommended, yes bool
}

// noRecommendedTools is printed when the removed --recommended flag is the
// only selection: the recommended tier no longer exists.
const noRecommendedTools = "there are no recommended tools any more; name the tools to install, or run `gol tools install` for every installable tool"

func newInstallCmd(a *app) *cobra.Command {
	var f installFlags
	c := &cobra.Command{
		Use:   "install [tool...]",
		Short: "Add tools to your aqua global config and install them",
		Long: `Install the named tools, or every installable tool when none is named, with
your own aqua. docker is only checked, never installed.

gol tools uses the aqua on PATH, else the one in aqua's standard root
($AQUA_ROOT_DIR, default ~/.local/share/aquaproj-aqua); with neither it
installs aqua there. An existing aqua is never replaced: one older than the
supported minimum is an error telling you to run ` + "`aqua update-aqua`" + `.

Each tool is added to your aqua global config (the first AQUA_GLOBAL_CONFIG
entry, default ~/.config/aquaproj-aqua/aqua.yaml) only when it is missing from
PATH or the copy that wins PATH is below the minimum golem needs, and a pin
below that minimum is raised. Nothing at or above the minimum is touched and nothing is
ever downgraded. The Golem registry and policy are written beside it, then
aqua installs the global config.

golem never edits shell files. When your shell still needs aqua's bin dir on
PATH, AQUA_GLOBAL_CONFIG or AQUA_POLICY_CONFIG, it prints the lines to add and
the file to add them to.

On a terminal it asks for confirmation unless --yes is given; in CI it never
asks.`,
		Example: "  gol tools install\n  gol tools install mintaka gh\n  gol tools install --yes",
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.runInstall(cmd.Context(), f, args)
		},
	}
	fl := c.Flags()
	fl.BoolVar(&f.all, "all", false, "")
	fl.BoolVar(&f.required, "required", false, "")
	fl.BoolVar(&f.recommended, "recommended", false, "")
	_ = fl.MarkDeprecated("all", "it installs every installable tool; run `gol tools install` instead")
	_ = fl.MarkDeprecated("required", "it installs every installable tool; run `gol tools install` instead")
	_ = fl.MarkDeprecated("recommended", "there are no recommended tools any more")
	fl.BoolVarP(&f.yes, "yes", "y", false, "Do not ask for confirmation")
	return c
}

func (a *app) runInstall(ctx context.Context, f installFlags, names []string) error {
	m, err := manifest.Load()
	if err != nil {
		return err
	}
	names, checkOnly := splitCheckOnly(m, names)
	for _, name := range checkOnly {
		a.println(a.stderr, a.styles().Warn("! ")+name+" is only checked, never installed: "+manifest.ExternalInstallHint)
	}
	plan, err := resolveInstallPlan(m, f, names, len(checkOnly) > 0)
	if err != nil {
		return err
	}
	if len(plan.Packages) == 0 {
		if len(checkOnly) == 0 {
			a.println(a.stderr, noRecommendedTools)
		}
		return nil
	}
	if a.interactive() && !f.yes {
		ok, err := a.confirm(ctx, fmt.Sprintf("Install %s?", strings.Join(plan.Binaries(), ", ")))
		if err != nil || !ok {
			a.println(a.stderr, "Cancelled.")
			return ignoreAbort(err)
		}
	}
	report, coreErr := status.LoadCoreReport(ctx, a.run, status.GolemBinary(a.env))
	core := &report
	if coreErr != nil {
		a.println(a.stderr, a.styles().Warn("note: core's tool report is unavailable: "+coreErr.Error()))
		core = nil
	}
	engine, err := a.newEngine(m, core, a.stderr, wizard.TextReporter{Out: func(s string) { a.println(a.stderr, s) }, Styles: a.styles()})
	if err != nil {
		return err
	}
	res, err := engine.Install(ctx, plan)
	a.printSummary(res, err, "")
	return err
}

// splitCheckOnly separates the check-only tools (docker) from names: released
// core hints name docker beside installable tools, and that must install the
// rest rather than abort.
func splitCheckOnly(m manifest.Manifest, names []string) (rest, checkOnly []string) {
	for _, n := range names {
		if m.CheckOnly(n) {
			checkOnly = append(checkOnly, n)
		} else {
			rest = append(rest, n)
		}
	}
	return rest, checkOnly
}

// resolveInstallPlan validates the named tools, so a typo is an error even
// when a deprecated flag widens the install, then applies the flags. --all and
// --required used to select whole tiers; released core hints still print
// `gol tools install <tool> --required`, so both keep installing every
// installable tool, of either tier.
// An empty plan means nothing installable was selected: --recommended or only
// check-only tools were named, so "no tool named means everything" does not
// apply.
func resolveInstallPlan(m manifest.Manifest, f installFlags, names []string, namedCheckOnly bool) (install.Plan, error) {
	if len(names) == 0 && (f.recommended || namedCheckOnly) && !f.all && !f.required {
		return install.Plan{}, nil
	}
	plan, err := install.ResolvePlan(m, install.Selection{Names: names})
	if err != nil || !(f.all || f.required) {
		return plan, err
	}
	return install.ResolvePlan(m, install.Selection{})
}

func (a *app) confirm(ctx context.Context, question string) (bool, error) {
	ok := true
	form := huh.NewForm(huh.NewGroup(huh.NewConfirm().Title(question).Affirmative("Install").Negative("Cancel").Value(&ok))).
		WithTheme(a.styles().FormTheme()).
		WithAccessible(a.accessible())
	if err := a.runForm(ctx, form); err != nil {
		return false, err
	}
	return ok, nil
}

// ignoreAbort turns a user abort (ctrl+c in a form) into a clean exit.
func ignoreAbort(err error) error {
	if errors.Is(err, huh.ErrUserAborted) {
		return nil
	}
	return err
}

// observations turns core's report into the merge's view of PATH; nil (core
// unavailable) leaves versions unknown.
func observations(core *status.CoreReport) install.Observations {
	if core == nil {
		return install.Observations{}
	}
	obs := install.Observations{Available: true, Tools: map[string]install.Observation{}}
	for _, t := range core.Tools {
		obs.Tools[t.Binary] = install.Observation{Found: t.Found, Min: t.Min}
	}
	return obs
}

func (a *app) newEngine(m manifest.Manifest, core *status.CoreReport, output io.Writer, rep install.Reporter) (*install.Engine, error) {
	stateDir, err := install.StateDir(a.env)
	if err != nil {
		return nil, err
	}
	home, _ := a.env.HomeDir()
	return &install.Engine{
		Manifest: m,
		Aqua: install.Aqua{
			Version:         m.AquaVersion,
			MinVersion:      m.AquaMinVersion,
			Run:             a.run,
			Env:             a.env,
			HTTPGet:         a.httpGet,
			Output:          output,
			InstallerSHA256: a.installerSHA256,
		},
		Run:      a.run,
		Env:      a.env,
		Output:   output,
		Reporter: rep,
		Observed: observations(core),
		Options: install.Options{
			Home:     home,
			Shell:    a.env.Getenv("SHELL"),
			StateDir: stateDir,
		},
	}, nil
}

// printSummary reports what an install did and what is left to do. logPath,
// when set, is where aqua's output went.
func (a *app) printSummary(res install.Result, err error, logPath string) {
	st := a.styles()
	w := a.stderr
	a.println(w, "")
	if err != nil {
		a.println(w, st.Err("✗ Install failed: ")+err.Error())
		if logPath != "" {
			a.println(w, "  aqua output: "+logPath)
		}
	}
	a.printAqua(w, st, res.Aqua)
	a.printConfigReport(w, st, res.Config)
	if res.Installed {
		a.println(w, st.OK("✓")+" aqua installed every package in "+res.Config.Paths.GlobalConfig)
	}
	for _, n := range res.Notes {
		a.println(w, st.Warn("! ")+n)
	}
	a.printShellSetup(w, res.Shell)
}

func (a *app) printAqua(w io.Writer, st ui.Styler, t install.AquaTool) {
	switch {
	case t.Version == "":
		return
	case t.Bootstrapped:
		a.println(w, st.OK("✓")+" Installed aqua "+t.Version+" into "+t.Root)
	default:
		a.println(w, st.OK("✓")+" Using aqua "+t.Version+" at "+t.Binary)
	}
}

// printConfigReport prints every tool's decision, every registry or policy
// entry that changed or was skipped, and every file written with its backup.
func (a *app) printConfigReport(w io.Writer, st ui.Styler, r globalcfg.Report) {
	if len(r.Packages) == 0 {
		return
	}
	a.println(w, st.OK("✓")+" aqua global config "+r.Paths.GlobalConfig+":")
	for _, c := range r.Packages {
		a.println(w, "    "+c.String())
	}
	a.printNotable(w, r.Registries)
	if slices.ContainsFunc(r.Policy, notable) {
		a.println(w, "  aqua policy "+r.Paths.Policy+":")
		a.printNotable(w, r.Policy)
	}
	for _, f := range []globalcfg.FileResult{r.RegistryFile, r.PolicyFile, r.Config} {
		a.printFileResult(w, f)
	}
}

// notable reports whether the user should see c: it edited a file, or it was
// deliberately left alone.
func notable(c globalcfg.Change) bool {
	return c.Action.Mutates() || c.Action == globalcfg.Skipped
}

func (a *app) printNotable(w io.Writer, changes []globalcfg.Change) {
	for _, c := range changes {
		if notable(c) {
			a.println(w, "    "+c.String())
		}
	}
}

func (a *app) printFileResult(w io.Writer, f globalcfg.FileResult) {
	if !f.Wrote {
		return
	}
	line := "  wrote " + f.Target
	if f.Backup != "" {
		line += " (backup: " + f.Backup + ")"
	}
	a.println(w, line)
}

// printShellSetup prints the one-time manual shell change: golem never edits
// shell files itself.
func (a *app) printShellSetup(w io.Writer, s install.ShellSetup) {
	if !s.Needed() {
		return
	}
	file := s.File
	if file == "" {
		file = "your shell's startup file"
	}
	a.println(w, "")
	a.println(w, "One-time setup: golem does not edit shell files. Add these lines to "+file+",")
	a.println(w, "then open a new shell (or run them in this one):")
	for _, l := range s.Lines {
		a.println(w, "  "+l)
	}
}
