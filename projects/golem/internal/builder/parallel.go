package builder

import (
	"fmt"
	"os"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/charmbracelet/log"
	"github.com/duplicateguid/golem/projects/golem/internal/live"
	"github.com/duplicateguid/golem/projects/golem/internal/taskrunner"
)

// imageStatus represents the current state of an image build for display.
type imageStatus int

const (
	statusPending imageStatus = iota
	statusWaiting
	statusBuilding
	statusDone
	statusFailed
	statusSkipped
)

// progressLabels describe the work a progress display is reporting on. The
// display is shared by the parallel build and parallel push sessions, which
// differ only in how their work is named.
type progressLabels struct {
	verb       string // present participle, e.g. "building"
	skipReason string // why an image was skipped, e.g. "dependency failed"
}

// BuildImagesCommand builds the images whose names follow it.
const BuildImagesCommand = "gol build images"

var (
	buildLabels = progressLabels{verb: "building", skipReason: "dependency failed"}
	pushLabels  = progressLabels{verb: "pushing", skipReason: "an earlier push failed"}
)

// progressDisplay reports the state of every image in a parallel session. The
// live tree shows it when there is one. Otherwise each change is a line of its
// own.
type progressDisplay struct {
	mu     sync.Mutex
	labels progressLabels
}

// setStatus records that image name is now in state s. err is why it failed.
func (p *progressDisplay) setStatus(name string, s imageStatus, elapsed time.Duration, err error) {
	live.SetItem(name, s.live(), err)
	if live.Visible() {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.renderLine(name, s, elapsed)
}

// live is the state as the live tree knows it.
func (s imageStatus) live() live.Status {
	switch s {
	case statusBuilding:
		return live.Running
	case statusDone:
		return live.Done
	case statusFailed:
		return live.Failed
	case statusSkipped:
		return live.Skipped
	case statusPending, statusWaiting:
		return live.Waiting
	default:
		return live.Waiting
	}
}

// ImageItems announces images to the live tree. retry is the command that,
// followed by an image's name, handles only that image.
func ImageItems(images []DockerImage, retry string) []live.ItemPlan {
	names := make(map[string]bool, len(images))
	for _, img := range images {
		names[img.Name] = true
	}
	items := make([]live.ItemPlan, len(images))
	for i, img := range images {
		items[i] = live.ItemPlan{
			Kind: live.KindImage, Name: img.Name, Dir: img.Dir, Aliases: img.Aliases,
			Retry: retry + " " + img.Name,
		}
		for _, dep := range img.DependsOn {
			if dep != img.Name && names[dep] {
				items[i].After = dep
				break
			}
		}
	}
	return items
}

// withDisplay runs a session that starts commands at the same time. They cannot
// each draw on the terminal, so without a live tree they get one together.
func withDisplay(title string, fn func() error) error {
	if live.Visible() || taskrunner.IsVerbose() || !taskrunner.IsTTY() {
		return fn()
	}
	return live.Run(live.Options{Title: title, Visible: true}, func() error {
		return live.Step(title, fn)
	})
}

func (p *progressDisplay) renderLine(name string, s imageStatus, elapsed time.Duration) {
	switch s {
	case statusBuilding:
		_, _ = fmt.Fprintf(os.Stderr, "  ⠿ %s %s...\n", name, p.labels.verb)
	case statusDone:
		_, _ = fmt.Fprintf(os.Stderr, "  ✓ %s completed (%s)\n", name, elapsed.Round(time.Millisecond))
	case statusFailed:
		_, _ = fmt.Fprintf(os.Stderr, "  ✗ %s failed (%s)\n", name, elapsed.Round(time.Millisecond))
	case statusSkipped:
		_, _ = fmt.Fprintf(os.Stderr, "  ⊘ %s skipped (%s)\n", name, p.labels.skipReason)
	case statusPending:
		// no output
	case statusWaiting:
		// no output
	}
}

// MaxParallelBuilds limits the number of concurrent docker build processes.
// Defaults to the number of logical CPUs. Override for testing or resource-
// constrained environments.
var MaxParallelBuilds = runtime.NumCPU()

// detectCycle checks for dependency cycles among the given images.
// Returns an error describing the cycle if one is found.
func detectCycle(images []DockerImage) error {
	// Build adjacency map from image name to its dependencies.
	deps := make(map[string][]string, len(images))
	for _, img := range images {
		deps[img.Name] = img.DependsOn
	}

	const (
		unvisited = 0
		visiting  = 1
		visited   = 2
	)

	state := make(map[string]int, len(images))
	var path []string

	var visit func(name string) error
	visit = func(name string) error {
		switch state[name] {
		case visited:
			return nil
		case visiting:
			// Find the cycle start in path for a clear error message.
			for i, n := range path {
				if n == name {
					cycle := append(path[i:], name)
					return fmt.Errorf("dependency cycle detected: %s", strings.Join(cycle, " -> "))
				}
			}
			return fmt.Errorf("dependency cycle detected involving %s", name)
		}

		state[name] = visiting
		path = append(path, name)

		for _, dep := range deps[name] {
			if dep == name {
				// Self-reference: the image depends on a project artifact
				// with the same name (e.g., "build binary before container").
				continue
			}
			if _, exists := deps[dep]; !exists {
				// Dependency references a project, not another container image.
				// Skip — only container-to-container deps can form cycles.
				continue
			}
			if err := visit(dep); err != nil {
				return err
			}
		}

		path = path[:len(path)-1]
		state[name] = visited
		return nil
	}

	for _, img := range images {
		if err := visit(img.Name); err != nil {
			return err
		}
	}
	return nil
}

// buildState holds shared state for a parallel build session.
type buildState struct {
	done       map[string]chan struct{}
	imageNames map[string]bool
	mu         sync.Mutex
	imgErr     map[string]error
	skipped    map[string]bool
	firstErr   error
}

// waitForDeps blocks until all inter-image dependencies of img have completed.
// Returns true if all dependencies succeeded, false if any failed or were skipped
// (transitive failure propagation).
func (s *buildState) waitForDeps(img DockerImage) bool {
	for _, dep := range img.DependsOn {
		if dep == img.Name {
			continue
		}
		if !s.imageNames[dep] {
			continue
		}
		ch, ok := s.done[dep]
		if !ok {
			continue
		}
		log.Debugf("image %s: waiting for dependency %s", img.Name, dep)
		<-ch
		log.Debugf("image %s: dependency %s completed", img.Name, dep)

		s.mu.Lock()
		depFailed := s.imgErr[dep] != nil || s.skipped[dep]
		s.mu.Unlock()
		if depFailed {
			log.Warnf("image %s: skipping because dependency %s failed", img.Name, dep)
			return false
		}
	}
	return true
}

// recordError stores an image build error and captures the first failure.
func (s *buildState) recordError(name string, err error) {
	wrappedErr := fmt.Errorf("building image %s: %w", name, err)
	s.mu.Lock()
	s.imgErr[name] = wrappedErr
	if s.firstErr == nil {
		s.firstErr = wrappedErr
	}
	s.mu.Unlock()
}

// recordSkip marks an image as skipped due to a failed dependency.
func (s *buildState) recordSkip(name string) {
	s.mu.Lock()
	s.skipped[name] = true
	s.mu.Unlock()
}

// skippedCount returns the number of images skipped.
func (s *buildState) skippedCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.skipped)
}

