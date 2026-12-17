package index

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

const fixedNow = "2026-12-17T09:12:44Z"

func testNow(t *testing.T) time.Time {
	t.Helper()
	at, err := time.Parse(time.RFC3339, fixedNow)
	if err != nil {
		t.Fatal(err)
	}
	return at
}

func newTestCache(t *testing.T) *Cache {
	t.Helper()
	c := OpenCache(t.TempDir())
	now := testNow(t)
	c.now = func() time.Time { return now }
	return c
}

func TestCacheFileName(t *testing.T) {
	c := OpenCache("/cfg")
	tests := []struct {
		repo, want string
		ok         bool
	}{
		{coreRepo, "duplicateguid__golem.json", true},
		{"Acme/Alpha.Go", "acme__alpha.go.json", true},
		{"../etc", "", false},
		{"acme/..", "", false},
		{"acme/a/b", "", false},
		{"-x/y", "", false},
		{"", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.repo, func(t *testing.T) {
			got, err := c.cacheFile(tt.repo)
			if (err == nil) != tt.ok {
				t.Fatalf("err = %v, want ok %v", err, tt.ok)
			}
			if tt.ok && got != filepath.Join("/cfg", FetchedManagerSubdir, tt.want) {
				t.Fatalf("got %s", got)
			}
		})
	}
}

func TestCacheWriteAndReadCaseInsensitive(t *testing.T) {
	c := newTestCache(t)
	cr := &CachedRepo{Schema: CacheSchema, Repo: "Acme/Alpha", Track: TrackOwn, Status: StatusOK,
		FetchedAt: fixedNow, Plugins: []CachedPlugin{{Name: "one"}, {Name: "two"}}}
	if err := c.write(cr); err != nil {
		t.Fatal(err)
	}
	got, ok := c.Repo("acme/alpha")
	if !ok || got.Repo != "Acme/Alpha" {
		t.Fatalf("Repo = %+v, %v", got, ok)
	}
	names, ok := c.Offers("ACME/ALPHA")
	if !ok || !slices.Equal(names, []string{"one", "two"}) {
		t.Fatalf("Offers = %v, %v", names, ok)
	}
	entries, err := os.ReadDir(c.Dir())
	if err != nil {
		t.Fatal(err)
	}
	var files []string
	for _, e := range entries {
		files = append(files, e.Name())
	}
	if !slices.Equal(files, []string{cacheLockName, "acme__alpha.json"}) {
		t.Fatalf("cache dir holds %v; a temp file was left or the name is wrong", files)
	}
}

