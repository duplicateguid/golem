package builder

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/signal"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/charmbracelet/log"
	"github.com/duplicateguid/golem/projects/golem/internal/taskrunner"
)

// syncBuffer is a concurrency-safe bytes.Buffer used to capture output
// from parallel builds without interleaving partial writes.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (sb *syncBuffer) Write(p []byte) (int, error) {
	sb.mu.Lock()
	defer sb.mu.Unlock()
	return sb.buf.Write(p)
}

func (sb *syncBuffer) String() string {
	sb.mu.Lock()
	defer sb.mu.Unlock()
	return sb.buf.String()
}

func (sb *syncBuffer) Len() int {
	sb.mu.Lock()
	defer sb.mu.Unlock()
	return sb.buf.Len()
}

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

// spinnerFrames are the braille glyphs cycled to animate a building image in
// TTY mode. The set is immutable.
const spinnerFrames = "⠋⠙⠹⠸⠼⠴⠦⠧⠇⠏"

// spinnerRunes is the precomputed rune view of spinnerFrames, built once to
// avoid per-tick allocations during animation.
var spinnerRunes = []rune(spinnerFrames)

// spinnerInterval is how often the animation advances. It is a var (not a
// const) only so tests can shrink it for fast, deterministic runs.
var spinnerInterval = 100 * time.Millisecond

// spinnerFrame returns the spinner glyph for frame index i, wrapping around.
func spinnerFrame(i int) rune {
	return spinnerRunes[i%len(spinnerRunes)]
}

// progressLabels describe the work a progress display is reporting on. The
// display is shared by the parallel build and parallel push sessions, which
// differ only in how their work is named.
type progressLabels struct {
	verb       string // present participle, e.g. "building"
	skipReason string // why an image was skipped, e.g. "dependency failed"
}

var (
	buildLabels = progressLabels{verb: "building", skipReason: "dependency failed"}
	pushLabels  = progressLabels{verb: "pushing", skipReason: "an earlier push failed"}
)

// progressDisplay manages the multi-line progress output for a parallel
// session. In TTY mode, it redraws the status block in place. In non-TTY
// mode, it appends lines as state changes occur.
type progressDisplay struct {
	mu       sync.Mutex
	names    []string
	nameToIx map[string]int
	statuses []imageStatus
	elapsed  []time.Duration
	labels   progressLabels
	isTTY    bool
	rendered bool // whether we've rendered at least once
	frame    int  // current spinner animation frame (TTY mode)

	stopCh chan struct{} // signals the animation goroutine to stop
	doneCh chan struct{} // closed when the animation goroutine has exited
}

// newProgressDisplay creates a build progress display.
func newProgressDisplay(images []DockerImage, isTTY bool) *progressDisplay {
	return newProgressDisplayWithLabels(images, isTTY, buildLabels)
}

// newProgressDisplayWithLabels creates a progress display whose status lines
// are worded with the given labels.
func newProgressDisplayWithLabels(images []DockerImage, isTTY bool, labels progressLabels) *progressDisplay {
	names := make([]string, len(images))
	nameToIx := make(map[string]int, len(images))
	for i, img := range images {
		names[i] = img.Name
		// First occurrence wins, matching the linear scan this replaces.
		if _, dup := nameToIx[img.Name]; !dup {
			nameToIx[img.Name] = i
		}
	}
	return &progressDisplay{
		names:    names,
		nameToIx: nameToIx,
		statuses: make([]imageStatus, len(images)),
		elapsed:  make([]time.Duration, len(images)),
		labels:   labels,
		isTTY:    isTTY,
	}
}

func (p *progressDisplay) setStatus(name string, s imageStatus, elapsed time.Duration) {
	p.mu.Lock()
	defer p.mu.Unlock()

	// O(1) lookup: setStatus is called on every build transition and the
	// linear scan it replaces ran under the mutex, serializing all builders.
	if i, ok := p.nameToIx[name]; ok {
		p.statuses[i] = s
		p.elapsed[i] = elapsed
	}

	if p.isTTY {
		p.renderTTY()
	} else {
		p.renderLine(name, s, elapsed)
	}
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

func (p *progressDisplay) renderTTY() {
	// Move cursor up to overwrite previous render.
	if p.rendered {
		_, _ = fmt.Fprintf(os.Stderr, "\033[%dA", len(p.names))
	}
	p.rendered = true

	for i, name := range p.names {
		// Clear the line and write the current status.
		_, _ = fmt.Fprintf(os.Stderr, "\033[2K")
		switch p.statuses[i] {
		case statusPending:
			_, _ = fmt.Fprintf(os.Stderr, "  ○ %s pending\n", name)
		case statusWaiting:
			_, _ = fmt.Fprintf(os.Stderr, "  ◌ %s waiting for deps...\n", name)
		case statusBuilding:
			_, _ = fmt.Fprintf(os.Stderr, "  %c %s %s...\n", spinnerFrame(p.frame), name, p.labels.verb)
		case statusDone:
			_, _ = fmt.Fprintf(os.Stderr, "  ✓ %s completed (%s)\n", name, p.elapsed[i].Round(time.Millisecond))
		case statusFailed:
			_, _ = fmt.Fprintf(os.Stderr, "  ✗ %s failed (%s)\n", name, p.elapsed[i].Round(time.Millisecond))
		case statusSkipped:
			_, _ = fmt.Fprintf(os.Stderr, "  ⊘ %s skipped (%s)\n", name, p.labels.skipReason)
		}
	}
}

// startAnimation launches a background goroutine that animates the spinner for
// building images. It is a no-op outside TTY mode or if already started.
func (p *progressDisplay) startAnimation() {
	if !p.isTTY || p.stopCh != nil {
		return
	}
	stopCh := make(chan struct{})
	doneCh := make(chan struct{})
	p.stopCh = stopCh
	p.doneCh = doneCh
	go p.animate(stopCh, doneCh)
}

// animate advances the spinner frame on a fixed interval until stopped.
func (p *progressDisplay) animate(stopCh <-chan struct{}, doneCh chan<- struct{}) {
	ticker := time.NewTicker(spinnerInterval)
	defer ticker.Stop()
	defer close(doneCh)
	for {
		select {
		case <-stopCh:
			return
		case <-ticker.C:
			p.tick()
		}
	}
}

// tick advances the animation frame and redraws the block, but only while at
// least one image is building. It stays quiet otherwise so no escape codes are
// emitted before a build actually starts.
func (p *progressDisplay) tick() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.hasBuildingLocked() {
		return
	}
	p.frame++
	p.renderTTY()
}

