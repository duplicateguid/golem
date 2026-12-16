package cmd

import (
	cmdvalidate "github.com/duplicateguid/golem/projects/golem/cmd/validate"

	"github.com/spf13/cobra"
)

// validateCmd is built by the validate sub-package; the cmd package only
// registers it under rootCmd and injects shared helpers via validate.Deps.
var validateCmd *cobra.Command

// Package-level function variable for testability.
var cmdRunHelmValidationFn = cmdvalidate.RunHelmValidation

// runHelmValidation runs helm-chart validation. It is referenced by
// build.go to wire the validation step into the build command.
// When helmImage or pullPolicy are non-empty they override the defaults
// that the validate sub-package would otherwise use.
func runHelmValidation(workDir, semver, helmImage, pullPolicy string) error {
	return cmdRunHelmValidationFn(workDir, semver, helmImage, pullPolicy)
}

func init() {
	validateCmd = cmdvalidate.NewValidateCmd(cmdvalidate.Deps{
		ResolveVersion: resolveVersion,
	})
	rootCmd.AddCommand(validateCmd)
}
