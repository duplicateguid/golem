package plugin

import (
	"fmt"

	"github.com/duplicateguid/golem/projects/golem/internal/cmdlog"
	"github.com/duplicateguid/golem/projects/golem/internal/config"
	pluginpkg "github.com/duplicateguid/golem/projects/golem/internal/plugin"
	"github.com/spf13/cobra"
)

func newDisableCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:               "disable <name>",
		Short:             "Disable a plugin without removing it",
		Args:              cobra.ExactArgs(1),
		ValidArgsFunction: completePluginNames,
		RunE: cmdlog.WrapRunE("plugin", nil, func(cmd *cobra.Command, args []string) error {
			return runDisable(cmd, args[0])
		}),
	}
	return cmd
}

func runDisable(cmd *cobra.Command, name string) error {
	if err := pluginpkg.SetEnabled(config.PluginDir(), name, false); err != nil {
		return err
	}
	_, _ = fmt.Fprintf(cmd.OutOrStdout(), "✓ Plugin %q disabled\n", name)
	return nil
}
