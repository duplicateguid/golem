package floatingtags

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/duplicateguid/golem/projects/golem/internal/registry"
)

func TestFilterFloating(t *testing.T) {
	t.Parallel()
	pat := regexp.MustCompile(DefaultTagPattern)
	tests := []struct {
		name   string
		tags   []string
		target string
		want   []string
	}{
		{
			name:   "matches floating, excludes target and semver",
			tags:   []string{"latest", "2-latest", "2.0-latest", "2.0.13", "2.0.12", "random"},
			target: "2.0.13",
			want:   []string{"latest", "2-latest", "2.0-latest"},
		},
		{
			name:   "prerelease variants",
			tags:   []string{"latest-prerelease", "2-latest-prerelease", "2.0-latest-prerelease"},
			target: "2.0.13",
			want:   []string{"latest-prerelease", "2-latest-prerelease", "2.0-latest-prerelease"},
		},
		{
			name:   "dev variants",
			tags:   []string{"latest-dev", "2-latest-dev", "2.0-latest-dev", "2.0.13", "random"},
			target: "2.0.13",
			want:   []string{"latest-dev", "2-latest-dev", "2.0-latest-dev"},
		},
		{
			name:   "excludes target even if it looks floating",
			tags:   []string{"latest", "latest"},
			target: "latest",
			want:   []string{},
		},
		{
			name:   "no floating tags",
			tags:   []string{"2.0.13", "1.2.3"},
			target: "2.0.13",
			want:   []string{},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := FilterFloating(pat, tt.tags, tt.target)
			if len(got) != len(tt.want) {
				t.Fatalf("got %v, want %v", got, tt.want)
			}
			for i := range got {
				if got[i] != tt.want[i] {
					t.Errorf("index %d: got %q, want %q", i, got[i], tt.want[i])
				}
			}
		})
	}
}

func TestIsFloating_NilPatternUsesDefault(t *testing.T) {
	t.Parallel()
	if !IsFloating(nil, "2-latest") {
		t.Error("expected 2-latest to match default pattern")
	}
	if IsFloating(nil, "2.0.13") {
		t.Error("expected semver not to match")
	}
}

// fakeClient is a controllable in-memory RegistryClient.
//
// Refresh processes images concurrently, so every field mutated during a run
// (the call recorders and putCount) is guarded by mu. The configuration fields
// are written only during test setup, before Refresh is called.
type fakeClient struct {
	mu         sync.Mutex
	catalog    []string
	catalogErr error
	tags       map[string][]string
	tagsErr    map[string]error
	manifests  map[string]registry.Manifest // "image/ref"
	getErr     map[string]error
	getCalls   []string
	putDigest  string
	putErr     error
	putErrOnce bool // fail first PUT only
	putCount   int
	deleteErr  error
	deleted    []string
	puts       []string

	// onListTags, when set, is invoked at the start of ListTags. Tests use it
	// to observe how many image refreshes overlap.
	onListTags func(image string)
	// onDeleteTag, when set, is invoked after a successful DeleteTag. Tests
	// use it to park an image inside the delete -> re-PUT window.
	onDeleteTag func(image, tag string)
}

// ctxErr makes the fake honour cancellation the way a real registry client
// does: registry.httpClient builds every request with
// http.NewRequestWithContext, so a cancelled context fails the call. Without
// this, no test could observe a Refresh that abandons work in flight.
func (f *fakeClient) ctxErr(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	default:
		return nil
	}
}

func newFakeClient() *fakeClient {
	return &fakeClient{
		tags:      map[string][]string{},
		tagsErr:   map[string]error{},
		manifests: map[string]registry.Manifest{},
		getErr:    map[string]error{},
		putDigest: "sha256:target",
	}
}

func (f *fakeClient) Catalog(_ context.Context) ([]string, error) {
	return f.catalog, f.catalogErr
}

func (f *fakeClient) ListTags(ctx context.Context, image string) ([]string, error) {
	if f.onListTags != nil {
		f.onListTags(image)
	}
	if err := f.ctxErr(ctx); err != nil {
		return nil, err
	}
	if err := f.tagsErr[image]; err != nil {
		return nil, err
	}
	return f.tags[image], nil
}

