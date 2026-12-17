package index

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	digestA      = "4c1f000000000000000000000000000000000000000000000000000000000000"
	descFetch    = "release download --repo %s --pattern golem-plugins.yaml --output - -- %s"
	rootFetch    = "api repos/%s/contents/golem-plugins.yaml -H Accept: application/vnd.github.raw"
	releasesList = "api repos/%s/releases?per_page=100 --jq .[] | " + releaseJQ
	semverRefs   = "api repos/duplicateguid/golem-plugins/git/matching-refs/tags/projects/golem-semver/v --paginate --jq .[].ref"
	semverTag    = "projects/golem-semver/v1.0.0"
	descHeader   = "apiVersion: golem.udit.ca/v1\nkind: PluginRepo\nplugins:\n"
	https        = "https://example.test/"
)

type fakeResp struct {
	out string
	err error
}

type fakeGH struct {
	t     *testing.T
	mu    sync.Mutex
	resp  map[string]fakeResp
	calls []string
}

func (f *fakeGH) run(_ context.Context, args ...string) ([]byte, error) {
	key := strings.Join(args, " ")
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, key)
	r, ok := f.resp[key]
	if !ok {
		f.t.Errorf("unexpected gh call %q", key)
		return nil, fmt.Errorf("unexpected call %q", key)
	}
	return []byte(r.out), r.err
}

func installFake(t *testing.T, resp map[string]fakeResp) *fakeGH {
	t.Helper()
	f := &fakeGH{t: t, resp: resp}
	origRun, origLook, origVersion := runGHFn, lookPathFn, CLIVersion
	runGHFn = f.run
	lookPathFn = func(string) (string, error) { return "/usr/bin/gh", nil }
	t.Cleanup(func() { runGHFn, lookPathFn, CLIVersion = origRun, origLook, origVersion })
	return f
}

func rel(tag string, pre bool, assets ...string) string {
	r := ghRelease{Tag: tag, PublishedAt: fixedNow, Prerelease: pre}
	for _, a := range assets {
		r.Assets = append(r.Assets, ghAsset{Name: a, URL: https + tag + "/" + a, Digest: digestPrefix + digestA})
	}
	data, err := json.Marshal(r)
	if err != nil {
		panic(err)
	}
	return string(data)
}

func lines(s ...string) string { return strings.Join(s, "\n") + "\n" }

func loadIndex(t *testing.T, user string) (*Index, string) {
	t.Helper()
	dir := t.TempDir()
	if user != "" {
		write(t, filepath.Join(dir, UserFileName), header+user)
	}
	ix, errs := Load(dir, "")
	if len(errs) > 0 {
		t.Fatal(errs)
	}
	return ix, dir
}

func refreshOneRepo(t *testing.T, repo string) (*Cache, RefreshResult) {
	t.Helper()
	ix, dir := loadIndex(t, "repos:\n  - repo: acme/alpha\n")
	c := OpenCache(dir)
	now := testNow(t)
	c.now = func() time.Time { return now }
	res := Refresh(context.Background(), ix, c, []string{repo}, false)
	if len(res) != 1 {
		t.Fatalf("results = %+v", res)
	}
	return c, res[0]
}

func TestRefreshCoreTrack(t *testing.T) {
	f := installFake(t, map[string]fakeResp{
		fmt.Sprintf(releasesList, coreRepo): {out: lines(
			rel("v1.6.0", false, "golem-plugin-cluster-linux-amd64.tar.gz", descriptorAsset),
			rel("v1.5.0", false, "golem-plugin-cluster-linux-amd64.tar.gz", "golem-plugin-tools-linux-arm64.tar.gz",
				descriptorAsset, "golem-plugin-x.zip"),
			rel("v1.4.0", false, "golem-plugin-cluster-linux-amd64.tar.gz"),
		)},
		fmt.Sprintf(descFetch, coreRepo, "v1.5.0"): {out: descHeader +
			"  - {name: cluster, path: projects/golem-cluster, shortDescription: Clusters, version: 1.3.0, golemVersion: \">=1.0.0 <2.0.0\"}\n" +
			"  - {name: tools, path: projects/golem-tools, version: 1.0.0}\n"},
		fmt.Sprintf(descFetch, coreRepo, "v1.6.0"): {out: descHeader +
			"  - {name: cluster, path: projects/golem-cluster, version: 1.4.0}\n"},
	})
	CLIVersion = "v1.5.0"
	c, res := refreshOneRepo(t, "Duplicateguid/Golem")
	if res.Err != nil || res.Skipped {
		t.Fatalf("result = %+v", res)
	}
	cr, ok := c.Repo(coreRepo)
	if !ok || cr.Status != StatusOK || !cr.Described || cr.Track != TrackCore || cr.FetchedAt != fixedNow {
		t.Fatalf("entry = %+v", cr)
	}
	if !slices.Equal(cr.Names(), []string{"cluster", "tools"}) {
		t.Fatalf("names = %v", cr.Names())
	}
	checkCorePlugins(t, cr)
	for _, call := range f.calls {
		if strings.Contains(call, "v1.4.0") {
			t.Fatalf("an unusable core release was read: %s", call)
		}
	}
}

