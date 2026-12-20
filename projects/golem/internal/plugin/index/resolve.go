package index

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

// Error codes used by callers in --json error documents (§1.5).
const (
	CodeAmbiguousPlugin = "ambiguous-plugin"
	CodeUnknownPlugin   = "unknown-plugin"
	CodeReservedName    = "reserved-name"
)

var (
	// ErrUnknownPlugin: no layer offers the name.
	ErrUnknownPlugin = errors.New(CodeUnknownPlugin)
	// ErrAmbiguousPlugin: two user-layer repos offer the name and no built-in layer does.
	ErrAmbiguousPlugin = errors.New(CodeAmbiguousPlugin)
	// ErrReservedName: a first-party name would go to a repo that is not built in.
	ErrReservedName = errors.New(CodeReservedName)
)

// OffersFunc is the cache seam: it returns the names a repo offers and true
// when the repo has been fetched successfully at least once. Cache.Offers
// supplies it; nil means only the index's provides lists are used. It is called
// with the entry's display casing; repo identity is case-insensitive.
type OffersFunc func(repo string) ([]string, bool)

// ResolveOpts carries the inputs of §1.5.
type ResolveOpts struct {
	// Recorded is the repo recorded in an installed plugin's state (point 1).
	// It wins over Repo, as point 1 comes first.
	Recorded string
	// Repo is an explicit "owner/name" (--repo or owner/name:plugin). It
	// need not be indexed; an unindexed repo is a direct, untrusted source.
	Repo   string
	Offers OffersFunc
}

// Moved reports whether e is not the repo recorded for an installed plugin,
// that is, the repo was renamed or the plugin moved (§1.5 point 1).
func Moved(recorded string, e RepoEntry) bool {
	return recorded != "" && !strings.EqualFold(recorded, e.Repo)
}

// Resolve returns the repo that provides name (§1.5).
func (ix *Index) Resolve(name string, opts ResolveOpts) (RepoEntry, error) {
	if opts.Recorded != "" {
		return ix.recorded(name, opts.Recorded, opts.Offers)
	}
	if opts.Repo != "" {
		return ix.explicit(opts.Repo)
	}
	return ix.indexed(name, opts.Offers)
}

// Shadowed returns the repo that wins name under Resolve's rule and the other
// repos that offer it. Both are empty when no repo wins (unknown or ambiguous).
func (ix *Index) Shadowed(name string, offers OffersFunc) (winner string, losers []string) {
	won, err := ix.indexed(name, offers)
	if err != nil {
		return "", nil
	}
	for _, e := range ix.matches(name, offers) {
		if !strings.EqualFold(e.Repo, won.Repo) {
			losers = append(losers, e.Repo)
		}
	}
	return won.Repo, losers
}

// Offered reports whether repo, indexed or not, offers name, by the rule
// Resolve applies to it.
func (ix *Index) Offered(repo, name string, offers OffersFunc) bool {
	e, ok := ix.Repo(repo)
	if !ok {
		e = RepoEntry{Repo: repo}
	}
	return ix.offers(e, name, offers)
}

// matches returns the offerers a lookup of name may choose between: none for a
// reserved name that no built-in repo offers.
func (ix *Index) matches(name string, offers OffersFunc) []RepoEntry {
	found := ix.offerers(name, offers)
	builtIn := func(e RepoEntry) bool { return e.Trusted }
	if ix.Reserved(name) && !slices.ContainsFunc(found, builtIn) {
		return nil
	}
	return found
}

// offerers returns every entry offering name: those a built-in file lists it
// for first, then the others, each group in precedence order.
func (ix *Index) offerers(name string, offers OffersFunc) []RepoEntry {
	var claimed, others []RepoEntry
	for _, e := range ix.entries {
		if !ix.offers(e, name, offers) {
			continue
		}
		e.Provides = slices.Clone(e.Provides)
		if ix.claims(e.Repo, name) {
			claimed = append(claimed, e)
		} else {
			others = append(others, e)
		}
	}
	return append(claimed, others...)
}

