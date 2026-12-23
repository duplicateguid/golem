package validate

import (
	"fmt"
	"os"

	"github.com/duplicateguid/golem/projects/golem/internal/builder"
	"github.com/duplicateguid/golem/projects/golem/internal/cmdlog"
	"github.com/duplicateguid/golem/projects/golem/internal/ejectcli"

	"github.com/spf13/cobra"
)

var (
	validateHelmImage  string
	validatePullPolicy string
	skipValidation     bool
	chartsEjectFlags   ejectcli.Flags
)

func newChartsCmd() *cobra.Command {
	chartsEjectFlags = ejectcli.Flags{}
	cmd := &cobra.Command{
		Use:   "charts",
		Short: "Validate Helm charts",
		Long: `Validate all Helm charts in the repository.

Runs the golem-helm-build Docker container in validation mode, which
performs helm lint and template checks on every chart found
under helm-charts/.

Use --skip to bypass validation (e.g. during rapid development).

Use --plan to show whether this step (validate-charts) currently runs a
built-in default or an overriding user-owned Taskfile task, without executing.
To override the step, define a validate-charts task in taskfile.yml or a
flattened include (it is not a 'gol eject task' target).`,
		RunE: cmdlog.WrapRunE("validate", wireRunners, func(cmd *cobra.Command, args []string) error {
			workDir, err := os.Getwd()
			if err != nil {
				return fmt.Errorf("failed to get working directory: %w", err)
			}

			if handled, err := chartsEjectFlags.Handle("validate", workDir, []string{"validate-charts"}, os.Stdout); handled {
				return err
			}

			if skipValidation {
				cmdlog.Println("Skipping Helm chart validation (--skip flag set)")
				return nil
			}

			result, err := deps.ResolveVersion(workDir)
			if err != nil {
				return fmt.Errorf("failed to compute version: %w", err)
			}

			semver := result.VersionTag
			cmdlog.Printf("Validating Helm charts with version %s\n", semver)

			if err := validateChartsFn(workDir, semver, validateHelmImage, validatePullPolicy); err != nil {
				return fmt.Errorf("helm chart validation failed: %w", err)
			}
			return nil
		}),
	}

	cmd.Flags().StringVar(&validateHelmImage, "helm-image", "", "Docker image used to validate Helm charts (default host follows registries.pull)")
	// Keep the default visible in help without turning an unset flag into an override.
	cmd.Flags().Lookup("helm-image").DefValue = builder.DefaultHelmBuildImage
	cmd.Flags().StringVar(&validatePullPolicy, "pull-policy", builder.DefaultPullPolicy, "Docker pull policy for the golem-helm-build image (always, missing, never)")
	cmd.Flags().BoolVar(&skipValidation, "skip", false, "Skip chart validation")
	chartsEjectFlags.Register(cmd)

	return cmd
}
