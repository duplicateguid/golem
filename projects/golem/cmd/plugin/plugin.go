package plugin

import (
	"github.com/duplicateguid/golem/projects/golem/internal/cmdutil"
	"github.com/spf13/cobra"
)

// Deps holds functions injected from the parent cmd package.
type Deps struct {
	Verbose func() bool
	// Version returns the running gol version. First-party plugins install
	// and update from the core release tagged with it.
	Version func() string
}

// cliVersion returns the running gol version, or "" when none is injected,
// which resolves first-party plugins like a non-release build.
func (d Deps) cliVersion() string {
	if d.Version == nil {
		return ""
	}
	return d.Version()
}

// NewPluginCmd creates and returns the plugin management command with all sub-commands.
func NewPluginCmd(d Deps) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "plugin",
		Short: "Manage golem plugins",
		Long: `Install, update, list, and remove golem plugins.

Plugins extend golem with additional commands. Each plugin is a standalone
executable installed in the golem plugin directory with a plugin.yaml manifest.`,
		// plugin groups its sub-commands (list, install, ...) and has no action
		// of its own. Without a RunE it is not runnable, so a stray positional —
		// a mistyped sub-command — makes Cobra print help and exit 0.
		// GroupCommandRunE keeps the bare `gol plugin` help behaviour while
		// rejecting an unknown sub-command with a non-zero exit.
		Args: cobra.ArbitraryArgs,
		RunE: cmdutil.GroupCommandRunE,
	}

	cmd.AddCommand(newListCmd())
	cmd.AddCommand(newInstallCmd(d.cliVersion))
	cmd.AddCommand(newUpdateCmd(d.cliVersion))
	cmd.AddCommand(newRemoveCmd())
	cmd.AddCommand(newInfoCmd())
	cmd.AddCommand(newEnableCmd())
	cmd.AddCommand(newDisableCmd())

	return cmd
}