func checkCorePlugins(t *testing.T, cr *CachedRepo) {
	t.Helper()
	cluster := cr.Plugins[0]
	if cluster.ShortDescription != "Clusters" || len(cluster.Releases) != 2 {
		t.Fatalf("cluster = %+v", cluster)
	}
	got := cluster.Releases[0]
	asset := got.Assets["linux/amd64"]
	if got.Tag != "v1.5.0" || got.Version != "1.3.0" || got.GolemVersion != ">=1.0.0 <2.0.0" || asset.SHA256 != digestA {
		t.Fatalf("release = %+v", got)
	}
	if cluster.Releases[1].Tag != "v1.6.0" || cluster.Releases[1].Version != "1.4.0" {
		t.Fatalf("latest = %+v", cluster.Releases[1])
	}
	if tools := cr.Plugins[1]; len(tools.Releases) != 1 || tools.Releases[0].Assets["linux/arm64"].Name == "" {
		t.Fatalf("tools = %+v", tools)
	}
}

func TestRefreshCoreTrackDevBuildUsesLatestAndRootDescriptor(t *testing.T) {
	installFake(t, map[string]fakeResp{
		fmt.Sprintf(releasesList, coreRepo): {out: lines(
			rel("v2.0.0-rc.1", true, "golem-plugin-cluster-linux-amd64.tar.gz"),
			rel("v1.6.0", false, "golem-plugin-cluster-linux-amd64.tar.gz"),
		)},
		fmt.Sprintf(rootFetch, coreRepo): {err: fmt.Errorf("%w: HTTP 404", errNotFound)},
	})
	CLIVersion = "dev"
	c, res := refreshOneRepo(t, coreRepo)
	if res.Err != nil {
		t.Fatal(res.Err)
	}
	cr, _ := c.Repo(coreRepo)
	if cr.Described || len(cr.Plugins) != 1 || len(cr.Plugins[0].Releases) != 1 ||
		cr.Plugins[0].Releases[0].Tag != "v1.6.0" {
		t.Fatalf("entry = %+v", cr)
	}
}

const descriptorAsset = "golem-plugins.yaml"

func sharedRepoFake() map[string]fakeResp {
	return map[string]fakeResp{
		fmt.Sprintf(releasesList, pluginsRepo): {out: lines(
			rel("projects/golem-other/v2.0.0", false, "golem-plugin-other-linux-amd64.tar.gz",
				"golem-plugin-semver-linux-amd64.tar.gz", descriptorAsset),
			rel("projects/golem-other/v1.0.0", false, "golem-plugin-other-linux-amd64.tar.gz"),
		)},
		fmt.Sprintf(descFetch, pluginsRepo, "projects/golem-other/v2.0.0"): {out: descHeader +
			"  - {name: other, path: projects/golem-other, tagPattern: \"projects/golem-{name}/v{version}\", version: 2.0.0, golemVersion: \">=1.0.0\"}\n"},
		fmt.Sprintf(rootFetch, pluginsRepo): {out: descHeader +
			"  - {name: other, path: projects/golem-other, tagPattern: \"projects/golem-{name}/v{version}\"}\n" +
			"  - {name: semver, path: projects/golem-semver, tagPattern: \"projects/golem-{name}/v{version}\", shortDescription: Versions}\n"},
		semverRefs: {out: lines(
			"refs/tags/projects/golem-semver/v1.0.0",
			"refs/tags/projects/golem-semver/v1.1.0",
			"refs/tags/projects/golem-semver/v1.0.0-rc.1",
			"refs/tags/projects/golem-semver/v1.2.0/../../x",
			"refs/heads/main",
		)},
		"api repos/duplicateguid/golem-plugins/releases/tags/projects%2Fgolem-semver%2Fv1.1.0 --jq " + releaseJQ: {
			err: fmt.Errorf("%w: HTTP 404", errNotFound)},
		"api repos/duplicateguid/golem-plugins/releases/tags/projects%2Fgolem-semver%2Fv1.0.0 --jq " + releaseJQ: {
			out: rel(semverTag, false, "golem-plugin-semver-linux-amd64.tar.gz", "golem-plugin-other-linux-amd64.tar.gz")},
		"api repos/duplicateguid/golem-plugins/releases/tags/projects%2Fgolem-semver%2Fv1.0.0-rc.1 --jq " + releaseJQ: {
			out: rel("projects/golem-semver/v1.0.0-rc.1", true, "golem-plugin-semver-linux-amd64.tar.gz")},
	}
}

