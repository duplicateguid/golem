// Package cmd is the `gol tools` command tree.
package cmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"

	"charm.land/fang/v2"
	"charm.land/huh/v2"
	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"

	"github.com/duplicateguid/golem/projects/golem-tools/internal/install"
	"github.com/duplicateguid/golem/projects/golem-tools/internal/sys"
	"github.com/duplicateguid/golem/projects/golem-tools/internal/ui"
	"github.com/duplicateguid/golem/projects/golem-tools/internal/wizard"
)

// pluginVersion is the plugin's version, from its own version.yaml (see
// [ParseVersionYAML]). It is deliberately not the `cmd.Version` symbol that
// `gol build go` stamps with the repository's (core's) version.
var pluginVersion = "dev"

// errSilent ends a command with exit status 1 after it has already explained
// itself (doctor's findings), so the error handler prints nothing more.
var errSilent = errors.New("silent failure")

// app is the command tree's dependencies. Every process, network and terminal
// interaction is a field, so tests run the real commands against fakes.
type app struct {
	env     sys.Env
	run     sys.Runner
	httpGet install.HTTPGetter
	// installerSHA256 overrides the pinned aqua-installer digest (tests).
	installerSHA256 string
	stdout          io.Writer
	stderr          io.Writer
	// stdinTTY and stdoutTTY report whether the streams are terminals.
	stdinTTY  func() bool
	stdoutTTY func() bool
	// runForm runs a huh form (the wizard, the install confirmation).
	runForm func(ctx context.Context, f *huh.Form) error
	// runProgress installs under the bubbletea progress view.
	runProgress func(ctx context.Context, e *install.Engine, p install.Plan, s ui.Styler) (install.Result, error)
}

func newApp() *app {
	env := sys.OSEnv()
	return &app{
		env:       env,
		run:       sys.ExecRunner{},
		httpGet:   install.DefaultHTTPGet,
		stdout:    os.Stdout,
		stderr:    os.Stderr,
		stdinTTY:  func() bool { return sys.IsTerminal(os.Stdin) },
		stdoutTTY: func() bool { return sys.IsTerminal(os.Stdout) },
		runForm:   func(ctx context.Context, f *huh.Form) error { return f.RunWithContext(ctx) },
		runProgress: func(ctx context.Context, e *install.Engine, p install.Plan, s ui.Styler) (install.Result, error) {
			return wizard.RunProgress(ctx, e, p, s)
		},
	}
}

// interactive reports whether prompts and the wizard may run: stdin and
// stdout are terminals, and this is not CI.
func (a *app) interactive() bool {
	return a.stdinTTY() && a.stdoutTTY() && !a.env.IsCI()
}

// accessible reports huh's accessible mode (plain prompts, no TUI).
func (a *app) accessible() bool { return a.env.Getenv("ACCESSIBLE") != "" }

func (a *app) styles() ui.Styler { return ui.NewStyler(a.env.Getenv, a.stdoutTTY()) }

func (a *app) println(w io.Writer, s string) { _, _ = fmt.Fprintln(w, s) }

// ParseVersionYAML renders a version.yaml (major/minor/patch) as "X.Y.Z", or
// "dev" when it cannot be read.
func ParseVersionYAML(raw []byte) string {
	var v struct {
		Major *int `yaml:"major"`
		Minor *int `yaml:"minor"`
		Patch *int `yaml:"patch"`
	}
	if err := yaml.Unmarshal(raw, &v); err != nil || v.Major == nil || v.Minor == nil || v.Patch == nil {
		return "dev"
	}
	return fmt.Sprintf("%d.%d.%d", *v.Major, *v.Minor, *v.Patch)
}

// Execute runs the command tree as plugin version version and returns the
// process exit status.
func Execute(version string) int {
	pluginVersion = version
	a := newApp()
	err := fang.Execute(context.Background(), newRootCmd(a),
		fang.WithVersion(version),
		fang.WithoutManpage(),
		fang.WithoutCompletions(),
		fang.WithErrorHandler(errorHandler),
		fang.WithNotifySignal(os.Interrupt),
	)
	if err != nil {
		return 1
	}
	return 0
}

func errorHandler(w io.Writer, styles fang.Styles, err error) {
	if errors.Is(err, errSilent) {
		return
	}
	fang.DefaultErrorHandler(w, styles, err)
}

func newRootCmd(a *app) *cobra.Command {
	root := &cobra.Command{
		Use:   "tools",
		Short: "Install the external tools Golem works with, at the pinned versions",
		Long: `Install the external tools Golem works with: task, syft, grype and mintaka,
which its preflight requires, and the optional helm, kubectl, gh, hauler, jq
and yq. docker is reported on but never installed.

With no subcommand on a terminal, a wizard lists every installable tool with
its installed and target version, preselects the ones that are missing or
too old, and installs your selection. Without a terminal, or in CI, it
prints the list instead and exits 0.

Tools are installed with your own aqua: golem adds the tools that are missing
or below its minimums to your aqua global config (never downgrading anything)
and runs aqua. It never edits shell files; it prints any lines you need to add.`,
		Args:          cobra.NoArgs,
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if !a.interactive() {
				return a.runListHint(cmd.Context())
			}
			return a.runWizard(cmd.Context())
		},
	}
	root.AddCommand(newInstallCmd(a), newListCmd(a), newDoctorCmd(a))
	return root
}
