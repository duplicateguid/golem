package builder

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// --- spinner animation tests ---

func TestSpinnerFrame(t *testing.T) {
	frames := []rune(spinnerFrames)
	n := len(frames)
	tests := []struct {
		name string
		i    int
		want rune
	}{
		{"first", 0, frames[0]},
		{"second", 1, frames[1]},
		{"last", n - 1, frames[n-1]},
		{"wraps to first", n, frames[0]},
		{"wraps to second", n + 1, frames[1]},
		{"wraps after two cycles", 2 * n, frames[0]},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := spinnerFrame(tt.i); got != tt.want {
				t.Errorf("spinnerFrame(%d) = %q, want %q", tt.i, got, tt.want)
			}
		})
	}
}

// captureStderr redirects os.Stderr to a file in t.TempDir() for the duration of
// fn, then returns everything written. Safe for read-only CI: writes only to the
// temp dir. fn must ensure no goroutine writes to os.Stderr after it returns.
func captureStderr(t *testing.T, fn func()) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "stderr.out")
	f, err := os.Create(path)
	if err != nil {
		t.Fatalf("create capture file: %v", err)
	}
	orig := os.Stderr
	os.Stderr = f
	// Restore the global even if fn panics or calls t.Fatal/runtime.Goexit.
	defer func() { os.Stderr = orig }()

	func() {
		defer func() { _ = f.Close() }()
		fn()
	}()

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read capture file: %v", err)
	}
	return string(data)
}

func TestProgressDisplay_NonTTYNoEscapeCodes(t *testing.T) {
	out := captureStderr(t, func() {
		p := newProgressDisplay([]DockerImage{{Name: "img"}}, false)
		p.startAnimation() // no-op in non-TTY mode
		p.setStatus("img", statusBuilding, 0)
		p.setStatus("img", statusDone, 5*time.Millisecond)
		p.stopAnimation()
	})

	if strings.Contains(out, "\033") {
		t.Errorf("expected no ANSI escape codes in non-TTY output, got %q", out)
	}
	if !strings.Contains(out, "building...") || !strings.Contains(out, "completed") {
		t.Errorf("expected static line output, got %q", out)
	}
}

func TestProgressDisplay_TTYAnimates(t *testing.T) {
	origInterval := spinnerInterval
	spinnerInterval = 2 * time.Millisecond
	defer func() { spinnerInterval = origInterval }()

	out := captureStderr(t, func() {
		p := newProgressDisplay([]DockerImage{{Name: "img"}}, true)
		p.startAnimation()
		p.setStatus("img", statusBuilding, 0)
		time.Sleep(60 * time.Millisecond) // allow several ticks
		p.setStatus("img", statusDone, 10*time.Millisecond)
		p.stopAnimation() // joins goroutine before os.Stderr is restored
	})

	if !strings.Contains(out, "\033") {
		t.Errorf("expected ANSI escape codes in TTY output, got %q", out)
	}
	seen := 0
	for _, fr := range []rune(spinnerFrames) {
		if strings.ContainsRune(out, fr) {
			seen++
		}
	}
	if seen < 2 {
		t.Errorf("expected animation across >=2 distinct spinner frames, saw %d; output=%q", seen, out)
	}
}

func TestProgressDisplay_StopAnimationIdempotent(t *testing.T) {
	p := newProgressDisplay([]DockerImage{{Name: "img"}}, true)
	p.startAnimation()
	p.stopAnimation()
	p.stopAnimation() // must not panic or block
}