func (f *fakeClient) GetManifest(ctx context.Context, image, ref string) (registry.Manifest, error) {
	if err := f.ctxErr(ctx); err != nil {
		return registry.Manifest{}, err
	}
	key := image + "/" + ref
	f.mu.Lock()
	f.getCalls = append(f.getCalls, key)
	f.mu.Unlock()
	if err := f.getErr[key]; err != nil {
		return registry.Manifest{}, err
	}
	m, ok := f.manifests[key]
	if !ok {
		return registry.Manifest{}, &registry.StatusError{Op: "get manifest " + key, StatusCode: http.StatusNotFound, Body: "not found"}
	}
	return m, nil
}

func (f *fakeClient) PutManifest(ctx context.Context, image, tag string, _ registry.Manifest) (string, error) {
	if err := f.ctxErr(ctx); err != nil {
		return "", err
	}
	f.mu.Lock()
	f.putCount++
	count := f.putCount
	f.puts = append(f.puts, image+"/"+tag)
	f.mu.Unlock()
	if f.putErr != nil {
		if f.putErrOnce && count > 1 {
			return f.putDigest, nil
		}
		return "", f.putErr
	}
	return f.putDigest, nil
}

func (f *fakeClient) DeleteTag(ctx context.Context, image, tag string) error {
	if err := f.ctxErr(ctx); err != nil {
		return err
	}
	if f.deleteErr != nil {
		return f.deleteErr
	}
	f.mu.Lock()
	f.deleted = append(f.deleted, image+"/"+tag)
	f.mu.Unlock()
	if f.onDeleteTag != nil {
		f.onDeleteTag(image, tag)
	}
	return nil
}

func target(digest string) registry.Manifest {
	return registry.Manifest{MediaType: registry.MediaTypeOCIIndex, Digest: digest, Body: []byte(`{"manifests":[]}`)}
}

// previewFakeClient wraps fakeClient and also implements
// registry.CommandPreviewer so dry-run preview wiring can be asserted.
type previewFakeClient struct {
	*fakeClient
	deletePreviews int
	putPreviews    int
	// previews records the emission order. It is deliberately unguarded: a
	// dry run must stay on the serial path, so a race here is a real defect
	// rather than a gap in the test.
	previews []string
}

func (p *previewFakeClient) PreviewDeleteTag(image, tag string) {
	p.deletePreviews++
	p.previews = append(p.previews, "delete "+image+"/"+tag)
}

func (p *previewFakeClient) PreviewPutManifest(image, tag string, _ registry.Manifest) {
	p.putPreviews++
	p.previews = append(p.previews, "put "+image+"/"+tag)
}

func TestRefresh_HappyPath_MultiArch(t *testing.T) {
	t.Parallel()
	f := newFakeClient()
	f.catalog = []string{"alpha"}
	f.manifests["alpha/2.0.13"] = target("sha256:target")
	f.tags["alpha"] = []string{"2.0.13", "latest", "2-latest", "2.0-latest"}
	f.putDigest = "sha256:target"

	rep, err := Refresh(context.Background(), f, Options{TargetTag: "2.0.13"})
	if err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	if rep.Refreshed != 3 || rep.Failed != 0 {
		t.Fatalf("expected 3 refreshed 0 failed, got %+v", rep)
	}
	if len(f.deleted) != 3 {
		t.Errorf("expected 3 deletes, got %v", f.deleted)
	}
}

func TestRefresh_SkipsImageWithoutTarget(t *testing.T) {
	t.Parallel()
	f := newFakeClient()
	f.catalog = []string{"legacy"}
	// no manifest for legacy/2.0.13 -> GetManifest errors -> skip
	f.tags["legacy"] = []string{"1-latest", "latest"}

	rep, err := Refresh(context.Background(), f, Options{TargetTag: "2.0.13"})
	if err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	if rep.Skipped != 1 || rep.Refreshed != 0 || rep.Failed != 0 {
		t.Fatalf("expected 1 skipped, got %+v", rep)
	}
	if len(f.deleted) != 0 {
		t.Errorf("expected no deletes for skipped image, got %v", f.deleted)
	}
}

func TestRefresh_TargetManifestNonNotFoundErrorFails(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		err  error
	}{
		{
			name: "status forbidden",
			err:  &registry.StatusError{Op: "get manifest alpha:2.0.13", StatusCode: http.StatusForbidden, Body: "denied"},
		},
		{
			name: "network error",
			err:  errors.New("connection reset"),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			assertTargetManifestFailure(t, tt.err, false)
			assertTargetManifestFailure(t, tt.err, true)
		})
	}
}

