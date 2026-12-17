package index

import (
	"errors"
	"path/filepath"
	"slices"
	"testing"
)

const (
	acmeMgr     = "acme/mgr"
	acmeOld     = "acme/old"
	evilRepo    = "evil/repo"
	pluginsRepo = "duplicateguid/golem-plugins"
	semverOld   = "duplicateguid/golem-semver"
)

// loadFixture loads an index from the shipped file of a plugin manager released
// by the seed repo, an optional fetched copy and an optional user file, each
// given as the body after the header.
func loadFixture(t *testing.T, shipped, fetched, user string) *Index {
	t.Helper()
	cfg := t.TempDir()
	mgr := installedManager(t, header+shipped)
	if fetched != "" {
		write(t, filepath.Join(cfg, FetchedManagerSubdir, FetchedManagerName), header+fetched)
	}
	if user != "" {
		write(t, filepath.Join(cfg, UserFileName), header+user)
	}
	ix, errs := Load(cfg, mgr)
	if len(errs) != 0 {
		t.Fatal(errs)
	}
	return ix
}

func cached(names map[string][]string) OffersFunc {
	return func(repo string) ([]string, bool) {
		n, ok := names[repo]
		return n, ok
	}
}

func resolveFixture(t *testing.T) *Index {
	t.Helper()
	return loadFixture(t, "serial: 1\nrepos:\n"+coreShipped+"  - repo: acme/mgr\n    provides: [m1, shared]\n", "",
		"repos:\n"+
			"  - repo: acme/alpha\n    track: own\n    tagPattern: \"v{version}\"\n    provides: [dup, tools, shared, solo]\n"+
			"  - repo: acme/beta\n    provides: [dup]\n")
}

func TestResolve(t *testing.T) {
	ix := resolveFixture(t)
	cacheOffers := cached(map[string][]string{acmeB: {"cached"}})
	// An attack through the cache: the built-in repo's entry drops its names
	// while a user repo still lists one of them.
	emptied := cached(map[string][]string{coreRepo: {"added"}})
	tests := []struct {
		name, plugin, wantRepo string
		opts                   ResolveOpts
		wantErr                error
	}{
		{"seed", "plugin-manager", coreRepo, ResolveOpts{}, nil},
		{"shipped", "tools", coreRepo, ResolveOpts{}, nil},
		{"seed semver", "semver", pluginsRepo, ResolveOpts{}, nil},
		{"manager beats user", "shared", acmeMgr, ResolveOpts{}, nil},
		{"user only", "solo", acmeA, ResolveOpts{}, nil},
		{"ambiguous", "dup", "", ResolveOpts{}, ErrAmbiguousPlugin},
		{"unknown", "nope", "", ResolveOpts{}, ErrUnknownPlugin},
		{"cache authoritative for user repo", "cached", acmeB, ResolveOpts{Offers: cacheOffers}, nil},
		{"cache removes dup from user repo", "dup", acmeA, ResolveOpts{Offers: cacheOffers}, nil},
		{"cache cannot remove a built-in name", "tools", coreRepo, ResolveOpts{Offers: emptied}, nil},
		{"cache adds to a built-in repo", "added", coreRepo, ResolveOpts{Offers: emptied}, nil},
		{"explicit indexed", "dup", acmeB, ResolveOpts{Repo: acmeB}, nil},
		{"explicit other casing", "dup", acmeB, ResolveOpts{Repo: "ACME/Beta"}, nil},
		{"explicit direct", "x", "other/repo", ResolveOpts{Repo: "other/repo"}, nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ix.Resolve(tc.plugin, tc.opts)
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("err = %v, want %v", err, tc.wantErr)
				}
				return
			}
			if err != nil || got.Repo != tc.wantRepo {
				t.Fatalf("got %+v, %v", got, err)
			}
		})
	}
}

func TestResolveDetails(t *testing.T) {
	ix := resolveFixture(t)
	a, _ := ix.Resolve("solo", ResolveOpts{})
	if a.TagPattern != "v{version}" || a.Track != TrackOwn || a.Trusted {
		t.Fatalf("alpha = %+v", a)
	}
	a.Provides[0] = "mutated"
	if again, _ := ix.Repo(acmeA); again.Provides[0] == "mutated" {
		t.Fatal("Resolve leaks internal slice")
	}
	d, _ := ix.Resolve("x", ResolveOpts{Repo: "other/repo"})
	if d.Trusted || d.Track != TrackOwn || d.TagPattern != DefaultTagPattern || d.Layer != "" {
		t.Fatalf("direct = %+v", d)
	}
	for _, opts := range []ResolveOpts{{Repo: "bad"}, {Repo: "a/.."}, {Recorded: "-a/b"}} {
		if _, err := ix.Resolve("x", opts); err == nil {
			t.Fatalf("%+v: want invalid repo error", opts)
		}
	}
}

func TestResolveRecorded(t *testing.T) {
	ix := loadFixture(t,
		"serial: 1\nrepos:\n"+
			"  - repo: acme/old\n    provides: [kept]\n"+
			"  - repo: acme/mgr\n    provides: [moved, twice]\n    formerly: [acme/was]\n"+
			"  - repo: acme/second\n    provides: [twice]\n", "",
		"repos:\n"+
			"  - repo: acme/alpha\n    provides: [mine, grabbed]\n"+
			"  - repo: acme/beta\n")
	tests := []struct {
		name, plugin, recorded, want string
		moved                        bool
	}{
		{"still offers", "kept", acmeOld, acmeOld, false},
		{"other casing is not a move", "kept", "Acme/OLD", acmeOld, false},
		{"moved to the sole built-in repo", "moved", acmeOld, acmeMgr, true},
		{"two built-in offers", "twice", acmeOld, acmeOld, false},
		{"only a user repo offers it", "grabbed", acmeOld, acmeOld, false},
		{"user repo never loses an install", "moved", acmeB, acmeB, false},
		{"direct repo stays", "moved", "other/repo", "other/repo", false},
		{"renamed", "moved", "ACME/was", acmeMgr, true},
		{"renamed and not offered", "gone", "acme/was", acmeMgr, true},
		{"seed rename", "semver", semverOld, pluginsRepo, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ix.Resolve(tc.plugin, ResolveOpts{Recorded: tc.recorded, Repo: evilRepo})
			if err != nil || got.Repo != tc.want || Moved(tc.recorded, got) != tc.moved {
				t.Fatalf("got %+v, %v", got, err)
			}
		})
	}
	if Moved("", RepoEntry{Repo: acmeA}) {
		t.Fatal("nothing recorded is not a move")
	}
}

func TestShadowed(t *testing.T) {
	ix := resolveFixture(t)
	tests := []struct {
		name, plugin, winner string
		losers               []string
	}{
		{"manager shadows user", "shared", acmeMgr, []string{acmeA}},
		{"seed shadows user", "tools", coreRepo, []string{acmeA}},
		{"single", "solo", acmeA, nil},
		{"ambiguous", "dup", "", nil},
		{"unknown", "nope", "", nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			winner, losers := ix.Shadowed(tc.plugin, nil)
			if winner != tc.winner || !slices.Equal(losers, tc.losers) {
				t.Fatalf("got %q %v", winner, losers)
			}
		})
	}
}