// TestProgressDisplay_SetStatusIndex covers the O(1) name->index lookup that
// replaced the linear scan in setStatus, including the two cases the scan
// handled implicitly: an unknown name is a no-op, and a duplicated name
// resolves to its first occurrence.
func TestProgressDisplay_SetStatusIndex(t *testing.T) {
	tests := []struct {
		name     string
		images   []DockerImage
		set      string
		wantIx   int
		wantNoOp bool
	}{
		{
			name:   "first image",
			images: []DockerImage{{Name: "a"}, {Name: "b"}, {Name: "c"}},
			set:    "a",
			wantIx: 0,
		},
		{
			name:   "last image",
			images: []DockerImage{{Name: "a"}, {Name: "b"}, {Name: "c"}},
			set:    "c",
			wantIx: 2,
		},
		{
			name:   "duplicate name resolves to first occurrence",
			images: []DockerImage{{Name: "dup"}, {Name: "other"}, {Name: "dup"}},
			set:    "dup",
			wantIx: 0,
		},
		{
			name:     "unknown name is a no-op",
			images:   []DockerImage{{Name: "a"}, {Name: "b"}},
			set:      "nope",
			wantNoOp: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			p := newProgressDisplay(tc.images, false)
			p.setStatus(tc.set, statusDone, 5*time.Second)

			if tc.wantNoOp {
				for i, s := range p.statuses {
					if s != statusPending {
						t.Errorf("statuses[%d] = %v, want untouched %v", i, s, statusPending)
					}
				}
				return
			}

			for i, s := range p.statuses {
				want := statusPending
				wantElapsed := time.Duration(0)
				if i == tc.wantIx {
					want = statusDone
					wantElapsed = 5 * time.Second
				}
				if s != want {
					t.Errorf("statuses[%d] = %v, want %v", i, s, want)
				}
				if p.elapsed[i] != wantElapsed {
					t.Errorf("elapsed[%d] = %v, want %v", i, p.elapsed[i], wantElapsed)
				}
			}
		})
	}
}

// --- detectCycle tests ---

func TestDetectCycle_NoCycle(t *testing.T) {
	images := []DockerImage{
		{Name: "app", DependsOn: []string{"base"}},
		{Name: "base", DependsOn: nil},
		{Name: "worker", DependsOn: []string{"base"}},
	}
	if err := detectCycle(images); err != nil {
		t.Fatalf("expected no cycle, got: %v", err)
	}
}

func TestDetectCycle_DirectCycle(t *testing.T) {
	images := []DockerImage{
		{Name: "a", DependsOn: []string{"b"}},
		{Name: "b", DependsOn: []string{"a"}},
	}
	err := detectCycle(images)
	if err == nil {
		t.Fatal("expected cycle error, got nil")
	}
	if !strings.Contains(err.Error(), "dependency cycle detected") {
		t.Errorf("expected cycle message, got: %v", err)
	}
}

func TestDetectCycle_IndirectCycle(t *testing.T) {
	images := []DockerImage{
		{Name: "a", DependsOn: []string{"b"}},
		{Name: "b", DependsOn: []string{"c"}},
		{Name: "c", DependsOn: []string{"a"}},
	}
	err := detectCycle(images)
	if err == nil {
		t.Fatal("expected cycle error, got nil")
	}
	if !strings.Contains(err.Error(), "dependency cycle detected") {
		t.Errorf("expected cycle message, got: %v", err)
	}
}

func TestDetectCycle_SelfReference(t *testing.T) {
	// A self-reference is a project artifact dependency (e.g., "build binary
	// before container"), not a container-to-container cycle.
	images := []DockerImage{
		{Name: "a", DependsOn: []string{"a"}},
	}
	if err := detectCycle(images); err != nil {
		t.Fatalf("expected no cycle for self-reference, got: %v", err)
	}
}

func TestDetectCycle_ExternalDepsIgnored(t *testing.T) {
	// DependsOn referencing a project (not another image) should not form a cycle.
	images := []DockerImage{
		{Name: "app", DependsOn: []string{"some-project"}},
	}
	if err := detectCycle(images); err != nil {
		t.Fatalf("expected no cycle for external dep, got: %v", err)
	}
}

func TestDetectCycle_EmptyImages(t *testing.T) {
	if err := detectCycle(nil); err != nil {
		t.Fatalf("expected nil for empty slice, got: %v", err)
	}
}

// --- buildParallel tests ---

