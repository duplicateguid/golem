package deploy

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/duplicateguid/golem/projects/golem/internal/eject"
	"github.com/duplicateguid/golem/projects/golem/internal/ejectcli"
	"github.com/duplicateguid/golem/projects/golem/internal/layout"

	"github.com/spf13/cobra"
)

// deployPlanFlags holds the plan-preview flag state, shared across the deploy
// command tree. Every previewable (sub-)command binds these same values via
// Register; only the executed command's flag set is parsed per invocation, so
// sharing is safe. Reset in NewDeployCmd so repeated in-process constructions
// (tests) start clean.
var deployEjectFlags ejectcli.Flags

// deployEjectCommand is the top-level command name resolved against the shared
// ownership-set catalog.
const deployEjectCommand = "deploy"

// installChartsStep is the pipeline step overrides apply to.
const installChartsStep = "install-charts"

// testChartsStep is the pipeline step that runs Helm tests.
const testChartsStep = "test-charts"

// planClusterPlaceholder stands in for the cluster name in the vars of a plan
// that names no cluster. A run without a cluster is rejected, so the plan shows
// where the cluster goes instead of inventing one.
const planClusterPlaceholder = "<cluster>"

// ejectWriter receives plan output. Overridable in tests.
var ejectWriter io.Writer = os.Stdout

// resetEjectFlags clears the shared plan flag state.
func resetEjectFlags() { deployEjectFlags = ejectcli.Flags{} }

// addEjectFlags registers the plan flags on a previewable (sub-)command via the
// shared ejectcli adapter.
func addEjectFlags(cmd *cobra.Command) { deployEjectFlags.Register(cmd) }

// planActive reports whether a --plan/--dry-run preview was requested. When true
// the command previews instead of executing, and no cluster is required.
func planActive() bool {
	return deployEjectFlags.Plan || deployEjectFlags.DryRun
}

// handleEjectOrPlan renders the `--plan` preview for the given step scope. An
// empty scope means the whole deploy pipeline. runTests controls the test-charts
// skip condition in plan output.
//
// The plan path stays deploy-specific so it can annotate the chart steps with
// their skip conditions (no helm-charts/ directory, --run-helm-tests unset) before
// rendering via the shared resolver-backed renderer.
func handleEjectOrPlan(scope []string, runTests bool) error {
	return handleEjectOrPlanForCharts(scope, runTests, nil)
}

// handleEjectOrPlanForCharts renders the plan as handleEjectOrPlan does, with
// the override-profile preview restricted to the named charts. An empty charts
// slice previews every chart in helm-charts/.
func handleEjectOrPlanForCharts(scope []string, runTests bool, charts []string) error {
	repoRoot, err := osGetwd()
	if err != nil {
		return fmt.Errorf(errGetWd, err)
	}
	return runDeployPlan(repoRoot, scope, runTests, charts)
}

// runDeployPlan resolves the in-scope steps to built-in-or-task and prints the
// plan. It honours the deploy skip conditions (no helm-charts/, --run-helm-tests
// unset), labels each stage with what the override profile does there, then
// appends the override-profile preview when the scope installs charts.
//
// Two orderings here are load-bearing:
//
// The profile is resolved *before* the rows render, because the rows state which
// stage it reaches; resolving once and feeding both consumers is what stops a
// plan from contradicting itself.
//
// A resolution error is nonetheless held until *after* the rows are printed. The
// override-tree errors are diagnosed ahead of every Helm invocation, but they
// were always reported beneath the plan, and hoisting the resolution must not
// quietly move them above it.
func runDeployPlan(repoRoot string, scope []string, runTests bool, charts []string) error {
	cmd, err := eject.CommandFor(deployEjectCommand, repoRoot)
	if err != nil {
		return err
	}
	applyDeploySkipConditions(&cmd, repoRoot, runTests)
	applyDeployPlanVars(&cmd)

	// Out-of-scope previews resolve nothing at all: 'deploy images --plan' never
	// consulted the override tree, and must not start reporting its faults.
	if !scopeInstallsCharts(scope) {
		ejectcli.RenderPlan(ejectWriter, repoRoot, planTitle(scope), cmd, scope)
		return nil
	}

	preview, previewErr := buildProfilePreview(repoRoot, charts)
	if previewErr == nil && preview.renders() {
		applyProfileStageLabels(&cmd)
	}
	ejectcli.RenderPlan(ejectWriter, repoRoot, planTitle(scope), cmd, scope)
	if previewErr != nil {
		return previewErr
	}
	renderProfilePreview(ejectWriter, preview)
	return nil
}