func assertTargetManifestFailure(t *testing.T, getErr error, failFast bool) {
	t.Helper()
	f := newFakeClient()
	f.catalog = []string{"alpha"}
	f.getErr["alpha/2.0.13"] = getErr
	f.tags["alpha"] = []string{"latest", "2-latest"}

	rep, err := Refresh(context.Background(), f, Options{TargetTag: "2.0.13", FailFast: failFast})
	if failFast && err == nil {
		t.Fatal("expected FailFast to return target manifest error")
	}
	if !failFast && err != nil {
		t.Fatalf("Refresh without FailFast should collect failures, got fatal error: %v", err)
	}
	if rep.Failed != 1 || rep.Skipped != 0 || rep.Refreshed != 0 {
		t.Fatalf("expected 1 failed and 0 skipped/refreshed, got %+v", rep)
	}
	if len(rep.Results) != 1 || rep.Results[0].Err == nil {
		t.Fatalf("expected one failed result with error, got %+v", rep.Results)
	}
}

func TestRefresh_ListTagsErrors(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name        string
		err         error
		wantSkipped int
		wantFailed  int
		wantErr     bool
	}{
		{
			name:        "not found skips even with fail fast",
			err:         &registry.StatusError{Op: "list tags missing", StatusCode: http.StatusNotFound, Body: "not found"},
			wantSkipped: 1,
		},
		{
			name:       "forbidden fails",
			err:        &registry.StatusError{Op: "list tags alpha", StatusCode: http.StatusForbidden, Body: "denied"},
			wantFailed: 1,
			wantErr:    true,
		},
		{
			name:       "network error fails",
			err:        errors.New("connection reset"),
			wantFailed: 1,
			wantErr:    true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newFakeClient()
			f.catalog = []string{"alpha"}
			f.tagsErr["alpha"] = tt.err

			rep, err := Refresh(context.Background(), f, Options{TargetTag: "2.0.13", FailFast: true})
			if tt.wantErr && err == nil {
				t.Fatal("expected FailFast to return ListTags error")
			}
			if !tt.wantErr && err != nil {
				t.Fatalf("expected ListTags not-found to skip without error, got %v", err)
			}
			if rep.Skipped != tt.wantSkipped || rep.Failed != tt.wantFailed || rep.Refreshed != 0 {
				t.Fatalf("unexpected report: got %+v, want skipped=%d failed=%d refreshed=0", rep, tt.wantSkipped, tt.wantFailed)
			}
			if len(rep.Results) != 1 {
				t.Fatalf("expected one result, got %+v", rep.Results)
			}
			if tt.wantErr {
				for _, gotErr := range []error{err, rep.Results[0].Err} {
					if gotErr == nil || !strings.Contains(gotErr.Error(), "alpha") {
						t.Fatalf("expected ListTags error to include image name alpha, got %v", gotErr)
					}
				}
			}
			if rep.Results[0].Tag != "2.0.13" && tt.wantSkipped == 1 {
				t.Fatalf("expected skipped result tag to be target tag, got %+v", rep.Results[0])
			}
		})
	}
}

func TestRefresh_DigestMismatch_FailsClosed(t *testing.T) {
	t.Parallel()
	f := newFakeClient()
	f.catalog = []string{"alpha"}
	f.manifests["alpha/2.0.13"] = target("sha256:target")
	f.tags["alpha"] = []string{"2-latest"}
	f.putDigest = "sha256:WRONG"

	rep, err := Refresh(context.Background(), f, Options{TargetTag: "2.0.13"})
	if err != nil {
		t.Fatalf("Refresh returned fatal error: %v", err)
	}
	if rep.Failed != 1 || rep.Refreshed != 0 {
		t.Fatalf("expected 1 failed, got %+v", rep)
	}
	if rep.Results[len(rep.Results)-1].Err == nil {
		t.Fatal("expected digest-mismatch error recorded")
	}
}

func TestRefresh_PartialFailure_ContinueAndCollect(t *testing.T) {
	t.Parallel()
	f := newFakeClient()
	f.catalog = []string{"alpha"}
	f.manifests["alpha/2.0.13"] = target("sha256:target")
	f.tags["alpha"] = []string{"latest", "2-latest"}
	f.deleteErr = errors.New("boom") // every delete fails

	rep, err := Refresh(context.Background(), f, Options{TargetTag: "2.0.13"})
	if err != nil {
		t.Fatalf("Refresh returned fatal error: %v", err)
	}
	if rep.Failed != 2 {
		t.Fatalf("expected 2 failures collected, got %+v", rep)
	}
}