func TestRefreshSharedOwnRepo(t *testing.T) {
	f := installFake(t, sharedRepoFake())
	c, res := refreshOneRepo(t, pluginsRepo)
	if res.Err != nil {
		t.Fatal(res.Err)
	}
	cr, _ := c.Repo(pluginsRepo)
	if !cr.Described || !slices.Equal(cr.Names(), []string{"other", "semver"}) {
		t.Fatalf("entry = %+v", cr)
	}
	other := cr.Plugins[0]
	if len(other.Releases) != 2 || other.Releases[0].Version != "2.0.0" || other.Releases[0].GolemVersion != ">=1.0.0" {
		t.Fatalf("other = %+v", other)
	}
	if _, ok := other.Releases[0].Assets["linux/amd64"]; !ok || len(other.Releases[0].Assets) != 1 {
		t.Fatalf("other's release holds another plugin's asset: %+v", other.Releases[0].Assets)
	}
	semver := cr.Plugins[1]
	if semver.ShortDescription != "Versions" || len(semver.Releases) != 2 {
		t.Fatalf("semver = %+v", semver)
	}
	if semver.Releases[0].Tag != semverTag || semver.Releases[1].Version != "1.0.0-rc.1" || !semver.Releases[1].Prerelease {
		t.Fatalf("semver releases = %+v", semver.Releases)
	}
	for _, call := range f.calls {
		if strings.Contains(call, "..") {
			t.Fatalf("an unsafe tag reached gh: %s", call)
		}
	}
}

func TestRefreshUndescribedOwnRepo(t *testing.T) {
	tests := []struct {
		name     string
		releases string
		want     []string
		version  string
	}{
		{"tags match the default pattern", lines(
			rel("plugins/one/1.2.0", false, "golem-plugin-one-linux-amd64.tar.gz"),
			rel("plugins/one/1.1.0", false, "golem-plugin-one-linux-amd64.tar.gz"),
			rel("nightly", false, "golem-plugin-two-linux-amd64.tar.gz"),
		), []string{"one"}, "1.2.0"},
		{"no tag matches: latest release", lines(
			rel("v3.0.0-beta", true, "golem-plugin-one-linux-amd64.tar.gz"),
			rel("v2.0.0", false, "golem-plugin-one-linux-amd64.tar.gz", "golem-plugin-two-darwin-arm64.tar.gz"),
		), []string{"one", "two"}, ""},
		{"no releases at all", "", nil, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			installFake(t, map[string]fakeResp{
				fmt.Sprintf(releasesList, acmeA): {out: tt.releases},
				fmt.Sprintf(rootFetch, acmeA):    {err: fmt.Errorf("%w: HTTP 404", errNotFound)},
			})
			c, res := refreshOneRepo(t, acmeA)
			if res.Err != nil {
				t.Fatal(res.Err)
			}
			cr, _ := c.Repo(acmeA)
			if cr.Described || !slices.Equal(cr.Names(), tt.want) {
				t.Fatalf("entry = %+v", cr)
			}
			if len(tt.want) > 0 && cr.Plugins[0].Releases[0].Version != tt.version {
				t.Fatalf("version = %q", cr.Plugins[0].Releases[0].Version)
			}
		})
	}
}

