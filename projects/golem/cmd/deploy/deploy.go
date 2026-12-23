package deploy

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/duplicateguid/golem/projects/golem/internal/builder"
	"github.com/duplicateguid/golem/projects/golem/internal/cmdlog"
	"github.com/duplicateguid/golem/projects/golem/internal/cmdrunner"
	"github.com/duplicateguid/golem/projects/golem/internal/cmdutil"
	"github.com/duplicateguid/golem/projects/golem/internal/config"
	"github.com/duplicateguid/golem/projects/golem/internal/explain"
	"github.com/duplicateguid/golem/projects/golem/internal/layout"
	"github.com/duplicateguid/golem/projects/golem/internal/pipeline"
	"github.com/duplicateguid/golem/projects/golem/internal/taskrunner"
	"github.com/duplicateguid/golem/projects/golem/internal/version"

	"github.com/charmbracelet/log"
	"github.com/spf13/cobra"
)

const errGetWd = "failed to get working directory: %w"

// Deps holds functions injected from the parent cmd package to avoid
// circular imports. Each field corresponds to a helper defined in cmd/.
type Deps struct {
	RunFullBuild      func(runner *taskrunner.TaskRunner, skipValidation, generateSBOM bool) (string, error)
	ResolveVersion    func(workDir string) (*version.VersionResult, error)
	GetPrereleaseName func() string
	Verbose           func() bool
	GenerateSBOM      func() bool
	ContainerDir      func() string
	TaskRunner        *taskrunner.TaskRunner
}

var cluster string
var skipValidation bool
var runHelmTests bool
var helmTimeout string
var deps Deps
var showTimeline bool

// Package-level function variables for external dependencies, enabling
// test substitution without touching production call-sites.
var (
	// configGetCluster is the package's only seam for config.GetCluster. A
	// test driving the real command passes through several call sites (the
	// root PersistentPreRunE, the chart install, charts, images…), so
	// one stub must cover them all; a second alias would silently fall
	// through to real configuration.
	configGetCluster        = config.GetCluster
	osGetwd                 = os.Getwd
	builderPushAll          = builder.PushAll
	genericDeployPipelineFn = genericDeployPipeline
	hasSubdirsFn            = taskrunner.HasSubdirs
	deployIsTTYFn           = taskrunner.IsTTY

	// newTaskRunnerForCmd creates the TaskRunner used by command handlers.
	// Tests can stub this to inject a test runner; the default delegates to
	// cmdrunner.New.
	newTaskRunnerForCmd = cmdrunner.New
)

// wireRunners assigns a TaskRunner (built from w) to deps.TaskRunner and the
// internal builder/validate package runners via cmdrunner.WireBuilderValidate,
// which clears the runners back to literal nil for the cleanup (nil writer)
// call.
func wireRunners(w io.Writer) {
	deps.TaskRunner = cmdrunner.WireBuilderValidate(w, newTaskRunnerForCmd)
}