func TestBuildParallel_IndependentImages(t *testing.T) {
	fake, cleanup := installFakeRunner(nil)
	defer cleanup()

	images := []DockerImage{
		{Name: "app-a", Dir: "/tmp/a", DockerfilePath: "/tmp/a/Dockerfile"},
		{Name: "app-b", Dir: "/tmp/b", DockerfilePath: "/tmp/b/Dockerfile"},
		{Name: "app-c", Dir: "/tmp/c", DockerfilePath: "/tmp/c/Dockerfile"},
	}

	err := buildParallel(images, "1.0.0", "1.0.0", "", ImageLabels{})
	if err != nil {
		t.Fatalf("expected nil error, got: %v", err)
	}

	// All three should have been built.
	if len(fake.Commands) != 3 {
		t.Fatalf("expected 3 build commands, got %d: %v", len(fake.Commands), fake.Commands)
	}
}

func TestBuildParallel_RespectsOrdering(t *testing.T) {
	// Track build order using timestamps.
	var (
		mu         sync.Mutex
		buildOrder []string
	)

	// Use a runner that records order with a small delay to make ordering observable.
	orig := Runner
	Runner = &orderTrackingRunner{
		mu:    &mu,
		order: &buildOrder,
		delay: 50 * time.Millisecond,
	}
	defer func() { Runner = orig }()

	// "app" depends on "base"; "worker" is independent.
	images := []DockerImage{
		{Name: "app", Dir: "/tmp/app", DockerfilePath: "/tmp/app/Dockerfile", DependsOn: []string{"base"}},
		{Name: "base", Dir: "/tmp/base", DockerfilePath: "/tmp/base/Dockerfile"},
		{Name: "worker", Dir: "/tmp/worker", DockerfilePath: "/tmp/worker/Dockerfile"},
	}

	err := buildParallel(images, "1.0.0", "1.0.0", "", ImageLabels{})
	if err != nil {
		t.Fatalf("expected nil error, got: %v", err)
	}

	mu.Lock()
	order := append([]string{}, buildOrder...)
	mu.Unlock()

	if len(order) != 3 {
		t.Fatalf("expected 3 builds, got %d: %v", len(order), order)
	}

	// "base" must appear before "app" in the order.
	baseIdx := -1
	appIdx := -1
	for i, name := range order {
		if name == "base" {
			baseIdx = i
		}
		if name == "app" {
			appIdx = i
		}
	}
	if baseIdx == -1 || appIdx == -1 {
		t.Fatalf("missing base or app in order: %v", order)
	}
	if baseIdx >= appIdx {
		t.Errorf("expected base (idx=%d) before app (idx=%d), order: %v", baseIdx, appIdx, order)
	}
}

func TestBuildParallel_ErrorStopsDownstream(t *testing.T) {
	// "base" fails; "app" depends on "base" and should not build.
	// "worker" is independent and should still build successfully.
	var (
		mu       sync.Mutex
		builtSet []string
	)
	orig := Runner
	Runner = &selectiveErrRunner{
		failName: "base",
		err:      errors.New("base build failed"),
		mu:       &mu,
		built:    &builtSet,
	}
	defer func() { Runner = orig }()

	images := []DockerImage{
		{Name: "base", Dir: "/tmp/base", DockerfilePath: "/tmp/base/Dockerfile"},
		{Name: "app", Dir: "/tmp/app", DockerfilePath: "/tmp/app/Dockerfile", DependsOn: []string{"base"}},
		{Name: "worker", Dir: "/tmp/worker", DockerfilePath: "/tmp/worker/Dockerfile"},
	}

	err := buildParallel(images, "1.0.0", "1.0.0", "", ImageLabels{})
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if !strings.Contains(err.Error(), "base") {
		t.Errorf("expected error about base, got: %v", err)
	}

	// "worker" should still have been built (independent of base).
	mu.Lock()
	built := append([]string{}, builtSet...)
	mu.Unlock()

	workerBuilt := false
	appBuilt := false
	for _, name := range built {
		if name == "worker" {
			workerBuilt = true
		}
		if name == "app" {
			appBuilt = true
		}
	}
	if !workerBuilt {
		t.Errorf("expected independent image 'worker' to be built, built set: %v", built)
	}
	if appBuilt {
		t.Errorf("expected dependent image 'app' to NOT be built, built set: %v", built)
	}
}

