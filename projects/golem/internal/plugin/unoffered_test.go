package plugin

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/plugin/index"
)

// The names golem stopped offering: each is free for any repo.
var deletedPlugins = []string{"repo-health", "setup-dev", "update-branches"}

func TestDeletedPluginsAreFreeAndUnknown(t *testing.T) {
	useShippedIndex(t)
	ix, _ := LoadIndex()

	for _, name := range deletedPlugins {
		t.Run(name, func(t *testing.T) {
			if ix.Reserved(name) {
				t.Errorf("Reserved(%q) = true, want the name free", name)
			}
			if _, err := ix.Resolve(name, index.ResolveOpts{}); !errors.Is(err, index.ErrUnknownPlugin) {
				t.Errorf("Resolve(%q) error = %v, want unknown-plugin", name, err)
			}
		})
	}
}

func TestReservedNames(t *testing.T) {
	ix, _ := index.Load(t.TempDir(), "")
	want := []string{"cluster", "plugin-manager", "report", "semver", "tools"}
	names := append(slices.Clone(want), deletedPlugins...)

	var got []string
	for _, name := range names {
		if ix.Reserved(name) {
			got = append(got, name)
		}
	}
	if !slices.Equal(got, want) {
		t.Errorf("reserved = %v, want %v", got, want)
	}
}

func TestUnoffered(t *testing.T) {
	const (
		gone  = "repo-health"
		extra = "acme/extras"
	)
	release := func(url string) *SourceInfo { return &SourceInfo{Type: sourceTypeRelease, URL: url} }
	// fetched holds what each fetched repo listed; a repo not in it was never
	// fetched.
	fetched := func(lists map[string][]string) index.OffersFunc {
		return func(repo string) ([]string, bool) {
			names, ok := lists[repo]
			return names, ok
		}
	}
	const core = "duplicateguid/golem"
	golemDropped := fetched(map[string][]string{core: {"report"}})
	tests := []struct {
		name   string
		plugin string
		source *SourceInfo
		offers index.OffersFunc
		want   bool
	}{
		{name: "dropped by a built-in repo", plugin: gone, source: release(firstPartyRepoURL),
			offers: golemDropped, want: true},
		{name: "dropped, fetched list empty", plugin: gone, source: release(firstPartyRepoURL),
			offers: fetched(map[string][]string{core: nil}), want: true},
		{name: "dropped by a repo that is not built in", plugin: gone,
			source: release("https://github.com/" + extra),
			offers: fetched(map[string][]string{extra: {"lint"}}), want: true},
		{name: "another repo lists it", plugin: gone, source: release(firstPartyRepoURL),
			offers: fetched(map[string][]string{core: nil, extra: {gone}}), want: true},
		{name: "never fetched", plugin: gone, source: release(firstPartyRepoURL),
			offers: fetched(nil)},
		{name: "only another repo fetched", plugin: gone, source: release(firstPartyRepoURL),
			offers: fetched(map[string][]string{extra: nil})},
		{name: "no cache", plugin: gone, source: release(firstPartyRepoURL)},
		{name: "still in the fetched list", plugin: gone, source: release(firstPartyRepoURL),
			offers: fetched(map[string][]string{core: {gone}})},
		{name: "a built-in file lists it", plugin: pluginManagerName, source: release(firstPartyRepoURL),
			offers: golemDropped},
		{name: "a built-in file moved it", plugin: "semver", source: release(firstPartyRepoURL),
			offers: fetched(map[string][]string{core: nil, "duplicateguid/golem-plugins": {"semver"}})},
		{name: "plain git", plugin: gone, source: &SourceInfo{Type: "git", URL: firstPartyRepoURL},
			offers: golemDropped},
		{name: "local directory", plugin: gone, source: &SourceInfo{Type: "local", LocalPath: "/x"},
			offers: golemDropped},
		{name: "no source", plugin: gone, offers: golemDropped},
	}

	ix, _ := index.Load(t.TempDir(), "")
	ix = ix.WithWorkspaceRepos([]string{extra})
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Unoffered(ix, tt.offers, tt.plugin, tt.source); got != tt.want {
				t.Errorf("Unoffered = %v, want %v", got, tt.want)
			}
		})
	}
}

// An update's skip says no repo offers the plugin only when that is so, and
// stays a no-asset outcome.
func TestNotOffered(t *testing.T) {
	dir := useIndexConfigDir(t)
	data, err := json.Marshal(index.CachedRepo{
		Schema: index.CacheSchema, Repo: "duplicateguid/golem", FetchedAt: "2026-12-20T00:00:00Z",
	})
	if err != nil {
		t.Fatal(err)
	}
	writeConfigFile(t, filepath.Join(index.OpenCache(dir).Dir(), "duplicateguid__golem.json"), string(data))
	cause := errors.New("lookup found nothing")
	source := &SourceInfo{Type: sourceTypeRelease, URL: firstPartyRepoURL}

	got := notOffered("repo-health", source, cause)
	if !errors.Is(got, ErrNotOffered) || !errors.Is(got, ErrNoAsset) {
		t.Errorf("dropped plugin: %v", got)
	}
	if got := notOffered(pluginManagerName, source, cause); !errors.Is(got, cause) {
		t.Errorf("listed plugin: %v, want the cause", got)
	}
}
