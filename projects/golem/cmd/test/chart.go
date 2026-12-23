package test

import (
	"fmt"
	"os"
	"os/exec"

	"github.com/duplicateguid/golem/projects/golem/internal/cmdlog"
	"github.com/duplicateguid/golem/projects/golem/internal/cmdrunner"
	"github.com/duplicateguid/golem/projects/golem/internal/cmdutil"
	"github.com/duplicateguid/golem/projects/golem/internal/config"
	"github.com/duplicateguid/golem/projects/golem/internal/live"
	"github.com/duplicateguid/golem/projects/golem/internal/taskrunner"

	"github.com/spf13/cobra"
)

// Package-level function variables for single-chart dependencies.
var (
	tscConfigGetCluster = config.GetCluster
	tscOsGetwd          = os.Getwd
	tscExecCommand      = exec.Command
)

var tscChartTimeout string
var tscChartFilters []string

func newChartCmd() *cobra.Command {
	tscChartTimeout = ""
	tscChartFilters = nil

	cmd := &cobra.Command{
		Use:   "chart <name>",
		Short: "Run Helm tests for a single chart on the target cluster",
		Long: `Run Helm tests for a single chart on the target cluster using helm test.

The chart must already be deployed to the cluster (e.g. via "gol deploy chart").

The --cluster flag (inherited from test) selects which cluster to test against,
defaulting to active-cluster from config. Whichever way the cluster is
resolved, its kube-context is read from config.yaml and passed to helm, and the
resolved target is printed before the tests run. Use --namespace (-n) when the
release was installed into a namespace other than the kube-context's default.

After helm test finishes (pass or fail), the logs of every test pod are
printed under a "POD LOGS: <pod>" header, including every pod of a Job-based
(e.g. sharded or indexed) test hook, which "helm test --logs" cannot fetch.
kubectl must be on PATH to collect the logs; failing to collect them only
prints a warning and never changes the test result.

Examples:
  gol test chart my-app
  gol test chart my-app --cluster staging
  gol test chart my-app --timeout 10m
  gol test chart my-app --namespace my-ns
  gol test chart my-app --filter name=smoke-tests --filter name=regression-tests`,
		Args: cobra.ExactArgs(1),
		RunE: cmdlog.WrapRunE("test", wireRunners, func(_ *cobra.Command, args []string) error {
			if err := cmdutil.CheckTestNamespaceHandoff(args[0], namespace); err != nil {
				return err
			}
			return cmdrunner.Timed("Test chart", live.KindChart, args[0], func() error {
				return testHelmChart(args[0], tscChartTimeout, Cluster(), namespace, tscChartFilters...)
			})
		}),
	}

	cmd.Flags().StringVar(&tscChartTimeout, "timeout", "5m", "Helm test timeout (e.g. 5m, 10m, 30m)")
	cmd.Flags().StringSliceVar(&tscChartFilters, "filter", nil, "Helm test filter (repeatable; e.g. name=smoke-tests)")
	addNamespaceFlag(cmd)

	return cmd
}

// testHelmChart runs `helm test` for one chart against the resolved cluster.
//
// The kube-context is pinned whenever a cluster resolved, not merely when the
// user typed --cluster. This is the same defect the chart *install* path had
// (see appendKubeContextArg in cmd/deploy/chart.go): PersistentPreRunE has
// already defaulted the cluster from active-cluster, and defaulting does not
// set Flags().Changed, so gating on that bit sent `helm test` to the ambient
// kubeconfig context in exactly the ordinary case. Running a release's test
// pods against the wrong cluster produces plausible passing output and logs,
// which makes it worse than a failure.
//
// An empty namespace leaves both helm and kubectl on the kube-context's
// default namespace.
func testHelmChart(chartName, timeout, clusterName, releaseNamespace string, filters ...string) error {
	workDir, err := tscOsGetwd()
	if err != nil {
		return fmt.Errorf("failed to get working directory: %w", err)
	}

	helmArgs := []string{"test", chartName, "--timeout", timeout}
	kubeContext := ""

	if clusterName != "" {
		clusterCfg, err := tscConfigGetCluster(clusterName)
		if err != nil {
			return fmt.Errorf("cluster configuration error: %w", err)
		}
		if clusterCfg.KubeContext == "" {
			return fmt.Errorf(
				"cluster %q has no kube-context configured — refusing to test %q against whatever "+
					"context the ambient kubeconfig happens to select; add clusters.%s.kube-context to config.yaml",
				clusterName, chartName, clusterName)
		}
		cmdlog.Printf("Target: cluster %s (kube-context %s%s)\n", clusterName, clusterCfg.KubeContext, namespaceNote(releaseNamespace))
		kubeContext = clusterCfg.KubeContext
		helmArgs = append(helmArgs, "--kube-context", kubeContext)
	}

	if releaseNamespace != "" {
		helmArgs = append(helmArgs, "--namespace", releaseNamespace)
	}
	for _, filter := range filters {
		helmArgs = append(helmArgs, "--filter", filter)
	}

	if taskrunner.IsVerbose() {
		helmArgs = append(helmArgs, "--debug")
	}

	cmdlog.Printf("Testing Helm chart %s\n", chartName)

	helmCmd := tscExecCommand("helm", helmArgs...)
	helmCmd.Dir = workDir

	label := fmt.Sprintf("helm test %s", chartName)
	testErr := deps.TaskRunner.RunCmd(label, helmCmd)

	// Logs are collected by golem rather than `helm test --logs`, which cannot
	// fetch the pods of a Job hook; they matter most when the test failed.
	collectTestLogs(chartName, kubeContext, releaseNamespace, filters)
	return testErr
}