func TestRefresh_FailFast_Aborts(t *testing.T) {
	t.Parallel()
	f := newFakeClient()
	f.catalog = []string{"alpha"}
	f.manifests["alpha/2.0.13"] = target("sha256:target")
	f.tags["alpha"] = []string{"latest", "2-latest"}
	f.deleteErr = errors.New("boom")

	_, err := Refresh(context.Background(), f, Options{TargetTag: "2.0.13", FailFast: true})
	if err == nil {
		t.Fatal("expected fatal error with FailFast")
	}
}

func TestRefresh_DryRun_NoMutations(t *testing.T) {
	t.Parallel()
	f := newFakeClient()
	f.catalog = []string{"alpha"}
	f.manifests["alpha/2.0.13"] = target("sha256:target")
	f.tags["alpha"] = []string{"latest", "2-latest"}

	rep, err := Refresh(context.Background(), f, Options{TargetTag: "2.0.13", DryRun: true})
	if err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	if rep.Refreshed != 2 {
		t.Fatalf("expected 2 planned refreshes, got %+v", rep)
	}
	if len(f.deleted) != 0 || f.putCount != 0 {
		t.Errorf("dry-run must not mutate: deleted=%v puts=%d", f.deleted, f.putCount)
	}
}

func TestRefresh_DryRun_PreviewsCommands(t *testing.T) {
	t.Parallel()
	f := newFakeClient()
	f.catalog = []string{"alpha"}
	f.manifests["alpha/2.0.13"] = target("sha256:target")
	f.tags["alpha"] = []string{"latest", "2-latest"}

	pf := &previewFakeClient{fakeClient: f}
	rep, err := Refresh(context.Background(), pf, Options{TargetTag: "2.0.13", DryRun: true})
	if err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	if rep.Refreshed != 2 {
		t.Fatalf("expected 2 planned refreshes, got %+v", rep)
	}
	// One delete-preview + one put-preview per floating tag, no real mutations.
	if pf.deletePreviews != 2 || pf.putPreviews != 2 {
		t.Errorf("expected 2 delete + 2 put previews, got delete=%d put=%d", pf.deletePreviews, pf.putPreviews)
	}
	if len(f.deleted) != 0 || f.putCount != 0 {
		t.Errorf("dry-run must not mutate: deleted=%v puts=%d", f.deleted, f.putCount)
	}
}

func TestRefresh_PutRetrySucceeds(t *testing.T) {
	t.Parallel()
	f := newFakeClient()
	f.catalog = []string{"alpha"}
	f.manifests["alpha/2.0.13"] = target("sha256:target")
	f.tags["alpha"] = []string{"2-latest"}
	f.putErr = errors.New("transient")
	f.putErrOnce = true // first PUT fails, retry succeeds

	rep, err := Refresh(context.Background(), f, Options{TargetTag: "2.0.13"})
	if err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	if rep.Refreshed != 1 || rep.Failed != 0 {
		t.Fatalf("expected retry to succeed, got %+v", rep)
	}
	if f.putCount != 2 {
		t.Errorf("expected 2 PUT attempts, got %d", f.putCount)
	}
}

func TestRefresh_Idempotent(t *testing.T) {
	t.Parallel()
	f := newFakeClient()
	f.catalog = []string{"alpha"}
	f.manifests["alpha/2.0.13"] = target("sha256:target")
	f.tags["alpha"] = []string{"2-latest"}

	for i := 0; i < 2; i++ {
		rep, err := Refresh(context.Background(), f, Options{TargetTag: "2.0.13"})
		if err != nil {
			t.Fatalf("run %d: %v", i, err)
		}
		if rep.Failed != 0 || rep.Refreshed != 1 {
			t.Fatalf("run %d: expected stable result, got %+v", i, rep)
		}
	}
}

func TestRefresh_ExplicitImages_SkipsCatalog(t *testing.T) {
	t.Parallel()
	f := newFakeClient()
	f.catalogErr = errors.New("catalog should not be called")
	f.manifests["alpha/2.0.13"] = target("sha256:target")
	f.tags["alpha"] = []string{"2-latest"}

	rep, err := Refresh(context.Background(), f, Options{TargetTag: "2.0.13", Images: []string{"alpha"}})
	if err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	if rep.Refreshed != 1 {
		t.Fatalf("expected 1 refreshed, got %+v", rep)
	}
}

