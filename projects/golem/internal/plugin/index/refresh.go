package index

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/duplicateguid/golem/projects/golem/internal/plugin/descriptor"
)

// Refresh limits (§1.8.4, §3.5).
const maxConcurrentRefresh = 4

var (
	// CLIVersion is the running gol's version. The core track keeps the
	// release tagged with it (§3.1); the command layer sets it.
	CLIVersion string

	// ErrGHMissing: gh is not on PATH. Every repo fails with it; callers
	// report it once (§3.5).
	ErrGHMissing = errors.New("gh is not on PATH")
	// ErrNotIndexed: a repo named for refresh is not in the index.
	ErrNotIndexed = errors.New("repo is not in the plugin index")
)

// RefreshResult is the outcome for one repo.
type RefreshResult struct {
	Repo    string
	Skipped bool  // --if-stale and the entry was fresh
	Err     error // nil on success
}

// Refresh refreshes repos (every indexed repo when empty) concurrently, at
// most four at once, each independently (§3.3, §3.5). With ifStale, fresh
// entries are skipped. A failure is recorded in that repo's entry, which
// keeps its last good data (§3.4). Once ctx is cancelled no further repo is
// started, and nothing is recorded as failed.
func Refresh(ctx context.Context, ix *Index, c *Cache, repos []string, ifStale bool) []RefreshResult {
	targets := refreshTargets(ix, repos)
	results := make([]RefreshResult, len(targets))
	var ghErr error
	if _, err := lookPathFn(ghCommand); err != nil {
		ghErr = ErrGHMissing
	}
	sem := make(chan struct{}, maxConcurrentRefresh)
	var wg sync.WaitGroup
	for i, t := range targets {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			results[i] = c.refreshOne(ctx, t, ifStale, ghErr)
		}()
	}
	wg.Wait()
	return results
}

type refreshTarget struct {
	name  string
	entry RepoEntry
	err   error
}

func refreshTargets(ix *Index, repos []string) []refreshTarget {
	if len(repos) == 0 {
		var out []refreshTarget
		for _, e := range ix.Repos() {
			out = append(out, refreshTarget{name: e.Repo, entry: e})
		}
		return out
	}
	seen := map[string]bool{}
	var out []refreshTarget
	for _, r := range repos {
		if seen[repoKey(r)] {
			continue
		}
		seen[repoKey(r)] = true
		out = append(out, lookupTarget(ix, r))
	}
	return out
}

func lookupTarget(ix *Index, repo string) refreshTarget {
	if err := validateRepoName(repo); err != nil {
		return refreshTarget{name: repo, err: err}
	}
	e, ok := ix.Repo(repo)
	if !ok {
		return refreshTarget{name: repo, err: fmt.Errorf("%w: %s", ErrNotIndexed, repo)}
	}
	return refreshTarget{name: e.Repo, entry: e}
}

func (c *Cache) refreshOne(ctx context.Context, t refreshTarget, ifStale bool, ghErr error) RefreshResult {
	res := RefreshResult{Repo: t.name, Err: t.err}
	if t.err != nil {
		return res
	}
	if res.Err = ctx.Err(); res.Err != nil {
		return res
	}
	if ifStale && !c.Stale(t.entry.Repo) {
		res.Skipped = true
		return res
	}
	if ghErr != nil {
		res.Err = c.recordFailure(t.entry, ghErr)
		return res
	}
	cr, err := fetchRepo(ctx, t.entry, c.now())
	if err != nil {
		if res.Err = ctx.Err(); res.Err != nil {
			return res // interrupted, not a failure of the repo
		}
		res.Err = c.recordFailure(t.entry, err)
		return res
	}
	if err := c.write(cr); err != nil {
		res.Err = err
	}
	return res
}

// recordFailure marks repo's entry failed, keeping its last good data, and
// returns cause (joined with any write error).
func (c *Cache) recordFailure(e RepoEntry, cause error) error {
	// Read under the lock, so a concurrent refresh's data is not undone.
	unlock, err := c.lock()
	if err != nil {
		return errors.Join(cause, err)
	}
	defer unlock()
	cr, ok := c.Repo(e.Repo)
	if !ok {
		cr = &CachedRepo{Schema: CacheSchema, Repo: e.Repo, Track: e.Track}
	}
	cr.Status = StatusError
	cr.Error = stripControl(oneLine(cause.Error()))
	cr.LastAttemptAt = c.now().UTC().Format(time.RFC3339)
	if err := c.writeLocked(cr); err != nil {
		return errors.Join(cause, err)
	}
	return cause
}

// fetcher gathers one repo's data.
type fetcher struct {
	ctx      context.Context
	entry    RepoEntry
	releases []ghRelease // newest first, as GitHub lists them
	descs    map[string]*descriptor.Repo
}

func fetchRepo(ctx context.Context, e RepoEntry, now time.Time) (*CachedRepo, error) {
	out, err := runGHFn(ctx, "api", "repos/"+e.Repo+"/releases?per_page=100", "--jq", ".[] | "+releaseJQ)
	if err != nil {
		return nil, err
	}
	rels, err := parseReleases(out)
	if err != nil {
		return nil, err
	}
	f := &fetcher{ctx: ctx, entry: e, releases: rels, descs: map[string]*descriptor.Repo{}}
	var plugins []CachedPlugin
	var described bool
	if e.Track == TrackCore {
		plugins, described, err = f.core()
	} else {
		plugins, described, err = f.own()
	}
	if err != nil {
		return nil, err
	}
	stamp := now.UTC().Format(time.RFC3339)
	return &CachedRepo{
		Schema: CacheSchema, Repo: e.Repo, Track: e.Track, FetchedAt: stamp, LastAttemptAt: stamp,
		Status: StatusOK, Described: described, Plugins: plugins, GolVersion: CLIVersion,
	}, nil
}