// claims reports whether the seed or shipped manager file lists name for repo.
func (ix *Index) claims(repo, name string) bool {
	return ix.builtInProvides[repoKey(repo)][name]
}

func (ix *Index) indexed(name string, offers OffersFunc) (RepoEntry, error) {
	found := ix.matches(name, offers)
	if len(found) == 0 {
		return RepoEntry{}, ix.notFound(name, offers)
	}
	found = aboveWorkspace(found)
	if found[0].Layer == LayerUser && len(found) > 1 {
		repos := make([]string, len(found))
		for i, m := range found {
			repos[i] = m.Repo
		}
		return RepoEntry{}, fmt.Errorf("%w: %q is offered by %s; pass --repo",
			ErrAmbiguousPlugin, name, strings.Join(repos, ", "))
	}
	return found[0], nil
}

// aboveWorkspace drops the workspace layer's entries when any other layer
// offers the name: the workspace ranks below them, so they neither win nor
// make the choice ambiguous.
func aboveWorkspace(found []RepoEntry) []RepoEntry {
	above := slices.DeleteFunc(slices.Clone(found), func(e RepoEntry) bool { return e.Layer == LayerWorkspace })
	if len(above) == 0 {
		return found
	}
	return above
}

// notFound says why a lookup of name has nothing to choose from.
func (ix *Index) notFound(name string, offers OffersFunc) error {
	if len(ix.offerers(name, offers)) == 0 {
		return fmt.Errorf("%w: no indexed repo offers %q; run gol plugin search", ErrUnknownPlugin, name)
	}
	return fmt.Errorf("%w: %q is a first-party plugin name and no built-in repo is known to offer it yet; "+
		"run gol plugin repo refresh, or install the plugin manager (gol plugin install plugin-manager)",
		ErrReservedName, name)
}

// recorded follows an installed plugin's source. Only built-in entries rename
// a repo or move a plugin, so an untrusted repo never gains or loses one.
func (ix *Index) recorded(name, repo string, offers OffersFunc) (RepoEntry, error) {
	current, _ := ix.CurrentRepo(repo)
	base, err := ix.explicit(current)
	if err != nil || !base.Trusted || ix.claims(base.Repo, name) || cacheHas(base.Repo, name, offers) {
		return base, err
	}
	if to, ok := ix.soleClaimant(name); ok {
		return to, nil
	}
	return base, nil
}

// soleClaimant returns the only repo a built-in file lists name for, if there
// is exactly one. Names added by lower layers or a cache do not move installs.
func (ix *Index) soleClaimant(name string) (RepoEntry, bool) {
	var found []RepoEntry
	for _, e := range ix.Repos() {
		if ix.claims(e.Repo, name) {
			found = append(found, e)
		}
	}
	if len(found) != 1 {
		return RepoEntry{}, false
	}
	return found[0], true
}

func cacheHas(repo, name string, offers OffersFunc) bool {
	if offers == nil {
		return false
	}
	names, ok := offers(repo)
	return ok && slices.Contains(names, name)
}

func (ix *Index) explicit(repo string) (RepoEntry, error) {
	if err := validateRepoName(repo); err != nil {
		return RepoEntry{}, err
	}
	if e, ok := ix.Repo(repo); ok {
		return e, nil
	}
	return RepoEntry{Repo: repo, Track: TrackOwn, TagPattern: DefaultTagPattern}, nil
}

// offers reports whether e offers name. A name a built-in file lists is always
// offered (§1.9 point 1); for any other a cache entry replaces the merged list.
func (ix *Index) offers(e RepoEntry, name string, offers OffersFunc) bool {
	if ix.claims(e.Repo, name) {
		return true
	}
	names := e.Provides
	if offers != nil {
		if cached, ok := offers(e.Repo); ok {
			names = cached
		}
	}
	return slices.Contains(names, name)
}
