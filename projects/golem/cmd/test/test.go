package test

import (
	"fmt"
	"io"
	"os"

	"github.com/duplicateguid/golem/projects/golem/internal/cmdlog"
	"github.com/duplicateguid/golem/projects/golem/internal/cmdrunner"
	"github.com/duplicateguid/golem/projects/golem/internal/cmdutil"
	"github.com/duplicateguid/golem/projects/golem/internal/config"
	"github.com/duplicateguid/golem/projects/golem/internal/taskrunner"

	"github.com/charmbracelet/log"
	"github.com/spf13/cobra"
)

// Deps holds functions injected from the parent cmd package to avoid
// circular imports. Each field corresponds to a helper defined in cmd/.
type Deps struct {
	Verbose    func() bool
	TaskRunner *taskrunner.TaskRunner
}

var cluster string
var deps Deps

// Package-level function variables for external dependencies, enabling
// test substitution without touching production call-sites.
var (
	osGetwd = os.Getwd

	// newTaskRunnerForCmd creates the TaskRunner used by command handlers.
	// Tests can stub this to inject a test runner; the default delegates to
	// cmdrunner.New.
	newTaskRunnerForCmd = cmdrunner.New
)

// wireRunners assigns a TaskRunner (built from w) to deps.TaskRunner. Test
// sub-commands only execute commands via deps.TaskRunner and never reach the
// builder/validate package runners, so the wiring is intentionally minimal.
// When w is nil (the cleanup call WrapRunE makes after the command body
// returns) newTaskRunnerForCmd returns nil, clearing the runner so state does
// not leak across command executions in the same process.
func wireRunners(w io.Writer) {
	deps.TaskRunner = newTaskRunnerForCmd(w)
}

// NewTestCmd creates and returns the test command with all sub-commands
// registered. The caller must supply Deps to wire shared helpers from the
// parent cmd package.
func NewTestCmd(d Deps) *cobra.Command {
	deps = d
	cluster = ""
	namespace = ""

	cmd := &cobra.Command{
		Use:   "test",
		Short: "Run Helm tests against a target cluster",
		Long: `Test runs Helm tests against charts deployed on a target cluster.

When run without sub-commands, all charts are tested via the 'test-charts'
task. Use "gol test chart <name>" to test a single chart, or
"gol test charts" to test all charts.

The --cluster flag selects which cluster to test against (default:
active-cluster from config). Cluster configurations (kube-context) are
read from config.yaml (see 'gol --help' for configuration directory selection).

Charts must be deployed first (e.g. via "gol deploy").

Examples:
  gol test                          # test all charts
  gol test chart my-chart           # test a single chart
  gol test charts                   # test all charts (explicit)
  gol test -n my-ns                 # test releases installed into my-ns`,
		PersistentPreRunE: func(_ *cobra.Command, _ []string) error {
			taskrunner.SetVerbose(deps.Verbose())
			if deps.Verbose() {
				log.SetLevel(log.DebugLevel)
			} else {
				log.SetLevel(log.FatalLevel)
			}
			if err := cmdutil.ValidateNamespace(namespace); err != nil {
				return err
			}
			if cluster == "" {
				cluster = config.ActiveCluster()
			}
			if cluster == "" {
				return fmt.Errorf("no cluster specified — use --cluster or set active-cluster in config")
			}
			return nil
		},
		// A stray positional can only be a mistyped subcommand; reject it
		// rather than running the whole command on a typo.
		Args: cmdutil.RejectUnknownSubcommand,
		RunE: cmdlog.WrapRunE("test", wireRunners, cmdrunner.LiveRunE("Test", "Helm charts", func(cmd *cobra.Command, args []string) error {
			return runTestCharts(cluster)
		})),
	}

	cmd.PersistentFlags().StringVar(&cluster, "cluster", "", "Target cluster name (must be defined in config.yaml; see --config)")
	addNamespaceFlag(cmd)

	cmd.AddCommand(newChartsCmd())
	cmd.AddCommand(newChartCmd())

	return cmd
}

// runTestCharts executes the test-charts task for all charts on the target
// cluster.
func runTestCharts(clusterName string) error {
	workDir, err := osGetwd()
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

// Cluster returns the current --cluster flag value. Sub-command files in
// this package use it to look up the target cluster configuration.
func Cluster() string {
	return cluster
}