func TestCacheRepoRejectsBadFiles(t *testing.T) {
	tests := []struct{ name, body string }{
		{"corrupt", "{"},
		{"wrong schema", `{"schema": 2, "repo": "acme/alpha"}`},
		{"foreign repo", `{"schema": 1, "repo": "acme/beta"}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := newTestCache(t)
			write(t, filepath.Join(c.Dir(), "acme__alpha.json"), tt.body)
			if _, ok := c.Repo(acmeA); ok {
				t.Fatal("bad file read as an entry")
			}
			if !c.Stale(acmeA) {
				t.Fatal("a bad entry must be stale")
			}
		})
	}
	if _, ok := newTestCache(t).Repo("../x"); ok {
		t.Fatal("invalid repo name read")
	}
}

func TestOffersAnswersFromLastGoodData(t *testing.T) {
	tests := []struct {
		name, status, fetchedAt string
		want                    bool
	}{
		{"fetched", StatusOK, fixedNow, true},
		{"failed after a good fetch", StatusError, fixedNow, true},
		{"never fetched successfully", StatusError, "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := newTestCache(t)
			if err := c.write(&CachedRepo{Schema: CacheSchema, Repo: acmeA, Status: tt.status,
				FetchedAt: tt.fetchedAt, Plugins: []CachedPlugin{{Name: "one"}}}); err != nil {
				t.Fatal(err)
			}
			names, ok := c.Offers(acmeA)
			if ok != tt.want || (tt.want && !slices.Equal(names, []string{"one"})) {
				t.Fatalf("Offers = %v, %v", names, ok)
			}
		})
	}
	if _, ok := newTestCache(t).Offers(acmeB); ok {
		t.Fatal("a missing entry must not answer Offers")
	}
}

func TestCoreEntryStaleAfterUpgrade(t *testing.T) {
	orig := CLIVersion
	t.Cleanup(func() { CLIVersion = orig })
	now := testNow(t)
	tests := []struct {
		name       string
		track      Track
		fetchedBy  string
		running    string
		status     string
		want       bool
		wantBefore bool
	}{
		{"fetched by the running gol", TrackCore, "v1.5.0", "v1.5.0", StatusOK, false, false},
		{"source build fetched by itself", TrackCore, "dev", "dev", StatusOK, false, false},
		{"upgraded", TrackCore, "v1.5.0", "v1.6.0", StatusOK, true, false},
		{"upgraded and the refresh failed", TrackCore, "v1.5.0", "v1.6.0", StatusError, true, true},
		{"written before golVersion was recorded", TrackCore, "", "v1.5.0", StatusOK, true, false},
		{"own track ignores the gol version", TrackOwn, "v1.5.0", "v1.6.0", StatusError, false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			CLIVersion = tt.running
			cr := &CachedRepo{Track: tt.track, FetchedAt: fixedNow, GolVersion: tt.fetchedBy, Status: tt.status}
			if got := cr.Stale(now); got != tt.want {
				t.Fatalf("Stale = %v, want %v", got, tt.want)
			}
			if got := cr.FromBeforeUpgrade(); got != tt.wantBefore {
				t.Fatalf("FromBeforeUpgrade = %v, want %v", got, tt.wantBefore)
			}
		})
	}
	if (*CachedRepo)(nil).FromBeforeUpgrade() {
		t.Fatal("no entry is not data from before an upgrade")
	}
}

// TestCoreRefreshOncePerGolVersion: a source build ahead of its release, and
// an upgrade, each refresh a core-track entry once and then find it fresh.
func TestCoreRefreshOncePerGolVersion(t *testing.T) {
	f := installFake(t, map[string]fakeResp{
		fmt.Sprintf(releasesList, coreRepo): {out: lines(rel("v1.5.0", false, "golem-plugin-cluster-linux-amd64.tar.gz"))},
		fmt.Sprintf(rootFetch, coreRepo):    {err: fmt.Errorf("%w: HTTP 404", errNotFound)},
	})
	ix, dir := loadIndex(t, "")
	c := OpenCache(dir)
	now := testNow(t)
	c.now = func() time.Time { return now }
	refreshes := func() int {
		before := len(f.calls)
		res := Refresh(context.Background(), ix, c, []string{coreRepo}, true)
		if res[0].Err != nil {
			t.Fatal(res[0].Err)
		}
		return len(f.calls) - before
	}
	for _, version := range []string{"v1.6.0-dev", "v1.6.0"} { // no release carries either
		CLIVersion = version
		if refreshes() == 0 {
			t.Fatalf("%s: the first command did not refresh", version)
		}
		if n := refreshes(); n != 0 {
			t.Fatalf("%s: refreshed again (%d calls); a successful refresh must clear staleness", version, n)
		}
	}
}

// holdLock takes c's lock and returns a channel that receives once another
// caller has found it busy.
func holdLock(t *testing.T, c *Cache) (unlock func(), busy <-chan struct{}) {
	t.Helper()
	unlock, err := c.lock()
	if err != nil {
		t.Fatal(err)
	}
	seen := make(chan struct{}, 1)
	orig := tryLockFn
	t.Cleanup(func() { tryLockFn = orig })
	tryLockFn = func(f *os.File) (bool, error) {
		locked, err := orig(f)
		if !locked {
			select {
			case seen <- struct{}{}:
			default:
			}
		}
		return locked, err
	}
	return unlock, seen
}

func TestCacheLockWaitIsBounded(t *testing.T) {
	c := newTestCache(t)
	unlock, _ := holdLock(t, c)
	defer unlock()
	origWait := lockWait
	t.Cleanup(func() { lockWait = origWait })
	lockWait = 0
	if err := c.write(&CachedRepo{Schema: CacheSchema, Repo: acmeA}); !errors.Is(err, errCacheBusy) {
		t.Fatalf("write = %v", err)
	}
	cause := errors.New("no network")
	err := c.recordFailure(RepoEntry{Repo: acmeA}, cause)
	if !errors.Is(err, cause) || !errors.Is(err, errCacheBusy) {
		t.Fatalf("recordFailure = %v", err)
	}
}

func TestRecordFailureReadsUnderTheLock(t *testing.T) {
	c := newTestCache(t)
	entry := func(name string) *CachedRepo {
		return &CachedRepo{Schema: CacheSchema, Repo: acmeA, Status: StatusOK, FetchedAt: fixedNow,
			Plugins: []CachedPlugin{{Name: name}}}
	}
	if err := c.write(entry("old")); err != nil {
		t.Fatal(err)
	}
	unlock, busy := holdLock(t, c)
	done := make(chan error)
	go func() { done <- c.recordFailure(RepoEntry{Repo: acmeA}, errors.New("no network")) }()
	<-busy
	err := c.writeLocked(entry("new"))
	unlock()
	if failure := <-done; failure == nil {
		t.Fatal("recordFailure lost its cause")
	}
	if err != nil {
		t.Fatal(err)
	}
	got, _ := c.Repo(acmeA)
	if got.Status != StatusError || !slices.Equal(got.Names(), []string{"new"}) {
		t.Fatalf("entry = %+v", got)
	}
}

func TestStale(t *testing.T) {
	now := testNow(t)
	tests := []struct {
		name string
		cr   *CachedRepo
		want bool
	}{
		{"nil", nil, true},
		{"never fetched", &CachedRepo{}, true},
		{"bad time", &CachedRepo{FetchedAt: "yesterday"}, true},
		{"fresh", &CachedRepo{FetchedAt: now.Add(-time.Hour).Format(time.RFC3339)}, false},
		{"exactly 24h", &CachedRepo{FetchedAt: now.Add(-StaleAfter).Format(time.RFC3339)}, false},
		{"old", &CachedRepo{FetchedAt: now.Add(-25 * time.Hour).Format(time.RFC3339)}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.cr.Stale(now); got != tt.want {
				t.Fatalf("Stale = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestCacheWriteFailsOnBlockedDir(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, "cache"), "not a directory")
	c := OpenCache(root)
	if err := c.write(&CachedRepo{Schema: CacheSchema, Repo: acmeA}); err == nil {
		t.Fatal("write into a blocked directory succeeded")
	}
	if err := c.write(&CachedRepo{Repo: "../x"}); err == nil {
		t.Fatal("write of an invalid repo succeeded")
	}
}
