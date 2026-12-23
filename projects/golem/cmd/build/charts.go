package build

import (
	"fmt"

	"github.com/duplicateguid/golem/projects/golem/internal/builder"
	"github.com/duplicateguid/golem/projects/golem/internal/cmdlog"
	"github.com/duplicateguid/golem/projects/golem/internal/cmdrunner"
	"github.com/duplicateguid/golem/projects/golem/internal/ejectcli"
	"github.com/duplicateguid/golem/projects/golem/internal/live"

	"github.com/spf13/cobra"
)

var helmBuildImage string
var helmPullPolicy string
var chartsEjectFlags ejectcli.Flags

func newChartsCmd() *cobra.Command {
	chartsEjectFlags = ejectcli.Flags{}
	cmd := &cobra.Command{
		Use:   "charts",
		Short: "Build Helm charts",
		Long: `Validate and package all Helm charts in the repository.

By default, Helm chart validation (lint + template checks) runs before
the build. Use --skip-validation to bypass validation.

Runs the golem-helm-build Docker container with the repository mounted in.
The container handles dependency updates, version stamping, and
helm package for every chart found under helm-charts/.

Packaged charts are written to artifacts/charts/.`,
		RunE: cmdlog.WrapRunE("build", wireRunners, func(cmd *cobra.Command, args []string) error {
			workDir, err := getwdFn()
			if err != nil {
				return fmt.Errorf(errGetWd, err)
			}
			if handled, err := handleBuildPlan(&chartsEjectFlags, workDir, ejectScope(workDir, buildChartsSelector)); handled {
				return err
			}
			return cmdrunner.Live(false, nil, func() error {
				return live.Step(stepBuildCharts, executeHelmChartsBuild)
			})
		}),
	}

	cmd.Flags().StringVar(&helmBuildImage, "helm-image", "", "Docker image used to validate and build Helm charts (default host follows registries.pull)")
	// Keep the default visible in help without turning an unset flag into an override.
	cmd.Flags().Lookup("helm-image").DefValue = builder.DefaultHelmBuildImage
	cmd.Flags().StringVar(&helmPullPolicy, "pull-policy", builder.DefaultPullPolicy, "Docker pull policy for the golem-helm-build image (always, missing, never)")
	chartsEjectFlags.Register(cmd)

	return cmd
}

// executeHelmChartsBuild contains the extracted logic from the helm-charts Run closure.
func executeHelmChartsBuild() error {
	workDir, result, err := resolveWorkDir()
	if err != nil {
		return err
	}
	semver := result.VersionTag

	if !skipBuildValidation {
		cmdlog.Printf("Validating Helm charts with version %s\n", semver)
		if err := deps.RunHelmValidation(workDir, semver, helmBuildImage, helmPullPolicy); err != nil {
			return fmt.Errorf("Helm chart validation failed: %w", err)
		}
		cmdlog.Println("Helm chart validation passed")
	} else {
		cmdlog.Println("Skipping Helm chart validation (--skip-validation flag set)")
	}

	cmdlog.Printf("Building Helm charts with version %s\n", semver)

	if err := buildChartsFn(workDir, semver, helmBuildImage, helmPullPolicy); err != nil {
		return fmt.Errorf("failed to build Helm charts: %w", err)
	}

	return nil
}