func TestRefresh_NoFloatingTags_SkipsTargetLookup(t *testing.T) {
	t.Parallel()
	f := newFakeClient()
	f.catalog = []string{"alpha"}
	f.tags["alpha"] = []string{"2.0.13", "1.2.3"}

	rep, err := Refresh(context.Background(), f, Options{TargetTag: "2.0.13"})
	if err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	if rep.Refreshed != 0 || rep.Failed != 0 || rep.Skipped != 0 {
		t.Fatalf("expected no-op refresh report, got %+v", rep)
	}
	if len(f.getCalls) != 0 {
		t.Fatalf("expected no target manifest lookup when no floating tags exist, got calls %v", f.getCalls)
	}
}

func TestRefresh_DefaultSkipsOldDigestLookup(t *testing.T) {
	t.Parallel()
	f := newFakeClient()
	f.catalog = []string{"alpha"}
	f.manifests["alpha/2.0.13"] = target("sha256:target")
	f.manifests["alpha/latest"] = target("sha256:old")
	f.tags["alpha"] = []string{"2.0.13", "latest"}

	rep, err := Refresh(context.Background(), f, Options{TargetTag: "2.0.13"})
	if err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	if rep.Refreshed != 1 || rep.Failed != 0 {
		t.Fatalf("expected one successful refresh, got %+v", rep)
	}
	if rep.Results[0].OldDigest != "" {
		t.Errorf("OldDigest = %q, want empty when capture is off", rep.Results[0].OldDigest)
	}
	// Only the target manifest is fetched; the pre-delete lookup is skipped.
	if len(f.getCalls) != 1 || f.getCalls[0] != "alpha/2.0.13" {
		t.Errorf("getCalls = %v, want only [alpha/2.0.13]", f.getCalls)
	}
}

// multiImageClient builds a fake with n images, each carrying one floating tag.
func multiImageClient(n int) (*fakeClient, []string) {
	f := newFakeClient()
	images := make([]string, n)
	for i := range images {
		img := fmt.Sprintf("img%02d", i)
		images[i] = img
		f.manifests[img+"/2.0.13"] = target("sha256:target")
		f.tags[img] = []string{"2.0.13", "latest"}
	}
	f.catalog = images
	return f, images
}

// TestRefresh_ParallelMatchesSerial is the core guarantee of processing images
// concurrently: the merged Report must be identical to the serial one,
// including the order of Results, regardless of completion order.
func TestRefresh_ParallelMatchesSerial(t *testing.T) {
	t.Parallel()

	const images = 12

	serialClient, _ := multiImageClient(images)
	serial, err := Refresh(context.Background(), serialClient,
		Options{TargetTag: "2.0.13", MaxParallelImages: 1})
	if err != nil {
		t.Fatalf("serial Refresh: %v", err)
	}

	parallelClient, _ := multiImageClient(images)
	parallel, err := Refresh(context.Background(), parallelClient,
		Options{TargetTag: "2.0.13", MaxParallelImages: 8})
	if err != nil {
		t.Fatalf("parallel Refresh: %v", err)
	}

	if serial.Refreshed != images || parallel.Refreshed != serial.Refreshed {
		t.Fatalf("Refreshed: serial=%d parallel=%d, want %d",
			serial.Refreshed, parallel.Refreshed, images)
	}
	if parallel.Failed != serial.Failed || parallel.Skipped != serial.Skipped {
		t.Errorf("counts differ: serial=%+v parallel=%+v", serial, parallel)
	}
	if len(parallel.Results) != len(serial.Results) {
		t.Fatalf("len(Results): serial=%d parallel=%d", len(serial.Results), len(parallel.Results))
	}
	// Report ordering is input-driven, not completion-driven.
	for i := range serial.Results {
		if parallel.Results[i] != serial.Results[i] {
			t.Errorf("Results[%d]: parallel=%+v, want %+v", i, parallel.Results[i], serial.Results[i])
		}
	}

	// Every image was actually acted on, once.
	sort.Strings(parallelClient.puts)
	sort.Strings(serialClient.puts)
	if len(parallelClient.puts) != images {
		t.Errorf("puts = %d, want %d", len(parallelClient.puts), images)
	}
	for i := range serialClient.puts {
		if parallelClient.puts[i] != serialClient.puts[i] {
			t.Errorf("puts[%d] = %q, want %q", i, parallelClient.puts[i], serialClient.puts[i])
		}
	}
}

