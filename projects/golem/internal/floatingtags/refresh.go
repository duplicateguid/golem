package floatingtags

import (
	"context"
	"fmt"
	"regexp"
	"sync"

	"github.com/duplicateguid/golem/projects/golem/internal/registry"
)

// defaultMaxParallelImages bounds how many images Refresh processes at once.
// The work is network-bound rather than CPU-bound, so the default is set above
// a typical core count; it is deliberately modest to stay friendly to the
// registry.
const defaultMaxParallelImages = 8

// RegistryClient is the subset of registry.Client used by Refresh. Declaring
// it here lets tests substitute a fake without a live registry.
type RegistryClient interface {
	Catalog(ctx context.Context) ([]string, error)
	ListTags(ctx context.Context, image string) ([]string, error)
	GetManifest(ctx context.Context, image, ref string) (registry.Manifest, error)
	PutManifest(ctx context.Context, image, tag string, m registry.Manifest) (string, error)
	DeleteTag(ctx context.Context, image, tag string) error
}

// CacheEvictor is an optional extension point for evicting a stale tag from a
// caching layer (e.g. an Artifactory virtual/remote repo or CDN) after the
// authoritative tag has been refreshed. The default is no eviction.
type CacheEvictor interface {
	Evict(ctx context.Context, image, tag string) error
}

// Options configures a Refresh run.
type Options struct {
	// TargetTag is the immutable source tag whose manifest floating tags are
	// re-pointed to. The CLI defaults this to the immutable tag actually pushed:
	// the full resolved version (VersionResult.VersionTag, from the semver plugin's
	// repo-version), e.g. "2.0.13" for releases or "2.0.13-dev.5" for
	// prereleases.
	TargetTag string
	// TagPattern selects floating tags. Nil uses DefaultTagPattern.
	TagPattern *regexp.Regexp
	// Images optionally restricts the run to these image names. Empty means
	// discover all images via the registry catalog.
	Images []string
	// FailFast aborts on the first failing tag instead of collecting all.
	FailFast bool
	// DryRun reports the planned actions without mutating the registry.
	DryRun bool
	// CaptureOldDigest records each floating tag's pre-delete digest in
	// TagResult.OldDigest. It costs one extra registry GET per floating tag,
	// so it is opt-in: nothing in golem reads OldDigest today, and the lookup
	// is purely informational.
	CaptureOldDigest bool
	// MaxParallelImages caps how many images are refreshed concurrently.
	// Zero or negative selects defaultMaxParallelImages; 1 forces the fully
	// serial behaviour.
	MaxParallelImages int
	// Evictor, when set, is invoked after each successful tag refresh. It may
	// be called concurrently from several image refreshes at once, so an
	// implementation must be goroutine-safe.
	Evictor CacheEvictor
}

// parallelism returns the effective image concurrency for this run.
func (o Options) parallelism() int {
	if o.MaxParallelImages > 0 {
		return o.MaxParallelImages
	}
	return defaultMaxParallelImages
}

func (o Options) pattern() *regexp.Regexp {
	if o.TagPattern != nil {
		return o.TagPattern
	}
	return defaultTagPatternRe
}

// TagResult records the outcome for a single (image, tag).
type TagResult struct {
	Image     string
	Tag       string
	OldDigest string
	NewDigest string
	Skipped   bool
	Err       error
}

// Report aggregates the outcome of a Refresh run.
type Report struct {
	Results   []TagResult
	Refreshed int // floating tags successfully re-pointed (or planned, in dry-run)
	Skipped   int // images skipped (no target manifest present)
	Failed    int // tag operations that errored
}

func (r *Report) add(res TagResult) {
	r.Results = append(r.Results, res)
}

// Refresh re-points every floating tag of every selected image to the target
// manifest. It returns a Report; callers should treat Report.Failed > 0 as a
// non-zero exit condition. A non-nil error is only returned for a fatal,
// run-aborting condition (catalog failure, or any failure when FailFast).
//
// Images are refreshed concurrently, bounded by Options.MaxParallelImages,
// because each image's tags are independent and the work is dominated by
// registry round trips. Each image writes into its own Report slot and the
// slots are merged in input order afterwards, so for a run that completes,
// the returned Report is identical to the serial version regardless of
// completion order.
//
// FailFast is the one case where the Report is deliberately partial: it stops
// further images from starting, so which images are represented depends on
// timing. It never abandons an image already in flight -- see refreshParallel.
func Refresh(ctx context.Context, c RegistryClient, o Options) (Report, error) {
	images := o.Images
	if len(images) == 0 {
		var err error
		images, err = c.Catalog(ctx)
		if err != nil {
			return Report{}, fmt.Errorf("listing images: %w", err)
		}
	}

	if len(images) == 0 {
		return Report{}, nil
	}

	// A single image needs no pool; skip the goroutine and channel overhead.
	//
	// Dry runs stay serial too. They perform no registry I/O, so there is no
	// latency for concurrency to hide, while a CommandPreviewer emits the
	// delete and the re-PUT as two separate calls that are only meaningful
	// adjacent and in order. The interface promises no thread safety, so
	// running images concurrently could interleave one image's pair with
	// another's for no gain.
	if len(images) == 1 || o.parallelism() == 1 || o.DryRun {
		return refreshSerial(ctx, c, images, o)
	}

	return refreshParallel(ctx, c, images, o)
}

