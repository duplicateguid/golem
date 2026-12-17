package index

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Cache format and policy (spec §3.1, §3.2).
const (
	CacheSchema = 1

	// StaleAfter is how old a repo entry may be before it is stale.
	StaleAfter = 24 * time.Hour

	// MaxCachedReleases is how many releases are kept per plugin.
	MaxCachedReleases = 20

	StatusOK    = "ok"
	StatusError = "error"

	cacheLockName  = ".lock"
	cacheFileExt   = ".json"
	cacheSeparator = "__"
	cacheDirMode   = 0o700
	cacheFileMode  = 0o600
)

var (
	// lockWait bounds how long one write waits for another; lockPoll is how
	// often it looks. Variables so tests need not wait that long.
	lockWait = 30 * time.Second
	lockPoll = 20 * time.Millisecond

	tryLockFn = tryLock

	errCacheBusy = errors.New("another command is still writing the plugin cache; retry when it has finished")
)

// CachedAsset is one platform's package of a plugin release.
type CachedAsset struct {
	Name   string `json:"name"`
	URL    string `json:"url"`
	SHA256 string `json:"sha256"`
}

// CachedRelease is one release of a plugin.
type CachedRelease struct {
	Version      string                 `json:"version"`
	Tag          string                 `json:"tag"`
	PublishedAt  string                 `json:"publishedAt"`
	Prerelease   bool                   `json:"prerelease"`
	GolemVersion string                 `json:"golemVersion"`
	Assets       map[string]CachedAsset `json:"assets"`
}

// CachedPlugin is one plugin a repo offers, its releases newest first.
type CachedPlugin struct {
	Name             string          `json:"name"`
	ShortDescription string          `json:"shortDescription"`
	TagPattern       string          `json:"tagPattern"`
	Releases         []CachedRelease `json:"releases"`
}

// CachedRepo is one repo's cache file.
type CachedRepo struct {
	Schema        int    `json:"schema"`
	Repo          string `json:"repo"`
	Track         Track  `json:"track"`
	FetchedAt     string `json:"fetchedAt"`
	LastAttemptAt string `json:"lastAttemptAt"`
	Status        string `json:"status"`
	Error         string `json:"error"`
	Described     bool   `json:"described"`
	// GolVersion is the version of the gol that fetched the last good data
	// (§3.9 point 2); a failed refresh does not move it.
	GolVersion string         `json:"golVersion"`
	Plugins    []CachedPlugin `json:"plugins"`
}

// Names returns the names of the plugins the entry holds.
func (cr *CachedRepo) Names() []string {
	names := make([]string, len(cr.Plugins))
	for i, p := range cr.Plugins {
		names[i] = p.Name
	}
	return names
}

// Stale reports whether the entry was never fetched, was fetched more than
// StaleAfter before now, or is a core-track entry fetched by another gol
// version (§3.2, §3.9 point 2).
func (cr *CachedRepo) Stale(now time.Time) bool {
	if cr == nil || cr.FetchedAt == "" || cr.fetchedByAnotherGol() {
		return true
	}
	at, err := time.Parse(time.RFC3339, cr.FetchedAt)
	return err != nil || now.Sub(at) > StaleAfter
}

// fetchedByAnotherGol reports whether a core-track entry's last good data was
// fetched by a gol other than the running one. An entry with no golVersion
// was written before it was recorded, so it counts as another version's.
func (cr *CachedRepo) fetchedByAnotherGol() bool {
	return cr.Track == TrackCore && cr.GolVersion != CLIVersion
}

// FromBeforeUpgrade reports whether a core-track entry still serves data a
// different gol fetched because the latest refresh failed (§3.9 point 2).
// Callers say so beside the data ("the data is from before the upgrade").
func (cr *CachedRepo) FromBeforeUpgrade() bool {
	return cr != nil && cr.FetchedAt != "" && cr.Status == StatusError && cr.fetchedByAnotherGol()
}

// Cache is the per-repo cache under $CONFIG/cache/plugin-repos. Reading it
// never touches the network.
type Cache struct {
	dir string
	now func() time.Time
}

// OpenCache returns the cache of configDir. Nothing is read or created until
// it is used.
func OpenCache(configDir string) *Cache {
	return &Cache{dir: filepath.Join(configDir, FetchedManagerSubdir), now: time.Now}
}

// Dir is the cache directory.
func (c *Cache) Dir() string { return c.dir }

// cacheFile returns the file of repo. The name is validated first, so a repo
// name can never leave the cache directory; identity is case-insensitive.
func (c *Cache) cacheFile(repo string) (string, error) {
	if err := validateRepoName(repo); err != nil {
		return "", err
	}
	owner, name, _ := strings.Cut(repoKey(repo), "/")
	return filepath.Join(c.dir, owner+cacheSeparator+name+cacheFileExt), nil
}

// Repo returns repo's entry, in any casing. A missing, unreadable or foreign
// file is no entry.
func (c *Cache) Repo(repo string) (*CachedRepo, bool) {
	path, err := c.cacheFile(repo)
	if err != nil {
		return nil, false
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, false
	}
	var cr CachedRepo
	if err := json.Unmarshal(data, &cr); err != nil {
		return nil, false
	}
	if cr.Schema != CacheSchema || !strings.EqualFold(cr.Repo, repo) {
		return nil, false
	}
	return &cr, true
}

// Offers is the cache seam of Resolve (ResolveOpts.Offers): the names a repo
// offers, and true when it has been fetched successfully at least once. A
// later failed refresh does not discard that data (§3.9 point 1).
func (c *Cache) Offers(repo string) ([]string, bool) {
	cr, ok := c.Repo(repo)
	if !ok || cr.FetchedAt == "" {
		return nil, false
	}
	return cr.Names(), true
}

// Stale reports whether repo's entry is stale or missing.
func (c *Cache) Stale(repo string) bool {
	cr, _ := c.Repo(repo)
	return cr.Stale(c.now())
}

// write stores cr atomically under the cache lock: a temp file in the same
// directory, renamed over the old one, so readers never see a partial file.
func (c *Cache) write(cr *CachedRepo) error {
	unlock, err := c.lock()
	if err != nil {
		return err
	}
	defer unlock()
	return c.writeLocked(cr)
}

// writeLocked is write for a caller that already holds the cache lock.
func (c *Cache) writeLocked(cr *CachedRepo) error {
	path, err := c.cacheFile(cr.Repo)
	if err != nil {
		return err
	}
	data, err := json.MarshalIndent(cr, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic(path, append(data, '\n'))
}

// lock takes the advisory cache lock, waiting at most lockWait for it.
func (c *Cache) lock() (func(), error) {
	if err := os.MkdirAll(c.dir, cacheDirMode); err != nil {
		return nil, err
	}
	path := filepath.Join(c.dir, cacheLockName)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, cacheFileMode)
	if err != nil {
		return nil, err
	}
	if err := waitForLock(f); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("locking %s: %w", path, err)
	}
	return func() { _ = f.Close() }, nil // closing releases the lock
}

// waitForLock polls rather than blocks, so the wait is bounded (as
// internal/config/lock.go does).
func waitForLock(f *os.File) error {
	deadline := time.Now().Add(lockWait)
	for {
		locked, err := tryLockFn(f)
		if locked || err != nil {
			return err
		}
		if !time.Now().Before(deadline) {
			return errCacheBusy
		}
		time.Sleep(lockPoll)
	}
}

func writeAtomic(path string, data []byte) (err error) {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = os.Remove(tmp.Name())
		}
	}()
	if _, err = tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err = tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
