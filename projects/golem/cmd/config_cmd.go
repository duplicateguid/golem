package cmd

import (
	configcmd "github.com/duplicateguid/golem/projects/golem/cmd/config"
)

func init() {
	rootCmd.AddCommand(configcmd.NewConfigCmd())
}
