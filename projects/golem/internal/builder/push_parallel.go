package builder

import (
	"fmt"
	"os"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/duplicateguid/golem/projects/golem/internal/runreport"
	"github.com/duplicateguid/golem/projects/golem/internal/taskrunner"
)

// maxPushParallelismCap bounds the default push concurrency. Pushing is
// network-bound rather than CPU-bound and registries rate-limit aggressive
// clients, so the default stays well below a large machine's CPU count.
const maxPushParallelismCap = 4

// MaxParallelPushes limits the number of concurrent `docker push` processes.
// Defaults to the number of logical CPUs, capped at maxPushParallelismCap.
// Override for testing or bandwidth-constrained environments.
var MaxParallelPushes = defaultPushParallelism()

// defaultPushParallelism returns this machine's CPU count clamped to the
// push-safe range.
func defaultPushParallelism() int {
	return clampPushParallelism(runtime.NumCPU())
}

// clampPushParallelism constrains n to [1, maxPushParallelismCap].
func clampPushParallelism(n int) int {
	if n > maxPushParallelismCap {
		return maxPushParallelismCap
	}
	if n < 1 {
		return 1
	}
	return n
}

// pushState aggregates outcomes across concurrent pushes.
type pushState struct {
	mu sync.Mutex
	// failedName is the image whose failure stopped the session, retained so
	// the coverage line can name the cause of the skips.
	failedName string
	failed     int
	// skippedNames are the images never attempted because of that failure.
	skippedNames []string
	firstErr     error
}

// recordError stores a push failure, wrapping it with the image name and
// retaining the first failure as the returned error.
func (s *pushState) recordError(name string, err error) {
	wrapped := fmt.Errorf(errPushingImage, name, err)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.failed++
	if s.firstErr == nil {
		s.firstErr = wrapped
		s.failedName = name
	}
}

// recordSkip marks an image as not attempted because an earlier push failed.
func (s *pushState) recordSkip(name string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.skippedNames = append(s.skippedNames, name)
}

// failedCount returns the number of images that failed to push.
func (s *pushState) failedCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.failed
}

// counts returns the number of failed and skipped images.
func (s *pushState) counts() (failed, skipped int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.failed, len(s.skippedNames)
}

// skipReport returns the image that stopped the session and the images never
// attempted because of it, in the order they were dispatched.
func (s *pushState) skipReport() (failedName string, skipped []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.failedName, append(skipped, s.skippedNames...)
}

// validateUniquePushRefs rejects image sets in which two images would push to
// the same registry reference. Each image contributes its own name plus every
// alias, and all of them receive the same tag set, so a duplicate means two
// images race to tag and push the same reference — the loser silently ships
// the wrong content, or fails when PrePushRemove deletes the tag mid-flight.
//
// It also rejects a destination that is another image's local source. With
// registry "acme", pushing image "api" retags "acme/api:<semver>", which is
// the source every tag of image "acme/api" is created from; a concurrent push
// of "acme/api" could then tag and ship "api"'s content. An image whose
// destination is its own source is allowed only when prePushRemove is false;
// with it set, removing the stale destination would delete the source.
func validateUniquePushRefs(images []DockerImage, registry string, prePushRemove bool) error {
	owner := make(map[string]string, len(images))
	for _, img := range images {
		for _, ref := range pushRefs(img) {
			key := canonicalDockerRepo(registry + "/" + ref)
			if prev, dup := owner[key]; dup {
				return fmt.Errorf("container images %q and %q both push to %q; image names and Dockerfile.aliases entries must be unique", prev, img.Name, ref)
			}
			owner[key] = img.Name
		}
	}
	return validateNoSourceOverlap(images, registry, prePushRemove)
}

// pushRefs returns the image's own name followed by its aliases.
func pushRefs(img DockerImage) []string {
	refs := make([]string, 0, len(img.Aliases)+1)
	refs = append(refs, img.Name)
	return append(refs, img.Aliases...)
}

