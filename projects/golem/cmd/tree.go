package cmd

import "github.com/spf13/cobra"

// Root returns gol's command tree. Plugin commands are not in it: Execute adds
// those. It is for the guard that checks the documentation against the CLI
// without building a binary (tests/integration/docsagreement).
func Root() *cobra.Command { return rootCmd }
