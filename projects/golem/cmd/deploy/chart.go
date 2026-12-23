package deploy

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/duplicateguid/golem/projects/golem/internal/builder"
	"github.com/duplicateguid/golem/projects/golem/internal/chartprofile"
	"github.com/duplicateguid/golem/projects/golem/internal/cmdlog"
	"github.com/duplicateguid/golem/projects/golem/internal/cmdrunner"
	"github.com/duplicateguid/golem/projects/golem/internal/config"
	"github.com/duplicateguid/golem/projects/golem/internal/layout"
	"github.com/duplicateguid/golem/projects/golem/internal/live"
	"github.com/duplicateguid/golem/projects/golem/internal/taskrunner"

	"github.com/spf13/cobra"
)

// defaultChartTimeout bounds a 'helm upgrade --install --wait' when no
// timeout is chosen.
const defaultChartTimeout = "5m"

// helmInstallLabelFmt labels the task that installs one chart.
const helmInstallLabelFmt = "helm install %s"

// Package-level function variables for single-chart dependencies.
var (
	scOsGetwd               = os.Getwd
	scExecCommand           = exec.Command
	scConfigGetHelmRemote   = config.GetHelmRemote
	scConfigGetDockerRemote = config.GetDockerRemote
	scBuildChartsFn         = builder.BuildCharts
	scEnsureChartArchiveFn  = ensureChartArchive
)

var chartTimeout string
var chartRepo string
var chartVersion string
var chartSkipBuild bool

func newChartCmd() *cobra.Command {
	chartTimeout = ""
	chartRepo = ""
	chartVersion = ""
	chartSkipBuild = false
	resetNamespaceFlags()

	cmd := &cobra.Command{
		Use:   "chart <name>",
		Short: "Install a single Helm chart to the target cluster",
		Long: `Install a single Helm chart to the target cluster using helm upgrade --install.

By default the chart archive is resolved from artifacts/charts/<name>-<version>.tgz.
When that archive does not exist yet and helm-charts/<name> does, the repository's
charts are built first (equivalent to "gol build charts --skip-validation").
Use --skip-build to install a previously built archive only.

Use --repo to install a chart from a Helm repository instead of from local
artifacts. When --repo is set, --version is required. The chart reference
becomes <repo>/<name> and helm fetches it directly from the repo.

When a matching remotes.helm.<repo> entry exists in config.yaml, the repo is
automatically configured for you (equivalent to "helm repo add"). If no such
config entry exists, the named repo must already exist in your local Helm
client (for example, via "helm repo add myrepo https://example.com/helm").

Override values come from the cluster's profile tree, and only from there:

  chart-overrides/<cluster>/default/<name>-overrides.yaml   (always applied)
  chart-overrides/<cluster>/<profile>/<name>-overrides.yaml (with --profile)

The default layer is passed to Helm first and the named profile second, as
ordered "helm -f" arguments — Golem resolves the paths and Helm does all of
the merging, so a profile file is a delta over the default rather than a copy.
<cluster> comes from --cluster or the active-cluster setting in config.

The --cluster flag (inherited from deploy) selects which cluster to deploy to,
defaulting to active-cluster from config. Whichever way the cluster is
resolved, its kube-context is read from config.yaml and passed to helm, and the
resolved target is printed before the install runs. A cluster with no
kube-context configured is refused rather than installed against whatever the
ambient kubeconfig happens to select.

The override tree is validated before any helm invocation, with the same
errors 'deploy --plan' reports for the same input: a --profile naming a profile
that does not exist or contributes no override file, and any file in a layer
directory that belongs to no chart under helm-charts/. With --repo the chart is not
in helm-charts/, so only the profile directory is checked (it must exist and be
non-empty).

Examples:
  gol deploy chart my-app --cluster my-cluster
  gol deploy chart my-app --profile qa-example-1
  gol deploy chart my-app --timeout 10m
  gol deploy chart my-app --skip-build
  gol deploy chart my-app --repo myrepo --version 1.0.0 --cluster my-cluster
  gol deploy chart my-app --namespace my-ns --create-namespace`,
		Args: func(cmd *cobra.Command, args []string) error {
			if planActive() {
				return nil
			}
			return cobra.ExactArgs(1)(cmd, args)
		},
		RunE: cmdlog.WrapRunE("deploy", wireRunners, func(cmd *cobra.Command, args []string) error {
			if planActive() {
				return handleEjectOrPlanForCharts([]string{installChartsStep}, false, args)
			}
			if err := checkNamespaceHandoff(args[0]); err != nil {
				return err
			}
			return cmdrunner.Timed("Deploy chart", live.KindChart, args[0], func() error {
				return deployOneChart(cmd, args[0])
			})
		}),
	}

	cmd.Flags().StringVar(&chartTimeout, "timeout", defaultChartTimeout, "Helm install timeout (e.g. 5m, 10m, 30m)")
	cmd.Flags().StringVar(&chartRepo, "repo", "", "Helm repository name (auto-configured from config when available)")
	cmd.Flags().StringVar(&chartVersion, "version", "", "Chart version to install (required with --repo)")
	addNamespaceFlags(cmd)
	cmd.Flags().BoolVar(&chartSkipBuild, "skip-build", false, "Do not build charts when the local chart archive is missing")
	cmd.MarkFlagsRequiredTogether("repo", "version")
	cmd.MarkFlagsMutuallyExclusive("repo", "skip-build")
	addEjectFlags(cmd)

	return cmd
}

