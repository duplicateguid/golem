package cmd

import (
	"github.com/duplicateguid/golem/projects/golem/cmd/build"
	"github.com/duplicateguid/golem/projects/golem/internal/taskrunner"

	"github.com/spf13/cobra"
)

// buildCmd is built by the build sub-package; the cmd package only
// registers it under rootCmd and injects shared helpers via build.Deps.
var buildCmd *cobra.Command

func init() {
	buildCmd = build.NewBuildCmd(build.Deps{
		ResolveVersion:    resolveVersion,
		RunHelmValidation: runHelmValidation,
		Verbose:           Verbose,
	})
	rootCmd.AddCommand(buildCmd)
}

// buildRunFullBuildFn is a package-level function variable for testability.
var buildRunFullBuildFn = build.RunFullBuild

// runFullBuild delegates to the build sub-package. It is referenced by
// deploy.go to wire the full build pipeline into the deploy command. The
// runner is threaded through so the deploy command's TaskRunner (with its
// output sink) drives the build phase instead of an uninitialized build
// package global.
func runFullBuild(runner *taskrunner.TaskRunner, skipValidation, generateSBOM bool) (string, error) {
	return buildRunFullBuildFn(runner, skipValidation, generateSBOM)
}
