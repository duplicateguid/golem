package builder

import (
	"fmt"
	"os/exec"
	"strings"

	"github.com/charmbracelet/log"
	"github.com/duplicateguid/golem/projects/golem/internal/taskrunner"
	"github.com/duplicateguid/golem/projects/golem/internal/toolexec"
)

// PushOptions controls behavior related to pushing Docker images.
// Threading this as an explicit parameter avoids reliance on mutable
// package-level global state and prevents data races when tests run
// in parallel.
type PushOptions struct {
	// PrePushRemove controls whether locally cached image tags are removed
	// (via "docker rmi -f") before pushing. This works around Artifactory
	// caching issues where repeated pushes to the same tag may otherwise
	// serve stale images from the registry.
	//
	// Deprecated: local "docker rmi -f" does not reliably bust Artifactory's
	// tag→digest mapping for floating tags. Prefer the registry-side
	// floating-tag refresh (`gol publish images --refresh-floating-tags`,
	// implemented in internal/floatingtags), which deletes and re-PUTs the
	// target manifest by reference. When that refresh is enabled, callers
	// pass PrePushRemove:false so the two strategies do not stack. This field
	// is retained only as the pre-adoption default and is slated for removal
	// once consumers have migrated.
	PrePushRemove bool
}

// removeImageOutputFn executes a docker command and returns its combined
// stdout+stderr instead of streaming it to the user. It is a package variable
// so removeImage's branches are reachable in unit tests without a daemon.
var removeImageOutputFn = runDockerCaptured

// runDockerCaptured runs the docker CLI and buffers its output.
//
// This deliberately bypasses Runner.RunCmd. That path streams the subprocess's
// stdout/stderr straight through in any non-TTY context (taskrunner.execCmd's
// `verbose || !IsTTY()` branch), which is correct for commands whose output the
// user asked for, and wrong for a best-effort cleanup whose expected outcome is
// a diagnostic-looking line. Only this call site changes; the shared runner and
// its error rendering are untouched.
func runDockerCaptured(args ...string) ([]byte, error) {
	cmd := exec.Command("docker", args...)
	// Verbose mode still names the command, so `--verbose` remains a complete
	// account of what golem executed.
	taskrunner.PrintVerboseCommand(cmd)
	out, err := cmd.CombinedOutput()
	return out, toolexec.Explain(toolexec.Docker, err)
}

// removeImage runs "docker rmi -f" to remove a locally cached image tag.
//
// The removal is best-effort: on a first push the tag does not exist locally,
// and that is the healthy outcome rather than a problem. The subtlety is that
// `docker rmi -f` reports a missing tag by writing
// "Error response from daemon: No such image: ..." to stderr and exiting **0**.
// Streaming that through made a completely successful publish print six lines
// containing the word "Error", training readers to ignore the string and
// camouflaging a real fault in identically-shaped noise.
//
// So the exit code, not the output, decides which case this is:
//
//   - exit 0 — nothing to remove, or removed. Report at debug level only.
//   - non-zero — a genuine fault (daemon unreachable, docker absent). Report it,
//     including docker's own output, which is the only description of the cause.
//
// The genuine-fault branch logs at ERROR, not warn, and that is load-bearing
// rather than alarmism. `gol publish` sets log.SetLevel(log.ErrorLevel) for
// non-verbose runs (cmd/publish/publish.go), so a log.Warnf here is discarded
// before it reaches the user. Until now that did not show, because docker's
// stderr was streaming through independently of golem's logger — which means
// suppressing the stream without raising the level would have converted a
// visible daemon fault into a silent one. Silencing the six benign lines must
// not silence the seventh real one.
//
// Note what this is NOT. The previous implementation guarded with
// `if err != nil { log.Warnf("...may not exist...") }`, whose message describes
// the benign case — but docker returns success there, so that branch could
// never run for the reason it named. The error handling was already correct;
// the output was not.
func removeImage(tag string) {
	log.Debugf("Removing local image tag %s before push", tag)

	out, err := removeImageOutputFn("rmi", "-f", tag)
	details := strings.TrimSpace(string(out))

	if err != nil {
		// The cleanup is best-effort, so the push continues; say so, or the
		// message reads as a failed publish that nevertheless exits 0.
		if details != "" {
			log.Errorf("docker rmi -f %s failed (continuing; pre-push cleanup is best-effort): %v: %s",
				tag, err, details)
		} else {
			log.Errorf("docker rmi -f %s failed (continuing; pre-push cleanup is best-effort): %v",
				tag, err)
		}
		return
	}

	if details != "" {
		log.Debugf("docker rmi -f %s: %s", tag, details)
	}
}