// NewDeployCmd creates and returns the deploy command with all sub-commands
// registered. The caller must supply Deps to wire shared helpers from the
// parent cmd package.
func NewDeployCmd(d Deps) *cobra.Command {
	deps = d
	cluster = ""
	profile = ""
	skipValidation = false
	runHelmTests = false
	helmTimeout = ""
	showTimeline = false
	resetNamespaceFlags()
	allowContextMismatch = false
	resetEjectFlags()

	cmd := &cobra.Command{
		Use:   "deploy",
		Short: "Build, push, and install to a target cluster",
		Long: `Deploy orchestrates the full release pipeline for a target cluster:

  1. Run the full build pipeline (projects, Helm charts, container images)
     — validations are included unless --skip-validation is set
  2. Push container images to all registries associated with the cluster
  3. Install Helm charts to the cluster via 'task install-charts'
  4. Run Helm tests against installed charts (only when --run-helm-tests is set)

The --cluster flag selects which cluster to deploy to (default: active-cluster from config).
Cluster configurations (registries, kube-context) are read from
config.yaml (see 'gol --help' for configuration directory selection):

  clusters:
    my-cluster:
      registries:
        - registry.example.com:5000
      kube-context: my-cluster-admin@kubernetes

Context guard:
  Golem targets active-cluster, but raw kubectl/helm act on the kubectl
  current-context. When the two disagree, deploy refuses and names both contexts
  and the remedy; --allow-context-mismatch downgrades that to a warning. An
  undeterminable current-context only warns, and --plan/--dry-run never refuses.
  See 'gol cluster status' (from the cluster plugin).

Plan preview:
  --plan (or --dry-run) prints the resolved pipeline, labelling each step as a
  built-in default or an overriding Taskfile task (with the exact
  'task <name> VAR=…' invocation and the file that defines it), and honours
  skip conditions (no helm-charts/ directory, --run-helm-tests unset). It never
  executes.

  A plan resolves the same target a run would, and validates it: a --plan for a
  cluster that is not defined in config.yaml is an error, not a plan. It still
  contacts nothing — the check is a lookup in already-loaded configuration.

  When the previewed scope installs charts, --plan additionally prints, per
  chart, the ordered override files that would become 'helm -f' arguments and
  the values they merge to. That is the only way to review what a profile
  actually changes before it is applied: an override that leaves a stale block
  in place still deploys successfully.

  Each previewed stage is also labelled with what the profile does there —
  --profile is inert through build, image push and chart test, and applies only
  at chart install, so a flag that cannot affect most of a pipeline says so
  rather than leaving the reader to assume it worked.

  Sub-command scope: 'gol deploy chart|charts --plan' previews only the
  chart-install (and, for charts, test) steps; 'gol deploy images --plan'
  previews only the image-push step.

Override profiles:
  --profile names a per-cluster set of Helm value overrides under
  chart-overrides/<cluster>/<profile>/. The cluster's default layer
  (chart-overrides/<cluster>/default/) is always applied first, then the named
  profile, as ordered 'helm -f' arguments — Golem resolves the paths and Helm
  does all of the merging. Profile files are deltas, not copies.

  --profile is accepted on 'gol deploy', 'gol deploy charts' and
  'gol deploy chart <name>', and resolves identically on all three. On this
  root command it applies only at the chart-install stage: the build, image
  push and package stages ignore it.

Namespace:
  --namespace (-n) installs every chart into the named namespace, and
  --create-namespace creates it if it does not exist. Both are accepted on
  'gol deploy', 'gol deploy charts' and 'gol deploy chart <name>'.
  The plural and root surfaces forward them to each per-chart install through
  NAMESPACE_ARG in the install-charts task, and forward --namespace to
  test-charts when --run-helm-tests is set. Without --namespace, the namespace
  comes from the cluster's kube-context.

  To list the profiles defined for a cluster, and the charts each one
  touches, use 'gol deploy profiles list'.

  To take ownership of a step, use the 'gol eject' subcommands.`,
		PersistentPreRunE: deployPreRun,
		// A stray positional can only be a mistyped subcommand; reject it
		// rather than running the whole command on a typo.
		Args: cmdutil.RejectUnknownSubcommand,
		RunE: cmdlog.WrapRunE("deploy", wireRunners, func(cmd *cobra.Command, args []string) error {
			if planActive() {
				return handleEjectOrPlan(nil, runHelmTests)
			}
			return runFullDeploy(deps, cluster, skipValidation, runHelmTests)
		}),
	}

	cmd.PersistentFlags().StringVar(&cluster, "cluster", "", "Target cluster name (must be defined in config.yaml; see --config)")
	cmd.PersistentFlags().StringVar(&profile, "profile", "", "Named override profile layered on top of the cluster's default overrides (chart-overrides/<cluster>/<profile>/)")
	cmd.PersistentFlags().BoolVar(&allowContextMismatch, flagAllowContextMismatch, false, "Proceed (with a warning) when kubectl's current-context is not the target cluster's kube-context")
	cmd.Flags().BoolVar(&skipValidation, "skip-validation", false, "Skip running validations")
	cmd.Flags().BoolVar(&runHelmTests, "run-helm-tests", false, "Run Helm tests after chart installation")
	cmd.Flags().StringVar(&helmTimeout, "timeout", "", "Helm install/test timeout (e.g. 10m, 30m). Overrides timeout in generated taskfile.")
	cmd.Flags().BoolVar(&showTimeline, "timeline", false, "Show pipeline timeline view during deploy")
	addNamespaceFlags(cmd)
	addEjectFlags(cmd)

	cmd.AddCommand(newImagesCmd())
	cmd.AddCommand(newChartsCmd())
	cmd.AddCommand(newChartCmd())
	cmd.AddCommand(newS3AssetsCmd())
	cmd.AddCommand(newProfilesCmd())

	return cmd
}

