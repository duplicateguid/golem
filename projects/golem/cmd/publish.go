package cmd

import (
	"github.com/duplicateguid/golem/projects/golem/cmd/publish"

	"github.com/spf13/cobra"
)

// publishCmd is built by the publish sub-package; the cmd package only
// registers it under rootCmd and injects shared helpers via publish.Deps.
var publishCmd *cobra.Command

func init() {
	publishCmd = publish.NewPublishCmd(publish.Deps{
		ResolveVersion: resolveVersion,
		Verbose:        Verbose,
	})
	rootCmd.AddCommand(publishCmd)
}
