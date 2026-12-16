package cmd

import (
	plugincmd "github.com/duplicateguid/golem/projects/golem/cmd/plugin"

	"github.com/spf13/cobra"
)

// pluginCmd is built by the plugin sub-package; the cmd package only
// registers it under rootCmd and injects shared helpers via plugincmd.Deps.
var pluginCmd *cobra.Command

func init() {
	pluginCmd = plugincmd.NewPluginCmd(plugincmd.Deps{
		Verbose: Verbose,
		Version: func() string { return Version },
	})
	rootCmd.AddCommand(pluginCmd)
}
