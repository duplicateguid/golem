package cmd

import (
	cicmd "github.com/duplicateguid/golem/projects/golem/cmd/ci"
)

func init() {
	rootCmd.AddCommand(cicmd.NewCICmd())
}