func TestBuildParallel_CycleReturnsError(t *testing.T) {
	fake, cleanup := installFakeRunner(nil)
	defer cleanup()

	images := []DockerImage{
		{Name: "a", Dir: "/tmp/a", DockerfilePath: "/tmp/a/Dockerfile", DependsOn: []string{"b"}},
		{Name: "b", Dir: "/tmp/b", DockerfilePath: "/tmp/b/Dockerfile", DependsOn: []string{"a"}},
	}

	err := buildParallel(images, "1.0.0", "1.0.0", "", ImageLabels{})
	if err == nil {
		t.Fatal("expected cycle error, got nil")
	}
	if !strings.Contains(err.Error(), "cycle") {
		t.Errorf("expected cycle error, got: %v", err)
	}
	// No builds should have been attempted.
	if len(fake.Commands) != 0 {
		t.Errorf("expected 0 commands on cycle, got %d", len(fake.Commands))
	}
}

func TestBuildParallel_ActuallyParallel(t *testing.T) {
	// Two independent images with artificial delay — verify they run concurrently.
	orig := Runner
	origMax := MaxParallelBuilds
	MaxParallelBuilds = 2
	var concurrent atomic.Int32
	var maxConcurrent atomic.Int32
	Runner = &concurrencyTrackingRunner{
		delay:         100 * time.Millisecond,
		concurrent:    &concurrent,
		maxConcurrent: &maxConcurrent,
	}
	defer func() {
		Runner = orig
		MaxParallelBuilds = origMax
	}()

	images := []DockerImage{
		{Name: "img-a", Dir: "/tmp/a", DockerfilePath: "/tmp/a/Dockerfile"},
		{Name: "img-b", Dir: "/tmp/b", DockerfilePath: "/tmp/b/Dockerfile"},
	}

	err := buildParallel(images, "1.0.0", "1.0.0", "", ImageLabels{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if maxConcurrent.Load() < 2 {
		t.Errorf("expected at least 2 concurrent builds, max was %d", maxConcurrent.Load())
	}
}

func TestBuildParallel_ExternalDepsDoNotBlock(t *testing.T) {
	fake, cleanup := installFakeRunner(nil)
	defer cleanup()

	// "app" depends on "some-project" which is NOT a container image.
	// It should build immediately without waiting.
	images := []DockerImage{
		{Name: "app", Dir: "/tmp/app", DockerfilePath: "/tmp/app/Dockerfile", DependsOn: []string{"some-project"}},
	}

	err := buildParallel(images, "1.0.0", "1.0.0", "", ImageLabels{})
	if err != nil {
		t.Fatalf("expected nil error, got: %v", err)
	}
	if len(fake.Commands) != 1 {
		t.Fatalf("expected 1 build command, got %d", len(fake.Commands))
	}
}

func TestBuildParallel_SelfReferenceBuildsSuccessfully(t *testing.T) {
	// An image with DependsOn referencing itself (project artifact dep)
	// must build without deadlock or error.
	fake, cleanup := installFakeRunner(nil)
	defer cleanup()

	images := []DockerImage{
		{Name: "my-app", Dir: "/tmp/my-app", DockerfilePath: "/tmp/my-app/Dockerfile", DependsOn: []string{"my-app"}},
	}

	err := buildParallel(images, "1.0.0", "1.0.0", "", ImageLabels{})
	if err != nil {
		t.Fatalf("self-referencing depends-on should not block build, got: %v", err)
	}
	if len(fake.Commands) != 1 {
		t.Fatalf("expected 1 build command, got %d", len(fake.Commands))
	}
}

func TestBuildParallel_ZeroMaxParallelBuildsNoDeadlock(t *testing.T) {
	// MaxParallelBuilds = 0 should not deadlock; it is clamped to 1.
	orig := Runner
	origMax := MaxParallelBuilds
	MaxParallelBuilds = 0
	Runner = &orderTrackingRunner{
		mu:    &sync.Mutex{},
		order: &[]string{},
	}
	defer func() {
		Runner = orig
		MaxParallelBuilds = origMax
	}()

	images := []DockerImage{
		{Name: "img", Dir: "/tmp/img", DockerfilePath: "/tmp/img/Dockerfile"},
	}

	done := make(chan error, 1)
	go func() {
		done <- buildParallel(images, "1.0.0", "1.0.0", "", ImageLabels{})
	}()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("buildParallel deadlocked with MaxParallelBuilds=0")
	}
}

// --- Integration test: BuildAll uses parallel ---

func TestBuildAll_ParallelWithDeps(t *testing.T) {
	var (
		mu         sync.Mutex
		buildOrder []string
	)

	orig := Runner
	Runner = &orderTrackingRunner{
		mu:    &mu,
		order: &buildOrder,
		delay: 100 * time.Millisecond,
	}
	defer func() { Runner = orig }()

	origSBOMDir := SBOMOutputDir
	SBOMOutputDir = filepath.Join(t.TempDir(), "sboms")
	defer func() { SBOMOutputDir = origSBOMDir }()

	tmp := t.TempDir()

	// Create "base" and "app" (app depends on base).
	baseDir := filepath.Join(tmp, "base")
	appDir := filepath.Join(tmp, "app")
	if err := os.MkdirAll(baseDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(appDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(baseDir, "Dockerfile"), []byte("FROM scratch\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(appDir, "Dockerfile"),
		[]byte("FROM scratch\nLABEL golem.depends-on=\"base\"\n"), 0644); err != nil {
		t.Fatal(err)
	}

	err := BuildAll(tmp, "1.0.0", "1.0.0", "", false, ImageLabels{})
	if err != nil {
		t.Fatalf("expected nil error, got: %v", err)
	}

	mu.Lock()
	order := append([]string{}, buildOrder...)
	mu.Unlock()

	if len(order) != 2 {
		t.Fatalf("expected 2 builds, got %d: %v", len(order), order)
	}

	// base must be built before app (app depends on base).
	baseIdx := -1
	appIdx := -1
	for i, name := range order {
		if name == "base" {
			baseIdx = i
		}
		if name == "app" {
			appIdx = i
		}
	}
	if baseIdx == -1 || appIdx == -1 {
		t.Fatalf("missing base or app in order: %v", order)
	}
	if baseIdx >= appIdx {
		t.Errorf("expected base before app, got order: %v", order)
	}
}

func TestBuildAll_SelfReferenceDependsOn(t *testing.T) {
	// Reproduces the cluster-cert-operator pattern: an image has
	// golem.depends-on referencing itself (project artifact dep).
	// This must NOT be treated as a cycle.
	fake, cleanup := installFakeRunner(nil)
	defer cleanup()

	origSBOMDir := SBOMOutputDir
	SBOMOutputDir = filepath.Join(t.TempDir(), "sboms")
	defer func() { SBOMOutputDir = origSBOMDir }()

	tmp := t.TempDir()
	imgDir := filepath.Join(tmp, "my-app")
	if err := os.MkdirAll(imgDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(imgDir, "Dockerfile"),
		[]byte("FROM scratch\nLABEL golem.depends-on=\"my-app\"\n"), 0644); err != nil {
		t.Fatal(err)
	}

	err := BuildAll(tmp, "1.0.0", "1.0.0", "", false, ImageLabels{})
	if err != nil {
		t.Fatalf("self-referencing depends-on should not cause cycle error, got: %v", err)
	}
	if len(fake.Commands) != 1 {
		t.Fatalf("expected 1 build command, got %d", len(fake.Commands))
	}
}

func TestBuildAll_SelfRefWithCrossImageDeps(t *testing.T) {
	// Multiple images where some have self-references AND cross-image deps.
	// Mirrors real repos like cluster-cert-operator.
	var (
		mu         sync.Mutex
		buildOrder []string
	)

	orig := Runner
	Runner = &orderTrackingRunner{
		mu:    &mu,
		order: &buildOrder,
		delay: 50 * time.Millisecond,
	}
	defer func() { Runner = orig }()

	origSBOMDir := SBOMOutputDir
	SBOMOutputDir = filepath.Join(t.TempDir(), "sboms")
	defer func() { SBOMOutputDir = origSBOMDir }()

	tmp := t.TempDir()

	// "operator" self-references + depends on "base"
	// "tests" self-references only
	// "base" self-references only (no cross-image deps)
	for _, dir := range []string{"operator", "tests", "base"} {
		if err := os.MkdirAll(filepath.Join(tmp, dir), 0755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(tmp, "base", "Dockerfile"),
		[]byte("FROM scratch\nLABEL golem.depends-on=\"base\"\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmp, "operator", "Dockerfile"),
		[]byte("FROM scratch\nLABEL golem.depends-on=\"operator,base\"\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmp, "tests", "Dockerfile"),
		[]byte("FROM scratch\nLABEL golem.depends-on=\"tests\"\n"), 0644); err != nil {
		t.Fatal(err)
	}

	err := BuildAll(tmp, "1.0.0", "1.0.0", "", false, ImageLabels{})
	if err != nil {
		t.Fatalf("expected nil error, got: %v", err)
	}

	mu.Lock()
	order := append([]string{}, buildOrder...)
	mu.Unlock()

	if len(order) != 3 {
		t.Fatalf("expected 3 builds, got %d: %v", len(order), order)
	}

	// "base" must appear before "operator" (operator depends on base).
	baseIdx := -1
	opIdx := -1
	for i, name := range order {
		if name == "base" {
			baseIdx = i
		}
		if name == "operator" {
			opIdx = i
		}
	}
	if baseIdx == -1 || opIdx == -1 {
		t.Fatalf("missing base or operator in order: %v", order)
	}
	if baseIdx >= opIdx {
		t.Errorf("expected base before operator, got order: %v", order)
	}
}

// --- Test helper runners ---

// orderTrackingRunner records the order in which images are built.
type orderTrackingRunner struct {
	mu    *sync.Mutex
	order *[]string
	delay time.Duration
}

func (r *orderTrackingRunner) RunCmd(label string, _ *exec.Cmd) error {
	// Extract image name from the label "docker build <name>:<version>"
	name := extractImageName(label)
	// Record immediately on entry to capture true ordering.
	r.mu.Lock()
	*r.order = append(*r.order, name)
	r.mu.Unlock()
	if r.delay > 0 {
		time.Sleep(r.delay)
	}
	return nil
}

// selectiveErrRunner fails for a specific image and tracks which images were built.
type selectiveErrRunner struct {
	failName string
	err      error
	mu       *sync.Mutex
	built    *[]string
}

func (r *selectiveErrRunner) RunCmd(label string, _ *exec.Cmd) error {
	name := extractImageName(label)
	if strings.Contains(label, r.failName) {
		return r.err
	}
	r.mu.Lock()
	*r.built = append(*r.built, name)
	r.mu.Unlock()
	return nil
}

// concurrencyTrackingRunner tracks how many builds are running simultaneously.
type concurrencyTrackingRunner struct {
	delay         time.Duration
	concurrent    *atomic.Int32
	maxConcurrent *atomic.Int32
}

func (r *concurrencyTrackingRunner) RunCmd(_ string, _ *exec.Cmd) error {
	cur := r.concurrent.Add(1)
	for {
		old := r.maxConcurrent.Load()
		if cur <= old || r.maxConcurrent.CompareAndSwap(old, cur) {
			break
		}
	}
	time.Sleep(r.delay)
	r.concurrent.Add(-1)
	return nil
}

// extractImageName pulls the image name from a "docker build <name>:<tag>" label.
func extractImageName(label string) string {
	// Label format: "docker build <name>:<version>"
	parts := strings.Fields(label)
	if len(parts) >= 3 {
		nameTag := parts[2]
		if idx := strings.LastIndex(nameTag, ":"); idx != -1 {
			return nameTag[:idx]
		}
		return nameTag
	}
	return label
}
