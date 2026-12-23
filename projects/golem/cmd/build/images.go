package build

import (
	"errors"
	"fmt"

	"github.com/duplicateguid/golem/projects/golem/internal/builder"
	"github.com/duplicateguid/golem/projects/golem/internal/cmdlog"
	"github.com/duplicateguid/golem/projects/golem/internal/cmdrunner"
	"github.com/duplicateguid/golem/projects/golem/internal/ejectcli"
	"github.com/duplicateguid/golem/projects/golem/internal/generators"
	"github.com/duplicateguid/golem/projects/golem/internal/live"
	"github.com/duplicateguid/golem/projects/golem/internal/taskrunner"

	"github.com/charmbracelet/log"
	"github.com/spf13/cobra"
)

var containerDir string

// Package-level function variables for container image external calls.
var (
	findOneFn             = builder.FindOne
	buildOneFn            = builder.BuildOne
	discoverDockerfilesFn = builder.DiscoverDockerfiles
)

var imagesEjectFlags ejectcli.Flags

func newImagesCmd() *cobra.Command {
	imagesEjectFlags = ejectcli.Flags{}
	cmd := &cobra.Command{
		Use:   "images [name...]",
		Short: "Build container images",
		Long: `Build container images discovered in the container directory.

When one or more names are given, only those images are built.
For each named image, the 'stage-artifacts-<name>' task is invoked to
copy project build outputs into that container's build context, then the
image is built.

When no names are given, all images are built. The 'stage-artifacts'
task is invoked to stage all build outputs, then all discovered images
are built.

The container directory (default: ./images) is scanned recursively
for directories containing a Dockerfile. Each image is named after its
relative path from the container directory and tagged with the computed
semver version (e.g. images/team/tools/go/Dockerfile → team/tools/go).

Examples:
  gol build images                          # build all
  gol build images my-app                   # build only 'my-app'
  gol build images team/tools/go            # build a nested image
  gol build images my-app sidecar           # build 'my-app' and 'sidecar'`,
		Args: cobra.ArbitraryArgs,
		RunE: cmdlog.WrapRunE("build", wireRunners, func(cmd *cobra.Command, args []string) error {
			workDir, err := getwdFn()
			if err != nil {
				return fmt.Errorf(errGetWd, err)
			}
			if handled, err := handleBuildPlan(&imagesEjectFlags, workDir, ejectScope(workDir, buildImagesSelector)); handled {
				return err
			}
			return cmdrunner.Live(false, nil, func() error {
				return live.Step(stepBuildImages, func() error { return executeContainerImagesBuild(args) })
			})
		}),
	}

	cmd.Flags().StringVar(&containerDir, "container-dir", "./images", "Path to the container directory")
	imagesEjectFlags.Register(cmd)

	return cmd
}

// executeContainerImagesBuild contains the extracted logic from the
// container-images Run closure, returning an error instead of calling os.Exit.
func executeContainerImagesBuild(args []string) error {
	workDir, result, err := resolveWorkDir()
	if err != nil {
		return err
	}
	semver := result.VersionTag
	releaseTag := ""
	if !result.IsRelease {
		releaseTag = "latest-dev"
	}

	if len(args) > 0 {
		return buildNamedImages(workDir, semver, result.BaseVersion, releaseTag, args)
	}
	return buildAllImages(workDir, semver, result.BaseVersion, releaseTag)
}

// buildNamedImages stages and builds each named container image. On failure it
// names the images it therefore never reached before returning the error.
func buildNamedImages(workDir, semver, baseVersion, releaseTag string, names []string) error {
	items := namedItems(names, live.KindImage, containerDir, "gol build images")
	live.Items(items...)
	for i, name := range names {
		if err := live.Do(items[i], func() error {
			return buildNamedImage(workDir, semver, baseVersion, releaseTag, name)
		}); err != nil {
			reportUnattempted("images", names, i)
			return err
		}
	}
	return nil
}

// buildNamedImage stages and builds one named container image.
func buildNamedImage(workDir, semver, baseVersion, releaseTag, name string) error {
	if _, err := findOneFn(containerDir, name); err != nil {
		return fmt.Errorf("failed to find container image: %w", err)
	}

	stageTask := generators.StageArtifactsTaskName(name)
	cmdlog.Printf("Staging artifacts for %s...\n", name)
	if err := runStageArtifacts(deps.TaskRunner, workDir, stageTask); err != nil {
		return err
	}

	cmdlog.Printf("Building container image %s with version %s\n", name, semver)
	labels := buildImageLabelsFn(workDir, semver)
	if err := buildOneFn(containerDir, name, semver, baseVersion, releaseTag, generateSBOM, labels); err != nil {
		return fmt.Errorf("failed to build container image %s: %w", name, err)
	}
	return nil
}

// buildAllImages stages all artifacts and builds every discovered container image.
func buildAllImages(workDir, semver, baseVersion, releaseTag string) error {
	cmdlog.Println("Staging artifacts into container build contexts...")
	if err := runStageArtifacts(deps.TaskRunner, workDir, taskStageArtifacts); err != nil {
		return err
	}

	cmdlog.Printf("Building container images with version %s\n", semver)
	labels := buildImageLabelsFn(workDir, semver)
	if err := buildAllFn(containerDir, semver, baseVersion, releaseTag, generateSBOM, labels); err != nil {
		return fmt.Errorf("failed to build container images: %w", err)
	}
	return nil
}

// runStageArtifacts runs an artifact-staging task that the repository is not
// obliged to define.
//
// Staging is optional by design — the pipeline has always built images in repos
// that define no such task — so a task that is simply *not there* is reported
// and the build continues. A task that exists, runs and fails is a real failure
// and is returned.
//
// Every entry point that stages goes through here: the `gol build` pipeline
// step, `gol build images`, and the per-image `stage-artifacts-<name>` path.
// That is deliberate. Those paths previously held opposite positions on the
// identical condition — the pipeline swallowed every error, the sub-command
// returned every one — so a repository could build its images through one
// entry point and be refused by the other. Routing them through one
// function is what stops them disagreeing again, rather than two call sites
// that merely happen to agree today.
func runStageArtifacts(runner *taskrunner.TaskRunner, workDir, taskName string) error {
	err := runner.Run(workDir, taskName)
	switch {
	case err == nil:
		return nil
	case errors.Is(err, taskrunner.ErrTaskUnavailable):
		cmdlog.Printf("No %s task defined in this repository; skipping artifact staging.\n", taskName)
		log.Debugf("%s unavailable: %v", taskName, err)
		return nil
	default:
		return fmt.Errorf("%s task failed: %w", taskName, err)
	}
}
