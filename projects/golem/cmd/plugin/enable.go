package plugin

import (
	"fmt"

	"github.com/spf13/cobra"
	"udit.ca/golem/internal/config"
	pluginpkg "udit.ca/golem/internal/plugin"
)

func newEnableCmd() *cobra.Command {
	var jsonOutput bool
	cmd := &cobra.Command{
		Use:               "enable <name>",
		Short:             "Enable a disabled plugin",
		Args:              nameArgs(cobra.ExactArgs(1), actionEnable, &jsonOutput, runnableName),
		ValidArgsFunction: completePluginNames,
		RunE: pluginRunE(func(cmd *cobra.Command, args []string) error {
			if jsonOutput {
				return setEnabledJSON(cmd, args[0], true)
			}
			return runEnable(cmd, args[0])
		}),
	}
	cmd.Flags().BoolVar(&jsonOutput, jsonFlag, false, jsonFlagUsage)
	return cmd
}

func runEnable(cmd *cobra.Command, name string) error {
	if err := pluginpkg.SetEnabled(config.PluginDir(), name, true); err != nil {
		return err
	}
	_, _ = fmt.Fprintf(cmd.OutOrStdout(), "✓ Plugin %q enabled\n", name)
	return nil
}
