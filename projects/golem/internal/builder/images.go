package builder

import (
	"os/exec"
	"strings"

	"github.com/charmbracelet/log"
	"github.com/duplicateguid/golem/projects/golem/internal/preflight"
)

// ImageRegistryPrefix is the registry and repository path under which the
// default build images, and the runner image named in generated workflows, are
// published. It is the one place to change when the images move.
const ImageRegistryPrefix = "ghcr.io/duplicateguid/golem/"

// defaultImageTag is the rolling major tag the default build images are pulled
// by; the images are tagged from this repository's version.yaml.
const defaultImageTag = ":1-latest"

// LocalImageHost is the registry host a container engine gives an image that
// was built locally and never pushed: `gol build images build-go` under
// Podman stores `localhost/build-go:1-latest`. Nothing can be pulled from it.
const LocalImageHost = "localhost"

// localImageExists reports whether ref is present in the local image store.
// It is a variable so tests can stub the docker call.
var localImageExists = func(ref string) bool {
	return exec.Command("docker", "image", "inspect", "--format", "{{.Id}}", ref).Run() == nil
}

// LocalDefaultImage returns the local name of a default build image: the
// ImageRegistryPrefix is replaced by LocalImageHost, so
// "ghcr.io/duplicateguid/golem/build-go:1-latest" becomes
// "localhost/build-go:1-latest". References outside ImageRegistryPrefix are
// returned unchanged.
func LocalDefaultImage(image string) string {
	rest, ok := strings.CutPrefix(image, ImageRegistryPrefix)
	if !ok {
		return image
	}
	return LocalImageHost + "/" + rest
}

// ResolveDefaultImage picks the reference a default build image is run from.
// A configured pull registry (`registries.pull`) wins. Otherwise, outside CI
// (preflight.IsCI), a locally built copy (LocalDefaultImage) is preferred when
// it is present, so an unpublished or locally modified default image is used
// without a pull; the replacement is logged. Otherwise the published default
// is returned. Only defaults go through this: an image the user names
// explicitly is never swapped for a local one.
func ResolveDefaultImage(image string) string {
	if pulled := applyPullRegistry(image); pulled != image {
		return pulled
	}
	return preferLocalCopy(image)
}

// preferLocalCopy returns the locally built copy of the default image when
// there is one and this is not CI, where what runs must not depend on what a
// runner happens to hold. Otherwise it returns image.
func preferLocalCopy(image string) string {
	local := LocalDefaultImage(image)
	if local == image || preflight.IsCI() || !localImageExists(local) {
		return image
	}
	log.Info("using the locally built image instead of the published default; "+
		"to use the published one, name it with --build-image (--helm-image for charts) or remove the local copy",
		"local", local, "published", image)
	return local
}

// IsLocalImage reports whether image names the local-only LocalImageHost
// (`localhost/...`). A `localhost:<port>/...` reference is a real registry and
// is not local.
func IsLocalImage(image string) bool {
	host, _, ok := imageHasRegistryHost(image)
	return ok && host == LocalImageHost
}

// EffectivePullPolicy downgrades PullPolicyAlways to PullPolicyMissing for a
// local-only image, which no registry can serve, so `--pull always` would
// always fail for it. Every other image and policy is returned unchanged, so
// images on a real registry keep the policy the user chose.
func EffectivePullPolicy(image, policy string) string {
	if policy == PullPolicyAlways && IsLocalImage(image) {
		return PullPolicyMissing
	}
	return policy
}
