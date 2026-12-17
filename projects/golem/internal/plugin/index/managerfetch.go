package index

import (
	"context"
	"fmt"
	"net/url"
	"path/filepath"
	"strings"
)

// rawContentHeader asks GitHub for a file's bytes rather than its metadata.
const rawContentHeader = "Accept: application/vnd.github.raw"

// ManagerResult is the outcome of fetching a newer manager index.
type ManagerResult struct {
	// Skipped: there is no built-in source to fetch from, or with ifStale the
	// source's repo was fresh.
	Skipped bool
	Serial  *int // of the copy in use afterwards, nil when unknown
	Updated bool // a copy with another serial is now in use
	Err     error
}

// RefreshManager fetches the manager index from the source the shipped file of
// a built-in plugin manager names, and keeps it when its serial is higher than
// that file's (§1.3). With ifStale it does nothing while the source's repo is
// fresh. A failure leaves the copy already kept as it was.
func RefreshManager(ctx context.Context, ix *Index, c *Cache, ifStale bool) ManagerResult {
	res := ManagerResult{Serial: ix.ManagerSerial}
	src := ix.ManagerSource
	if src == nil || (ifStale && !c.Stale(src.Repo)) {
		res.Skipped = true
		return res
	}
	serial, err := c.fetchManager(ctx, *src, ix.shippedSerial)
	if err != nil {
		res.Err = err
		return res
	}
	if serial != nil {
		res.Updated = ix.ManagerSerial == nil || *ix.ManagerSerial != *serial
		res.Serial = serial
	}
	return res
}

// fetchManager fetches src and stores it when its serial is above floor,
// returning the stored serial, nil when nothing was stored.
func (c *Cache) fetchManager(ctx context.Context, src Source, floor int) (*int, error) {
	if _, err := lookPathFn(ghCommand); err != nil {
		return nil, ErrGHMissing
	}
	data, err := runGHFn(withOutputLimit(ctx, maxDescriptorBytes),
		"api", contentsEndpoint(src), "-H", rawContentHeader)
	if err != nil {
		return nil, fmt.Errorf("fetching the plugin manager's index from %s: %w", src.Repo, err)
	}
	f, err := parseFetched(data)
	if err != nil {
		return nil, fmt.Errorf("the plugin manager's index of %s is invalid: %w", src.Repo, err)
	}
	if serialOf(f) <= floor {
		return nil, nil
	}
	unlock, err := c.lock()
	if err != nil {
		return nil, err
	}
	defer unlock()
	if err := writeAtomic(filepath.Join(c.dir, FetchedManagerName), data); err != nil {
		return nil, err
	}
	return f.Serial, nil
}

// contentsEndpoint is the API path of src's file. Parse has checked that the
// repo is owner/name and the path is clean and relative.
func contentsEndpoint(src Source) string {
	segments := strings.Split(src.Path, "/")
	for i, s := range segments {
		segments[i] = url.PathEscape(s)
	}
	return "repos/" + src.Repo + "/contents/" + strings.Join(segments, "/") + "?ref=" + url.QueryEscape(src.Ref)
}
