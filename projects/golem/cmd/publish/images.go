package publish

import (
	"fmt"
	"os"

	"github.com/duplicateguid/golem/projects/golem/internal/ejectcli"
	"github.com/duplicateguid/golem/projects/golem/internal/taskrunner"

	"github.com/charmbracelet/log"
	"github.com/spf13/cobra"
)

var publishContainerDir string

func newImagesCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "images",
		Short: "Publish container images to a registry",
		Long: `Push all built container images to one or more Docker registries.

Target registries are determined by one of:
  --registry <url>   Push to a single explicit registry
  --cluster <name>   Push to all registries defined for the named cluster
                     in config.yaml (see 'gol --help' for configuration
                     directory selection)

When neither flag is given, images are pushed to the configured
registries.push host in config.yaml. There is no default: with no flag and no
registries.push, publishing images fails.
These can also be supplied via the CI_ARTIFACTORY_USR and
CI_ARTIFACTORY_PAT environment variables.

Images are pushed with a semver tag and partial-version tags:
  - Release builds  → semver + "<major>-latest" + "<major>.<minor>-latest"
  - Prerelease builds → semver + "latest-dev" + "<major>-latest-dev" + "<major>.<minor>-latest-dev"

Artifactory may serve a stale floating tag (e.g. "<major>-latest") that keeps
resolving to an old manifest digest even after a newer image is pushed. Pass
--refresh-floating-tags to fix this registry-side: after pushing, each floating
tag is deleted and the immutable target manifest is re-PUT by reference (a
sub-second, manifest-only operation). The refresh is scoped to exactly the
images built in this run (the Dockerfiles under --container-dir and their pushed
aliases); it never touches other images in the Artifactory repository. This
supersedes the legacy local "docker rmi -f" workaround, which does not reliably
bust the tag→digest mapping; when --refresh-floating-tags is set the local
removal is skipped so the two strategies do not stack.

Images must be built first (e.g. via "gol build images").`,
		Run: func(cmd *cobra.Command, args []string) {
			workDir, err := os.Getwd()
			if err != nil {
				log.Errorf("failed to get working directory: %v", err)
				osExitFn(1)
				return
			}

			if err := taskrunner.CheckGolemRepo(workDir); err != nil {
				log.Error(err)
				osExitFn(1)
				return
			}

			if handlePublishEject(&imagesEjectFlags, workDir, []string{taskPublishImages}) {
				return
			}

			result, err := deps.ResolveVersion(workDir)
			if err != nil {
				log.Errorf("failed to compute version: %v", err)
				osExitFn(1)
				return
			}

			semver := result.VersionTag
			fmt.Printf("Publishing container images with version %s\n", semver)

			publishContainerImages(semver, result.BaseVersion, result.IsRelease)

			if refreshFloatingTags {
				runFloatingTagRefresh(result)
			}
		},
	}

	cmd.Flags().StringVar(&publishContainerDir, "container-dir", "./containers", "Path to the container directory")
	cmd.Flags().BoolVar(&refreshFloatingTags, "refresh-floating-tags", false,
		"After pushing, force-refresh floating tags in Artifactory (registry-side delete + re-PUT of the target manifest) to bust stale tag→digest mappings; supersedes the local docker rmi workaround")
	addFloatingTagFlags(cmd)
	// `images` already owns a `--dry-run` flag (floating-tag preview), so the
	// plan flag is registered without ejectcli's `--dry-run` alias; `--plan`
	// is the pipeline preview here.
	cmd.Flags().BoolVar(&imagesEjectFlags.Plan, ejectcli.FlagPlan, false,
		"Show whether publish-images runs a built-in default or an overriding task, then exit without executing")

	return cmd
}