// concurrencyBarrier returns a ListTags hook that blocks until want
// goroutines have arrived, together with a peak-overlap accessor. Because the
// pool also caps overlap at want, a run that completes proves peak == want
// exactly -- no sleeps, and a regression to serial execution fails loudly
// rather than passing vacuously.
func concurrencyBarrier(want int, timeout time.Duration) (hook func(string), peak func() int) {
	var mu sync.Mutex
	var inFlight, maxInFlight, arrived int

	gate := make(chan struct{})
	var once sync.Once
	open := func() { once.Do(func() { close(gate) }) }

	hook = func(string) {
		mu.Lock()
		inFlight++
		arrived++
		if inFlight > maxInFlight {
			maxInFlight = inFlight
		}
		reached := arrived >= want
		mu.Unlock()

		if reached {
			open()
		}
		select {
		case <-gate:
		case <-time.After(timeout):
			// Never reached `want` concurrent refreshes. Release everyone so
			// the run finishes and the peak assertion reports the shortfall.
			open()
		}

		mu.Lock()
		inFlight--
		mu.Unlock()
	}

	peak = func() int {
		mu.Lock()
		defer mu.Unlock()
		return maxInFlight
	}
	return hook, peak
}

func TestRefresh_RespectsParallelismBound(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		bound int
		want  int
	}{
		{name: "explicit bound of two", bound: 2, want: 2},
		{name: "serial when bound is one", bound: 1, want: 1},
		{name: "default applies when unset", bound: 0, want: defaultMaxParallelImages},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			f, _ := multiImageClient(16)
			hook, peak := concurrencyBarrier(tc.want, 5*time.Second)
			f.onListTags = hook

			rep, err := Refresh(context.Background(), f,
				Options{TargetTag: "2.0.13", MaxParallelImages: tc.bound})
			if err != nil {
				t.Fatalf("Refresh: %v", err)
			}
			if rep.Refreshed != 16 {
				t.Fatalf("Refreshed = %d, want 16", rep.Refreshed)
			}

			// Upper bound comes from the pool, lower bound from the barrier.
			if got := peak(); got != tc.want {
				t.Errorf("peak concurrency = %d, want exactly %d", got, tc.want)
			}
		})
	}
}

// errFailFastSentinel is the single distinguishable failure used to prove
// which error FailFast actually surfaces.
var errFailFastSentinel = errors.New("sentinel: target lookup refused")

func TestRefresh_FailFastReturnsTheFailingImagesError(t *testing.T) {
	t.Parallel()

	const (
		images  = 16
		failing = "img09"
	)

	f, _ := multiImageClient(images)
	// Exactly one image fails, so the assertion below pins *which* error is
	// returned rather than passing whichever slot happened to win a race.
	f.getErr[failing+"/2.0.13"] = errFailFastSentinel

	rep, err := Refresh(context.Background(), f,
		Options{TargetTag: "2.0.13", FailFast: true, MaxParallelImages: 4})

	if err == nil {
		t.Fatal("expected a FailFast error")
	}
	if !errors.Is(err, errFailFastSentinel) {
		t.Errorf("error = %v, want it to wrap errFailFastSentinel", err)
	}
	if rep.Failed != 1 {
		t.Errorf("Failed = %d, want exactly 1; halting must not manufacture failures", rep.Failed)
	}
	// Every image that did run succeeded: halting never corrupts a sibling.
	if rep.Refreshed+rep.Failed != len(rep.Results) {
		t.Errorf("accounting mismatch: refreshed=%d failed=%d results=%d",
			rep.Refreshed, rep.Failed, len(rep.Results))
	}
}

