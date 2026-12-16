package builder

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/duplicateguid/golem/projects/golem/internal/taskrunner"
)

// makeImages returns n images named img0..imgN-1.
func makeImages(n int) []DockerImage {
	images := make([]DockerImage, n)
	for i := range images {
		images[i] = DockerImage{Name: "img" + string(rune('0'+i)), Dir: "/tmp"}
	}
	return images
}

// testPushSpec returns the push parameters used across these tests.
func testPushSpec() pushSpec {
	return pushSpec{
		semver:      "1.0.0",
		baseVersion: "1.0.0",
		registry:    "registry.example.com",
	}
}

func TestDefaultPushParallelism(t *testing.T) {
	got := defaultPushParallelism()
	if got < 1 || got > maxPushParallelismCap {
		t.Errorf("defaultPushParallelism() = %d, want within [1, %d]", got, maxPushParallelismCap)
	}
}

func TestClampPushParallelism(t *testing.T) {
	tests := []struct {
		name string
		n    int
		want int
	}{
		{"negative floors to one", -2, 1},
		{"zero floors to one", 0, 1},
		{"one passes through", 1, 1},
		{"below cap passes through", maxPushParallelismCap - 1, maxPushParallelismCap - 1},
		{"at cap passes through", maxPushParallelismCap, maxPushParallelismCap},
		{"above cap is capped", maxPushParallelismCap + 64, maxPushParallelismCap},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := clampPushParallelism(tt.n); got != tt.want {
				t.Errorf("clampPushParallelism(%d) = %d, want %d", tt.n, got, tt.want)
			}
		})
	}
}

func TestPushParallelism_Clamping(t *testing.T) {
	tests := []struct {
		name string
		max  int
		want int
	}{
		{"negative clamps to one", -3, 1},
		{"zero clamps to one", 0, 1},
		{"one stays one", 1, 1},
		{"positive passes through", 6, 6},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			defer stubGuard(&MaxParallelPushes, tt.max)()
			if got := pushParallelism(); got != tt.want {
				t.Errorf("pushParallelism() = %d, want %d", got, tt.want)
			}
		})
	}
}

func TestPushState_RecordError(t *testing.T) {
	tests := []struct {
		name        string
		record      []string
		skips       int
		wantFailed  int
		wantSkipped int
		wantFirst   string
	}{
		{"no failures", nil, 0, 0, 0, ""},
		{"single failure", []string{"alpha"}, 0, 1, 0, "pushing image alpha"},
		{"first failure wins", []string{"alpha", "beta"}, 0, 2, 0, "pushing image alpha"},
		{"failure with skips", []string{"alpha"}, 3, 1, 3, "pushing image alpha"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := &pushState{}
			for _, name := range tt.record {
				s.recordError(name, errors.New("boom"))
			}
			for i := 0; i < tt.skips; i++ {
				s.recordSkip(fmt.Sprintf("skipped-%d", i))
			}
			failed, skipped := s.counts()
			if failed != tt.wantFailed || skipped != tt.wantSkipped {
				t.Errorf("counts() = (%d, %d), want (%d, %d)", failed, skipped, tt.wantFailed, tt.wantSkipped)
			}
			if got := s.failedCount(); got != tt.wantFailed {
				t.Errorf("failedCount() = %d, want %d", got, tt.wantFailed)
			}
			if tt.wantFirst == "" {
				if s.firstErr != nil {
					t.Errorf("firstErr = %v, want nil", s.firstErr)
				}
				return
			}
			if s.firstErr == nil {
				t.Fatalf("firstErr = nil, want one containing %q", tt.wantFirst)
			}
			if !strings.Contains(s.firstErr.Error(), tt.wantFirst) {
				t.Errorf("firstErr = %q, want it to contain %q", s.firstErr, tt.wantFirst)
			}
		})
	}
}

func TestPushState_RecordIsConcurrencySafe(t *testing.T) {
	const n = 50
	s := &pushState{}
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(2)
		go func() {
			defer wg.Done()
			s.recordError("img", errors.New("boom"))
		}()
		go func() {
			defer wg.Done()
			s.recordSkip("img")
		}()
	}
	wg.Wait()
	failed, skipped := s.counts()
	if failed != n || skipped != n {
		t.Errorf("counts() = (%d, %d), want (%d, %d)", failed, skipped, n, n)
	}
}

