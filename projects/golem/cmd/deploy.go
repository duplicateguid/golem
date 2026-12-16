package cmd

import (
	"github.com/duplicateguid/golem/projects/golem/cmd/build"
	"github.com/duplicateguid/golem/projects/golem/cmd/deploy"

	"github.com/spf13/cobra"
)

// deployCmd is built by the deploy sub-package; the cmd package only
// registers it under rootCmd and injects shared helpers via deploy.Deps.
var deployCmd *cobra.Command

func init() {
	deployCmd = deploy.NewDeployCmd(deploy.Deps{
		RunFullBuild:      runFullBuild,
		ResolveVersion:    resolveVersion,
		GetPrereleaseName: func() string { return prereleaseName },
		Verbose:           Verbose,
		GenerateSBOM:      build.GenerateSBOM,
		ContainerDir:      build.ContainerDir,
	})
	rootCmd.AddCommand(deployCmd)
}
