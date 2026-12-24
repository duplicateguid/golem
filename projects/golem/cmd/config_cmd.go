package cmd

import (
	configcmd "udit.ca/golem/cmd/config"
)

func init() {
	rootCmd.AddCommand(configcmd.NewConfigCmd())
}
