package cmd

import (
	"github.com/duplicateguid/golem/projects/golem/cmd/eject"

	"github.com/spf13/cobra"
)

// ejectCmd is built by the eject sub-package; the cmd package only registers it
// under rootCmd and injects shared helpers via eject.Deps.
var ejectCmd *cobra.Command

func init() {
	ejectCmd = eject.NewEjectCmd(eject.Deps{
		Version: func() string { return Version },
		Verbose: Verbose,
	})
	rootCmd.AddCommand(ejectCmd)
}