// deployOneChart deploys the named chart of this repository, or of the Helm
// repository that --repo names.
func deployOneChart(cmd *cobra.Command, name string) error {
	installOpts := chartInstallOpts{
		chartName:       name,
		timeout:         chartTimeout,
		profile:         Profile(),
		clusterName:     Cluster(),
		namespace:       namespace,
		createNamespace: createNamespace,
		skipBuild:       chartSkipBuild,
	}

	if cmd.Flags().Changed("repo") {
		if chartRepo == "" {
			return fmt.Errorf("--repo cannot be empty")
		}
		if chartVersion == "" {
			return fmt.Errorf("--version cannot be empty when --repo is used")
		}
		return deployHelmChartFromRepo(repoChartInstallOpts{
			chartInstallOpts: installOpts,
			repo:             chartRepo,
			version:          chartVersion,
		})
	}
	return deployHelmChart(deps, installOpts)
}

// chartInstallOpts describes one chart installation as the deploy surface knows
// it, before any Helm argument is built.
//
// Passing these as a struct is not merely about the parameter count. Six of the
// seven fields are copied verbatim into helmCommonOpts, and that literal
// previously appeared twice — once in each deploy function — with nothing
// keeping the two copies in step.
type chartInstallOpts struct {
	chartName string
	timeout   string
	// profile is threaded explicitly rather than read from the package-level
	// --profile flag variable, so a deploy resolves its override files purely
	// from its arguments. The --plan renderer reads that flag directly; if the
	// deploy path did too, the equivalence between what --plan displays and
	// what a deploy applies could only be exercised by mutating a global.
	profile         string
	clusterName     string
	namespace       string
	createNamespace bool
	// skipBuild disables building charts when the local archive is missing.
	// It only applies to local installs and is not part of helmCommonOpts.
	skipBuild bool
}

// repoChartInstallOpts describes a chart installed from a Helm repository rather
// than from local artifacts. repo and version stay out of chartInstallOpts
// because they are meaningless for a local install.
type repoChartInstallOpts struct {
	chartInstallOpts
	repo    string
	version string
}

// commonOpts projects a repo install onto the Helm-argument contract, marking
// it as a chart that is not in helm-charts/ so the override tree is not judged
// against that closed set.
func (o repoChartInstallOpts) commonOpts(repoRoot string) helmCommonOpts {
	opts := o.chartInstallOpts.commonOpts(repoRoot)
	opts.fromRepo = true
	return opts
}

// commonOpts projects the install options onto the Helm-argument contract,
// supplying the repo root that only the deploy functions can resolve.
//
// This is the single place the two contracts meet, which is what stops the
// chart-repo concerns above from leaking into the argument builder below.
func (o chartInstallOpts) commonOpts(repoRoot string) helmCommonOpts {
	return helmCommonOpts{
		chartName:       o.chartName,
		repoRoot:        repoRoot,
		profile:         o.profile,
		clusterName:     o.clusterName,
		namespace:       o.namespace,
		createNamespace: o.createNamespace,
	}
}