// TestRefreshPool_FailFastStopsStartingNewImages pins the half of FailFast
// that a zero-latency fake cannot otherwise show: once an image fails, the
// pool must stop pulling further images off the queue.
//
// It drives a refreshPool directly rather than going through Refresh so it can
// gate on the pool's own halt signal. Synchronizing on the failing image
// merely *entering* ListTags would be a race: the halt only lands once
// ListTags has returned the error and the worker has called halt, and in that
// window a sibling worker can legitimately drain several zero-latency images,
// failing the bound below against a correct implementation.
func TestRefreshPool_FailFastStopsStartingNewImages(t *testing.T) {
	t.Parallel()

	const (
		images  = 16
		workers = 2
		failing = "img00"
	)

	f, names := multiImageClient(images)
	f.tagsErr[failing] = errFailFastSentinel

	opts := Options{TargetTag: "2.0.13", FailFast: true, MaxParallelImages: workers}
	p := newRefreshPool(f, names, opts)

	// Hold every non-failing image until the run has actually halted. A
	// sibling may therefore only complete if it was already in flight at the
	// halt; anything the pool starts afterwards is a regression.
	f.onListTags = func(image string) {
		if image == failing {
			return
		}
		select {
		case <-p.stop:
		case <-time.After(5 * time.Second):
			t.Errorf("timed out waiting for the pool to halt after %s failed", failing)
		}
	}

	p.run(context.Background())
	rep, err := mergeSlots(p.slots, opts)

	if err == nil || !errors.Is(err, errFailFastSentinel) {
		t.Fatalf("error = %v, want it to wrap errFailFastSentinel", err)
	}
	// Only the images already in flight when the halt fired may have run.
	if rep.Refreshed > workers-1 {
		t.Errorf("Refreshed = %d; expected at most %d images in flight to complete",
			rep.Refreshed, workers-1)
	}
	if rep.Failed != 1 {
		t.Errorf("Failed = %d, want exactly 1", rep.Failed)
	}
}

// TestRefreshPoolWorker_DoesNotStartAnImageAfterTheHalt covers the other half
// of "start no further images": a worker that is handed an index *after* the
// run has halted must drop it rather than refresh it. The feeder's own stop
// select normally keeps such an index from ever being handed out, so this
// drives the worker directly, feeding it by hand once the halt is observable.
func TestRefreshPoolWorker_DoesNotStartAnImageAfterTheHalt(t *testing.T) {
	t.Parallel()

	const (
		failing = "img00"
		unread  = "img01"
	)

	f, names := multiImageClient(2)
	f.tagsErr[failing] = errFailFastSentinel

	var mu sync.Mutex
	var listed []string
	f.onListTags = func(image string) {
		mu.Lock()
		listed = append(listed, image)
		mu.Unlock()
	}

	p := newRefreshPool(f, names, Options{TargetTag: "2.0.13", FailFast: true, MaxParallelImages: 2})

	var wg sync.WaitGroup
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			p.worker(context.Background())
		}()
	}

	p.work <- 0
	select {
	case <-p.stop:
	case <-time.After(5 * time.Second):
		close(p.work)
		wg.Wait()
		t.Fatalf("pool never halted after %s failed", failing)
	}

	// The remaining worker is parked in its receive, so this send lands. It
	// must be discarded by the pre-start stop check, not refreshed.
	p.work <- 1
	close(p.work)
	wg.Wait()

	mu.Lock()
	defer mu.Unlock()
	if slices.Contains(listed, unread) {
		t.Errorf("%s was refreshed after the halt (listed=%v); a halted pool must start no further images",
			unread, listed)
	}
}

// TestRefresh_FailFastDoesNotAbandonAnImageMidRefresh is the regression test
// for the destructive shape of FailFast: halting the run must not cancel the
// context that a sibling image is using, because that image may sit between
// DeleteTag and the PutManifest that restores the tag. Cancelling there leaves
// a floating tag deleted with nothing pointing at it.
func TestRefresh_FailFastDoesNotAbandonAnImageMidRefresh(t *testing.T) {
	t.Parallel()

	const (
		held    = "img00"
		failing = "img01"
	)

	f, _ := multiImageClient(2)
	f.getErr[failing+"/2.0.13"] = errFailFastSentinel

	failed := make(chan struct{})
	var once sync.Once
	f.onListTags = func(image string) {
		if image != failing {
			return
		}
		// Signal from the failing image's own goroutine, just before it
		// discovers the failure that triggers the halt.
		once.Do(func() { close(failed) })
	}

	// Park the held image inside the delete -> re-PUT window until the other
	// image has failed and the run has had time to halt.
	f.onDeleteTag = func(image, _ string) {
		if image != held {
			return
		}
		select {
		case <-failed:
		case <-time.After(5 * time.Second):
			t.Errorf("timed out waiting for %s to fail", failing)
			return
		}
		time.Sleep(50 * time.Millisecond)
	}

	rep, err := Refresh(context.Background(), f,
		Options{TargetTag: "2.0.13", FailFast: true, MaxParallelImages: 2})

	if err == nil || !errors.Is(err, errFailFastSentinel) {
		t.Fatalf("error = %v, want it to wrap errFailFastSentinel", err)
	}

	// The held image was deleted; it must also have been re-PUT.
	if !slices.Contains(f.deleted, held+"/latest") {
		t.Fatalf("expected %s/latest to have been deleted, got %v", held, f.deleted)
	}
	if !slices.Contains(f.puts, held+"/latest") {
		t.Errorf("%s/latest was deleted but never restored (puts=%v); halting the run must not "+
			"cancel an image already in flight", held, f.puts)
	}
	if rep.Failed != 1 {
		t.Errorf("Failed = %d, want exactly 1", rep.Failed)
	}
}

