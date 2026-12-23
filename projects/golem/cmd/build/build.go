package build

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/duplicateguid/golem/projects/golem/internal/builder"
	"github.com/duplicateguid/golem/projects/golem/internal/cmdlog"
	"github.com/duplicateguid/golem/projects/golem/internal/cmdrunner"
	"github.com/duplicateguid/golem/projects/golem/internal/cmdutil"
	"github.com/duplicateguid/golem/projects/golem/internal/config"
	"github.com/duplicateguid/golem/projects/golem/internal/ejectcli"
	"github.com/duplicateguid/golem/projects/golem/internal/explain"
	"github.com/duplicateguid/golem/projects/golem/internal/pipeline"
	"github.com/duplicateguid/golem/projects/golem/internal/taskrunner"
	"github.com/duplicateguid/golem/projects/golem/internal/version"

	"github.com/charmbracelet/log"
	"github.com/spf13/cobra"
)

// Error format strings shared across multiple functions (SonarQube S1192).
const (
	errGetWd          = "failed to get working directory: %w"
	errComputeVersion = "failed to compute version: %w"
	// generateSBOMName is the shared name of the SBOM-generation flag and its
	// corresponding Taskfile step (the flag drives the step of the same name).
	generateSBOMName = "generate-sbom"
)

// Deps holds functions injected from the parent cmd package to avoid
// circular imports. Each field corresponds to a helper defined in cmd/.
type Deps struct {
	ResolveVersion    func(workDir string) (*version.VersionResult, error)
	RunHelmValidation func(workDir, semver, helmImage, pullPolicy string) error
	Verbose           func() bool
	TaskRunner        *taskrunner.TaskRunner
}

var skipBuildValidation bool
var generateSBOM bool
var showTimeline bool
var deps Deps

// buildEjectFlags holds the plan-preview flags for the top-level build command
// (whole-pipeline scope). Each sub-command declares its own scoped instance.
var buildEjectFlags ejectcli.Flags

// gitLabeler is the subset of version.GitClient methods used by BuildImageLabels.
type gitLabeler interface {
	FullSHA() (string, error)
	RemoteURL() (string, error)
}

// Package-level function variables for external calls, enabling test stubbing.
var (
	getwdFn             = os.Getwd
	removeAllFn         = os.RemoveAll
	buildChartsFn       = builder.BuildCharts
	buildAllFn          = builder.BuildAll
	buildImageLabelsFn  = BuildImageLabels
	generateRepoSBOMFn  = builder.GenerateRepoSBOM
	resolveProjectDirFn = builder.ResolveProjectDir
	newGitLabelerFn     = func(workDir string) gitLabeler { return version.NewGitClient(workDir) }
	hasSubdirsFn        = taskrunner.HasSubdirs
	buildPipelineFn     = buildPipeline

	// newTaskRunnerForCmd creates the TaskRunner used by command handlers.
	// Tests can stub this to inject a test runner; the default delegates to
	// cmdrunner.New.
	newTaskRunnerForCmd = cmdrunner.New
)

// wireRunners assigns a TaskRunner (built from w) to deps.TaskRunner and the
// internal builder/validate package runners via cmdrunner.WireBuilderValidate,
// which clears the runners back to literal nil for the cleanup (nil writer)
// call so state does not leak across command executions in the same process.
func wireRunners(w io.Writer) {
	deps.TaskRunner = cmdrunner.WireBuilderValidate(w, newTaskRunnerForCmd)
}