// helmCommonOpts captures the options shared by local and repo-based chart deploys.
type helmCommonOpts struct {
	chartName       string
	repoRoot        string
	profile         string
	clusterName     string
	namespace       string
	createNamespace bool
	// fromRepo marks a chart fetched from a Helm repository ('deploy chart
	// --repo'), which is not one of the charts under helm-charts/.
	fromRepo bool
}

// appendCommonHelmArgs resolves override files, cluster context, and namespace
// flags, appending them to helmArgs. It returns the updated slice or an error.
func appendCommonHelmArgs(helmArgs []string, opts helmCommonOpts) ([]string, error) {
	valueArgs, err := profileValueArgs(opts)
	if err != nil {
		return nil, err
	}
	helmArgs = append(helmArgs, valueArgs...)

	helmArgs, err = appendKubeContextArg(helmArgs, opts)
	if err != nil {
		return nil, err
	}

	if opts.namespace != "" {
		helmArgs = append(helmArgs, "--namespace", opts.namespace)
	}
	if opts.createNamespace {
		helmArgs = append(helmArgs, "--create-namespace")
	}

	return helmArgs, nil
}

// appendKubeContextArg pins the install to the resolved cluster's kube-context
// and states the target it resolved.
//
// The gate is "a cluster resolved", not "the user typed --cluster". It used to
// be the latter — Flags().Changed("cluster") — which is a question about the
// *user*, never about the *state*: PersistentPreRunE has already defaulted the
// cluster from active-cluster by the time this runs, and defaulting does not
// set the Changed bit. So the ordinary case, where the flag is omitted,
// resolved a cluster for the override files and then let Helm pick its target
// from the ambient kubeconfig. The two halves of the install named different
// clusters and only the override path was ever printed.
//
// A resolved cluster with no kube-context is refused rather than passed through
// empty: an empty --kube-context sends Helm to the ambient context, which is
// the same wrong-target write this guard exists to prevent.
func appendKubeContextArg(helmArgs []string, opts helmCommonOpts) ([]string, error) {
	if opts.clusterName == "" {
		return helmArgs, nil
	}

	clusterCfg, err := configGetCluster(opts.clusterName)
	if err != nil {
		return nil, fmt.Errorf("cluster configuration error: %w", err)
	}
	if clusterCfg.KubeContext == "" {
		return nil, fmt.Errorf(
			"cluster %q has no kube-context configured — refusing to install %q against whatever "+
				"context the ambient kubeconfig happens to select; add clusters.%s.kube-context to config.yaml",
			opts.clusterName, opts.chartName, opts.clusterName)
	}

	// State the target before acting on it. The override-file line names the
	// cluster whose *values* were chosen; without this the user has no way to
	// see which cluster the API call reaches — which is exactly the pair that
	// used to be allowed to disagree.
	cmdlog.Printf("Target: cluster %s (kube-context %s%s)\n",
		opts.clusterName, clusterCfg.KubeContext, namespaceNote(opts.namespace))

	return append(helmArgs, "--kube-context", clusterCfg.KubeContext), nil
}

// namespaceNote renders the namespace half of the target line. An unset
// --namespace leaves the namespace to whatever the kube-context selects, and
// saying so is more useful than printing nothing.
func namespaceNote(ns string) string {
	if ns == "" {
		return ", namespace from kube-context"
	}
	return ", namespace " + ns
}