func TestRefreshFailureKeepsLastGoodData(t *testing.T) {
	f := installFake(t, sharedRepoFake())
	ix, dir := loadIndex(t, "")
	c := OpenCache(dir)
	now := testNow(t)
	c.now = func() time.Time { return now }
	if res := Refresh(context.Background(), ix, c, []string{pluginsRepo}, false); res[0].Err != nil {
		t.Fatal(res[0].Err)
	}
	later := now.Add(48 * time.Hour)
	c.now = func() time.Time { return later }
	f.resp[fmt.Sprintf(releasesList, pluginsRepo)] = fakeResp{err: errors.New("gh: HTTP 403: rate limit\nmore")}
	res := Refresh(context.Background(), ix, c, []string{pluginsRepo}, true)
	if res[0].Err == nil || res[0].Skipped {
		t.Fatalf("result = %+v", res[0])
	}
	cr, _ := c.Repo(pluginsRepo)
	if cr.Status != StatusError || cr.Error != "gh: HTTP 403: rate limit" || cr.FetchedAt != fixedNow ||
		cr.LastAttemptAt == fixedNow || len(cr.Plugins) != 2 {
		t.Fatalf("entry = %+v", cr)
	}
	if names, ok := c.Offers(pluginsRepo); !ok || len(names) != 2 {
		t.Fatalf("Offers lost the last good data: %v, %v", names, ok)
	}
}

func TestRefreshPartialFailureAndSkips(t *testing.T) {
	installFake(t, map[string]fakeResp{
		fmt.Sprintf(releasesList, acmeA): {out: ""},
		fmt.Sprintf(rootFetch, acmeA):    {err: fmt.Errorf("%w: HTTP 404", errNotFound)},
		fmt.Sprintf(releasesList, acmeB): {err: errors.New("no network")},
	})
	ix, dir := loadIndex(t, "repos:\n  - repo: acme/alpha\n  - repo: acme/beta\n")
	c := OpenCache(dir)
	now := testNow(t)
	c.now = func() time.Time { return now }
	res := Refresh(context.Background(), ix, c, []string{acmeA, acmeB, "ACME/ALPHA", "nobody/here", "../x"}, false)
	if len(res) != 4 {
		t.Fatalf("results = %+v", res)
	}
	if res[0].Err != nil || res[1].Err == nil || !errors.Is(res[2].Err, ErrNotIndexed) || res[3].Err == nil {
		t.Fatalf("results = %+v", res)
	}
	if _, ok := c.Repo(acmeB); !ok {
		t.Fatal("a failed first refresh must still write an error entry")
	}
	res = Refresh(context.Background(), ix, c, []string{acmeA}, true)
	if !res[0].Skipped {
		t.Fatalf("a fresh entry was refreshed: %+v", res[0])
	}
}

func TestRefreshAllWithoutGH(t *testing.T) {
	installFake(t, nil)
	lookPathFn = func(string) (string, error) { return "", errors.New("not found") }
	ix, dir := loadIndex(t, "")
	c := OpenCache(dir)
	res := Refresh(context.Background(), ix, c, nil, false)
	if len(res) != len(ix.Repos()) {
		t.Fatalf("results = %+v", res)
	}
	for _, r := range res {
		if !errors.Is(r.Err, ErrGHMissing) {
			t.Fatalf("result = %+v", r)
		}
		if cr, ok := c.Repo(r.Repo); !ok || cr.Status != StatusError {
			t.Fatalf("entry = %+v", cr)
		}
	}
}

func TestRefreshBadDescriptorFails(t *testing.T) {
	installFake(t, map[string]fakeResp{
		fmt.Sprintf(releasesList, acmeA):                   {out: lines(rel("plugins/one/1.0.0", false, descriptorAsset))},
		fmt.Sprintf(descFetch, acmeA, "plugins/one/1.0.0"): {out: descHeader + "  - {name: ../x, path: x}\n"},
	})
	_, res := refreshOneRepo(t, acmeA)
	if res.Err == nil || !strings.Contains(res.Err.Error(), descriptorAsset) {
		t.Fatalf("result = %+v", res)
	}
}

func TestParseReleasesDropsDraftsAndUnsafeTags(t *testing.T) {
	out := lines(rel("v1.0.0", false), `{"tag":"v2.0.0","draft":true}`, rel("-x", false), rel("a/../b", false))
	rels, err := parseReleases([]byte(out))
	if err != nil || len(rels) != 1 || rels[0].Tag != "v1.0.0" {
		t.Fatalf("rels = %+v, %v", rels, err)
	}
	if _, err := parseReleases([]byte("{\n")); err == nil {
		t.Fatal("bad JSON accepted")
	}
}