func TestValidateUniquePushRefs(t *testing.T) {
	tests := []struct {
		name          string
		images        []DockerImage
		registry      string
		prePushRemove bool
		wantErr       string
	}{
		{"no images", nil, "", false, ""},
		{
			"distinct names and aliases",
			[]DockerImage{
				{Name: "api", Aliases: []string{"api-legacy"}},
				{Name: "web", Aliases: []string{"web-legacy"}},
			},
			"acme", false, "",
		},
		{
			"duplicate image names",
			[]DockerImage{{Name: "api"}, {Name: "api"}},
			"acme", false, `both push to "api"`,
		},
		{
			"alias collides with another image name",
			[]DockerImage{{Name: "api"}, {Name: "web", Aliases: []string{"api"}}},
			"acme", false, `both push to "api"`,
		},
		{
			"alias shared by two images",
			[]DockerImage{
				{Name: "api", Aliases: []string{"shared"}},
				{Name: "web", Aliases: []string{"shared"}},
			},
			"acme", false, `both push to "shared"`,
		},
		{
			"alias repeated within one image",
			[]DockerImage{{Name: "api", Aliases: []string{"dup", "dup"}}},
			"acme", false, `both push to "dup"`,
		},
		{
			"image name is another image's source",
			[]DockerImage{{Name: "acme/api"}, {Name: "api"}},
			"acme", false, `which is the local source of container image "acme/api"`,
		},
		{
			"alias is another image's source",
			[]DockerImage{{Name: "acme/web"}, {Name: "api", Aliases: []string{"web"}}},
			"acme", false, `which is the local source of container image "acme/web"`,
		},
		{
			"registry-like name under a different registry",
			[]DockerImage{{Name: "acme/api"}, {Name: "api"}},
			"docker.example.com", false, "",
		},
		{
			"docker hub registry normalises onto another image's source",
			[]DockerImage{{Name: "acme/api"}, {Name: "api"}},
			"docker.io/acme", false, `which is the local source of container image "acme/api"`,
		},
		{
			"index.docker.io registry normalises onto another image's source",
			[]DockerImage{{Name: "acme/api"}, {Name: "api"}},
			"index.docker.io/acme", false, `which is the local source of container image "acme/api"`,
		},
		{
			"own source without pre-push removal is allowed",
			[]DockerImage{{Name: "acme/api"}},
			"docker.io", false, "",
		},
		{
			"own source with pre-push removal is rejected",
			[]DockerImage{{Name: "acme/api"}},
			"docker.io", true, `which is its own local source`,
		},
		{
			"aliases spelling the same docker hub tag collide",
			[]DockerImage{
				{Name: "acme/first", Aliases: []string{"shared"}},
				{Name: "acme/second", Aliases: []string{"library/shared"}},
			},
			"docker.io", false, `both push to "library/shared"`,
		},
		{
			"localhost source is distinct from a docker hub localhost namespace",
			[]DockerImage{{Name: "localhost/api"}},
			"docker.io", true, "",
		},
		{
			"cross-image source rejected even without pre-push removal",
			[]DockerImage{{Name: "acme/api"}, {Name: "api"}},
			"docker.io/acme", false, `which is the local source of container image "acme/api"`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateUniquePushRefs(tt.images, tt.registry, tt.prePushRemove)
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("validateUniquePushRefs() = %v, want nil", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("validateUniquePushRefs() = nil, want an error containing %q", tt.wantErr)
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("error = %q, want it to contain %q", err, tt.wantErr)
			}
		})
	}
}