// profileValueArgs resolves the override files for one chart into the ordered
// "-f <path>" arguments Helm receives, default layer first and named profile
// second.
//
// This is the single place on the deploy path where override files are
// resolved. 'gol deploy charts' and the root 'gol deploy' both reach it
// by forwarding --profile into the install-charts task, which invokes
// 'gol deploy chart' per chart — so all three surfaces resolve identically
// by construction rather than by three implementations agreeing.
//
// Nothing here merges values: the resolved paths are handed to Helm in order
// and Helm performs 100% of the merging.
//
// The override tree is validated before anything is resolved (see
// validateInstallProfile). Resolve is right to treat a missing file as a
// non-error — a profile is a set of deltas and need not override every chart —
// so without the check a mistyped profile or override file name would resolve
// to less than intended and deploy, exit 0.
func profileValueArgs(opts helmCommonOpts) ([]string, error) {
	if opts.clusterName == "" {
		if opts.profile != "" {
			return nil, fmt.Errorf("cannot resolve profile %q without a cluster — use --cluster or set active-cluster in config", opts.profile)
		}
		return nil, nil
	}

	if err := validateInstallProfile(opts); err != nil {
		return nil, err
	}

	files, err := chartprofile.Resolve(opts.repoRoot, opts.clusterName, opts.profile, opts.chartName)
	if err != nil {
		return nil, err
	}

	args := make([]string, 0, 2*len(files))
	for _, f := range files {
		args = append(args, "--values", f.Path)
		cmdlog.Printf("Using override file: %s [%s]\n", f.Path, f.Layer)
	}
	return args, nil
}

// validateInstallProfile validates the override tree ahead of every Helm
// invocation.
//
// A chart installed from helm-charts/ gets validateOverrideTree — the full check,
// identical to --plan's, including the unknown-profile, empty-profile and
// unresolvable-file errors.
//
// A chart installed with --repo gets only chartprofile.ValidateProfileDir: the
// named profile directory must exist and be non-empty. Such a chart is not in
// helm-charts/, so the closed chart set cannot judge its override file, and an
// install that works would otherwise hard-fail on a file that is correct.
func validateInstallProfile(opts helmCommonOpts) error {
	if opts.fromRepo {
		return chartprofile.ValidateProfileDir(opts.repoRoot, opts.clusterName, opts.profile, chartNames(opts.repoRoot))
	}
	return validateOverrideTree(opts.repoRoot, opts.clusterName, opts.profile)
}

func deployHelmChart(d Deps, opts chartInstallOpts) error {
	workDir, err := scOsGetwd()
	if err != nil {
		return fmt.Errorf("failed to get working directory: %w", err)
	}

	result, err := d.ResolveVersion(workDir)
	if err != nil {
		return fmt.Errorf("failed to compute version: %w", err)
	}

	chartPath := fmt.Sprintf("./artifacts/charts/%s-%s.tgz", opts.chartName, result.VersionTag)
	helmArgs := []string{"upgrade", "--install", opts.chartName, chartPath, "--wait", "--timeout", opts.timeout}

	helmArgs, err = appendCommonHelmArgs(helmArgs, opts.commonOpts(workDir))
	if err != nil {
		return err
	}

	// Build only after profile and cluster input has been validated, so bad
	// input never waits on a chart build to be rejected.
	if err := scEnsureChartArchiveFn(workDir, opts.chartName, chartPath, result.VersionTag, opts.skipBuild); err != nil {
		return err
	}

	if taskrunner.IsVerbose() {
		helmArgs = append(helmArgs, "--debug")
	}

	cmdlog.Printf("Installing Helm chart %s\n", opts.chartName)

	helmCmd := scExecCommand("helm", helmArgs...)
	helmCmd.Dir = workDir

	label := fmt.Sprintf(helmInstallLabelFmt, opts.chartName)
	return deps.TaskRunner.RunCmd(label, helmCmd)
}

// ensureChartArchive builds the repository's charts when the archive a local
// install needs does not exist, matching how 'deploy images' builds before it
// pushes. Validation is left to 'gol build charts'; this is the inner-loop
// path. With skipBuild a missing archive is reported instead of built. A
// chart with no helm-charts/<name> source is rejected before any build, and the
// archive must exist once the build returns.
func ensureChartArchive(workDir, chartName, chartPath, semver string, skipBuild bool) error {
	exists, err := chartArchiveExists(workDir, chartPath)
	if err != nil || exists {
		return err
	}
	if skipBuild {
		return fmt.Errorf("chart archive %s not found and --skip-build is set: run 'gol build charts' first", chartPath)
	}
	if !slices.Contains(chartNames(workDir), chartName) {
		return fmt.Errorf("chart archive %s not found and there is no %s/%s to build it from", chartPath, layout.For(workDir).HelmCharts, chartName)
	}
	cmdlog.Printf("Chart archive %s not found; building charts with version %s (use --skip-build to disable)\n", chartPath, semver)
	if err := scBuildChartsFn(workDir, semver, "", ""); err != nil {
		return fmt.Errorf("failed to build Helm charts: %w", err)
	}
	if exists, err = chartArchiveExists(workDir, chartPath); err != nil || exists {
		return err
	}
	return fmt.Errorf("building charts did not produce %s", chartPath)
}