// validateNoSourceOverlap rejects any registry-qualified destination that
// names another image's local source repository. Both sides are compared in
// Docker's canonical form, so "docker.io/acme/api" clashes with "acme/api".
// A destination equal to the image's own source is tolerated unless
// prePushRemove would delete that source before re-tagging it.
func validateNoSourceOverlap(images []DockerImage, registry string, prePushRemove bool) error {
	sources := make(map[string]string, len(images))
	for _, img := range images {
		sources[canonicalDockerRepo(img.Name)] = img.Name
	}
	for _, img := range images {
		for _, ref := range pushRefs(img) {
			dest := registry + "/" + ref
			src, clash := sources[canonicalDockerRepo(dest)]
			if !clash {
				continue
			}
			if err := sourceClashError(img.Name, dest, src, prePushRemove); err != nil {
				return err
			}
		}
	}
	return nil
}

// sourceClashError explains why pushing image to dest, which normalises onto
// src's local repository, is unsafe, or returns nil when it is safe.
func sourceClashError(image, dest, src string, prePushRemove bool) error {
	if src != image {
		return fmt.Errorf("container image %q pushes to %q, which is the local source of container image %q; rename one of them", image, dest, src)
	}
	if prePushRemove {
		return fmt.Errorf("container image %q pushes to %q, which is its own local source; pre-push removal would delete it before tagging", image, dest)
	}
	return nil
}

// dockerHubDomain is the registry Docker assumes for an unqualified
// repository; legacyDockerHubDomain is an alias Docker rewrites to it.
const (
	dockerHubDomain       = "docker.io"
	legacyDockerHubDomain = "index.docker.io"
)

// canonicalDockerRepo returns the fully-qualified form Docker resolves a
// repository name to, so two spellings of the same local tag compare equal:
// "acme/api" and "docker.io/acme/api" are both "docker.io/acme/api", and
// "nginx" is "docker.io/library/nginx". Like Docker, it treats the first
// path component as a registry only when it contains "." or ":" or is
// "localhost", so "localhost/api" stays distinct from "docker.io/localhost/api".
func canonicalDockerRepo(repo string) string {
	domain, path := dockerHubDomain, repo
	if first, rest, ok := strings.Cut(repo, "/"); ok && isRegistryHost(first) {
		domain, path = first, rest
	}
	if domain == legacyDockerHubDomain {
		domain = dockerHubDomain
	}
	if domain == dockerHubDomain && !strings.Contains(path, "/") {
		path = "library/" + path
	}
	return domain + "/" + path
}

// isRegistryHost reports whether a leading repository component names a
// registry host rather than a Docker Hub namespace.
func isRegistryHost(component string) bool {
	return component == "localhost" || strings.ContainsAny(component, ".:")
}

// pushSpec carries the tagging and destination parameters shared by every
// image in a push session.
type pushSpec struct {
	semver      string
	baseVersion string
	releaseTag  string
	registry    string
	opts        PushOptions
}

// pushImages pushes every image, in parallel where that is safe.
//
// The parallel path draws its own progress block on the terminal, which is
// only safe when nothing else is rendering there. A single image gains nothing
// from parallelism and its push is rendered by the runner's own TUI, and an
// active pipeline sink (e.g. `gol deploy --timeline`) already owns the
// terminal and the log. Both cases therefore take the serial path, which
// leaves output entirely to the runner, exactly as before parallel pushes.
func pushImages(images []DockerImage, spec pushSpec) error {
	if len(images) <= 1 || pipelineSinkActive() {
		return pushSerial(images, spec)
	}
	return pushParallel(images, spec)
}

// pipelineSinkActive reports whether the configured Runner is already routing
// command output into a pipeline sink.
func pipelineSinkActive() bool {
	pc, ok := Runner.(taskrunner.PipelineController)
	if !ok {
		return false
	}
	sink, _ := pc.GetPipelineState()
	return sink != nil
}

// pushSerial pushes images one at a time, stopping at the first failure and
// naming the images that were therefore never attempted.
func pushSerial(images []DockerImage, spec pushSpec) error {
	state := &pushState{}
	for i, img := range images {
		err := PushImage(img, spec.semver, spec.baseVersion, spec.releaseTag, spec.registry, spec.opts)
		if err == nil {
			continue
		}
		state.recordError(img.Name, err)
		for _, rest := range images[i+1:] {
			state.recordSkip(rest.Name)
		}
		reportPushSkips(len(images), state)
		return state.firstErr
	}
	return nil
}

