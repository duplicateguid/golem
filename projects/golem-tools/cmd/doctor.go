package cmd

import (
	"context"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/duplicateguid/golem/projects/golem-tools/internal/doctor"
	"github.com/duplicateguid/golem/projects/golem-tools/internal/globalcfg"
	"github.com/duplicateguid/golem/projects/golem-tools/internal/install"
	"github.com/duplicateguid/golem/projects/golem-tools/manifest"
)

func newDoctorCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "doctor",
		Short: "Diagnose missing or too-old tools, aqua and its global config, and shell setup",
		Long: `Diagnose the tools setup, reading golem core's own report
(` + "`$GOLEM_BIN preflight --json`" + `, falling back to golem on PATH). Doctor only
reads; it never writes anything:

  - required tools that are missing, below core's minimum or unrecognized,
    with the command that fixes them (docker points to its install docs)
  - version skew: a pin of this plugin below the running core's minimum, a
    tool core requires that this plugin cannot install, or the reverse
  - your aqua (found, and at least the minimum version), its global config
    (lists each tool no copy on PATH already satisfies) and the Golem
    registry and policy beside it
  - whether this shell has aqua's bin dir on PATH and AQUA_GLOBAL_CONFIG /
    AQUA_POLICY_CONFIG, with the exact lines to add by hand and the file

Exits 1 when it finds a problem, 0 otherwise (warnings included).`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return a.runDoctor(cmd.Context())
		},
	}
}

func (a *app) runDoctor(ctx context.Context) error {
	s, err := a.takeSnapshot(ctx)
	if err != nil {
		return err
	}
	findings := doctor.Diagnose(a.doctorInput(ctx, s))
	a.printDoctor(s, findings)
	if !doctor.Healthy(findings) {
		return errSilent
	}
	return nil
}

func (a *app) printDoctor(s snapshot, findings []doctor.Finding) {
	st := a.styles()
	w := a.stdout
	core := "unavailable"
	if s.core != nil {
		core = s.core.CLIVersion
	}
	a.println(w, st.Title("gol tools doctor"))
	a.println(w, fmt.Sprintf("  plugin %s · golem core %s", pluginVersion, core))
	a.println(w, "")
	if len(findings) == 0 {
		a.println(w, st.OK("✓ Everything looks good."))
		return
	}
	for _, f := range findings {
		a.println(w, a.severityMark(f.Severity)+" "+f.Message)
		if f.Fix != "" {
			a.println(w, "    → "+f.Fix)
		}
	}
}

func (a *app) severityMark(s doctor.Severity) string {
	st := a.styles()
	switch s {
	case doctor.Problem:
		return st.Err("✗")
	case doctor.Warning:
		return st.Warn("!")
	case doctor.Info:
		return st.Muted("i")
	default:
		return "?"
	}
}

// doctorInput gathers the facts doctor judges. Everything here only reads.
func (a *app) doctorInput(ctx context.Context, s snapshot) doctor.Input {
	home, _ := a.env.HomeDir()
	in := doctor.Input{
		Manifest: s.manifest,
		Core:     s.core,
		CoreErr:  s.coreErr,
		Statuses: s.statuses,
	}
	in.Aqua = a.aquaFacts(ctx, s.manifest)
	paths, err := globalcfg.ResolvePaths(a.env.Getenv, home)
	if err != nil {
		in.PathsErr = err
		return in
	}
	in.Paths = paths
	in.Config = globalcfg.Inspect(paths)
	in.Shell = a.shellSetup(home, paths)
	return in
}

// aquaFacts finds the user's aqua the way install does, and reads its version.
func (a *app) aquaFacts(ctx context.Context, m manifest.Manifest) doctor.AquaFacts {
	f := doctor.AquaFacts{Min: m.AquaMinVersion}
	root, err := install.AquaRoot(a.env)
	if err != nil {
		f.Err = err
		return f
	}
	aqua := install.Aqua{Run: a.run, Env: a.env}
	bin, ok := aqua.Find(root)
	if !ok {
		return f
	}
	f.Binary = bin
	f.Version, f.Err = aqua.ReadVersion(ctx, bin)
	return f
}

// shellSetup is what this shell's environment still lacks for aqua: the same
// lines install prints, aqua's bin dir being its standard root's.
func (a *app) shellSetup(home string, paths globalcfg.Paths) install.ShellSetup {
	root, err := install.AquaRoot(a.env)
	if err != nil {
		return install.ShellSetup{}
	}
	binDir := install.AquaTool{Root: root}.BinDir()
	globalConflict, policyConflict := install.SettingsConflicts(a.env.Getenv, home, paths)
	return install.PlanShellSetup(install.ShellInput{
		Home: home, Shell: a.env.Getenv("SHELL"), PathEnv: a.env.Getenv("PATH"),
		BinDir: binDir, Paths: paths, GlobalConflict: globalConflict, PolicyConflict: policyConflict,
	})
}