func buildPipeline(runner *taskrunner.TaskRunner, skipValidation, genSBOM bool) (*pipeline.Pipeline, error) {
	workDir, err := getwdFn()
	if err != nil {
		return nil, fmt.Errorf(errGetWd, err)
	}

	if err := checkRepoReady(workDir); err != nil {
		return nil, err
	}

	result, err := deps.ResolveVersion(workDir)
	if err != nil {
		return nil, fmt.Errorf(errComputeVersion, err)
	}
	semver := result.VersionTag
	releaseTag := ""
	if !result.IsRelease {
		releaseTag = "latest-dev"
	}

	app := applicabilityFor(workDir, skipValidation, genSBOM)

	p := &pipeline.Pipeline{
		Title: "gol build",
		Steps: []pipeline.StepEntry{
			{
				Name:      "Validate Helm charts",
				Condition: func() bool { return app.skipReasonFor(taskValidateCharts) == "" },
				Run: func(ctx context.Context, sink io.Writer) error {
					return runStepOrBuiltin(runner, workDir, taskValidateCharts, func() error {
						return deps.RunHelmValidation(workDir, semver, helmBuildImage, helmPullPolicy)
					})
				},
			},
			{
				Name:      "Build projects",
				Condition: func() bool { return app.skipReasonFor(taskBuildProjects) == "" },
				Run: func(ctx context.Context, sink io.Writer) error {
					return runBuildProjects(runner, workDir, skipValidation)
				},
			},
			{
				Name:      "Generate SBOM",
				Condition: func() bool { return app.skipReasonFor(generateSBOMName) == "" },
				Run: func(ctx context.Context, sink io.Writer) error {
					return runStepOrBuiltin(runner, workDir, generateSBOMName, func() error {
						if err := removeAllFn(builder.SBOMOutputDir); err != nil {
							return fmt.Errorf("failed to clean SBOM output directory: %w", err)
						}
						repoName := filepath.Base(workDir)
						return generateRepoSBOMFn(workDir, repoName, semver, builder.SBOMOutputDir)
					})
				},
			},
			{
				Name:      "Build Helm charts",
				Condition: func() bool { return app.skipReasonFor(taskBuildCharts) == "" },
				Run: func(ctx context.Context, sink io.Writer) error {
					return runStepOrBuiltin(runner, workDir, taskBuildCharts, func() error {
						return buildChartsFn(workDir, semver, helmBuildImage, helmPullPolicy)
					})
				},
			},
			{
				Name:      "Build container images",
				Condition: func() bool { return app.skipReasonFor(taskBuildImages) == "" },
				Run: func(ctx context.Context, sink io.Writer) error {
					return runStepOrBuiltinVars(runner, workDir, taskBuildImages, sbomArgVars(genSBOM), func() error {
						if err := runStageArtifacts(runner, workDir, taskStageArtifacts); err != nil {
							return err
						}
						labels := buildImageLabelsFn(workDir, semver)
						return buildAllFn(containerDir, semver, result.BaseVersion, releaseTag, genSBOM, labels)
					})
				},
			},
		},
	}

	return p, nil
}

// NewBuildCmd creates and returns the build command with all sub-commands
// registered. The caller must supply Deps to wire shared helpers from the
// parent cmd package.
func NewBuildCmd(d Deps) *cobra.Command {
	deps = d
	buildEjectFlags = ejectcli.Flags{}
	cmd := &cobra.Command{
		Use:   "build",
		Short: "Build projects, container images, or Helm charts",
		Long: `Build commands for compiling projects, building container images, and packaging Helm charts.

When run without a sub-command, executes the full build pipeline:
  1. Run all validations (unless --skip-validation is set)
  2. Build projects — runs an overriding build-projects task when one is
     defined, otherwise builds each detected project via its language default
     (gol build <lang>). An empty or absent projects/ is skipped gracefully.
  3. Generate repository SBOM (when --generate-sbom is set)
  4. Build Helm charts 
  5. Build container images
  	 - Will generate SBOMs for all containers images (when --generate-sbom is set)

Language-specific build sub-commands are also available:
  gol build go      - Build a Go project (replaces go.yml task)
  gol build dotnet  - Build a .NET project (replaces dotnet.yml task)
  gol build java    - Build a Java/Maven project (replaces java.yml task)
  gol build pnpm    - Build a pnpm/Node frontend project (install/lint/build/test)
  gol build python  - Build a Python project (uv / Poetry / requirements.txt)

Previewing the pipeline:
  gol build --plan          - Show which steps run as a built-in default vs an
                                 overriding Taskfile task (with the exact
                                 'task <name> VAR=…' invocation and the file that
                                 defines it), then exit without building
                                 (--dry-run is an alias)

Each step is resolved to its overriding task when a task of the step's name is
defined (root taskfile or a flattened include), else the built-in default runs.
To take ownership of a step, use the 'gol eject' subcommands.`,
		PersistentPreRun: func(_ *cobra.Command, _ []string) {
			taskrunner.SetVerbose(deps.Verbose())
			if deps.Verbose() {
				log.SetLevel(log.DebugLevel)
			} else {
				log.SetLevel(log.ErrorLevel)
			}
		},
		// A stray positional can only be a mistyped subcommand; reject it
		// rather than running the whole command on a typo.
		Args: cmdutil.RejectUnknownSubcommand,
		RunE: cmdlog.WrapRunE("build", wireRunners, runBuildE),
	}

	cmd.PersistentFlags().BoolVar(&skipBuildValidation, "skip-validation", false, "Skip running validations before building")
	cmd.PersistentFlags().BoolVar(&generateSBOM, generateSBOMName, false, "Generate SBOMs for container images and the repository (used by CI/CD)")
	cmd.Flags().BoolVar(&showTimeline, "timeline", false, "Show pipeline timeline view during build")
	buildEjectFlags.Register(cmd)

	cmd.AddCommand(newDotnetCmd())
	cmd.AddCommand(newGoCmd())
	cmd.AddCommand(newHaulCmd())
	cmd.AddCommand(newImagesCmd())
	cmd.AddCommand(newChartsCmd())
	cmd.AddCommand(newJavaCmd())
	cmd.AddCommand(newPluginCmd())
	cmd.AddCommand(newPluginDescriptorCmd())
	cmd.AddCommand(newProjectsCmd())
	cmd.AddCommand(newPnpmCmd())
	cmd.AddCommand(newPythonCmd())
	cmd.AddCommand(newSbomCmd())

	return cmd
}

