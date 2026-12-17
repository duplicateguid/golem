package plugin

import (
	"context"
	"fmt"
	"io"

	"github.com/duplicateguid/golem/projects/golem/internal/plugin/index"
)

// refreshRepoFn refreshes one repo when its entry is stale or missing. A
// seam: it reaches the network.
var refreshRepoFn = func(ix *index.Index, c *index.Cache, repo string) []index.RefreshResult {
	return index.Refresh(context.Background(), ix, c, []string{repo}, true)
}

// refreshResolved brings the cache of the repo a name resolved to up to date
// before an install or update uses it (§3.2). A failure is reported and does
// not stop the command: the cache keeps its last good data.
func refreshResolved(ix *index.Index, c *index.Cache, repo string) {
	if _, ok := ix.Repo(repo); !ok {
		return // a direct source has no cache entry
	}
	for _, r := range refreshRepoFn(ix, c, repo) {
		if r.Err != nil {
			_, _ = fmt.Fprintf(indexStderr, "warning: could not refresh the plugin cache of %s: %s\n",
				r.Repo, index.CleanLine(r.Err.Error()))
		}
	}
	WarnBeforeUpgrade(indexStderr, c, repo)
}

// WarnBeforeUpgrade says on w, for each repo whose cached data another gol
// fetched and that could not be refreshed since, that the data is from before
// the upgrade (§3.9 point 2).
func WarnBeforeUpgrade(w io.Writer, c *index.Cache, repos ...string) {
	for _, repo := range repos {
		if cr, ok := c.Repo(repo); ok && cr.FromBeforeUpgrade() {
			_, _ = fmt.Fprintf(w, "warning: %s could not be refreshed: the data is from before the upgrade\n", repo)
		}
	}
}

// LoadIndexWithErrors is [LoadIndex] for a caller that reports the layers
// that could not be read, and the warnings of those that were, which are not
// printed here.
func LoadIndexWithErrors() (*index.Index, *index.Cache, []index.LayerError) {
	dir := indexConfigDirFn()
	ix, errs := indexLoadFn(dir, ManagerIndexPath())
	for _, e := range errs {
		if e.Warning {
			continue
		}
		if _, seen := reportedLayerErrors.LoadOrStore(e.Error(), true); !seen {
			_, _ = fmt.Fprintf(indexStderr, "warning: %v\n", e)
		}
	}
	return ix, index.OpenCache(dir), errs
}