// buildParallel builds all images concurrently, respecting DependsOn ordering.
// Images with no inter-image dependencies start immediately; images that
// depend on other container images wait for those to complete first.
// Only images whose prerequisites failed are skipped; independent images
// continue building even if an unrelated image fails.
// Concurrency is bounded by MaxParallelBuilds.
//
// On a terminal the live tree shows each image. In non-TTY/CI mode, lines are
// appended as status changes occur.
func buildParallel(images []DockerImage, semver, baseVersion, releaseTag string, labels ImageLabels) error {
	return withDisplay("Build container images", func() error {
		return buildImages(images, semver, baseVersion, releaseTag, labels)
	})
}

func buildImages(images []DockerImage, semver, baseVersion, releaseTag string, labels ImageLabels) error {
	if err := detectCycle(images); err != nil {
		return err
	}

	live.Items(ImageItems(images, BuildImagesCommand)...)
	progress := &progressDisplay{labels: buildLabels}

	state := newBuildState(images)

	parallelism := MaxParallelBuilds
	if parallelism < 1 {
		parallelism = 1
	}
	sem := make(chan struct{}, parallelism)
	var wg sync.WaitGroup
	start := time.Now()

	for _, img := range images {
		wg.Add(1)
		go func(img DockerImage) {
			defer wg.Done()
			defer close(state.done[img.Name])

			if hasImageDeps(img, state.imageNames) {
				progress.setStatus(img.Name, statusWaiting, 0, nil)
			}

			if !state.waitForDeps(img) {
				progress.setStatus(img.Name, statusSkipped, 0, nil)
				state.recordSkip(img.Name)
				return
			}

			// Acquire semaphore slot to bound concurrent builds.
			sem <- struct{}{}
			defer func() { <-sem }()

			progress.setStatus(img.Name, statusBuilding, 0, nil)
			imgStart := time.Now()

			err := BuildImage(img, semver, baseVersion, releaseTag, labels)

			elapsed := time.Since(imgStart).Round(time.Millisecond)

			if err != nil {
				progress.setStatus(img.Name, statusFailed, elapsed, err)
				state.recordError(img.Name, err)
			} else {
				progress.setStatus(img.Name, statusDone, elapsed, nil)
			}
		}(img)
	}

	wg.Wait()

	reportBuildSummary(len(images), state, time.Since(start).Round(time.Millisecond))
	return state.firstErr
}

// newBuildState returns the shared state for a parallel build of images.
func newBuildState(images []DockerImage) *buildState {
	state := &buildState{
		done:       make(map[string]chan struct{}, len(images)),
		imageNames: make(map[string]bool, len(images)),
		imgErr:     make(map[string]error, len(images)),
		skipped:    make(map[string]bool, len(images)),
	}
	for _, img := range images {
		state.done[img.Name] = make(chan struct{})
		state.imageNames[img.Name] = true
	}
	return state
}

// reportBuildSummary writes the end-of-session tally.
func reportBuildSummary(total int, state *buildState, elapsed time.Duration) {
	failed := len(state.imgErr)
	skipped := state.skippedCount()
	if state.firstErr == nil {
		_, _ = fmt.Fprintf(os.Stderr, "\nAll %d images built successfully (%s)\n", total, elapsed)
		return
	}
	_, _ = fmt.Fprintf(os.Stderr, "\n%d/%d images built (%d failed, %d skipped, %s)\n", total-failed-skipped, total, failed, skipped, elapsed)
}

// hasImageDeps returns true if any of img's dependencies are other container images.
func hasImageDeps(img DockerImage, imageNames map[string]bool) bool {
	for _, dep := range img.DependsOn {
		if dep == img.Name {
			continue
		}
		if imageNames[dep] {
			return true
		}
	}
	return false
}