// deployPreRun configures logging, rejects an invalid --namespace, and resolves
// and validates the target cluster before any deploy subcommand runs. It is a
// named function rather than a closure in NewDeployCmd so that command's
// construction stays within the cognitive-complexity limit.
func deployPreRun(cmd *cobra.Command, _ []string) error {
	taskrunner.SetVerbose(deps.Verbose())
	if deps.Verbose() {
		log.SetLevel(log.DebugLevel)
	} else {
		log.SetLevel(log.FatalLevel)
	}
	if err := cmdutil.ValidateNamespace(namespace); err != nil {
		return err
	}
	// A --plan preview is a local read-only op that does not touch a
	// cluster, so it does not require one to be configured. It does
	// require that any cluster it *names* exists: configGetCluster is
	// a lookup in already-loaded configuration that contacts nothing,
	// and a plan for a cluster that is not defined is not a plan.
	//
	// The defaulting runs ahead of the split so both paths resolve the
	// same target. Skipping validation for plans is what let a preview
	// and a run mean different things for one command line.
	if cluster == "" {
		cluster = configActiveCluster()
	}
	if planActive() {
		if cluster == "" {
			return nil
		}
		return validateAndGuardTarget(cmd, cluster, true)
	}
	if cluster == "" {
		return fmt.Errorf("no cluster specified — use --cluster or set active-cluster in config")
	}
	return validateAndGuardTarget(cmd, cluster, false)
}

// validateTargetCluster reports whether the named cluster is usable as a deploy
// target. It is the single check both the plan path and the run path perform,
// so a preview cannot succeed for a target a run would reject.
func validateTargetCluster(name string) error {
	if _, err := configGetCluster(name); err != nil {
		return fmt.Errorf("cluster configuration error: %w", err)
	}
	return nil
}

// validateAndGuardTarget validates the target cluster and then refuses (or, for
// a preview, warns) when kubectl's current-context has drifted from it.
func validateAndGuardTarget(cmd *cobra.Command, name string, preview bool) error {
	if err := validateTargetCluster(name); err != nil {
		return err
	}
	return enforceContextAlignment(cmd.ErrOrStderr(), name, preview)
}

// prereleaseNameFrom returns the prerelease name from d, or "" when
// GetPrereleaseName was not provided (nil-safe).
func prereleaseNameFrom(d Deps) string {
	if d.GetPrereleaseName == nil {
		return ""
	}
	return d.GetPrereleaseName()
}

// setPrereleaseEnv exports name to child golem processes via
// GOLEM_DEPLOY_PRERELEASE. Any pre-existing value is saved and restored on
// cleanup; if the variable was absent it is unset. Returns a no-op cleanup
// func when name is empty.
func setPrereleaseEnv(name string) func() {
	if name == "" {
		// No env var to set or restore; return a no-op cleanup.
		return func() { /* no-op: name is empty, nothing was set */ }
	}
	prev, hadPrev := os.LookupEnv("GOLEM_DEPLOY_PRERELEASE")
	_ = os.Setenv("GOLEM_DEPLOY_PRERELEASE", name)
	return func() {
		if hadPrev {
			_ = os.Setenv("GOLEM_DEPLOY_PRERELEASE", prev)
		} else {
			_ = os.Unsetenv("GOLEM_DEPLOY_PRERELEASE")
		}
	}
}

