package plugin

import (
	"fmt"

	"github.com/duplicateguid/golem/projects/golem/internal/config"
	pluginpkg "github.com/duplicateguid/golem/projects/golem/internal/plugin"
	"github.com/spf13/cobra"
)

func newDisableCmd() *cobra.Command {
	var jsonOutput bool
	cmd := &cobra.Command{
		Use:               "disable <name>",
		Short:             "Disable a plugin without removing it",
		Args:              nameArgs(cobra.ExactArgs(1), actionDisable, &jsonOutput, installedName),
		ValidArgsFunction: completePluginNames,
		RunE: pluginRunE(func(cmd *cobra.Command, args []string) error {
			if jsonOutput {
				return setEnabledJSON(cmd, args[0], false)
			}
			return runDisable(cmd, args[0])
		}),
	}
	cmd.Flags().BoolVar(&jsonOutput, jsonFlag, false, jsonFlagUsage)
	return cmd
}

func runDisable(cmd *cobra.Command, name string) error {
	if err := pluginpkg.RefuseRequired(name, resultDisabled); err != nil {
		return err
	}
	if err := pluginpkg.SetEnabled(config.PluginDir(), name, false); err != nil {
		return err
	}
	_, _ = fmt.Fprintf(cmd.OutOrStdout(), "✓ Plugin %q disabled\n", name)
	return nil
}