// partialVersionTags computes the partial-version tag strings for the given
// baseVersion and releaseTag. When releaseTag is empty (release builds), the
// tags are "<major>-latest" and "<major>.<minor>-latest". When releaseTag is
// set (e.g. "latest-dev"), the tags are "<major>-<releaseTag>" and
// "<major>.<minor>-<releaseTag>". Returns nil when baseVersion cannot be parsed.
func partialVersionTags(baseVersion, releaseTag string) []string {
	major, majorMinor := versionParts(baseVersion)
	if major == "" {
		return nil
	}
	if releaseTag == "" {
		return []string{major + "-latest", majorMinor + "-latest"}
	}
	return []string{major + "-" + releaseTag, majorMinor + "-" + releaseTag}
}

// removeAndTag optionally removes a stale local tag (when prePushRemove is
// true), then tags the source image with the given remote tag.
func removeAndTag(srcTag, remoteTag string, prePushRemove bool) error {
	if prePushRemove {
		removeImage(remoteTag)
	}
	return runDockerWithLabel(fmt.Sprintf(errDockerTag, remoteTag), "tag", srcTag, remoteTag)
}

// PushImage pushes a single image to the given registry with a semver tag,
// an optional releaseTag (e.g. "latest-dev"; empty for release builds), and
// partial-version tags derived from baseVersion.
func PushImage(image DockerImage, semver, baseVersion, releaseTag, registry string, opts PushOptions) error {
	srcTag := fmt.Sprintf(fmtImageTag, image.Name, semver)

	// Tag for the registry (semver).
	// When PrePushRemove is enabled, remove any stale local cache of the
	// registry-qualified tag before (re-)creating it so the subsequent push
	// always ships the freshly built layers.
	semverTag := fmt.Sprintf(fmtRegistryImageTag, registry, image.Name, semver)
	if opts.PrePushRemove {
		removeImage(semverTag)
	}
	if err := TagImage(image, semver, registry); err != nil {
		return err
	}

	// Tag with the release tag when set (pre-release builds only).
	var releaseRemoteTag string
	if releaseTag != "" {
		releaseRemoteTag = fmt.Sprintf(fmtRegistryImageTag, registry, image.Name, releaseTag)
		log.Infof(msgTagging, image.Name, releaseRemoteTag)
		if err := removeAndTag(srcTag, releaseRemoteTag, opts.PrePushRemove); err != nil {
			return err
		}
	}

	// Tag partial-version aliases (e.g. "4-latest", "4.7-latest")
	partialNames := partialVersionTags(baseVersion, releaseTag)
	partialRemoteTags := make([]string, 0, len(partialNames))
	for _, name := range partialNames {
		remote := fmt.Sprintf(fmtRegistryImageTag, registry, image.Name, name)
		log.Infof(msgTagging, image.Name, remote)
		if err := removeAndTag(srcTag, remote, opts.PrePushRemove); err != nil {
			return err
		}
		partialRemoteTags = append(partialRemoteTags, remote)
	}

	// Push all tags
	allTags := []string{semverTag}
	if releaseRemoteTag != "" {
		allTags = append(allTags, releaseRemoteTag)
	}
	allTags = append(allTags, partialRemoteTags...)
	for _, tag := range allTags {
		log.Infof("Pushing %s", tag)
		if err := runDockerWithLabel(fmt.Sprintf("docker push %s", tag), "push", tag); err != nil {
			return err
		}
	}

	// Push aliases with the full tag set.
	for _, alias := range image.Aliases {
		if err := pushAlias(alias, srcTag, semver, baseVersion, releaseTag, registry, opts); err != nil {
			return err
		}
	}

	return nil
}

