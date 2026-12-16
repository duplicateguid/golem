package config

import (
	"github.com/duplicateguid/golem/projects/golem/cmd/config/remote"
	"github.com/duplicateguid/golem/projects/golem/internal/cmdutil"
	"github.com/spf13/cobra"
)

// NewConfigCmd creates and returns the config command with sub-commands registered.
func NewConfigCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "config",
		Short: "Manage Golem CLI configuration",
		Long: `View and modify Golem CLI settings stored in config.yaml.

Supported sub-commands:

  gol config edit      — open the config file in your preferred editor
  gol config remote    — manage remote Helm and Docker registries`,
		// config groups sub-commands and has no action of its own. Without a
		// RunE it is not runnable, so a stray positional (a mistyped
		// sub-command) makes Cobra print help and exit 0.
		// GroupCommandRunE keeps the bare `gol config` help behaviour while
		// rejecting an unknown sub-command with a non-zero exit.
		Args: cobra.ArbitraryArgs,
		RunE: cmdutil.GroupCommandRunE,
	}

	cmd.AddCommand(newEditCmd())
	cmd.AddCommand(remote.NewRemoteCmd())

	return cmd
}
