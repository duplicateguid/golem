package deploy

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/duplicateguid/golem/projects/golem/internal/cmdlog"
	"github.com/duplicateguid/golem/projects/golem/internal/cmdrunner"
	"github.com/duplicateguid/golem/projects/golem/internal/layout"
	"github.com/duplicateguid/golem/projects/golem/internal/live"
	"github.com/duplicateguid/golem/projects/golem/internal/taskrunner"

	"github.com/spf13/cobra"
)

// Package-level function variables for helm-charts dependencies.
var (
	hcOsGetwd      = os.Getwd
	hcHasSubdirsFn = taskrunner.HasSubdirs
)

var hcRunHelmTests bool

func newChartsCmd() *cobra.Command {
	hcRunHelmTests = false
	resetNamespaceFlags()

	cmd := &cobra.Command{
		Use:   "charts",
		Short: "Install all charts to the target cluster",
		Long: `Install all charts to the target cluster via the 'install-charts' task.

By default, Helm tests are not run after installation. Pass --run-helm-tests
to execute Helm tests against the installed charts after install.

The --cluster flag (inherited from deploy) selects which cluster to
deploy to (default: active-cluster from config). The kube-context for
the cluster is read from config.yaml (see 'gol --help' for configuration
directory selection).

Use --profile (inherited from deploy) to layer a named override profile on
top of the cluster's default overrides for every chart installed. The profile
is forwarded to each per-chart install, so 'deploy charts --profile p'
resolves exactly the same override files as running
'deploy chart <name> --profile p' for each chart in turn.

Use --namespace (-n) to install every chart in the set into one namespace, and
--create-namespace to create it if it does not exist. Both are forwarded to
each per-chart install exactly as 'deploy chart <name>' would apply them, and
--namespace is forwarded to the Helm tests too when --run-helm-tests is set.
Without --namespace, the namespace comes from the cluster's kube-context.

Each per-chart install builds the repository's charts first when its chart
archive (artifacts/charts/<name>-<version>.tgz) does not exist yet, exactly as
'deploy chart <name>' does.

Examples:
  gol deploy charts                            # install all charts
  gol deploy charts --cluster staging          # install all to staging
  gol deploy charts --profile qa-example-1     # install all with a profile
  gol deploy charts -n my-ns --create-namespace  # install all into my-ns
  gol deploy charts --run-helm-tests           # install and run Helm tests`,
		Args: cobra.NoArgs,
		RunE: cmdlog.WrapRunE("deploy", wireRunners, func(cmd *cobra.Command, args []string) error {
			if planActive() {
				return handleEjectOrPlan([]string{"install-charts", "test-charts"}, hcRunHelmTests)
			}
			return cmdrunner.Live(false, nil, func() error { return deployAllCharts(Cluster(), hcRunHelmTests) })
		}),
	}

	cmd.Flags().BoolVar(&hcRunHelmTests, "run-helm-tests", false, "Run Helm tests after chart installation")
	addNamespaceFlags(cmd)
	addEjectFlags(cmd)

	return cmd
}

func deployAllCharts(clusterName string, runTst bool) error {
	clusterCfg, err := configGetCluster(clusterName)
	if err != nil {
		return fmt.Errorf("cluster configuration error: %w", err)
	}

	workDir, err := hcOsGetwd()
	if err != nil {
		return fmt.Errorf("failed to get working directory: %w", err)
	}

	if err := validateOverrideTree(workDir, clusterName, profile); err != nil {
		return err
	}

	if !hcHasSubdirsFn(filepath.Join(workDir, layout.For(workDir).HelmCharts)) {
		cmdlog.Println("Helm chart installation: N/A (no charts found)")
		return nil
	}

	// Install charts via task runner with drop-in variables.
	cmdlog.Printf("Installing Helm charts to cluster %q\n", clusterName)
	defer exportNamespaceHandoff()()
	plan := []live.StepPlan{{Name: stepInstallCharts}}
	if runTst {
		plan = append(plan, live.StepPlan{Name: stepTestCharts})
	}
	live.Plan(plan...)
	installVars := buildInstallVars(clusterName, clusterCfg.KubeContext, deps.Verbose())
	if err := live.Step(stepInstallCharts, func() error {
		return deps.TaskRunner.RunWithVars(workDir, "install-charts", installVars)
	}); err != nil {
		return fmt.Errorf("failed to install charts: %w", err)
	}

	// Run Helm tests only when explicitly requested.
	if runTst {
		testVars := buildTestVars(clusterName, deps.Verbose())
		if err := live.Step(stepTestCharts, func() error {
			return deps.TaskRunner.RunWithVars(workDir, "test-charts", testVars)
		}); err != nil {
			return fmt.Errorf("failed to test charts: %w", err)
		}
	}

	cmdlog.Println("Helm chart installation complete")
	return nil
}