func TestCanonicalDockerRepo(t *testing.T) {
	tests := []struct{ in, want string }{
		{"api", "docker.io/library/api"},
		{"acme/api", "docker.io/acme/api"},
		{"docker.io/acme/api", "docker.io/acme/api"},
		{"index.docker.io/acme/api", "docker.io/acme/api"},
		{"docker.io/library/nginx", "docker.io/library/nginx"},
		{"library/nginx", "docker.io/library/nginx"},
		{"library/team/app", "docker.io/library/team/app"},
		{"ghcr.io/acme/api", "ghcr.io/acme/api"},
		{"localhost/api", "localhost/api"},
		{"docker.io/localhost/api", "docker.io/localhost/api"},
		{"registry:5000/api", "registry:5000/api"},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			if got := canonicalDockerRepo(tt.in); got != tt.want {
				t.Errorf("canonicalDockerRepo(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestPushParallel_AllSucceed(t *testing.T) {
	fake, restore := installFakeRunner(nil)
	defer restore()
	defer stubGuard(&MaxParallelPushes, 2)()

	images := makeImages(3)
	var err error
	out := captureStderr(t, func() {
		err = pushParallel(images, testPushSpec())
	})
	if err != nil {
		t.Fatalf("pushParallel() = %v, want nil", err)
	}
	if !strings.Contains(out, "All 3 images pushed successfully") {
		t.Errorf("summary = %q, want it to report 3 successes", out)
	}
	// Each image performs at least one tag and one push.
	if len(fake.Commands) < len(images)*2 {
		t.Errorf("recorded %d commands, want at least %d", len(fake.Commands), len(images)*2)
	}
}

func TestPushParallel_StopsStartingNewPushesAfterFailure(t *testing.T) {
	sentinel := errors.New("registry unavailable")
	_, restore := installFakeRunner(sentinel)
	defer restore()
	defer stubGuard(&MaxParallelPushes, 1)()

	var err error
	out := captureStderr(t, func() {
		err = pushParallel(makeImages(5), testPushSpec())
	})
	if err == nil {
		t.Fatal("pushParallel() = nil, want an error")
	}
	if !errors.Is(err, sentinel) {
		t.Errorf("pushParallel() = %v, want it to wrap %v", err, sentinel)
	}
	if !strings.Contains(err.Error(), "pushing image ") {
		t.Errorf("error = %q, want it to name the failing image", err)
	}
	// Serialised, so exactly one image is attempted and the rest are skipped.
	if !strings.Contains(out, "images pushed (1 failed, 4 skipped") {
		t.Errorf("summary = %q, want 1 failure and 4 skips", out)
	}
	if !strings.Contains(out, "skipped (an earlier push failed)") {
		t.Errorf("output = %q, want the push-specific skip reason", out)
	}
}

// gatedPushRunner fails every command for one image, holds every command for
// another until released, and records which images were attempted at all.
type gatedPushRunner struct {
	failImage string
	holdImage string
	release   chan struct{}
	err       error

	mu        sync.Mutex
	attempted map[string]bool
}

func (g *gatedPushRunner) RunCmd(_ string, cmd *exec.Cmd) error {
	image := g.imageOf(cmd)
	g.mu.Lock()
	g.attempted[image] = true
	g.mu.Unlock()

	switch image {
	case g.failImage:
		return g.err
	case g.holdImage:
		select {
		case <-g.release:
		case <-time.After(5 * time.Second):
			// Never hang the suite; the assertions report the missed release.
		}
	}
	return nil
}

// imageOf returns the "imgN" image a docker command operates on.
func (g *gatedPushRunner) imageOf(cmd *exec.Cmd) string {
	for _, a := range cmd.Args {
		if i := strings.Index(a, "/img"); i >= 0 {
			return strings.SplitN(a[i+1:], ":", 2)[0]
		}
	}
	return ""
}

func (g *gatedPushRunner) wasAttempted(image string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.attempted[image]
}

// TestPushParallel_FailFastSkipsUnstarted covers the fail-fast gate with
// more than one slot: a push already in flight when another fails must be
// allowed to finish, while every image that had not yet started is skipped.
//
// With MaxParallelPushes = 2, img0 and img1 start together. img1 fails while
// img0 is held in flight, so img2..img4 can only ever acquire the slot img1
// freed — after its failure was recorded — and must be skipped. img0 is
// released only once the last skip has been reported on stderr, so the
// ordering is enforced rather than left to the scheduler.
func TestPushParallel_FailFastSkipsUnstarted(t *testing.T) {
	sentinel := errors.New("registry unavailable")
	runner := &gatedPushRunner{
		failImage: "img1",
		holdImage: "img0",
		release:   make(chan struct{}),
		err:       sentinel,
		attempted: map[string]bool{},
	}
	defer stubGuard[taskrunner.CommandRunner](&Runner, runner)()
	defer stubGuard(&MaxParallelPushes, 2)()

	out, err := pushReleasingOnLine(t, runner.release, "img4 skipped")

	if !errors.Is(err, sentinel) || !strings.Contains(err.Error(), "img1") {
		t.Fatalf("pushParallel() = %v, want img1's failure wrapping %v", err, sentinel)
	}
	if !strings.Contains(out, "img0 completed") {
		t.Errorf("in-flight img0 did not settle successfully:\n%s", out)
	}
	if !strings.Contains(out, "1/5 images pushed (1 failed, 3 skipped") {
		t.Errorf("summary missing or wrong:\n%s", out)
	}
	if !strings.Contains(out, "3 of 5 images not attempted after img1 failed: img2, img3, img4") {
		t.Errorf("skip report missing or wrong:\n%s", out)
	}
	for _, img := range []string{"img2", "img3", "img4"} {
		if runner.wasAttempted(img) {
			t.Errorf("%s was pushed after img1 failed, want it skipped", img)
		}
	}
}

// pushReleasingOnLine runs pushParallel over five images with stderr piped,
// closing release as soon as a status line containing trigger is written. It
// returns everything written to stderr and pushParallel's error.
func pushReleasingOnLine(t *testing.T, release chan struct{}, trigger string) (string, error) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("pipe: %v", err)
	}
	orig := os.Stderr
	os.Stderr = w
	defer func() { os.Stderr = orig }()

	var buf strings.Builder
	readDone := make(chan struct{})
	go func() {
		defer close(readDone)
		released := false
		scanner := bufio.NewScanner(r)
		for scanner.Scan() {
			line := scanner.Text()
			buf.WriteString(line + "\n")
			if !released && strings.Contains(line, trigger) {
				released = true
				close(release)
			}
		}
	}()

	pushErr := pushParallel(makeImages(5), testPushSpec())
	_ = w.Close()
	<-readDone
	_ = r.Close()
	return buf.String(), pushErr
}

// rendezvousRunner records the peak number of RunCmd calls in flight. Until
// `want` callers have been observed in flight simultaneously it holds each
// caller at a barrier, so the observed peak is deterministic rather than
// dependent on scheduler timing. Once the peak is reached the barrier is
// satisfied for good and later calls return immediately; the barrier also
// times out, so a serialised pool cannot hang the test.
type rendezvousRunner struct {
	want     int32
	reached  atomic.Bool
	inFlight atomic.Int32
	peak     atomic.Int32
}

func (c *rendezvousRunner) RunCmd(_ string, _ *exec.Cmd) error {
	cur := c.inFlight.Add(1)
	defer c.inFlight.Add(-1)

	for {
		peak := c.peak.Load()
		if cur <= peak || c.peak.CompareAndSwap(peak, cur) {
			break
		}
	}
	if c.peak.Load() >= c.want {
		c.reached.Store(true)
		return nil
	}

	deadline := time.Now().Add(2 * time.Second)
	for !c.reached.Load() && time.Now().Before(deadline) {
		if c.inFlight.Load() >= c.want {
			c.reached.Store(true)
			break
		}
		time.Sleep(time.Millisecond)
	}
	return nil
}

func TestPushParallel_RespectsMaxParallelPushes(t *testing.T) {
	tests := []struct {
		name     string
		max      int
		wantPeak int32
	}{
		{"serialised", 1, 1},
		{"two at a time", 2, 2},
		{"four at a time", 4, 4},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			counter := &rendezvousRunner{want: tt.wantPeak}
			defer stubGuard[taskrunner.CommandRunner](&Runner, counter)()
			defer stubGuard(&MaxParallelPushes, tt.max)()

			captureStderr(t, func() {
				if err := pushParallel(makeImages(8), testPushSpec()); err != nil {
					t.Errorf("pushParallel() = %v, want nil", err)
				}
			})
			// Exact: the bound must be reached (proving real parallelism) and
			// never exceeded (proving the bound is enforced).
			if got := counter.peak.Load(); got != tt.wantPeak {
				t.Errorf("peak concurrency = %d, want exactly %d", got, tt.wantPeak)
			}
		})
	}
}