// hasBuildingLocked reports whether any image is currently building. The caller
// must hold p.mu.
func (p *progressDisplay) hasBuildingLocked() bool {
	for _, s := range p.statuses {
		if s == statusBuilding {
			return true
		}
	}
	return false
}

// stopAnimation stops the animation goroutine and blocks until it has exited,
// guaranteeing no further rendering occurs after this returns. It is idempotent
// and a no-op outside TTY mode.
func (p *progressDisplay) stopAnimation() {
	if !p.isTTY || p.stopCh == nil {
		return
	}
	close(p.stopCh)
	<-p.doneCh
	p.stopCh = nil
	p.doneCh = nil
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

// setupSharedOutput routes the output of concurrently executed commands
// through a single shared buffer when running interactively, so multiple
// Bubble Tea TUI programs do not fight over the terminal. It returns the
// buffer (nil when no redirection was installed) and a cleanup function the
// caller must defer. Output is suppressed on success and dumped by the caller
// on failure. A signal-aware context allows clean cancellation on SIGINT.
func setupSharedOutput(count int, useTTY bool) (*syncBuffer, func()) {
	noop := func() {
		// No redirection was installed, so there is nothing to restore.
	}
	if count <= 1 || !useTTY {
		return nil, noop
	}
	// taskrunner encapsulates pipeline state per-runner, so we coordinate it
	// via the PipelineController the configured Runner implements.
	pc, ok := Runner.(taskrunner.PipelineController)
	if !ok {
		return nil, noop
	}
	if sink, _ := pc.GetPipelineState(); sink != nil {
		return nil, noop
	}
	buf := &syncBuffer{}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	restore := pc.SetPipelineState(buf, ctx)
	return buf, func() {
		restore()
		stop()
	}
}

// dumpOutput writes the captured shared output under the given heading so the
// user can diagnose a failure. It is a no-op when nothing was captured.
func dumpOutput(buf *syncBuffer, heading string) {
	if buf == nil || buf.Len() == 0 {
		return
	}
	_, _ = fmt.Fprintf(os.Stderr, "\n── %s ──\n%s\n", heading, buf.String())
}

// buildParallel builds all images concurrently, respecting DependsOn ordering.
// Images with no inter-image dependencies start immediately; images that
// depend on other container images wait for those to complete first.
// Only images whose prerequisites failed are skipped; independent images
// continue building even if an unrelated image fails.
// Concurrency is bounded by MaxParallelBuilds.
//
// In TTY mode, a fixed-position progress block is redrawn in place so each
// image's status line is updated rather than appended. In non-TTY/CI mode,
// lines are appended as status changes occur.
func buildParallel(images []DockerImage, semver, baseVersion, releaseTag string, labels ImageLabels) error {
	if err := detectCycle(images); err != nil {
		return err
	}

	// In verbose mode, disable the TUI so command output streams cleanly.
	useTTY := taskrunner.IsTTY() && !taskrunner.IsVerbose()
	outputBuf, cleanup := setupSharedOutput(len(images), useTTY)
	defer cleanup()

	progress := newProgressDisplay(images, useTTY)
	progress.startAnimation()
	defer progress.stopAnimation()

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
				progress.setStatus(img.Name, statusWaiting, 0)
			}

			if !state.waitForDeps(img) {
				progress.setStatus(img.Name, statusSkipped, 0)
				state.recordSkip(img.Name)
				return
			}

			// Acquire semaphore slot to bound concurrent builds.
			sem <- struct{}{}
			defer func() { <-sem }()

			progress.setStatus(img.Name, statusBuilding, 0)
			imgStart := time.Now()

			err := BuildImage(img, semver, baseVersion, releaseTag, labels)

			elapsed := time.Since(imgStart).Round(time.Millisecond)

			if err != nil {
				progress.setStatus(img.Name, statusFailed, elapsed)
				state.recordError(img.Name, err)
			} else {
				progress.setStatus(img.Name, statusDone, elapsed)
			}
		}(img)
	}

	wg.Wait()
	progress.stopAnimation()

	reportBuildSummary(len(images), state, outputBuf, time.Since(start).Round(time.Millisecond))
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

// reportBuildSummary writes the end-of-session tally, dumping the captured
// command output when any build failed.
func reportBuildSummary(total int, state *buildState, outputBuf *syncBuffer, elapsed time.Duration) {
	failed := len(state.imgErr)
	skipped := state.skippedCount()
	if state.firstErr == nil {
		_, _ = fmt.Fprintf(os.Stderr, "\nAll %d images built successfully (%s)\n", total, elapsed)
		return
	}
	_, _ = fmt.Fprintf(os.Stderr, "\n%d/%d images built (%d failed, %d skipped, %s)\n", total-failed-skipped, total, failed, skipped, elapsed)
	// Dump captured build output so the user can diagnose the failure.
	dumpOutput(outputBuf, "Build output")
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
