package cmd

import (
	cmdtest "github.com/duplicateguid/golem/projects/golem/cmd/test"

	"github.com/spf13/cobra"
)

// testCmd is built by the test sub-package; the cmd package only
// registers it under rootCmd and injects shared helpers via test.Deps.
var testCmd *cobra.Command

func init() {
	testCmd = cmdtest.NewTestCmd(cmdtest.Deps{
		Verbose: Verbose,
	})
	rootCmd.AddCommand(testCmd)
}
