package deploy

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/duplicateguid/golem/projects/golem/cmd/build"
	"github.com/duplicateguid/golem/projects/golem/internal/builder"
	"github.com/duplicateguid/golem/projects/golem/internal/cmdlog"
	"github.com/duplicateguid/golem/projects/golem/internal/cmdrunner"
	"github.com/duplicateguid/golem/projects/golem/internal/config"
	"github.com/duplicateguid/golem/projects/golem/internal/generators"
	"github.com/duplicateguid/golem/projects/golem/internal/live"

	"github.com/charmbracelet/log"
	"github.com/spf13/cobra"
)

// Package-level function variables for container-images dependencies.
var (
	ciOsGetwd                  = os.Getwd
	builderFindOne             = builder.FindOne
	builderBuildOne            = builder.BuildOne
	builderPushOne             = builder.PushOne
	builderDiscoverDockerfiles = builder.DiscoverDockerfiles
	builderBuildAll            = builder.BuildAll
	ciBuilderPushAll           = builder.PushAll
	ciBuildImageLabelsFn       = build.BuildImageLabels
)

func newImagesCmd() *cobra.Command {
	var containerDir string
	var skipContainerBuild bool

	cmd := &cobra.Command{
		Use:   "images [name...]",
		Short: "Push images to the target cluster registries",
		Long: `Push images to all registries associated with the target cluster.

When one or more names are given, only those images are pushed. When no
names are given, all discovered images are pushed.

The container directory is scanned recursively for directories containing
a Dockerfile. Each image is named after its relative path from the
container directory (e.g. images/base/go/Dockerfile → base/go).

Project dependencies declared via LABEL golem.depends-on in each
container's Dockerfile are automatically built and staged before the
image is built. Use --skip-build to push a previously built image
without rebuilding.

Images are pushed with a semver tag and partial-version tags:
  - Release builds   → semver + "<major>-latest" + "<major>.<minor>-latest"
  - Prerelease builds → semver + "latest-dev" + "<major>-latest-dev" + "<major>.<minor>-latest-dev"

The --cluster flag (inherited from deploy) selects which cluster
registries to push to (default: active-cluster). Cluster configurations are
read from config.yaml (see 'gol --help' for configuration directory selection).

Examples:
  gol deploy images                    # push all
  gol deploy images my-app              # push only 'my-app'
  gol deploy images base/go             # push a nested image
  gol deploy images my-app sidecar      # push 'my-app' and 'sidecar'`,
		Args: cobra.ArbitraryArgs,
		RunE: cmdlog.WrapRunE("deploy", wireRunners, func(cmd *cobra.Command, args []string) error {
			if planActive() {
				return handleEjectOrPlan([]string{"push-images"}, false)
			}
			return cmdrunner.Live(false, nil, func() error {
				return deployContainerImages(deps, Cluster(), containerDir, skipContainerBuild, args)
			})
		}),
	}

	cmd.Flags().StringVar(&containerDir, "container-dir", "./images", "Path to the container directory")
	cmd.Flags().BoolVar(&skipContainerBuild, "skip-build", false, "Skip building projects and container images; push previously built images only")
	addEjectFlags(cmd)

	return cmd
}

// deployContainerImages pushes container images to all registries for the
// target cluster. When names are given only those images are handled;
// otherwise all discovered images are processed.
func deployContainerImages(d Deps, clusterName, containerDir string, skipBuild bool, names []string) error {
	clusterCfg, err := configGetCluster(clusterName)
	if err != nil {
		return fmt.Errorf("cluster configuration error: %w", err)
	}
	if err := config.RequirePushRegistries(clusterName, clusterCfg); err != nil {
		return err
	}

	workDir, err := ciOsGetwd()
	if err != nil {
		return fmt.Errorf("failed to get working directory: %w", err)
	}

	result, err := d.ResolveVersion(workDir)
	if err != nil {
		return fmt.Errorf("failed to compute version: %w", err)
	}

	semver := result.VersionTag
	releaseTag := ""
	if !result.IsRelease {
		releaseTag = "latest-dev"
	}

	var deployErr error
	if len(names) > 0 {
		deployErr = live.Step("Deploy container images", func() error {
			return deployNamedImages(workDir, containerDir, clusterName, semver, result.BaseVersion, releaseTag, skipBuild, names, clusterCfg.Registries)
		})
	} else {
		deployErr = deployAllImages(workDir, containerDir, clusterName, semver, result.BaseVersion, releaseTag, skipBuild, clusterCfg.Registries)
	}
	if deployErr != nil {
		return deployErr
	}

	cmdlog.Println("Container image push complete")
	return nil
}

// deployNamedImages builds (unless skipped) and pushes each named image to
// every registry in the cluster.
func deployNamedImages(workDir, containerDir, clusterName, semver, baseVersion, releaseTag string, skipBuild bool, names, registries []string) error {
	items := make([]live.ItemPlan, len(names))
	for i, name := range names {
		items[i] = live.ItemPlan{
			Kind: live.KindImage, Name: name,
			Dir:   filepath.Join(containerDir, name),
			Retry: builder.DeployImagesCommand + " " + name,
		}
	}
	live.Items(items...)
	for i, name := range names {
		if err := live.Do(items[i], func() error {
			return deployNamedImage(workDir, containerDir, clusterName, semver, baseVersion, releaseTag, skipBuild, name, registries)
		}); err != nil {
			return err
		}
	}
	return nil
}

