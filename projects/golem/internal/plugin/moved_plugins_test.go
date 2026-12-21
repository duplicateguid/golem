package plugin

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/plugin/index"
)

// movedPlugins left the golem repo for duplicateguid/golem-plugins.
var movedPlugins = []string{"cluster", "report", "tools"}

// stubRefreshRepo replaces the refresh of a resolved repo's cache.
func stubRefreshRepo(t *testing.T, refresh func(c *index.Cache, repo string)) {
	t.Helper()
	orig := refreshRepoFn
	refreshRepoFn = func(_ *index.Index, c *index.Cache, repo string) []index.RefreshResult {
		refresh(c, repo)
		return nil
	}
	t.Cleanup(func() { refreshRepoFn = orig })
}

// stubRefreshIndex replaces the refresh run for a name no layer offers.
func stubRefreshIndex(t *testing.T, refresh func()) {
	t.Helper()
	orig := refreshIndexFn
	refreshIndexFn = func(*index.Index, *index.Cache) { refresh() }
	t.Cleanup(func() { refreshIndexFn = orig })
}

type movedCase struct {
	name string
	// manager installs the plugin manager with the index this repo ships.
	manager bool
	// golemCached is what the golem repo's cache lists before the command,
	// nil when it was never fetched.
	golemCached []string
	// golemDropsThem: a refresh of the golem repo no longer lists them.
	golemDropsThem bool
	// installed: the plugin is installed from a golem release, so the command
	// is its update.
	installed bool
	wantRepo  string
}

// resolveMoved resolves name the way an install, or an update of a golem
// install, does.
func resolveMoved(t *testing.T, tc movedCase, name string) *indexedPlugin {
	t.Helper()
	if tc.installed {
		p, ok := indexedRelease(name, &SourceInfo{Type: sourceTypeRelease, URL: firstPartyRepoURL})
		if !ok {
			t.Fatalf("indexedRelease(%s) did not resolve", name)
		}
		return p
	}
	p, ok, err := resolveIndexed(name, filepath.Join(t.TempDir(), "plugins"))
	if !ok || err != nil {
		t.Fatalf("resolveIndexed(%s) = %v, %v", name, ok, err)
	}
	return p
}

// setUpMovedCase prepares the index layers and caches of tc.
func setUpMovedCase(t *testing.T, tc movedCase) {
	t.Helper()
	if tc.manager {
		useShippedIndex(t)
	} else {
		usePluginDir(t)
	}
	c := index.OpenCache(useIndexConfigDir(t))
	if tc.golemCached != nil {
		cacheBuiltIn(t, c, tc.golemCached...)
	}
	cachePlugins := func() {
		cacheOffers(t, c, ownRepo, append([]string{ownName}, movedPlugins...)...)
	}
	stubRefreshBuiltIn(t, func(*index.Index, *index.Cache) { cachePlugins() })
	stubRefreshIndex(t, cachePlugins)
	stubRefreshRepo(t, func(_ *index.Cache, repo string) {
		switch {
		case repo == ownRepo:
			cachePlugins()
		case tc.golemDropsThem:
			cacheBuiltIn(t, c, pluginManagerName)
		}
	})
}

// TestMovedPluginsResolve covers installing, and updating a golem install of,
// the plugins that moved to duplicateguid/golem-plugins (§1.5).
func TestMovedPluginsResolve(t *testing.T) {
	listed := append([]string{pluginManagerName}, movedPlugins...)
	tests := []movedCase{
		{name: "fresh machine", wantRepo: ownRepo},
		{name: "plugin manager", manager: true, wantRepo: ownRepo},
		{name: "plugin manager with a stale golem cache", manager: true, golemCached: listed, wantRepo: ownRepo},
		{name: "stale golem cache is refreshed and resolved again", golemCached: listed, golemDropsThem: true,
			wantRepo: ownRepo},
		{name: "a gol whose release still holds them", golemCached: listed, wantRepo: firstPartyRepo},
		{name: "update moves the install", manager: true, installed: true, golemCached: listed, golemDropsThem: true,
			wantRepo: ownRepo},
		{name: "update on a gol whose release still holds them", manager: true, installed: true, golemCached: listed,
			wantRepo: firstPartyRepo},
		{name: "update without the plugin manager does not move", installed: true, golemCached: listed,
			golemDropsThem: true, wantRepo: firstPartyRepo},
	}
	for _, tc := range tests {
		for _, name := range movedPlugins {
			t.Run(tc.name+"/"+name, func(t *testing.T) {
				setUpMovedCase(t, tc)

				p := resolveMoved(t, tc, name)

				if p.entry.Repo != tc.wantRepo {
					t.Fatalf("%s resolved to %s, want %s", name, p.entry.Repo, tc.wantRepo)
				}
				wantTrack := index.TrackCore
				if tc.wantRepo == ownRepo {
					wantTrack = index.TrackOwn
				}
				if p.entry.Track != wantTrack {
					t.Errorf("track = %s, want %s", p.entry.Track, wantTrack)
				}
				if want := tc.installed && tc.wantRepo == ownRepo; p.moved() != want {
					t.Errorf("moved = %v, want %v", p.moved(), want)
				}
			})
		}
	}
}

// The moved names stay first-party: only a built-in repo is looked up for one.
func TestMovedPluginsStayReserved(t *testing.T) {
	usePluginDir(t)
	useIndexConfigDir(t)
	ix, _ := LoadIndex()
	for _, name := range movedPlugins {
		if !ix.Reserved(name) || slices.Contains(BuiltInPlugins(index.TrackCore), name) {
			t.Errorf("%s: reserved = %v, core = %v", name, ix.Reserved(name), BuiltInPlugins(index.TrackCore))
		}
	}
}