// runBuildE is the RunE body for the top-level build command. It short-circuits
// on --plan/--dry-run (rendering the pipeline preview), then either drives the
// interactive timeline pipeline (TTY) or runs the sequential full build.
// Extracted from NewBuildCmd to keep that constructor's cognitive complexity
// within budget.
func runBuildE(cmd *cobra.Command, args []string) error {
	workDir, err := getwdFn()
	if err != nil {
		return fmt.Errorf(errGetWd, err)
	}
	if handled, err := handleBuildPlan(&buildEjectFlags, workDir, nil); handled {
		return err
	}
	if (showTimeline || config.AlwaysShowTimeline()) && taskrunner.IsTTY() {
		p, err := buildPipelineFn(deps.TaskRunner, skipBuildValidation, generateSBOM)
		if err != nil {
			return err
		}
		return handlePipelineResult(p.Run(deps.TaskRunner, deps.TaskRunner.OutputSinkWriter()))
	}
	if _, err := RunFullBuild(deps.TaskRunner, skipBuildValidation, generateSBOM); err != nil {
		return err
	}
	cmdlog.Println("Build complete")
	return nil
}

// semver. It is shared between the build and deploy commands. The runner is
// passed explicitly so callers (notably deploy, which invokes the build phase
// without running the build command's own setSinks wiring) supply their own
// constructed TaskRunner rather than relying on this package's deps.TaskRunner.
func RunFullBuild(runner *taskrunner.TaskRunner, skipValidation, genSBOM bool) (string, error) {
	workDir, err := getwdFn()
	if err != nil {
		return "", fmt.Errorf(errGetWd, err)
	}

	if err := checkRepoReady(workDir); err != nil {
		return "", err
	}

	result, err := deps.ResolveVersion(workDir)
	if err != nil {
		return "", fmt.Errorf(errComputeVersion, err)
	}
	semver := result.VersionTag
	releaseTag := ""
	if !result.IsRelease {
		releaseTag = "latest-dev"
	}

	app := applicabilityFor(workDir, skipValidation, genSBOM)

	steps := []func() error{
		func() error { return runValidationStep(runner, workDir, semver, skipValidation, app.hasCharts) },
		func() error { return runBuildProjects(runner, workDir, skipValidation) },
		func() error { return runRepoSBOMStep(runner, workDir, semver, genSBOM) },
		func() error { return runBuildChartsStep(runner, workDir, semver, app.hasCharts) },
		func() error {
			return runBuildImagesStep(runner, workDir, semver, result.BaseVersion, releaseTag, genSBOM, app.hasContainers)
		},
	}
	for _, step := range steps {
		if err := step(); err != nil {
			return "", err
		}
	}

	return semver, nil
}