func TestPushParallel_ZeroMaxParallelPushesNoDeadlock(t *testing.T) {
	_, restore := installFakeRunner(nil)
	defer restore()
	defer stubGuard(&MaxParallelPushes, 0)()

	// captureStderr owns t.TempDir()/t.Fatalf and the os.Stderr swap, so it
	// must stay on the test goroutine; only the unit under test runs in the
	// child goroutine.
	timedOut := false
	captureStderr(t, func() {
		done := make(chan struct{})
		go func() {
			defer close(done)
			_ = pushParallel(makeImages(3), testPushSpec())
		}()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			timedOut = true
		}
	})
	if timedOut {
		t.Fatal("pushParallel deadlocked with MaxParallelPushes=0")
	}
}

func TestProgressDisplay_LabelsWordStatusLines(t *testing.T) {
	tests := []struct {
		name     string
		labels   progressLabels
		status   imageStatus
		wantLine string
	}{
		{"build in progress", buildLabels, statusBuilding, "img building..."},
		{"push in progress", pushLabels, statusBuilding, "img pushing..."},
		{"build skipped", buildLabels, statusSkipped, "img skipped (dependency failed)"},
		{"push skipped", pushLabels, statusSkipped, "img skipped (an earlier push failed)"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out := captureStderr(t, func() {
				p := newProgressDisplayWithLabels([]DockerImage{{Name: "img"}}, false, tt.labels)
				p.setStatus("img", tt.status, 0)
			})
			if !strings.Contains(out, tt.wantLine) {
				t.Errorf("output = %q, want it to contain %q", out, tt.wantLine)
			}
		})
	}
}