// runFullDeploy executes the deploy pipeline: build → push images → install
// Helm charts.
func runFullDeploy(d Deps, clusterName string, skipVal bool, runTst bool) error {
	defer setPrereleaseEnv(prereleaseNameFrom(d))()
	defer exportNamespaceHandoff()()

	clusterCfg, err := configGetCluster(clusterName)
	if err != nil {
		return fmt.Errorf("cluster configuration error: %w", err)
	}
	if err := config.RequirePushRegistries(clusterName, clusterCfg); err != nil {
		return err
	}
	if err := validateDeployOverrides(clusterName); err != nil {
		return err
	}

	// Timeline mode: use pipeline TUI instead of sequential execution.
	if (showTimeline || config.AlwaysShowTimeline()) && deployIsTTYFn() {
		return runDeployTimeline(d, clusterName, clusterCfg, skipVal, runTst)
	}

	cmdlog.Printf("Deploying to cluster %q (kube-context: %s)\n", clusterName, clusterCfg.KubeContext)

	// Step 1: Full build pipeline
	cmdlog.Println("\n── Step 1: Build ──")
	semver, err := d.RunFullBuild(deps.TaskRunner, skipVal, d.GenerateSBOM())
	if err != nil {
		return fmt.Errorf("build failed: %w", err)
	}

	// Step 2: Push container images to all registries
	cmdlog.Println("\n── Step 2: Push container images ──")
	workDir, err := osGetwd()
	if err != nil {
		return fmt.Errorf(errGetWd, err)
	}

	result, err := d.ResolveVersion(workDir)
	if err != nil {
		return fmt.Errorf("failed to compute version for release tag: %w", err)
	}
	releaseTag := ""
	if !result.IsRelease {
		releaseTag = "latest-dev"
	}

	for _, registry := range clusterCfg.Registries {
		cmdlog.Printf("Pushing images to %s...\n", registry)
		if err := builderPushAll(d.ContainerDir(), semver, result.BaseVersion, releaseTag, registry, builder.PushOptions{}); err != nil {
			return fmt.Errorf("failed to push images to %s: %w", registry, err)
		}
	}

	if err := installAndTestCharts(d, workDir, clusterName, clusterCfg.KubeContext, runTst); err != nil {
		return err
	}

	cmdlog.Printf("\nDeploy to %q complete\n", clusterName)
	return nil
}

// installAndTestCharts runs the sequential deploy's chart stages: step 3
// installs every chart under helm-charts/, and step 4 runs their Helm tests when
// requested. Both are skipped when there are no charts.
func installAndTestCharts(d Deps, workDir, clusterName, kubeContext string, runTst bool) error {
	cmdlog.Println("\n── Step 3: Install Helm charts ──")
	if !hasSubdirsFn(filepath.Join(workDir, layout.For(workDir).HelmCharts)) {
		cmdlog.Println("  Helm chart installation: N/A (no charts found)")
		return nil
	}
	installVars := buildInstallVars(clusterName, kubeContext, d.Verbose())
	if err := deps.TaskRunner.RunWithVars(workDir, "install-charts", installVars); err != nil {
		return fmt.Errorf("failed to install charts: %w", err)
	}

	if !runTst {
		return nil
	}
	cmdlog.Println("\n── Step 4: Test Helm charts ──")
	testVars := buildTestVars(clusterName, d.Verbose())
	if err := deps.TaskRunner.RunWithVars(workDir, "test-charts", testVars); err != nil {
		return fmt.Errorf("failed to test charts: %w", err)
	}
	return nil
}

func runDeployTimeline(d Deps, clusterName string, clusterCfg *config.ClusterConfig, skipVal, runTst bool) error {
	defer setPrereleaseEnv(prereleaseNameFrom(d))()

	p, err := genericDeployPipelineFn(d, clusterName, clusterCfg, skipVal, runTst)

	if err != nil {
		return err
	}

	pipeErr := p.Run(deps.TaskRunner, deps.TaskRunner.OutputSinkWriter())
	var explainReq *pipeline.ExplainRequestedError
	if errors.As(pipeErr, &explainReq) {
		_ = explain.AnalyzeFileWithSpinner(explainReq.LogFile, config.AIModel())
		return explainReq.Err
	}
	return pipeErr
}