// runValidationStep runs Helm validation before the build unless skipped or
// there are no charts to validate. When a validate-charts task has been ejected
// it runs that task instead of the built-in Helm validation.
func runValidationStep(runner *taskrunner.TaskRunner, workDir, semver string, skipValidation, hasCharts bool) error {
	if skipValidation {
		cmdlog.Println("Skipping validations (--skip-validation flag set)")
		return nil
	}
	if !hasCharts {
		return nil
	}
	cmdlog.Println("Running validations before build...")
	return runStepOrBuiltin(runner, workDir, "validate-charts", func() error {
		if err := deps.RunHelmValidation(workDir, semver, helmBuildImage, helmPullPolicy); err != nil {
			return fmt.Errorf("validation failed: %w", err)
		}
		return nil
	})
}

// runRepoSBOMStep generates the repository SBOM when requested. It runs
// sequentially because the syft DB is not concurrency-safe. An ejected
// generate-sbom task overrides the built-in generator.
func runRepoSBOMStep(runner *taskrunner.TaskRunner, workDir, semver string, genSBOM bool) error {
	if !genSBOM {
		return nil
	}
	return runStepOrBuiltin(runner, workDir, generateSBOMName, func() error {
		if err := removeAllFn(builder.SBOMOutputDir); err != nil {
			return fmt.Errorf("failed to clean SBOM output directory: %w", err)
		}
		repoName := filepath.Base(workDir)
		if err := generateRepoSBOMFn(workDir, repoName, semver, builder.SBOMOutputDir); err != nil {
			return fmt.Errorf("failed: repo SBOM: %w", err)
		}
		return nil
	})
}

// runBuildChartsStep builds the Helm charts, only when helm-charts/ has content. An
// ejected build-charts task overrides the built-in chart build.
func runBuildChartsStep(runner *taskrunner.TaskRunner, workDir, semver string, hasCharts bool) error {
	if !hasCharts {
		return nil
	}
	cmdlog.Printf("Building Helm charts with version %s...\n", semver)
	return runStepOrBuiltin(runner, workDir, "build-charts", func() error {
		if err := buildChartsFn(workDir, semver, helmBuildImage, helmPullPolicy); err != nil {
			return fmt.Errorf("failed to build Helm charts: %w", err)
		}
		return nil
	})
}

// runBuildImagesStep builds container images, only when images/ has content.
// When no build-images task has been ejected, it stages artifacts (via
// runStageArtifacts, which tolerates a repository that defines no staging task)
// and builds via the built-in. An ejected build-images task wholly owns the
// step — its seeded default (`gol build images`) stages artifacts itself, so
// the built-in staging is skipped to avoid double staging.
func runBuildImagesStep(runner *taskrunner.TaskRunner, workDir, semver, baseVersion, releaseTag string, genSBOM, hasContainers bool) error {
	if !hasContainers {
		return nil
	}
	return runStepOrBuiltinVars(runner, workDir, taskBuildImages, sbomArgVars(genSBOM), func() error {
		cmdlog.Println("Staging artifacts into container build contexts...")
		if err := runStageArtifacts(runner, workDir, taskStageArtifacts); err != nil {
			return err
		}
		cmdlog.Printf("Building container images with version %s...\n", semver)
		labels := buildImageLabelsFn(workDir, semver)
		if err := buildAllFn(containerDir, semver, baseVersion, releaseTag, genSBOM, labels); err != nil {
			return fmt.Errorf("failed to build container images: %w", err)
		}
		return nil
	})
}

// runBuildTask is the shared entry point for build subcommands (project, projects).
// It delegates to the taskrunner TUI. When skipValidation is true, it passes
// SKIP_VALIDATION_ARG=--skip-validation as a task variable.
func runBuildTask(runner *taskrunner.TaskRunner, taskName string, skipValidation bool) error {
	return runBuildTaskVars(runner, taskName, skipValidation, nil)
}

// runBuildTaskVars is runBuildTask with additional task variables merged in.
// When skipValidation is true it sets SKIP_VALIDATION_ARG=--skip-validation;
// extraVars (e.g. GENERATE_SBOM_ARG) are layered on top.
func runBuildTaskVars(runner *taskrunner.TaskRunner, taskName string, skipValidation bool, extraVars map[string]string) error {
	dir, err := getwdFn()
	if err != nil {
		return fmt.Errorf(errGetWd, err)
	}

	if err := runner.RunWithVars(dir, taskName, buildTaskVars(skipValidation, extraVars)); err != nil {
		return err
	}

	return nil
}

