package test

import (
	"fmt"
	"os"

	"github.com/duplicateguid/golem/projects/golem/internal/cmdlog"
	"github.com/duplicateguid/golem/projects/golem/internal/cmdrunner"
	"github.com/duplicateguid/golem/projects/golem/internal/taskrunner"

	"github.com/spf13/cobra"
)

// Package-level function variables for charts dependencies.
var (
	tcOsGetwd = os.Getwd
)

func newChartsCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "charts",
		Short: "Run Helm tests for all charts on the target cluster",
		Long: `Run Helm tests for all charts deployed on the target cluster via the
'test-charts' task.

The --cluster flag (inherited from test) selects which cluster to
test against (default: active-cluster from config). The kube-context
for the cluster is read from config.yaml. --namespace (-n) is forwarded to
the task as NAMESPACE_ARG for releases installed into a specific namespace.

To test a single chart, use "gol test chart <name>" instead.

Charts must be deployed first (e.g. via "gol deploy").

Examples:
  gol test charts                      # test all charts
  gol test charts --cluster staging    # test all on staging
  gol test charts -n my-ns             # test releases installed into my-ns`,
		Args: cobra.NoArgs,
		RunE: cmdlog.WrapRunE("test", wireRunners, cmdrunner.LiveRunE("Test", "Helm charts", func(cmd *cobra.Command, args []string) error {
			return testAllCharts(Cluster())
		})),
	}
	addNamespaceFlag(cmd)

	return cmd
}

// testAllCharts runs the test-charts task for all charts on the target cluster.
func testAllCharts(clusterName string) error {
	workDir, err := tcOsGetwd()
	if err != nil {
		return fmt.Errorf("failed to get working directory: %w", err)
	}

	if err := taskrunner.CheckGolemRepo(workDir); err != nil {
		return err
	}

	cmdlog.Printf("Testing Helm charts on cluster %q\n", clusterName)
	defer exportTestNamespaceHandoff()()
	if err := deps.TaskRunner.RunWithVars(workDir, "test-charts", testChartsVars(clusterName)); err != nil {
		return fmt.Errorf("failed to test charts: %w", err)
	}

	cmdlog.Println("Helm chart tests complete")
	return nil
}