func genericDeployPipeline(d Deps, clusterName string, clusterCfg *config.ClusterConfig, skipVal, runTst bool) (*pipeline.Pipeline, error) {
	workDir, err := osGetwd()
	if err != nil {
		return nil, fmt.Errorf(errGetWd, err)
	}
	hasCharts := hasSubdirsFn(filepath.Join(workDir, layout.For(workDir).HelmCharts))

	p := &pipeline.Pipeline{
		Title: "gol deploy --cluster " + clusterName,
		Steps: []pipeline.StepEntry{
			{
				Name: "Build",
				Run: func(ctx context.Context, sink io.Writer) error {
					_, err := d.RunFullBuild(deps.TaskRunner, skipVal, d.GenerateSBOM())
					return err
				},
			},
			{
				Name: "Push container images",
				Run: func(ctx context.Context, sink io.Writer) error {
					workDir, err := osGetwd()
					if err != nil {
						return fmt.Errorf(errGetWd, err)
					}
					result, err := d.ResolveVersion(workDir)
					if err != nil {
						return fmt.Errorf("failed to compute version for release tag: %w", err)
					}
					semver := result.VersionTag
					releaseTag := ""
					if !result.IsRelease {
						releaseTag = "latest-dev"
					}
					for _, registry := range clusterCfg.Registries {
						_, _ = fmt.Fprintf(sink, "Pushing images to %s...\n", registry)
						if err := builderPushAll(d.ContainerDir(), semver, result.BaseVersion, releaseTag, registry, builder.PushOptions{}); err != nil {
							return fmt.Errorf("failed to push images to %s: %w", registry, err)
						}
					}
					return nil
				},
			},
			{
				Name:      "Install Helm charts",
				Condition: func() bool { return hasCharts },
				Run: func(ctx context.Context, sink io.Writer) error {
					return deps.TaskRunner.RunWithVars(workDir, "install-charts",
						buildInstallVars(clusterName, clusterCfg.KubeContext, d.Verbose()))
				},
			},
			{
				Name:      "Test Helm charts",
				Condition: func() bool { return hasCharts && runTst },
				Run: func(ctx context.Context, sink io.Writer) error {
					return deps.TaskRunner.RunWithVars(workDir, "test-charts",
						buildTestVars(clusterName, d.Verbose()))
				},
			},
		},
	}
	return p, nil
}

// Cluster returns the current --cluster flag value. Sub-command files in
// this package use it to look up the target cluster configuration.
func Cluster() string {
	return cluster
}

// buildInstallVars constructs the task variable map for install-charts,
// including kube-context when provided.
//
// PROFILE_ARG is what carries --profile from the plural and root surfaces down
// to the per-chart install: the generated install-charts task invokes
// 'gol deploy chart <name> ... {{.PROFILE_ARG}}', so the profile is resolved
// exactly once, in one place, by whichever surface the user entered through.
// NAMESPACE_ARG carries --namespace and --create-namespace the same way.
func buildInstallVars(clusterName, kubeContext string, verbose bool) map[string]string {
	vars := map[string]string{
		"CLUSTER":     clusterName,
		"CLUSTER_ARG": "--cluster " + clusterName,
	}
	if kubeContext != "" {
		vars["KUBE_CONTEXT_ARG"] = "--kube-context " + kubeContext
	}
	if profile != "" {
		vars["PROFILE_ARG"] = "--profile " + profile
	}
	if arg := installNamespaceArg(); arg != "" {
		vars["NAMESPACE_ARG"] = arg
	}
	addHelmVars(vars, verbose)
	return vars
}

// buildTestVars constructs the task variable map for test-charts.
//
// It carries no PROFILE_ARG: overrides apply at chart install, and 'helm test'
// runs against what is already installed. It does carry NAMESPACE_ARG, without
// --create-namespace: a release installed into a namespace is only found by a
// test that looks in that namespace.
func buildTestVars(clusterName string, verbose bool) map[string]string {
	vars := map[string]string{
		"CLUSTER":     clusterName,
		"CLUSTER_ARG": "--cluster " + clusterName,
	}
	if arg := testNamespaceArg(); arg != "" {
		vars["NAMESPACE_ARG"] = arg
	}
	addHelmVars(vars, verbose)
	return vars
}

// addHelmVars appends optional helm timeout and verbose flags to vars.
func addHelmVars(vars map[string]string, verbose bool) {
	if helmTimeout != "" {
		vars["HELM_TIMEOUT_ARG"] = "--timeout " + helmTimeout
	}
	if verbose {
		vars["VERBOSE_ARG"] = "-v"
	}
}
