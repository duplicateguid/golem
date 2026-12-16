package plugin

import (
	"fmt"

	"github.com/duplicateguid/golem/projects/golem/internal/cmdlog"
	"github.com/duplicateguid/golem/projects/golem/internal/config"
	pluginpkg "github.com/duplicateguid/golem/projects/golem/internal/plugin"
	"github.com/spf13/cobra"
)

func newEnableCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:               "enable <name>",
		Short:             "Enable a disabled plugin",
		Args:              cobra.ExactArgs(1),
		ValidArgsFunction: completePluginNames,
		RunE: cmdlog.WrapRunE("plugin", nil, func(cmd *cobra.Command, args []string) error {
			return runEnable(cmd, args[0])
		}),
	}
	return cmd
}

func runEnable(cmd *cobra.Command, name string) error {
	if err := pluginpkg.SetEnabled(config.PluginDir(), name, true); err != nil {
		return err
	}
	_, _ = fmt.Fprintf(cmd.OutOrStdout(), "✓ Plugin %q enabled\n", name)
	return nil
}