// deployNamedImage builds (unless skipped) and pushes one image to every
// registry.
func deployNamedImage(workDir, containerDir, clusterName, semver, baseVersion, releaseTag string, skipBuild bool, name string, registries []string) error {
	if !skipBuild {
		if err := buildNamedImage(workDir, containerDir, name, semver, baseVersion, releaseTag); err != nil {
			return err
		}
	}

	cmdlog.Printf("Pushing container image %s to cluster %q\n", name, clusterName)
	for _, registry := range registries {
		cmdlog.Printf("Pushing %s to %s...\n", name, registry)
		if err := builderPushOne(containerDir, name, semver, baseVersion, releaseTag, registry, builder.PushOptions{}); err != nil {
			return fmt.Errorf("failed to push image %s to %s: %w", name, registry, err)
		}
	}
	return nil
}

// buildNamedImage finds a single container image, builds its project
// dependencies, stages artifacts, and builds the image.
func buildNamedImage(workDir, containerDir, name, semver, baseVersion, releaseTag string) error {
	image, err := builderFindOne(containerDir, name)
	if err != nil {
		return fmt.Errorf("failed to find container image: %w", err)
	}

	if len(image.DependsOn) > 0 {
		cmdlog.Printf("Building %d project dependency(ies) for %s: %v\n", len(image.DependsOn), name, image.DependsOn)
		for _, project := range image.DependsOn {
			buildTask := fmt.Sprintf("build-%s", project)
			if err := deps.TaskRunner.Run(workDir, buildTask); err != nil {
				return fmt.Errorf("build task %s failed: %w", buildTask, err)
			}
		}
	}

	stageTask := generators.StageArtifactsTaskName(name)
	cmdlog.Printf("Staging artifacts for %s...\n", name)
	if err := deps.TaskRunner.Run(workDir, stageTask); err != nil {
		log.Debugf("stage task %s skipped or failed: %v", stageTask, err)
	}

	cmdlog.Printf("Building container image %s with version %s\n", name, semver)
	labels := ciBuildImageLabelsFn(workDir, semver)
	if err := builderBuildOne(containerDir, name, semver, baseVersion, releaseTag, false, labels); err != nil {
		return fmt.Errorf("failed to build container image %s: %w", name, err)
	}
	return nil
}

// deployAllImages discovers all container images, builds them (unless
// skipped), and pushes them to every registry in the cluster.
func deployAllImages(workDir, containerDir, clusterName, semver, baseVersion, releaseTag string, skipBuild bool, registries []string) error {
	live.Plan(planImages(containerDir, skipBuild, registries)...)
	if !skipBuild {
		if err := live.Step(stepBuildImages, func() error {
			return buildAndStageAll(workDir, containerDir, semver, baseVersion, releaseTag)
		}); err != nil {
			return err
		}
	}

	cmdlog.Printf("Pushing all container images to cluster %q\n", clusterName)
	for _, registry := range registries {
		cmdlog.Printf("Pushing images to %s...\n", registry)
		if err := live.Step(pushStep(registry), func() error {
			return ciBuilderPushAll(containerDir, semver, baseVersion, releaseTag, registry, builder.PushOptions{})
		}); err != nil {
			return fmt.Errorf("failed to push images to %s: %w", registry, err)
		}
	}
	return nil
}

// planImages lists the steps of [deployAllImages], for the live tree.
func planImages(containerDir string, skipBuild bool, registries []string) []live.StepPlan {
	items := imageItems(containerDir)
	var plan []live.StepPlan
	if !skipBuild {
		plan = append(plan, live.StepPlan{Name: stepBuildImages, Items: items})
	}
	for _, registry := range registries {
		plan = append(plan, live.StepPlan{Name: pushStep(registry), Items: items})
	}
	return plan
}

// buildAndStageAll discovers container images, builds all unique project
// dependencies, stages artifacts, and builds every image.
func buildAndStageAll(workDir, containerDir, semver, baseVersion, releaseTag string) error {
	images, err := builderDiscoverDockerfiles(containerDir)
	if err != nil {
		return fmt.Errorf("failed to discover container images: %w", err)
	}

	built := map[string]bool{}
	for _, img := range images {
		for _, project := range img.DependsOn {
			if built[project] {
				continue
			}
			built[project] = true
			cmdlog.Printf("Building project dependency %s...\n", project)
			buildTask := fmt.Sprintf("build-%s", project)
			if err := deps.TaskRunner.Run(workDir, buildTask); err != nil {
				return fmt.Errorf("build task %s failed: %w", buildTask, err)
			}
		}
	}

	cmdlog.Println("Staging artifacts into container build contexts...")
	if err := deps.TaskRunner.Run(workDir, "stage-artifacts"); err != nil {
		log.Debugf("stage-artifacts task skipped or failed: %v", err)
	}

	cmdlog.Printf("Building all container images with version %s\n", semver)
	labels := ciBuildImageLabelsFn(workDir, semver)
	if err := builderBuildAll(containerDir, semver, baseVersion, releaseTag, false, labels); err != nil {
		return fmt.Errorf("failed to build container images: %w", err)
	}
	return nil
}