func TestSetupSharedOutput_NoRedirectionWhenNotApplicable(t *testing.T) {
	_, restore := installFakeRunner(nil)
	defer restore()

	tests := []struct {
		name   string
		count  int
		useTTY bool
	}{
		{"single image", 1, true},
		{"no images", 0, true},
		{"non-tty", 4, false},
		{"runner is not a pipeline controller", 4, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			buf, cleanup := setupSharedOutput(tt.count, tt.useTTY)
			defer cleanup()
			if buf != nil {
				t.Errorf("setupSharedOutput() buffer = %v, want nil", buf)
			}
		})
	}
}

// pipelineRunner is a fakeRunner that also implements
// taskrunner.PipelineController so the shared-output path can be exercised.
type pipelineRunner struct {
	*fakeRunner
	sink     io.Writer
	ctx      context.Context
	restored bool
}

func (p *pipelineRunner) SetPipelineState(sink io.Writer, ctx context.Context) func() {
	prevSink, prevCtx := p.sink, p.ctx
	p.sink, p.ctx = sink, ctx
	return func() {
		p.sink, p.ctx = prevSink, prevCtx
		p.restored = true
	}
}

func (p *pipelineRunner) GetPipelineState() (io.Writer, context.Context) {
	return p.sink, p.ctx
}

func TestSetupSharedOutput_InstallsSinkWhenPipelineIsIdle(t *testing.T) {
	runner := &pipelineRunner{fakeRunner: &fakeRunner{}}
	defer stubGuard[taskrunner.CommandRunner](&Runner, runner)()

	buf, cleanup := setupSharedOutput(3, true)
	if buf == nil {
		t.Fatal("setupSharedOutput() buffer = nil, want a shared buffer")
	}
	if runner.sink != io.Writer(buf) {
		t.Errorf("runner sink = %v, want the returned buffer", runner.sink)
	}
	if runner.ctx == nil {
		t.Error("runner ctx = nil, want a signal-aware context")
	}

	cleanup()
	if !runner.restored {
		t.Error("cleanup() did not restore the previous pipeline state")
	}
	if runner.sink != nil {
		t.Errorf("runner sink after cleanup = %v, want nil", runner.sink)
	}
}

func TestSetupSharedOutput_SkipsWhenPipelineAlreadyActive(t *testing.T) {
	existing := &syncBuffer{}
	runner := &pipelineRunner{fakeRunner: &fakeRunner{}, sink: existing}
	defer stubGuard[taskrunner.CommandRunner](&Runner, runner)()

	buf, cleanup := setupSharedOutput(3, true)
	defer cleanup()
	if buf != nil {
		t.Errorf("setupSharedOutput() buffer = %v, want nil when a sink is already installed", buf)
	}
	if runner.sink != io.Writer(existing) {
		t.Errorf("runner sink = %v, want the pre-existing sink untouched", runner.sink)
	}
}