// buildTaskVars merges the task variables an overriding build task is invoked
// with: SKIP_VALIDATION_ARG=--skip-validation when skipValidation is true, with
// extraVars layered on top. It returns nil when there is nothing to pass. It is
// shared by the run (runBuildTaskVars) and the `--plan` preview
// (buildStepVars), so the two cannot disagree.
func buildTaskVars(skipValidation bool, extraVars map[string]string) map[string]string {
	if !skipValidation && len(extraVars) == 0 {
		return nil
	}
	vars := make(map[string]string, len(extraVars)+1)
	if skipValidation {
		vars["SKIP_VALIDATION_ARG"] = "--skip-validation"
	}
	for k, v := range extraVars {
		vars[k] = v
	}
	return vars
}

// checkRepoReady runs pre-pipeline guards that verify the working directory
// is a golem-managed repository with something to build. The guard error is
// returned unprinted: the root command's error handler renders it once, with
// its diagnosis/remediation shape intact.
func checkRepoReady(workDir string) error {
	checks := []func(string) error{
		taskrunner.CheckGolemRepo,
		taskrunner.CheckBuildable,
	}
	for _, check := range checks {
		if err := check(workDir); err != nil {
			return err
		}
	}
	return nil
}

// resolveWorkDir gets the working directory, verifies it's a golem repo,
// and resolves the version. This consolidates the boilerplate repeated by
// every build sub-command.
func resolveWorkDir() (workDir string, result *version.VersionResult, err error) {
	workDir, err = getwdFn()
	if err != nil {
		return "", nil, fmt.Errorf(errGetWd, err)
	}
	if err := taskrunner.CheckGolemRepo(workDir); err != nil {
		return "", nil, err
	}
	result, err = deps.ResolveVersion(workDir)
	if err != nil {
		return "", nil, fmt.Errorf(errComputeVersion, err)
	}
	return workDir, result, nil
}

// resolveProjectType validates an explicit --type flag or auto-detects the
// project type using detectFn. This consolidates the duplicated pattern
// in go.go and java.go.
func resolveProjectType(projectType, projectDir string, detectFn func(string) (builder.ProjectType, string)) (builder.ProjectType, error) {
	if projectType != "" {
		pType := builder.ProjectType(projectType)
		if pType != builder.ProjectTypeExecutable && pType != builder.ProjectTypeLibrary {
			return "", fmt.Errorf("invalid --type value %q: must be 'executable' or 'library'", projectType)
		}
		return pType, nil
	}
	pType, reason := detectFn(projectDir)
	cmdlog.Printf("Detected project type: %s (%s)\n", pType, reason)
	return pType, nil
}

// ContainerDir returns the current --container-dir flag value.
func ContainerDir() string {
	return containerDir
}

// handlePipelineResult inspects the error returned by pipeline.Run. If the
// user pressed the explain shortcut, it invokes AI error analysis before
// returning the original pipeline error.
func handlePipelineResult(err error) error {
	var explainReq *pipeline.ExplainRequestedError
	if errors.As(err, &explainReq) {
		_ = explain.AnalyzeFileWithSpinner(explainReq.LogFile, config.AIModel())
		return explainReq.Err
	}
	return err
}

// HelmBuildImage returns the current --helm-image override, or empty when unset
// so the builder can resolve the configured default at execution time.
func HelmBuildImage() string {
	return helmBuildImage
}

// GenerateSBOM returns the current --generate-sbom flag value.
func GenerateSBOM() bool {
	return generateSBOM
}

// BuildImageLabels constructs dynamic OCI image labels from the current
// working directory's git state plus the computed semver. These are
// injected at build time via docker build --label so they never bust
// the Docker layer cache.
func BuildImageLabels(workDir, semver string) builder.ImageLabels {
	labels := builder.ImageLabels{
		Version: semver,
		Created: time.Now().UTC().Format(time.RFC3339),
	}

	git := newGitLabelerFn(workDir)

	if sha, err := git.FullSHA(); err == nil {
		labels.Revision = sha
	} else {
		log.Debugf("could not read full SHA for OCI label: %v", err)
	}

	if url, err := git.RemoteURL(); err == nil && url != "" {
		labels.Source = url
	}

	return labels
}
