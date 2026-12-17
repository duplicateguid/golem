package index

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
)

const (
	assetOne  = "golem-plugin-one-linux-amd64.tar.gz"
	tagRefs   = "api repos/acme/alpha/git/matching-refs/tags/plugins/%s/ --paginate --jq .[].ref"
	byTag     = "api repos/acme/alpha/releases/tags/plugins%%2F%s%%2F%s --jq " + releaseJQ
	alphaUser = "repos:\n  - repo: acme/alpha\n"
)

func notFound() fakeResp { return fakeResp{err: fmt.Errorf("%w: HTTP 404", errNotFound)} }

// refreshAlpha refreshes acme/alpha, listed by the given user layer, and
// returns its cache entry.
func refreshAlpha(t *testing.T, user string) *CachedRepo {
	t.Helper()
	ix, dir := loadIndex(t, user)
	c := OpenCache(dir)
	res := Refresh(context.Background(), ix, c, []string{acmeA}, false)
	if res[0].Err != nil {
		t.Fatal(res[0].Err)
	}
	cr, ok := c.Repo(acmeA)
	if !ok {
		t.Fatal("no entry")
	}
	return cr
}

func TestRefreshKeepsNewestReleasesUpToTheCap(t *testing.T) {
	var rels []string
	for i := range MaxCachedReleases + 5 {
		rels = append(rels, rel(fmt.Sprintf("plugins/one/1.0.%d", i), false, assetOne))
	}
	installFake(t, map[string]fakeResp{
		fmt.Sprintf(releasesList, acmeA): {out: lines(rels...)},
		fmt.Sprintf(rootFetch, acmeA):    notFound(),
	})
	got := refreshAlpha(t, alphaUser).Plugins[0].Releases
	if len(got) != MaxCachedReleases {
		t.Fatalf("kept %d releases", len(got))
	}
	if got[0].Version != "1.0.24" || got[len(got)-1].Version != "1.0.5" {
		t.Fatalf("kept %s to %s", got[0].Version, got[len(got)-1].Version)
	}
}

func TestRefreshProvidedOnlyPlugins(t *testing.T) {
	installFake(t, map[string]fakeResp{
		fmt.Sprintf(releasesList, acmeA): {out: lines(rel("plugins/one/1.0.0", false, assetOne))},
		fmt.Sprintf(rootFetch, acmeA):    notFound(),
		fmt.Sprintf(tagRefs, "hidden"):   {out: "refs/tags/plugins/hidden/2.0.0\n"},
		fmt.Sprintf(tagRefs, "ghost"):    {out: ""},
		fmt.Sprintf(byTag, "hidden", "2.0.0"): {out: rel("plugins/hidden/2.0.0", false,
			"golem-plugin-hidden-linux-amd64.tar.gz")},
	})
	cr := refreshAlpha(t, alphaUser+"    provides: [hidden, ghost]\n")
	if !slices.Equal(cr.Names(), []string{"one", "hidden"}) {
		t.Fatalf("names = %v", cr.Names())
	}
	if got := cr.Plugins[1].Releases; len(got) != 1 || got[0].Version != "2.0.0" {
		t.Fatalf("hidden = %+v", got)
	}
}

func TestRefreshReadsAtMostFiveTagCandidates(t *testing.T) {
	var refs []string
	resp := map[string]fakeResp{
		fmt.Sprintf(releasesList, acmeA): {out: lines(rel("plugins/one/1.0.0", false, assetOne))},
		fmt.Sprintf(rootFetch, acmeA):    notFound(),
	}
	for i := range 8 {
		refs = append(refs, fmt.Sprintf("refs/tags/plugins/rare/1.%d.0", i))
		if i >= 3 { // only the five newest may be read
			resp[fmt.Sprintf(byTag, "rare", fmt.Sprintf("1.%d.0", i))] = notFound()
		}
	}
	resp[fmt.Sprintf(tagRefs, "rare")] = fakeResp{out: lines(refs...)}
	f := installFake(t, resp)
	cr := refreshAlpha(t, alphaUser+"    provides: [rare]\n")
	if !slices.Equal(cr.Names(), []string{"one"}) {
		t.Fatalf("names = %v", cr.Names())
	}
	read := slices.DeleteFunc(slices.Clone(f.calls), func(c string) bool {
		return !strings.Contains(c, "releases/tags/")
	})
	if len(read) != MaxTagCandidates {
		t.Fatalf("read %d releases by tag", len(read))
	}
}

