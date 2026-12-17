package plugin

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/config"
	"github.com/duplicateguid/golem/projects/golem/internal/plugin/index"
)

// searchRowsOf runs `plugin search --json` and keys the results by repo/name.
func searchRowsOf(t *testing.T, args ...string) (searchDoc, map[string]searchResult) {
	t.Helper()
	stdout, _, err := runPlugin(t, "", append([]string{"search", "--json"}, args...)...)
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	doc := decode[searchDoc](t, stdout)
	rows := map[string]searchResult{}
	for _, r := range doc.Results {
		rows[r.Repo+"/"+r.Name] = r
	}
	return doc, rows
}

func TestSearch(t *testing.T) {
	e := seedContractEnv(t)
	e.cache(t, cached(otherRepo, index.TrackOwn, offering(lintPlugin, release("9.0.0", "lint-v9.0.0", ""))))
	doc, rows := searchRowsOf(t)

	cluster := rows[coreRepo+"/"+clusterPlugin]
	if !cluster.Installed || cluster.InstalledVersion != "1.2.0" || !cluster.UpdateAvailable ||
		cluster.LatestVersion != "1.3.0" || !cluster.PlatformSupported || !cluster.Builtin {
		t.Errorf("cluster = %+v", cluster)
	}
	semver := rows[pluginsRepo+"/"+semverPlugin]
	if !semver.Installed || semver.UpdateAvailable {
		t.Errorf("semver = %+v", semver)
	}
	// Two added repos offer lint: neither wins, so neither shadows.
	for _, repo := range []string{extrasRepo, otherRepo} {
		if r := rows[repo+"/"+lintPlugin]; r.Repo == "" || r.Installed || r.ShadowedBy != "" {
			t.Errorf("lint from %s = %+v", repo, r)
		}
	}
	// Every repo now has a cache fetched just now; one refresh failed.
	if doc.Cache.Stale || !slices.Equal(doc.Cache.FailedRepos, []string{pluginsRepo}) ||
		doc.Cache.OldestFetchedAt == "" {
		t.Errorf("cache = %+v", doc.Cache)
	}
	if !slices.IsSortedFunc(doc.Results, func(a, b searchResult) int { return strings.Compare(a.Name, b.Name) }) {
		t.Error("results are not sorted by name")
	}
}

// A repo that offers a built-in name is shadowed, and a copy with no recorded
// repo counts against the winner.
func TestSearch_ShadowedAndUnrecorded(t *testing.T) {
	e := newTestEnv(t)
	e.addRepos(t, extrasRepo)
	e.cache(t, cached(coreRepo, index.TrackCore, offering(clusterPlugin, release("1.3.0", "v1.5.0", ""))))
	e.cache(t, cached(extrasRepo, index.TrackOwn, offering(clusterPlugin, release("2.0.0", "v2.0.0", ""))))
	e.install(t, clusterPlugin, manifestText(clusterPlugin, "1.0.0", ""))

	_, rows := searchRowsOf(t, "CLUST")

	builtin, other := rows[coreRepo+"/"+clusterPlugin], rows[extrasRepo+"/"+clusterPlugin]
	if !builtin.Installed || builtin.UpdateAvailable || builtin.ShadowedBy != "" {
		t.Errorf("winner = %+v", builtin)
	}
	if other.Installed || other.ShadowedBy != coreRepo {
		t.Errorf("shadowed = %+v", other)
	}
	if len(rows) != 2 {
		t.Errorf("query kept %v", rows)
	}
}

func TestSearchText(t *testing.T) {
	tests := []struct {
		name    string
		query   string
		wantOut []string
	}{
		{name: "match by description", query: "cluster plugin", wantOut: []string{"NAME", clusterPlugin, "1.3.0"}},
		{name: "no match", query: "zzz", wantOut: []string{"No plugins found."}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			seedContractEnv(t)
			stdout, stderr, err := runPlugin(t, "", "search", tt.query)
			if err != nil {
				t.Fatalf("search: %v", err)
			}
			assertContains(t, stdout, tt.wantOut...)
			if !strings.Contains(stderr, "cache is stale") {
				t.Errorf("stderr = %q, want the stale note", stderr)
			}
		})
	}
}

func TestSearch_UnreadableStore(t *testing.T) {
	newTestEnv(t)
	writeTestFile(t, filepath.Join(config.PluginDir()), "not a directory")
	stdout, _, err := runPlugin(t, "", "search", "--json")
	if err == nil {
		t.Fatal("search succeeded")
	}
	if doc := decode[failureDoc](t, stdout); doc.Error == nil {
		t.Errorf("document = %+v", doc)
	}
}

func TestSearchWriteError(t *testing.T) {
	newTestEnv(t)
	c := loadCatalog()
	if err := c.printSearch(brokenWriter{}, brokenWriter{}, []searchResult{{Name: lintPlugin}}); err == nil {
		t.Error("a failed write was not reported")
	}
}

func TestPlatformsOf(t *testing.T) {
	rel := index.CachedRelease{Assets: map[string]index.CachedAsset{"linux/amd64": {}, "darwin/arm64": {}}}
	if got := platformsOf(rel); !slices.Equal(got, []string{"darwin/arm64", "linux/amd64"}) {
		t.Errorf("platformsOf() = %v", got)
	}
}