// refreshSerial preserves the original one-image-at-a-time behaviour.
func refreshSerial(ctx context.Context, c RegistryClient, images []string, o Options) (Report, error) {
	var rep Report
	for _, image := range images {
		if err := refreshImage(ctx, c, image, o, &rep); err != nil && o.FailFast {
			return rep, err
		}
	}
	return rep, nil
}

// imageSlot holds one image's independently-accumulated outcome, so concurrent
// refreshes never share a Report.
type imageSlot struct {
	rep Report
	err error
}

// refreshPool owns the state one parallel refresh shares between its feeder
// and its workers: the image list, the options, the per-image slots, and the
// work and halt channels. Holding it in one value keeps each worker's
// signature to a receiver and a context instead of threading every field
// through as a separate argument.
type refreshPool struct {
	client RegistryClient
	images []string
	opts   Options
	slots  []imageSlot
	work   chan int

	// stop is the FailFast signal, and it deliberately does not cancel ctx.
	// A sibling image may be sitting between DeleteTag and the PutManifest
	// that restores the tag; cancelling the context those calls share would
	// abort that re-PUT and leave the floating tag deleted with nothing
	// pointing at it -- the exact hazard putWithRetry exists to prevent.
	// Halting therefore means "start no further images", never "abandon work
	// already in flight".
	stop     chan struct{}
	stopOnce sync.Once
}

func newRefreshPool(c RegistryClient, images []string, o Options) *refreshPool {
	return &refreshPool{
		client: c,
		images: images,
		opts:   o,
		slots:  make([]imageSlot, len(images)),
		work:   make(chan int),
		stop:   make(chan struct{}),
	}
}

// halt stops further images from starting. It is safe to call from several
// workers at once and from a worker that has already halted the run.
func (p *refreshPool) halt() {
	p.stopOnce.Do(func() { close(p.stop) })
}

// refreshParallel refreshes images through a fixed pool of workers, then
// merges the per-image reports in input order.
//
// The pool is sized by Options.MaxParallelImages rather than spawning one
// goroutine per image, because the image list is unbounded on the discovery
// path: Refresh falls back to the registry catalog, which can hold thousands
// of repositories.
func refreshParallel(ctx context.Context, c RegistryClient, images []string, o Options) (Report, error) {
	p := newRefreshPool(c, images, o)
	p.run(ctx)
	return mergeSlots(p.slots, o)
}

// run starts the worker pool, feeds it every image index, and waits for the
// workers to drain. It is separate from refreshParallel so a test can drive a
// pool it constructed itself and observe the halt signal directly.
func (p *refreshPool) run(ctx context.Context) {
	var wg sync.WaitGroup
	for range min(p.opts.parallelism(), len(p.images)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			p.worker(ctx)
		}()
	}

	p.feed()
	wg.Wait()
}

// worker refreshes images pulled from the work channel until it is drained or
// the run is halted. Each index addresses a distinct slot, so workers never
// share a Report.
func (p *refreshPool) worker(ctx context.Context) {
	for idx := range p.work {
		select {
		case <-p.stop:
			return
		default:
		}

		p.slots[idx].err = refreshImage(ctx, p.client, p.images[idx], p.opts, &p.slots[idx].rep)
		if p.slots[idx].err != nil && p.opts.FailFast {
			p.halt()
			return
		}
	}
}

// feed hands out image indices until they run out or the run is halted.
// Selecting on stop is what keeps this deadlock-free: without it, a feeder
// could block on a send after every worker had already exited.
func (p *refreshPool) feed() {
	defer close(p.work)
	for i := range p.images {
		select {
		case p.work <- i:
		case <-p.stop:
			return
		}
	}
}

// mergeSlots folds per-image reports into a single Report, preserving the
// order of the input image list.
func mergeSlots(slots []imageSlot, o Options) (Report, error) {
	var rep Report
	var firstErr error
	for _, s := range slots {
		rep.Results = append(rep.Results, s.rep.Results...)
		rep.Refreshed += s.rep.Refreshed
		rep.Skipped += s.rep.Skipped
		rep.Failed += s.rep.Failed
		if s.err != nil && firstErr == nil {
			firstErr = s.err
		}
	}
	if firstErr != nil && o.FailFast {
		return rep, firstErr
	}
	return rep, nil
}