// chartArchiveExists reports whether the chart archive exists. Errors other
// than not-exist are returned rather than treated as a missing archive.
func chartArchiveExists(workDir, chartPath string) (bool, error) {
	_, err := os.Stat(filepath.Join(workDir, chartPath))
	if err == nil {
		return true, nil
	}
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return false, fmt.Errorf("checking chart archive %s: %w", chartPath, err)
}

// deployHelmChartFromRepo installs a Helm chart from a pre-configured Helm repository.
// The chart reference is <repo>/<chartName> and --version selects the exact version.
// If the install fails because the chart version is not found in the local index,
// it automatically runs "helm repo update" and retries once.
//
// When a docker remote is configured for the repo name, the function injects
// --set global.registry=<url> so the chart pulls images from the configured
// registry rather than the cluster-local registry.
func deployHelmChartFromRepo(opts repoChartInstallOpts) error {
	workDir, err := scOsGetwd()
	if err != nil {
		return fmt.Errorf("failed to get working directory: %w", err)
	}

	repo, version := opts.repo, opts.version
	chartName := opts.chartName

	chartRef := repo + "/" + chartName
	helmArgs := []string{"upgrade", "--install", chartName, chartRef, "--version", version, "--wait", "--timeout", opts.timeout}

	helmArgs, err = appendCommonHelmArgs(helmArgs, opts.commonOpts(workDir))
	if err != nil {
		return err
	}

	if taskrunner.IsVerbose() {
		helmArgs = append(helmArgs, "--debug")
	}

	// Override the Docker image registry when a docker remote is configured
	// for this repo, so the chart pulls from the correct registry.
	dockerRemote, dockerErr := scConfigGetDockerRemote(repo)
	if dockerErr == nil {
		helmArgs = append(helmArgs, "--set", "global.registry="+dockerRemote.URL)
	} else {
		cmdlog.Printf("note: no docker remote %q in config, chart will use cluster-default registry\n", repo)
	}

	// Auto-add helm repo from config if available.
	if helmRemote, err := scConfigGetHelmRemote(repo); err == nil {
		addCmd := scExecCommand("helm", "repo", "add", repo, helmRemote.URL)
		// Ignore error — repo may already exist.
		_ = deps.TaskRunner.RunCmd("helm repo add", addCmd)
	}

	cmdlog.Printf("Installing Helm chart %s from %s (version %s)\n", chartName, repo, version)

	helmCmd := scExecCommand("helm", helmArgs...)
	helmCmd.Dir = workDir

	label := fmt.Sprintf("helm install %s (%s)", chartName, repo)
	installErr := deps.TaskRunner.RunCmd(label, helmCmd)
	if installErr == nil {
		return nil
	}

	// If the error indicates a stale index, update the repo and retry.
	staleIndex := fmt.Sprintf("not found in %s index", repo)
	if !strings.Contains(installErr.Error(), staleIndex) {
		return installErr
	}

	cmdlog.Printf("Chart version not found in local index, running helm repo update %s\n", repo)
	updateCmd := scExecCommand("helm", "repo", "update", repo)
	updateCmd.Dir = workDir
	if err := deps.TaskRunner.RunCmd(fmt.Sprintf("helm repo update %s", repo), updateCmd); err != nil {
		return fmt.Errorf("failed to update helm repo %s: %w", repo, err)
	}

	cmdlog.Printf("Retrying install of %s from %s (version %s)\n", chartName, repo, version)
	retryCmd := scExecCommand("helm", helmArgs...)
	retryCmd.Dir = workDir
	return deps.TaskRunner.RunCmd(label, retryCmd)
}