// scopeInstallsCharts reports whether a plan scope covers chart installation,
// which is the only step override profiles affect. An empty scope is the whole
// pipeline and therefore includes it.
func scopeInstallsCharts(scope []string) bool {
	if len(scope) == 0 {
		return true
	}
	for _, s := range scope {
		if s == installChartsStep {
			return true
		}
	}
	return false
}

// applyDeploySkipConditions annotates the chart steps with a skip reason for
// plan output: install-charts/test-charts require a helm-charts/ directory, and
// test-charts additionally requires --run-helm-tests.
//
// The directory probed here is deliberately the same charts directory under the
// same repoRoot that chartNames reads. That identity is load-bearing: it is why
// a skipped install-charts always implies an empty known-chart set, which is in
// turn why no "profile would apply but the stage is skipped" label is needed.
// See TestProfileStage_SkippedInstallRendersNoLabels.
func applyDeploySkipConditions(cmd *eject.Command, repoRoot string, runTests bool) {
	chartsDir := layout.For(repoRoot).HelmCharts
	hasCharts := hasSubdirsFn(filepath.Join(repoRoot, chartsDir))
	for i := range cmd.Steps {
		switch cmd.Steps[i].TaskName {
		case installChartsStep:
			if !hasCharts {
				cmd.Steps[i].SkipReason = noChartsReason(chartsDir)
			}
		case testChartsStep:
			cmd.Steps[i].SkipReason = testChartsSkipReason(chartsDir, hasCharts, runTests)
		}
	}
}

// applyDeployPlanVars attaches to the chart steps the vars the deploy run passes
// to install-charts and test-charts. It builds them with the same helpers
// (buildInstallVars, buildTestVars), so the `--plan` invocation is the one that
// runs.
func applyDeployPlanVars(cmd *eject.Command) {
	clusterName, kubeContext := planTarget()
	verbose := deps.Verbose != nil && deps.Verbose()
	for i := range cmd.Steps {
		switch cmd.Steps[i].TaskName {
		case installChartsStep:
			cmd.Steps[i].Vars = buildInstallVars(clusterName, kubeContext, verbose)
		case testChartsStep:
			cmd.Steps[i].Vars = buildTestVars(clusterName, verbose)
		}
	}
}

// planTarget returns the cluster name and kube-context a run would use. With no
// cluster (neither --cluster nor an active cluster), it returns the placeholder.
// PersistentPreRunE has already validated a named cluster, so a lookup error
// here only drops the kube-context.
func planTarget() (clusterName, kubeContext string) {
	if cluster == "" {
		return planClusterPlaceholder, ""
	}
	cfg, err := configGetCluster(cluster)
	if err != nil || cfg == nil {
		return cluster, ""
	}
	return cluster, cfg.KubeContext
}

// noChartsReason is why a chart step is skipped in a repo with no charts.
func noChartsReason(chartsDir string) string {
	return "no " + chartsDir + "/ directory"
}

// testChartsSkipReason returns the plan skip reason for the test-charts step, or
// "" when it will run.
func testChartsSkipReason(chartsDir string, hasCharts, runTests bool) string {
	switch {
	case !hasCharts:
		return noChartsReason(chartsDir)
	case !runTests:
		return "--run-helm-tests not set"
	default:
		return ""
	}
}

// planTitle renders the plan header for a scope.
func planTitle(scope []string) string {
	if len(scope) == 0 {
		return "gol deploy"
	}
	return "gol deploy (" + strings.Join(scope, ", ") + ")"
}
