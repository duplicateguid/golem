// Package validate provides Helm chart validation and security scanning.
package validate

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/charmbracelet/log"
	"github.com/duplicateguid/golem/projects/golem/internal/builder"
	"github.com/duplicateguid/golem/projects/golem/internal/layout"
	"github.com/duplicateguid/golem/projects/golem/internal/taskrunner"
)

// Runner is the command runner used to execute docker CLI commands.
// Tests can replace this with a fake to avoid shelling out to real tools.
// In production, callers should set this to their *taskrunner.TaskRunner instance.
var Runner taskrunner.CommandRunner

// ValidateCharts runs the golem-helm-build Docker container in "validate" mode.
// This performs helm lint and template validation on all charts in the repo.
// The repository is bind-mounted at /app/repo inside the container.
// pullPolicy controls the Docker pull behaviour ("always", "missing", or "never").
func ValidateCharts(repoRoot, semver, helmBuildImage, pullPolicy string) error {
	absRoot, err := filepath.Abs(repoRoot)
	if err != nil {
		return fmt.Errorf("resolving repo root: %w", err)
	}

	chartsDir := filepath.Join(absRoot, layout.For(absRoot).HelmCharts)
	if _, err := os.Stat(chartsDir); os.IsNotExist(err) {
		log.Infof("No charts directory found at %s, nothing to validate", chartsDir)
		return nil
	}

	// Pre-create artifact directories on the host so they are owned by the
	// current user. Without this, the container might create them as root
	// on the bind-mounted volume, causing permission errors in later steps.
	for _, sub := range []string{"charts", "semgrep"} {
		dir := filepath.Join(absRoot, "artifacts", sub)
		if err := os.MkdirAll(dir, 0755); err != nil {
			return fmt.Errorf("creating artifacts/%s directory: %w", sub, err)
		}
	}

	helmBuildImage = builder.ResolveHelmBuildImage(helmBuildImage)

	log.Infof("Validating Helm charts with image %s (SEMVER=%s)", helmBuildImage, semver)

	mountArg := fmt.Sprintf("type=bind,src=%s,dst=/app/repo", filepath.ToSlash(absRoot))

	if pullPolicy == "" {
		pullPolicy = builder.DefaultPullPolicy
	}
	pullPolicy = builder.EffectivePullPolicy(helmBuildImage, pullPolicy)

	args := []string{
		"run",
		"--pull", pullPolicy,
		"--rm",
	}
	args = append(args, builder.DockerUserFlag()...)
	args = append(args, builder.SupplementaryGroupArgs()...)
	args = append(args, builder.HelmChartsDirArgs(absRoot)...)
	args = append(args,
		"--mount", mountArg,
		"-e", fmt.Sprintf("SEMVER=%s", semver),
		helmBuildImage,
		"validate",
	)

	cmd := exec.Command("docker", args...)
	if err := Runner.RunCmd("helm chart validation", cmd); err != nil {
		return fmt.Errorf("helm chart validation failed: %w", err)
	}

	log.Infof("Helm chart validation passed")
	return nil
}
