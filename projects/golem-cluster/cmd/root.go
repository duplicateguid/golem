// Package cmd is the `gol cluster` command tree.
package cmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"charm.land/fang/v2"
	"charm.land/huh/v2"
	"github.com/spf13/cobra"
	"golang.org/x/term"
	"gopkg.in/yaml.v3"

	"github.com/duplicateguid/golem/projects/golem-cluster/internal/config"
	"github.com/duplicateguid/golem/projects/golem-cluster/internal/ident"
	"github.com/duplicateguid/golem/projects/golem-cluster/internal/kube"
	"github.com/duplicateguid/golem/projects/golem-cluster/internal/ui"
)

// Exit statuses, following the plugin authoring guide.
const (
	exitOK                = 0
	exitFailed            = 1
	exitUsage             = 2
	exitUnknownSubcommand = 3
)

const (
	devVersion       = "dev"
	flagConfig       = "config"
	errNoKubeContext = "cluster %q has no kube-context configured"
	msgActiveSet     = "Active cluster set to %q"
	msgSwitched      = "Switched kubectl context to %q"
)

var (
	errUsage             = errors.New("usage error")
	errUnknownSubcommand = errors.New("unknown subcommand")
	errNoActiveCluster   = errors.New("no active cluster is set; specify a cluster name or use '" + ident.Command + " switch <name>' first")
)

// exitError tags an error with its exit status without changing its message.
type exitError struct {
	error
	kind error
}

func (e exitError) Unwrap() []error { return []error{e.error, e.kind} }

func exitCode(err error) int {
	switch {
	case err == nil:
		return exitOK
	case errors.Is(err, errUsage):
		return exitUsage
	case errors.Is(err, errUnknownSubcommand):
		return exitUnknownSubcommand
	default:
		return exitFailed
	}
}

// kubectl is what the commands need from kube.Client.
type kubectl interface {
	kube.ContextReader
	UseContext(ctx context.Context, name string) error
}

// app is the command tree's dependencies, so tests run the real commands.
type app struct {
	getenv func(string) string
	kube   kubectl
	// stdinTTY and stdoutTTY report whether the streams are terminals.
	stdinTTY  func() bool
	stdoutTTY func() bool
	// runForm runs one wizard prompt.
	runForm func(ctx context.Context, f *huh.Form) error
}

func newApp() *app {
	a := &app{
		getenv:    os.Getenv,
		kube:      kube.New(),
		stdinTTY:  func() bool { return term.IsTerminal(int(os.Stdin.Fd())) },
		stdoutTTY: func() bool { return term.IsTerminal(int(os.Stdout.Fd())) },
	}
	a.runForm = func(ctx context.Context, f *huh.Form) error {
		return f.WithAccessible(a.getenv("ACCESSIBLE") != "").RunWithContext(ctx)
	}
	return a
}

// interactive reports whether prompts may run: stdin and stdout are terminals,
// and this is not CI.
func (a *app) interactive() bool {
	switch strings.ToLower(strings.TrimSpace(a.getenv("CI"))) {
	case "", "0", "false", "no", "off":
		return a.stdinTTY() && a.stdoutTTY()
	default:
		return false
	}
}

func (a *app) styles() ui.Styler { return ui.NewStyler(a.getenv, a.stdoutTTY()) }

// configDir is the host's config directory. The host applies --config to
// GOLEM_CONFIG_DIR only when it precedes `cluster`; anywhere later it reaches
// the plugin as a flag alone, so the flag wins.
func (a *app) configDir(cmd *cobra.Command) string {
	if dir, err := cmd.Flags().GetString(flagConfig); err == nil && dir != "" {
		return dir
	}
	return a.getenv(ident.EnvConfigDir)
}

func (a *app) load(cmd *cobra.Command) (*config.File, error) { return config.Load(a.configDir(cmd)) }

// lockConfig serialises the commands that write config.yaml.
func (a *app) lockConfig(cmd *cobra.Command) (func(), error) {
	return config.Lock(cmd.Context(), a.configDir(cmd))
}