func TestRefreshOwnRepoPlainReleaseDescriptor(t *testing.T) {
	installFake(t, map[string]fakeResp{
		fmt.Sprintf(releasesList, acmeA): {out: lines(
			rel("plugins/one/2.0.0", false, assetOne, descriptorAsset),
			rel("plugins/one/1.0.0", false, assetOne, descriptorAsset),
		)},
		// No committed file is stubbed: reading it fails the test.
		fmt.Sprintf(descFetch, acmeA, "plugins/one/2.0.0"): {out: descHeader +
			"  - {name: one, path: one, shortDescription: First, version: 2.0.0, golemVersion: \">=1.0.0\"}\n"},
	})
	cr := refreshAlpha(t, alphaUser)
	if !cr.Described || !slices.Equal(cr.Names(), []string{"one"}) || cr.Plugins[0].ShortDescription != "First" {
		t.Fatalf("entry = %+v", cr)
	}
	if got := cr.Plugins[0].Releases; len(got) != 2 || got[0].GolemVersion != ">=1.0.0" {
		t.Fatalf("releases = %+v", got)
	}
}

func TestRefreshCleansRemoteText(t *testing.T) {
	entry := "  - {name: one, path: one, shortDescription: \"\\e[31mRed\\a\", " +
		"golemVersion: \">=1.0.0\\e\", version: ../../x}\n"
	tests := []struct {
		name, repo, tag string
	}{
		{"core track", coreRepo, "v1.0.0"},
		{"own track", acmeA, "plugins/one/1.0.0"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			installFake(t, map[string]fakeResp{
				fmt.Sprintf(releasesList, tt.repo):      {out: lines(rel(tt.tag, false, assetOne, descriptorAsset))},
				fmt.Sprintf(descFetch, tt.repo, tt.tag): {out: descHeader + entry},
			})
			ix, dir := loadIndex(t, alphaUser)
			c := OpenCache(dir)
			if res := Refresh(context.Background(), ix, c, []string{tt.repo}, false); res[0].Err != nil {
				t.Fatal(res[0].Err)
			}
			cr, _ := c.Repo(tt.repo)
			p := cr.Plugins[0]
			if p.ShortDescription != "[31mRed" || p.Releases[0].GolemVersion != ">=1.0.0" {
				t.Fatalf("plugin = %+v", p)
			}
			if strings.Contains(p.Releases[0].Version, "..") {
				t.Fatalf("version = %q", p.Releases[0].Version)
			}
		})
	}
}