func TestDumpOutput(t *testing.T) {
	populated := &syncBuffer{}
	_, _ = populated.Write([]byte("boom"))

	tests := []struct {
		name    string
		buf     *syncBuffer
		wantOut string
	}{
		{"nil buffer writes nothing", nil, ""},
		{"empty buffer writes nothing", &syncBuffer{}, ""},
		{"populated buffer writes heading and body", populated, "── Push output ──\nboom"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out := captureStderr(t, func() { dumpOutput(tt.buf, "Push output") })
			if tt.wantOut == "" {
				if out != "" {
					t.Errorf("output = %q, want empty", out)
				}
				return
			}
			if !strings.Contains(out, tt.wantOut) {
				t.Errorf("output = %q, want it to contain %q", out, tt.wantOut)
			}
		})
	}
}

func TestPipelineSinkActive(t *testing.T) {
	tests := []struct {
		name   string
		runner taskrunner.CommandRunner
		want   bool
	}{
		{"runner is not a pipeline controller", &fakeRunner{}, false},
		{"pipeline idle", &pipelineRunner{fakeRunner: &fakeRunner{}}, false},
		{"pipeline sink installed", &pipelineRunner{fakeRunner: &fakeRunner{}, sink: &syncBuffer{}}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			defer stubGuard(&Runner, tt.runner)()
			if got := pipelineSinkActive(); got != tt.want {
				t.Errorf("pipelineSinkActive() = %v, want %v", got, tt.want)
			}
		})
	}
}

// TestPushImages_SerialPathDrawsNoProgressBlock covers the two cases in which
// the parallel progress block would race another renderer for the terminal:
// a single image, and a pipeline sink that already owns the output.
func TestPushImages_SerialPathDrawsNoProgressBlock(t *testing.T) {
	tests := []struct {
		name   string
		count  int
		runner taskrunner.CommandRunner
	}{
		{"single image", 1, &fakeRunner{}},
		{"pipeline sink active", 3, &pipelineRunner{fakeRunner: &fakeRunner{}, sink: &syncBuffer{}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			defer stubGuard(&Runner, tt.runner)()
			var err error
			out := captureStderr(t, func() {
				err = pushImages(makeImages(tt.count), testPushSpec())
			})
			if err != nil {
				t.Fatalf("pushImages() = %v, want nil", err)
			}
			if strings.Contains(out, "pushed successfully") || strings.Contains(out, "pushing...") {
				t.Errorf("serial path wrote progress output %q, want none", out)
			}
		})
	}
}

func TestPushImages_MultipleImagesUseParallelPath(t *testing.T) {
	_, restore := installFakeRunner(nil)
	defer restore()

	var err error
	out := captureStderr(t, func() {
		err = pushImages(makeImages(2), testPushSpec())
	})
	if err != nil {
		t.Fatalf("pushImages() = %v, want nil", err)
	}
	if !strings.Contains(out, "All 2 images pushed successfully") {
		t.Errorf("output = %q, want the parallel session summary", out)
	}
}

func TestPushSerial_FailFastNamesSkippedImages(t *testing.T) {
	fake, restore := installFakeRunner(errors.New("registry unavailable"))
	defer restore()

	var err error
	out := captureStderr(t, func() {
		err = pushSerial(makeImages(3), testPushSpec())
	})
	if err == nil {
		t.Fatal("pushSerial() = nil, want the first push error")
	}
	if !strings.Contains(err.Error(), "pushing image img0") {
		t.Errorf("error = %q, want it to name img0", err)
	}
	if !strings.Contains(out, "2 of 3 images not attempted after img0 failed: img1, img2") {
		t.Errorf("output = %q, want the skipped images named", out)
	}
	for _, c := range fake.Commands {
		if strings.Contains(c, "img1") || strings.Contains(c, "img2") {
			t.Errorf("command %q ran for an image after the failure", c)
		}
	}
}
