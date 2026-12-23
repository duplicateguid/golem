package builder

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"

	"github.com/charmbracelet/log"

	"github.com/duplicateguid/golem/projects/golem/internal/layout"
)

// getUID and getGID are package-level vars so tests can stub them via stubGuard.
var getUID = os.Getuid
var getGID = os.Getgid

// DockerUserFlag returns the Docker flags that run a container as the current
// user: "-u uid:gid", plus "--userns=keep-id" when `docker` is rootless Podman.
// On Windows, os.Getuid and os.Getgid both return -1, which Docker
// rejects. In that case an empty slice is returned and the container runs as
// its default user — the standard Windows Docker workflow.
func DockerUserFlag() []string {
	uid := getUID()
	gid := getGID()
	if uid < 0 || gid < 0 {
		return nil
	}
	flags := []string{"-u", fmt.Sprintf("%d:%d", uid, gid)}
	if rootlessPodman() {
		flags = append(flags, usernsKeepID)
	}
	return flags
}

// DefaultHelmBuildImage is the default Docker image used to build Helm charts.
const DefaultHelmBuildImage = ImageRegistryPrefix + "golem-helm-build" + defaultImageTag

// ResolveHelmBuildImage applies the configured pull registry to the default
// image only when image is empty. Explicit images, including the original
// default, are used unchanged. Resolve at execution time, after config loads.
func ResolveHelmBuildImage(image string) string {
	if image != "" {
		return image
	}
	return ResolveDefaultImage(DefaultHelmBuildImage)
}

// DefaultPullPolicy is the default Docker pull policy for container-based builds.
const DefaultPullPolicy = PullPolicyAlways

// Accepted values for Docker --pull flags.
const (
	PullPolicyAlways  = "always"
	PullPolicyMissing = "missing"
	PullPolicyNever   = "never"
)

// validPullPolicies lists the accepted values for Docker --pull flags.
var validPullPolicies = []string{PullPolicyAlways, PullPolicyMissing, PullPolicyNever}

var validPullPolicySet = map[string]struct{}{
	PullPolicyAlways:  {},
	PullPolicyMissing: {},
	PullPolicyNever:   {},
}

// ValidatePullPolicy returns an error if policy is not one of the accepted Docker pull policies.
func ValidatePullPolicy(policy string) error {
	if _, ok := validPullPolicySet[policy]; ok {
		return nil
	}
	return fmt.Errorf("invalid pull policy %q: must be one of %v", policy, validPullPolicies)
}

// BuildCharts packages all Helm charts by running the golem-helm-build Docker
// container with the repository mounted in. The container receives the
// SEMVER environment variable and executes its "build" entrypoint, which
// handles dependency updates, version stamping, and helm package.
// pullPolicy controls the Docker pull behaviour ("always", "missing", or "never").
//
// Packaged charts are written to <repoRoot>/artifacts/charts/.
func BuildCharts(repoRoot, semver, helmBuildImage, pullPolicy string) error {
	absRoot, err := filepath.Abs(repoRoot)
	if err != nil {
		return fmt.Errorf("resolving repo root: %w", err)
	}

	chartsDir := filepath.Join(absRoot, layout.For(absRoot).HelmCharts)
	if _, err := os.Stat(chartsDir); os.IsNotExist(err) {
		log.Infof("No charts directory found at %s, nothing to build", chartsDir)
		return nil
	}

	artifactsDir := filepath.Join(absRoot, "artifacts", "charts")
	if err := os.MkdirAll(artifactsDir, 0755); err != nil {
		return fmt.Errorf("creating artifacts directory: %w", err)
	}

	helmBuildImage = ResolveHelmBuildImage(helmBuildImage)

	log.Infof("Building Helm charts with image %s (SEMVER=%s)", helmBuildImage, semver)

	return runHelmBuildContainer(absRoot, semver, helmBuildImage, pullPolicy, "build")
}

// runHelmBuildContainer executes the golem-helm-build container with the given
// command ("build" or "validate"). The repository is bind-mounted at
// /app/repo inside the container. The container is run as the current
// host user to avoid creating root-owned files on the bind mount.
// pullPolicy controls the Docker pull behaviour ("always", "missing", or "never").
func runHelmBuildContainer(repoRoot, semver, helmBuildImage, pullPolicy, command string) error {
	mountArg := fmt.Sprintf("type=bind,src=%s,dst=/app/repo", filepath.ToSlash(repoRoot))

	if pullPolicy == "" {
		pullPolicy = DefaultPullPolicy
	}
	pullPolicy = EffectivePullPolicy(helmBuildImage, pullPolicy)

	args := []string{
		"run",
		"--pull", pullPolicy,
		"--rm",
	}
	args = append(args, DockerUserFlag()...)
	args = append(args, SupplementaryGroupArgs()...)
	args = append(args, HelmChartsDirArgs(repoRoot)...)
	args = append(args,
		"--mount", mountArg,
		"-e", fmt.Sprintf("SEMVER=%s", semver),
		helmBuildImage,
		command,
	)

	label := fmt.Sprintf("helm %s", command)
	cmd := exec.Command("docker", args...)
	return Runner.RunCmd(label, cmd)
}

// HelmChartsDirArgs returns the Docker flags that tell the golem-helm-build
// container where the repository at repoRoot keeps its charts: none when that is
// the conventional directory, which the container uses by default.
func HelmChartsDirArgs(repoRoot string) []string {
	dir := layout.For(repoRoot).HelmCharts
	if dir == layout.DefaultHelmCharts {
		return nil
	}
	return []string{"-e", "HELM_CHARTS_DIR=" + dir}
}

// SupplementaryGroupArgs returns Docker --group-add flags for each of the
// current process's supplementary group IDs. This preserves host group
// memberships inside the container so that bind-mounted files remain
// accessible when permissions are granted via group ownership.
func SupplementaryGroupArgs() []string {
	gids, err := os.Getgroups()
	if err != nil {
		return nil
	}
	var args []string
	for _, gid := range gids {
		args = append(args, "--group-add", strconv.Itoa(gid))
	}
	return args
}