// pushAlias tags and pushes a single alias with the full set of tags
// (semver, optional releaseTag, partial-version) to the registry.
// srcTag is the locally built canonical image tag used as the source
// for all docker tag operations (e.g. "myimage:1.2.3").
func pushAlias(alias, srcTag, semver, baseVersion, releaseTag, registry string, opts PushOptions) error {
	log.Infof("Pushing alias %s to %s", alias, registry)

	// Semver tag.
	semverRemote := fmt.Sprintf(fmtRegistryImageTag, registry, alias, semver)
	if err := removeAndTag(srcTag, semverRemote, opts.PrePushRemove); err != nil {
		return err
	}

	allTags := []string{semverRemote}

	// Release tag (pre-release builds only).
	if releaseTag != "" {
		remote := fmt.Sprintf(fmtRegistryImageTag, registry, alias, releaseTag)
		log.Infof(msgTagging, alias, remote)
		if err := removeAndTag(srcTag, remote, opts.PrePushRemove); err != nil {
			return err
		}
		allTags = append(allTags, remote)
	}

	// Partial-version tags.
	for _, name := range partialVersionTags(baseVersion, releaseTag) {
		remote := fmt.Sprintf(fmtRegistryImageTag, registry, alias, name)
		log.Infof(msgTagging, alias, remote)
		if err := removeAndTag(srcTag, remote, opts.PrePushRemove); err != nil {
			return err
		}
		allTags = append(allTags, remote)
	}

	// Push all alias tags.
	for _, tag := range allTags {
		log.Infof("Pushing %s", tag)
		if err := runDockerWithLabel(fmt.Sprintf("docker push %s", tag), "push", tag); err != nil {
			return err
		}
	}
	return nil
}

// PushOne discovers container images under containerDir, finds the one
// matching name, and pushes it to the given registry. The image must already
// be built locally. Returns an error if no image with that name is found.
func PushOne(containerDir, name, semver, baseVersion, releaseTag, registry string, opts PushOptions) error {
	images, err := DiscoverDockerfiles(containerDir)
	if err != nil {
		return err
	}

	var target *DockerImage
	for i := range images {
		if images[i].Name == name {
			target = &images[i]
			break
		}
	}
	if target == nil {
		return fmt.Errorf(errNoImage, name, containerDir)
	}

	log.Infof("Pushing container image %s to %s", name, registry)
	if err := PushImage(*target, semver, baseVersion, releaseTag, registry, opts); err != nil {
		return fmt.Errorf(errPushingImage, name, err)
	}
	return nil
}

// PushAll discovers all container images under containerDir and pushes each
// one to the given registry, bounded-parallel (see MaxParallelPushes).
// Images must already be built locally. Pushing is network-bound and images
// have no inter-image push ordering, so they are pushed concurrently rather
// than one at a time.
//
// The session is fail-fast. As in the serial push it replaces, the first
// failure stops further images from starting and is returned once the pushes
// already in flight have settled. On failure it also names the images it
// therefore never pushed: after a push failure "was svc-b pushed before this,
// after it, or not at all?" decides whether a rollback is needed, and the
// answer was previously nowhere in the output.
func PushAll(containerDir, semver, baseVersion, releaseTag, registry string, opts PushOptions) error {
	images, err := DiscoverDockerfiles(containerDir)
	if err != nil {
		return err
	}
	if len(images) == 0 {
		log.Infof("No container images to push")
		return nil
	}
	if err := validateUniquePushRefs(images, registry, opts.PrePushRemove); err != nil {
		return err
	}

	log.Infof("Pushing %d container image(s) to %s", len(images), registry)
	spec := pushSpec{semver: semver, baseVersion: baseVersion, releaseTag: releaseTag, registry: registry, opts: opts}
	if err := pushImages(images, spec); err != nil {
		return err
	}
	log.Infof("All container images pushed successfully to %s", registry)
	return nil
}
