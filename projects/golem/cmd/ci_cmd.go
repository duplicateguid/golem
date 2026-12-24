package cmd

import (
	cicmd "udit.ca/golem/cmd/ci"
)

func init() {
	rootCmd.AddCommand(cicmd.NewCICmd())
}