func TestSafeVersion(t *testing.T) {
	tests := []struct{ in, want string }{
		{"1.2.3", "1.2.3"},
		{"1.2.3-rc.1", "1.2.3-rc.1"},
		{"../../x", ""},
		{"1.2.3\n", ""},
		{"1.2.3\x1b[2J", ""},
		{"", ""},
	}
	for _, tt := range tests {
		if got := safeVersion(tt.in); got != tt.want {
			t.Errorf("safeVersion(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestRefreshCleansCachedError(t *testing.T) {
	installFake(t, map[string]fakeResp{
		fmt.Sprintf(releasesList, acmeA): {err: errors.New("gh: \x1b[2Jboom\r\nmore")},
	})
	ix, dir := loadIndex(t, alphaUser)
	c := OpenCache(dir)
	Refresh(context.Background(), ix, c, []string{acmeA}, false)
	if cr, _ := c.Repo(acmeA); cr == nil || cr.Error != "gh: [2Jboom" {
		t.Fatalf("entry = %+v", cr)
	}
}

func relWithDescriptorSize(t *testing.T, size int64) string {
	t.Helper()
	data, err := json.Marshal(ghRelease{Tag: "plugins/one/1.0.0",
		Assets: []ghAsset{{Name: descriptorAsset, Size: size}}})
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestRefreshRefusesLargeDescriptors(t *testing.T) {
	if !strings.Contains(releaseJQ, "size: .size") {
		t.Fatal("the release list does not ask for asset sizes")
	}
	large := descHeader + "#" + strings.Repeat("x", maxDescriptorBytes)
	tests := []struct {
		name string
		resp map[string]fakeResp
	}{
		// The download is not stubbed: attempting it fails the test.
		{"release asset", map[string]fakeResp{
			fmt.Sprintf(releasesList, acmeA): {out: relWithDescriptorSize(t, maxDescriptorBytes+1)},
		}},
		{"committed file", map[string]fakeResp{
			fmt.Sprintf(releasesList, acmeA): {out: ""},
			fmt.Sprintf(rootFetch, acmeA):    {out: large},
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			installFake(t, tt.resp)
			_, res := refreshOneRepo(t, acmeA)
			if !errors.Is(res.Err, errTooLarge) {
				t.Fatalf("err = %v", res.Err)
			}
		})
	}
}

// userRepos is a user layer listing n repos, and their names.
func userRepos(n int) (user string, names []string) {
	user = "repos:\n"
	for i := range n {
		name := fmt.Sprintf("acme/r%d", i)
		names = append(names, name)
		user += "  - repo: " + name + "\n"
	}
	return user, names
}

// gauge records how many calls are in flight at once. Release lists block
// until gate is closed; anything else is not found.
type gauge struct {
	mu          sync.Mutex
	open, peak  int
	gate        chan struct{}
	releaseArgs string
}

func (g *gauge) add(n int) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.open += n
	g.peak = max(g.peak, g.open)
}

func (g *gauge) run(_ context.Context, args ...string) ([]byte, error) {
	if !strings.Contains(strings.Join(args, " "), g.releaseArgs) {
		return nil, errNotFound
	}
	g.add(1)
	defer g.add(-1)
	<-g.gate
	return nil, nil
}

func TestRefreshRunsAtMostFourAtOnce(t *testing.T) {
	installFake(t, nil)
	user, names := userRepos(3 * maxConcurrentRefresh)
	ix, dir := loadIndex(t, user)
	synctest.Test(t, func(t *testing.T) {
		g := &gauge{gate: make(chan struct{}), releaseArgs: "/releases?"}
		runGHFn = g.run
		done := make(chan []RefreshResult)
		go func() { done <- Refresh(context.Background(), ix, OpenCache(dir), names, false) }()
		synctest.Wait() // every goroutine that can start a call has
		close(g.gate)
		for _, r := range <-done {
			if r.Err != nil {
				t.Error(r.Err)
			}
		}
		if g.peak != 4 {
			t.Errorf("peak = %d, want 4", g.peak)
		}
	})
}

func allCancelled(t *testing.T, res []RefreshResult) {
	t.Helper()
	for _, r := range res {
		if !errors.Is(r.Err, context.Canceled) {
			t.Errorf("result = %+v", r)
		}
	}
}

func TestRefreshCancelledBeforeStarting(t *testing.T) {
	tests := []struct {
		name  string
		hasGH bool
	}{
		{"gh present", true},
		{"gh missing", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			installFake(t, nil) // any call fails the test
			if !tt.hasGH {
				lookPathFn = func(string) (string, error) { return "", errors.New("not found") }
			}
			ix, dir := loadIndex(t, "")
			c := OpenCache(dir)
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			allCancelled(t, Refresh(ctx, ix, c, nil, false))
			if _, err := os.Stat(c.Dir()); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("something was recorded: %v", err)
			}
		})
	}
}

func TestRefreshCancelledMidway(t *testing.T) {
	installFake(t, nil)
	ctx, cancel := context.WithCancel(context.Background())
	var mu sync.Mutex
	calls := 0
	runGHFn = func(context.Context, ...string) ([]byte, error) {
		mu.Lock()
		defer mu.Unlock()
		calls++
		cancel()
		return nil, errors.New("signal: killed")
	}
	user, names := userRepos(3 * maxConcurrentRefresh)
	ix, dir := loadIndex(t, user)
	c := OpenCache(dir)
	good := &CachedRepo{Schema: CacheSchema, Repo: names[0], Status: StatusOK, FetchedAt: fixedNow}
	if err := c.write(good); err != nil {
		t.Fatal(err)
	}
	allCancelled(t, Refresh(ctx, ix, c, names, false))
	if calls > maxConcurrentRefresh {
		t.Errorf("%d repos were started after cancellation", calls)
	}
	if cr, _ := c.Repo(names[0]); cr == nil || cr.Status != StatusOK {
		t.Errorf("entry = %+v", cr)
	}
	for _, name := range names[1:] {
		if _, ok := c.Repo(name); ok {
			t.Errorf("%s was recorded", name)
		}
	}
}