// addHostFlags accepts the Golem root flags the host forwards with a plugin's
// arguments. Only --config means anything here.
func addHostFlags(root *cobra.Command) {
	flags := root.PersistentFlags()
	flags.String(flagConfig, "", "Path to the golem config directory")
	flags.BoolP("verbose", "v", false, "")
	flags.String("prerelease-name", "", "")
	for _, name := range []string{flagConfig, "verbose", "prerelease-name"} {
		_ = flags.MarkHidden(name)
	}
	for _, name := range []string{"no-sudo", "fail-on-drift", "skip-preflight"} {
		flags.Bool(name, false, "")
		_ = flags.MarkHidden(name)
	}
}

// say prints one line; a closed stream is not worth failing a command over.
func say(w io.Writer, format string, args ...any) { _, _ = fmt.Fprintf(w, format+"\n", args...) }

// ParseVersionYAML renders a version.yaml (major/minor/patch) as "X.Y.Z", or
// "dev" when it cannot be read.
func ParseVersionYAML(raw []byte) string {
	var v struct {
		Major *int `yaml:"major"`
		Minor *int `yaml:"minor"`
		Patch *int `yaml:"patch"`
	}
	if err := yaml.Unmarshal(raw, &v); err != nil || v.Major == nil || v.Minor == nil || v.Patch == nil {
		return devVersion
	}
	return fmt.Sprintf("%d.%d.%d", *v.Major, *v.Minor, *v.Patch)
}

// Execute runs the command tree and returns the process exit status.
func Execute(version string) int {
	return execute(newRootCmd(newApp()), version)
}

func execute(root *cobra.Command, version string) int {
	return exitCode(fang.Execute(context.Background(), root,
		fang.WithVersion(version),
		fang.WithoutManpage(),
		fang.WithoutCompletions(),
		fang.WithErrorHandler(renderError),
		fang.WithNotifySignal(os.Interrupt),
	))
}

func newRootCmd(a *app) *cobra.Command {
	root := &cobra.Command{
		Use:   ident.Plugin,
		Short: "Manage cluster entries in the Golem configuration",
		Long: `Add, delete, switch, show and check cluster entries in the Golem
configuration. A cluster is a name, a kubectl context and an optional list of
container registries.`,
		Args:                       cobra.ArbitraryArgs,
		SilenceUsage:               true,
		SilenceErrors:              true,
		SuggestionsMinimumDistance: 2,
		RunE:                       runGroup,
	}
	root.SetFlagErrorFunc(func(_ *cobra.Command, err error) error { return exitError{err, errUsage} })
	addHostFlags(root)
	root.AddCommand(newAddCmd(a), newDeleteCmd(a), newShowCmd(a), newStatusCmd(a), newSwitchCmd(a))
	return root
}

// runGroup prints help for a bare invocation and rejects a mistyped
// subcommand, which would otherwise look like success.
func runGroup(cmd *cobra.Command, args []string) error {
	if len(args) == 0 {
		return cmd.Help()
	}
	msg := fmt.Sprintf("unknown command %q for %q", args[0], cmd.Name())
	if s := cmd.SuggestionsFor(args[0]); len(s) > 0 {
		msg += "\n\nDid you mean this?\n\t" + strings.Join(s, "\n\t")
	}
	return exitError{errors.New(msg), errUnknownSubcommand}
}

// usageArgs marks an argument-count error as a usage error.
func usageArgs(check cobra.PositionalArgs) cobra.PositionalArgs {
	return func(cmd *cobra.Command, args []string) error {
		if err := check(cmd, args); err != nil {
			return exitError{err, errUsage}
		}
		return nil
	}
}

// targetName is the cluster a command acts on: its argument, else the active
// one.
func targetName(args []string, f *config.File) (string, error) {
	if len(args) > 0 {
		return args[0], nil
	}
	if active := f.Active(); active != "" {
		return active, nil
	}
	return "", errNoActiveCluster
}
