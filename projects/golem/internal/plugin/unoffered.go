package plugin

import (
	"errors"
	"fmt"

	"github.com/duplicateguid/golem/projects/golem/internal/plugin/index"
)

// ErrNotOffered is why an update skips an [Unoffered] plugin.
var ErrNotOffered = errors.New("no repo offers this plugin any more")

// Unoffered reports whether the release install of name recorded in source
// came from a repo whose fetched index no longer lists the name (§1.9 point
// 12). Such a copy keeps working and is never removed. The repo asked is the
// one an update would follow, and a name a built-in file lists for it is still
// offered. A repo never fetched says nothing, and a local directory or a git
// clone is never reported.
func Unoffered(ix *index.Index, offers index.OffersFunc, name string, source *SourceInfo) bool {
	repo := SourceRepo(source)
	if repo == "" || offers == nil {
		return false
	}
	entry, err := ix.Resolve(name, index.ResolveOpts{Recorded: repo, Offers: offers})
	if err != nil {
		return false
	}
	if _, fetched := offers(entry.Repo); !fetched {
		return false
	}
	return !ix.Offered(entry.Repo, name, offers)
}

// notOffered is the reason an update of an unoffered plugin is skipped, or an
// install over it refused, in place of cause, the release lookup that found
// nothing. It stays a no-asset
// outcome, so its code is the one scripts already know.
func notOffered(name string, source *SourceInfo, cause error) error {
	ix, c := LoadIndex()
	if !Unoffered(ix, c.Offers, name, source) {
		return cause
	}
	return asKind(fmt.Errorf("%w; the installed copy is kept", ErrNotOffered), ErrNoAsset)
}