// refreshImage captures the image's target manifest and refreshes its floating
// tags. When the image has no floating tags to refresh and the target tag is
// already present, it returns nil immediately without a target-manifest lookup.
// Otherwise a 404 from listing tags or target lookup (target tag absent, for
// example a legacy repo without the current version) is a skip; any other
// listing or target lookup error, such as 401/403 or a network error, is a
// failure. The returned error is non-nil when a target lookup or tag op failed
// (used only to honor FailFast).
func refreshImage(ctx context.Context, c RegistryClient, image string, o Options, rep *Report) error {
	tags, err := c.ListTags(ctx, image)
	if err != nil {
		return recordListTagsError(image, o.TargetTag, err, rep)
	}
	floatingTags := FilterFloating(o.pattern(), tags, o.TargetTag)
	if len(floatingTags) == 0 && containsTag(tags, o.TargetTag) {
		return nil
	}

	target, err := c.GetManifest(ctx, image, o.TargetTag)
	if err != nil {
		return recordTargetManifestError(image, o.TargetTag, err, rep)
	}

	var firstErr error
	for _, tag := range floatingTags {
		res := refreshTag(ctx, c, image, tag, target, o)
		rep.add(res)
		if res.Err != nil {
			rep.Failed++
			if firstErr == nil {
				firstErr = res.Err
			}
			if o.FailFast {
				return res.Err
			}
			continue
		}
		rep.Refreshed++
	}
	return firstErr
}

func recordListTagsError(image, tag string, err error, rep *Report) error {
	if registry.IsNotFound(err) {
		rep.add(TagResult{Image: image, Tag: tag, Skipped: true, Err: err})
		rep.Skipped++
		return nil
	}
	res := TagResult{Image: image, Err: fmt.Errorf("listing tags for %s: %w", image, err)}
	rep.add(res)
	rep.Failed++
	return res.Err
}

func recordTargetManifestError(image, tag string, err error, rep *Report) error {
	if registry.IsNotFound(err) {
		rep.add(TagResult{Image: image, Tag: tag, Skipped: true, Err: err})
		rep.Skipped++
		return nil
	}
	res := TagResult{Image: image, Tag: tag, Err: fmt.Errorf("get target manifest %s:%s: %w", image, tag, err)}
	rep.add(res)
	rep.Failed++
	return res.Err
}

// refreshTag deletes a single floating tag and re-PUTs the target manifest,
// failing closed if the resulting digest does not match the target.
func refreshTag(ctx context.Context, c RegistryClient, image, tag string, target registry.Manifest, o Options) TagResult {
	res := TagResult{Image: image, Tag: tag, NewDigest: target.Digest}
	if o.DryRun {
		if p, ok := c.(registry.CommandPreviewer); ok {
			p.PreviewDeleteTag(image, tag)
			p.PreviewPutManifest(image, tag, target)
		}
		return res
	}

	if o.CaptureOldDigest {
		res.OldDigest = bestEffortDigest(ctx, c, image, tag)
	}

	if err := c.DeleteTag(ctx, image, tag); err != nil {
		res.Err = fmt.Errorf("delete %s:%s: %w", image, tag, err)
		return res
	}

	digest, err := putWithRetry(ctx, c, image, tag, target)
	if err != nil {
		res.Err = err
		return res
	}
	if digest != target.Digest {
		res.Err = fmt.Errorf("digest mismatch after re-PUT of %s:%s: got %s, want %s", image, tag, digest, target.Digest)
		return res
	}
	res.NewDigest = digest

	if o.Evictor != nil {
		if err := o.Evictor.Evict(ctx, image, tag); err != nil {
			res.Err = fmt.Errorf("cache evict %s:%s: %w", image, tag, err)
		}
	}
	return res
}

// putWithRetry re-PUTs the manifest, retrying once. Because the tag was just
// deleted, a transient PUT failure must not be allowed to leave it missing.
func putWithRetry(ctx context.Context, c RegistryClient, image, tag string, m registry.Manifest) (string, error) {
	digest, err := c.PutManifest(ctx, image, tag, m)
	if err == nil {
		return digest, nil
	}
	digest, retryErr := c.PutManifest(ctx, image, tag, m)
	if retryErr != nil {
		return "", fmt.Errorf("re-PUT of %s:%s failed (tag may be temporarily missing): %w", image, tag, retryErr)
	}
	return digest, nil
}

// bestEffortDigest returns the current digest of image:ref, or "" on error.
func bestEffortDigest(ctx context.Context, c RegistryClient, image, ref string) string {
	m, err := c.GetManifest(ctx, image, ref)
	if err != nil {
		return ""
	}
	return m.Digest
}

func containsTag(tags []string, target string) bool {
	for _, tag := range tags {
		if tag == target {
			return true
		}
	}
	return false
}