// pushParallel pushes every image concurrently, bounded by MaxParallelPushes.
// Push order carries no meaning — unlike builds, images have no inter-image
// push dependencies — so every image starts as soon as a slot frees up.
//
// The serial loop this replaces returned on the first failure, and that
// fail-fast behaviour is preserved: once any image fails, images that have
// not yet acquired a slot are skipped rather than attempted. Pushes already
// in flight are allowed to settle, and the first failure is returned.
//
// In TTY mode a fixed-position progress block is redrawn in place; in
// non-TTY/CI mode lines are appended as status changes occur.
func pushParallel(images []DockerImage, spec pushSpec) error {
	// In verbose mode, disable the TUI so command output streams cleanly.
	useTTY := taskrunner.IsTTY() && !taskrunner.IsVerbose()
	outputBuf, cleanup := setupSharedOutput(len(images), useTTY)
	defer cleanup()

	progress := newProgressDisplayWithLabels(images, useTTY, pushLabels)
	progress.startAnimation()
	defer progress.stopAnimation()

	state := &pushState{}
	sem := make(chan struct{}, pushParallelism())
	var wg sync.WaitGroup
	start := time.Now()

	// Slots are acquired by this loop rather than inside each worker, so
	// images start in discovery order. Order carries no meaning for the push
	// itself, but it makes the fail-fast gate deterministic: the images it
	// stops are exactly those after the one that failed, which is what the
	// coverage line reports.
	for _, img := range images {
		sem <- struct{}{}

		// An earlier image already failed: do not start new work.
		if state.failedCount() > 0 {
			<-sem
			state.recordSkip(img.Name)
			progress.setStatus(img.Name, statusSkipped, 0)
			continue
		}

		wg.Add(1)
		go func(img DockerImage) {
			defer wg.Done()
			defer func() { <-sem }()
			runPushJob(img, spec, progress, state)
		}(img)
	}

	wg.Wait()
	progress.stopAnimation()

	reportPushSummary(len(images), state, outputBuf, time.Since(start).Round(time.Millisecond))
	return state.firstErr
}

// pushParallelism returns the configured push concurrency, clamped to at
// least 1 so a misconfigured value cannot deadlock the worker pool.
func pushParallelism() int {
	if MaxParallelPushes < 1 {
		return 1
	}
	return MaxParallelPushes
}

// runPushJob pushes a single image and records its outcome in the shared
// progress display and error state.
//
// The outcome is recorded in pushState before the progress display is
// updated: setStatus takes the display lock and writes to stderr, so a
// worker blocked there would leave the fail-fast gate observing zero
// failures and let another worker start a doomed push.
func runPushJob(img DockerImage, spec pushSpec, progress *progressDisplay, state *pushState) {
	progress.setStatus(img.Name, statusBuilding, 0)
	imgStart := time.Now()

	err := PushImage(img, spec.semver, spec.baseVersion, spec.releaseTag, spec.registry, spec.opts)

	elapsed := time.Since(imgStart).Round(time.Millisecond)
	if err != nil {
		state.recordError(img.Name, err)
		progress.setStatus(img.Name, statusFailed, elapsed)
		return
	}
	progress.setStatus(img.Name, statusDone, elapsed)
}

// reportPushSkips names the images the fail-fast gate stopped from starting,
// so a failed publish says which images were never pushed rather than leaving
// "was it pushed or not?" unanswerable. Nothing is printed when every
// image was attempted.
func reportPushSkips(total int, state *pushState) {
	failedName, skipped := state.skipReport()
	if line := runreport.Skipped("images", failedName, skipped, total); line != "" {
		_, _ = fmt.Fprintln(os.Stderr, line)
	}
}

// reportPushSummary writes the end-of-session tally, dumping the captured
// command output when any push failed.
func reportPushSummary(total int, state *pushState, outputBuf *syncBuffer, elapsed time.Duration) {
	failed, skipped := state.counts()
	if failed == 0 {
		_, _ = fmt.Fprintf(os.Stderr, "\nAll %d images pushed successfully (%s)\n", total, elapsed)
		return
	}
	_, _ = fmt.Fprintf(os.Stderr, "\n%d/%d images pushed (%d failed, %d skipped, %s)\n",
		total-failed-skipped, total, failed, skipped, elapsed)
	reportPushSkips(total, state)
	dumpOutput(outputBuf, "Push output")
}