func TestParseAssetName(t *testing.T) {
	tests := []struct{ asset, name, platform string }{
		{"golem-plugin-cluster-linux-amd64.tar.gz", "cluster", "linux/amd64"},
		{"golem-plugin-repo-health-darwin-arm64.tar.gz", "repo-health", "darwin/arm64"},
		{"golem-plugin-linux-amd64.tar.gz", "", ""},
		{"golem-plugin-../x-linux-amd64.tar.gz", "", ""},
		{"golem-plugin-a-Linux-amd64.tar.gz", "", ""},
		{"golem-plugin-a-linux-amd64.zip", "", ""},
		{"other-a-linux-amd64.tar.gz", "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.asset, func(t *testing.T) {
			name, platform, ok := parseAssetName(tt.asset)
			if ok != (tt.name != "") || name != tt.name || platform != tt.platform {
				t.Fatalf("got %q %q %v", name, platform, ok)
			}
		})
	}
}

func TestAssetsForIgnoresUnsafeURLsAndDigests(t *testing.T) {
	r := ghRelease{Assets: []ghAsset{
		{Name: "golem-plugin-a-linux-amd64.tar.gz", URL: "http://x/a", Digest: digestPrefix + digestA},
		{Name: "golem-plugin-a-linux-arm64.tar.gz", URL: https + "a", Digest: "md5:abc"},
	}}
	got := assetsFor("a", r)
	if len(got) != 1 || got["linux/arm64"].SHA256 != "" {
		t.Fatalf("assets = %+v", got)
	}
	if assetsFor("b", r) != nil {
		t.Fatal("assets of another plugin returned")
	}
}

func TestCompareVersions(t *testing.T) {
	tests := []struct {
		a, b string
		want int
	}{
		{"1.0.0", "1.0.0", 0},
		{"1.10.0", "1.9.0", 1},
		{"1.0.0", "2.0.0", -1},
		{"1.0.0", "1.0.0-rc.1", 1},
		{"1.0.0-rc.1", "1.0.0", -1},
		{"1.0.0-rc.1", "1.0.0-rc.2", -1},
		{"1.0.0-rc.10", "1.0.0-rc.9", 1},
		{"1.0.0-alpha", "1.0.0-alpha.1", -1},
		{"1.0.0-alpha.1", "1.0.0-alpha.beta", -1},
		{"1.0.0-alpha.beta", "1.0.0-alpha.1", 1},
		{"1.0.0-beta.11", "1.0.0-rc.1", -1},
		{"1.0.0-rc.99999999999999999999", "1.0.0-rc.9999999999999999999", 1},
		{"99999999999999999999.0.0", "2.0.0", 1},
		{"1.007.0", "1.7.0", 0},
	}
	for _, tt := range tests {
		t.Run(tt.a+"_"+tt.b, func(t *testing.T) {
			got := compareVersions(tt.a, tt.b)
			if (got > 0) != (tt.want > 0) || (got < 0) != (tt.want < 0) {
				t.Fatalf("compare = %d, want sign of %d", got, tt.want)
			}
		})
	}
}

func TestTagHandling(t *testing.T) {
	f := &fetcher{entry: RepoEntry{TagPattern: DefaultTagPattern}}
	tests := []struct {
		pattern, name, tag, version string
	}{
		{"", "one", "plugins/one/1.2.3", "1.2.3"},
		{"projects/golem-{name}/v{version}", "semver", semverTag, "1.0.0"},
		{"projects/golem-{name}/v{version}", "semver", "projects/golem-semver/v1.0", ""},
		{"bad {other} {version}", "one", "plugins/one/1.0.0", "1.0.0"},
		{"", "a.b", "plugins/aXb/1.0.0", ""},
	}
	for _, tt := range tests {
		t.Run(tt.pattern+tt.tag, func(t *testing.T) {
			if got := tagVersion(f.tagMatcher(tt.name, tt.pattern), tt.tag); got != tt.version {
				t.Fatalf("version = %q, want %q", got, tt.version)
			}
		})
	}
	if got := escapePath("projects/golem semver/v"); got != "projects/golem%20semver/v" {
		t.Fatalf("escapePath = %q", got)
	}
	if digestHex(digestPrefix+"ABC") != "" || digestHex(digestA) != "" {
		t.Fatal("bad digest accepted")
	}
}
