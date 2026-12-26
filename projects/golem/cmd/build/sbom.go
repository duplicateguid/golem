package build

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	"udit.ca/golem/internal/builder"
	"udit.ca/golem/internal/cmdlog"
	"udit.ca/golem/internal/ejectcli"
	"udit.ca/golem/internal/toolexec"

	"github.com/charmbracelet/log"
	"github.com/spf13/cobra"
)

// Package-level function variables for SBOM generation, enabling test stubbing.
var (
	generateImageSBOMFn = builder.GenerateImageSBOM
	dockerImageExistsFn = dockerImageExists
)

var sbomEjectFlags ejectcli.Flags

func newSbomCmd() *cobra.Command {
	sbomEjectFlags = ejectcli.Flags{}
	var (
		outputDir        string
		sbomContainerDir string
		clean            bool
		repoMode         bool
		imagesMode       bool
	)

	cmd := &cobra.Command{
		Use:   "sbom",
		Short: "Generate SBOMs for the repository and container images",
		Long: `Generate Software Bill of Materials (SBOM) for the repository and container images.

This is a standalone SBOM generation command that can run independently
after individual build subcommands (e.g. gol build go, gol build images).

By default it generates both a repository SBOM and image SBOMs. Use --repo
or --images to generate only one kind, which is useful in CI pipelines where
binary and Docker image builds happen in separate jobs.

Each SBOM comes with a syft-json file of the same run in scan/ beside it,
which gol validate security reads.

The repository SBOM leaves out linked worktrees, test results, stale build
output, a project's pnpm store when it only caches what is installed elsewhere
in the repository, and the paths listed under scan.exclude in .golem.yaml and in
your own config.yaml. The list in config.yaml starts out with .git and the
report folders in artifacts/.

Examples:
  gol build sbom                          # generate repo + image SBOMs
  gol build sbom --repo                   # repo/filesystem SBOM only
  gol build sbom --images                 # image SBOMs only
  gol build sbom --output-dir ./my-sboms  # custom output directory
  gol build sbom --no-clean               # keep existing output dir
  gol build sbom --container-dir ./other  # custom container directory`,
		Args: cobra.NoArgs,
		RunE: cmdlog.WrapRunE("build", wireRunners, func(cmd *cobra.Command, args []string) error {
			workDir, err := getwdFn()
			if err != nil {
				return fmt.Errorf(errGetWd, err)
			}
			if handled, err := handleBuildPlan(&sbomEjectFlags, workDir, ejectScope(workDir, buildSbomSelector)); handled {
				return err
			}
			return executeSbomGeneration(outputDir, sbomContainerDir, clean, repoMode, imagesMode)
		}),
	}

	cmd.Flags().StringVar(&outputDir, "output-dir", builder.SBOMOutputDir, "SBOM output directory")
	cmd.Flags().StringVar(&sbomContainerDir, "container-dir", "./images", "Container directory for image discovery")
	cmd.Flags().BoolVar(&clean, "clean", true, "Remove existing output dir before generating")
	cmd.Flags().BoolVar(&repoMode, "repo", false, "Generate only the repo/filesystem SBOM")
	cmd.Flags().BoolVar(&imagesMode, "images", false, "Generate only image SBOMs")
	sbomEjectFlags.Register(cmd)

	return cmd
}

// executeSbomGeneration orchestrates SBOM generation for the repository
// and any container images that have been built.
// When neither repoMode nor imagesMode is set, both are generated.
// When only repoMode is set, only the repo SBOM is generated.
// When only imagesMode is set, only image SBOMs are generated.
func executeSbomGeneration(outputDir, sbomContainerDir string, clean, repoMode, imagesMode bool) error {
	// When neither flag is set, generate both
	if !repoMode && !imagesMode {
		repoMode = true
		imagesMode = true
	}

	workDir, result, err := resolveWorkDir()
	if err != nil {
		return err
	}
	semver := result.VersionTag

	if clean {
		if err := validateCleanPath(outputDir); err != nil {
			return err
		}
		if err := removeAllFn(outputDir); err != nil {
			return fmt.Errorf("failed to clean SBOM output directory: %w", err)
		}
	}

	if repoMode {
		repoName := filepath.Base(workDir)
		if err := generateRepoSBOMFn(workDir, repoName, semver, outputDir); err != nil {
			return fmt.Errorf("failed to generate repo SBOM: %w", err)
		}
	}

	if imagesMode {
		if err := generateImageSBOMs(sbomContainerDir, semver, outputDir); err != nil {
			return err
		}
	}

	cmdlog.Println("SBOM generation complete")
	return nil
}

// generateImageSBOMs discovers container images and generates an SBOM for
// each one that has already been built. Images that do not exist in Docker
// are skipped with an info log.
func generateImageSBOMs(sbomContainerDir, semver, outputDir string) error {
	imgs, err := discoverDockerfilesFn(sbomContainerDir)
	if err != nil {
		if os.IsNotExist(err) {
			log.Infof("Container directory %q does not exist; skipping image SBOM generation", sbomContainerDir)
			return nil
		}
		return fmt.Errorf("failed to discover container images: %w", err)
	}

	if len(imgs) == 0 {
		log.Info("No container images found; skipping image SBOM generation")
		return nil
	}

	generated := 0
	for _, img := range imgs {
		exists, err := dockerImageExistsFn(img.Name, semver)
		if err != nil {
			return fmt.Errorf("failed to check Docker image %s:%s: %w", img.Name, semver, err)
		}
		if !exists {
			log.Infof("Skipping SBOM for %s:%s — image not found in Docker", img.Name, semver)
			continue
		}
		if err := generateImageSBOMFn(img.Name, semver, outputDir); err != nil {
			return fmt.Errorf("failed to generate image SBOM for %s: %w", img.Name, err)
		}
		generated++
	}

	if generated > 0 {
		cmdlog.Printf("Generated SBOMs for %d container image(s)\n", generated)
	}
	return nil
}

// dockerImageExists checks whether a Docker image with the given name and tag
// exists in the local Docker daemon. Returns false with an error if Docker
// itself is unavailable (exec not found or daemon unreachable).
func dockerImageExists(name, tag string) (bool, error) {
	ref := fmt.Sprintf("%s:%s", name, tag)
	cmd := exec.Command("docker", "image", "inspect", "--format=.", ref)
	err := cmd.Run()
	if err == nil {
		return true, nil
	}
	// No docker CLI, or no daemon behind it: neither says the image is absent.
	if diagnosis := toolexec.Explain(toolexec.Docker, err); toolexec.Diagnosed(diagnosis) {
		return false, diagnosis
	}
	// Exit error from docker inspect — image simply doesn't exist
	return false, nil
}

// errUnsafeCleanPath is returned when the output directory is unsafe to remove.
var errUnsafeCleanPath = errors.New("refusing to clean unsafe output directory")

// validateCleanPath rejects output directory paths that would be dangerous
// to pass to os.RemoveAll (e.g. filesystem root, home directory, empty string).
// The rules live in builder.ValidateCleanTargetDir so this command and the
// build artifact directory share one implementation rather than two copies
// that can drift apart.
func validateCleanPath(path string) error {
	if err := builder.ValidateCleanTargetDir(path); err != nil {
		return fmt.Errorf("%w: %w", errUnsafeCleanPath, err)
	}
	return nil
}