func TestRefresh_NoImagesReturnsEmptyReport(t *testing.T) {
	t.Parallel()
	f := newFakeClient()
	f.catalog = nil

	rep, err := Refresh(context.Background(), f, Options{TargetTag: "2.0.13"})
	if err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	if len(rep.Results) != 0 || rep.Refreshed != 0 || rep.Failed != 0 || rep.Skipped != 0 {
		t.Errorf("expected an empty report, got %+v", rep)
	}
}

// TestRefresh_DryRunEmitsPreviewsSeriallyAndInOrder pins dry runs to the
// serial path. A CommandPreviewer emits the delete and the re-PUT as two
// separate calls that only make sense adjacent and in order, and the interface
// promises no thread safety, so concurrent images could interleave one pair
// with another. Dry runs do no registry I/O, so there is nothing to gain by
// risking it. Run under -race, this also fails if the previews slice is ever
// appended to concurrently.
func TestRefresh_DryRunEmitsPreviewsSeriallyAndInOrder(t *testing.T) {
	t.Parallel()

	const images = 12

	f, names := multiImageClient(images)
	p := &previewFakeClient{fakeClient: f}

	rep, err := Refresh(context.Background(), p,
		Options{TargetTag: "2.0.13", DryRun: true, MaxParallelImages: 8})
	if err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	if rep.Refreshed != images {
		t.Fatalf("Refreshed = %d, want %d", rep.Refreshed, images)
	}

	want := make([]string, 0, images*2)
	for _, name := range names {
		want = append(want, "delete "+name+"/latest", "put "+name+"/latest")
	}
	if !slices.Equal(p.previews, want) {
		t.Errorf("preview emission order:\ngot  %v\nwant %v", p.previews, want)
	}

	// A dry run must not touch the registry.
	if len(f.deleted) != 0 || len(f.puts) != 0 {
		t.Errorf("dry run mutated the registry: deleted=%v puts=%v", f.deleted, f.puts)
	}
}

// stubEvictor records eviction calls and optionally fails.
type stubEvictor struct {
	calls []string
	err   error
}

func (s *stubEvictor) Evict(_ context.Context, image, tag string) error {
	s.calls = append(s.calls, image+"/"+tag)
	return s.err
}

func TestRefresh_EvictorInvokedOnSuccess(t *testing.T) {
	t.Parallel()
	f := newFakeClient()
	f.catalog = []string{"alpha"}
	f.manifests["alpha/2.0.13"] = target("sha256:target")
	f.tags["alpha"] = []string{"2-latest"}
	ev := &stubEvictor{}

	rep, err := Refresh(context.Background(), f, Options{TargetTag: "2.0.13", Evictor: ev})
	if err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	if rep.Refreshed != 1 || len(ev.calls) != 1 || ev.calls[0] != "alpha/2-latest" {
		t.Fatalf("expected evictor called once for alpha/2-latest, got rep=%+v calls=%v", rep, ev.calls)
	}
}

func TestRefresh_EvictorFailure_FailsClosed(t *testing.T) {
	t.Parallel()
	f := newFakeClient()
	f.catalog = []string{"alpha"}
	f.manifests["alpha/2.0.13"] = target("sha256:target")
	f.tags["alpha"] = []string{"2-latest"}
	ev := &stubEvictor{err: errors.New("evict boom")}

	rep, err := Refresh(context.Background(), f, Options{TargetTag: "2.0.13", Evictor: ev})
	if err != nil {
		t.Fatalf("Refresh fatal: %v", err)
	}
	if rep.Failed != 1 {
		t.Fatalf("expected evictor failure to fail the tag, got %+v", rep)
	}
}

func TestRefresh_CatalogError_Fatal(t *testing.T) {
	t.Parallel()
	f := newFakeClient()
	f.catalogErr = errors.New("nope")
	if _, err := Refresh(context.Background(), f, Options{TargetTag: "2.0.13"}); err == nil {
		t.Fatal("expected fatal error when catalog fails")
	}
}
