package cmd

import (
	"github.com/duplicateguid/golem/projects/golem/cmd/generate"

	"github.com/spf13/cobra"
)

// generateCmd is built by the generate sub-package; the cmd package only
// registers it under rootCmd and injects shared helpers via generate.Deps.
var generateCmd *cobra.Command

func init() {
	generateCmd = generate.NewGenerateCmd(generate.Deps{
		Version: func() string { return Version },
		Verbose: Verbose,
	})
	rootCmd.AddCommand(generateCmd)
}
