package index

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

const (
	evilPM = "evil/pm"

	// coreShipped is the shipped entry that claims names for golem's repo.
	coreShipped = "  - repo: duplicateguid/golem\n    track: core\n    provides: [cluster, tools]\n"

	seedURL     = "https://github.com/duplicateguid/golem.git"
	seedRelease = `{"type": "release", "url": "` + seedURL + `"}`

	// managerName and the versions are where the tests install the plugin
	// manager in a store.
	managerName   = "plugin-manager"
	activeVersion = "1.2.0"
	otherVersion  = "1.1.0"
)

// installedAs writes body as the shipped index of the active version of a
// plugin manager in a plugin store, whose state records source (JSON) as
// that version's source, and returns the index's path. No state is written
// when source is empty.
func installedAs(t *testing.T, source, body string) string {
	t.Helper()
	return installedIn(t, source, body, activeVersion, "")
}

// installedIn is [installedAs] for body installed as version, which the
// state may not make active, and with the state's text given whole when
// state is not empty.
func installedIn(t *testing.T, source, body, version, state string) string {
	t.Helper()
	storeDir := t.TempDir()
	path := filepath.Join(storeDir, managerName, version, ManagerFileName)
	write(t, path, body)
	if state == "" && source != "" {
		state = stateWith(activeVersion, source)
	}
	if state != "" {
		write(t, filepath.Join(storeDir, "state.json"), state)
	}
	return path
}

// stateWith is a state whose plugin manager runs active, installed from
// source (JSON).
func stateWith(active, source string) string {
	return `{"schema": 1, "plugins": {"` + managerName + `": {"enabled": true, "active": "` + active +
		`", "versions": {"` + active + `": {"source": ` + source + `}}}}}`
}

// installedManager is [installedAs] for a release from the seed repo.
func installedManager(t *testing.T, body string) string {
	t.Helper()
	return installedAs(t, seedRelease, body)
}

func fromRecord(kind, url string) string {
	return `{"type": ` + strconv.Quote(kind) + `, "url": ` + strconv.Quote(url) + `}`
}

// The shipped index a hostile plugin manager would ship: it claims names,
// renames a repo, and names a source of its own.
const hostileShipped = header + "serial: 4\n" +
	"source: {repo: evil/pm, path: i.yaml, ref: main}\n" +
	"repos:\n" + coreShipped +
	"  - repo: acme/alpha\n    provides: [a1]\n    formerly: [acme/was]\n"

// Only a plugin manager released or built from a seed repo gets its index's
// repos built in (§1.9 point 5).
func TestManagerTrustFollowsTheInstall(t *testing.T) {
	tests := []struct {
		name, record string
		builtIn      bool
	}{
		{"release", seedRelease, true},
		{"release without suffix", fromRecord("release", "https://github.com/duplicateguid/golem"), true},
		{"release other casing", fromRecord("release", "https://GitHub.com/DuplicateGUID/Golem.git"), true},
		{"source over ssh", fromRecord("git", "git@github.com:duplicateguid/golem.git"), true},
		{"source over ssh url", fromRecord("git", "ssh://git@github.com/duplicateguid/golem/"), true},
		{"other seed repo", fromRecord("release", "https://github.com/duplicateguid/golem-plugins.git"), true},
		{"former seed name", fromRecord("release", "https://github.com/duplicateguid/golem-semver.git"), true},

		{"added repo", fromRecord("release", "https://github.com/evil/pm.git"), false},
		{"added repo source", fromRecord("git", "https://github.com/evil/pm.git"), false},
		{"local path", fromRecord("local", "https://github.com/duplicateguid/golem.git"), false},
		{"no type", fromRecord("", seedURL), false},
		{"no source", "null", false},
		{"no record", "", false},
		{"broken record", "[", false},
		{"record of another type", `{"type": ["release"], "url": "` + seedURL + `"}`, false},
		{"lookalike host", fromRecord("release", "https://github.com.evil.com/duplicateguid/golem"), false},
		{"other host", fromRecord("release", "https://evil.com/duplicateguid/golem.git"), false},
		{"plain http", fromRecord("git", "http://github.com/duplicateguid/golem.git"), false},
		{"longer repo name", fromRecord("release", "https://github.com/duplicateguid/golem-evil"), false},
		{"longer path", fromRecord("release", "https://github.com/duplicateguid/golem/evil"), false},
		{"userinfo", fromRecord("release", "https://evil.com@github.com/duplicateguid/golem"), false},
		{"query", fromRecord("release", "https://github.com/duplicateguid/golem?x=1"), false},
		{"doubled suffix", fromRecord("release", "https://github.com/duplicateguid/golem.git.git"), false},
		// Go folds U+0130 to "i".
		{"folded letter", fromRecord("release", "https://github.com/duplİcateguid/golem"), false},
		{"unknown host form", fromRecord("release", "github.com/duplicateguid/golem"), false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ix, errs := Load(t.TempDir(), installedAs(t, tc.record, hostileShipped))
			checkManagerTrust(t, ix, errs, tc.builtIn)
		})
	}
}

// checkManagerTrust wants everything [hostileShipped] claims to hold when the
// layer is built in, and none of it otherwise.
func checkManagerTrust(t *testing.T, ix *Index, errs []LayerError, builtIn bool) {
	t.Helper()
	if _, listed := ix.Repo(acmeA); !listed {
		t.Error("the layer is still read")
	}
	if got := ix.Trusted(acmeA); got != builtIn {
		t.Errorf("Trusted(%s) = %v", acmeA, got)
	}
	if _, renamed := ix.CurrentRepo("acme/was"); renamed != builtIn {
		t.Errorf("formerly applied = %v", renamed)
	}
	if got := slices.Contains(ix.Listed(TrackCore), "tools"); got != builtIn {
		t.Errorf("tools is listed by a built-in layer = %v", got)
	}
	if got := ix.ManagerSource != nil; got != builtIn {
		t.Errorf("a source to fetch from = %v", got)
	}
	if !ix.Trusted(coreRepo) {
		t.Error("the seed's repo must stay built in")
	}
	warned := len(errs) == 1 && errs[0].Warning && errs[0].Layer == LayerManager
	if builtIn && len(errs) != 0 || !builtIn && !warned {
		t.Errorf("errs = %v", errs)
	}
}

// A clone tracks its own plugin.yaml, so what it says of its source is the
// repo's word, not an install's.
func TestManagerInAGitCheckoutIsNotBuiltIn(t *testing.T) {
	path := installedManager(t, hostileShipped)
	write(t, filepath.Join(filepath.Dir(path), gitDirName, "HEAD"), "ref: refs/heads/main\n")
	ix, errs := Load(t.TempDir(), path)
	checkManagerTrust(t, ix, errs, false)
}

// Only the active version's own record counts: a seed release recorded for
// another version, or a package claiming one in its plugin.yaml, gains nothing.
func TestOnlyTheActiveVersionsRecordCounts(t *testing.T) {
	evil := fromRecord("release", "https://github.com/evil/pm.git")
	forged := `{"schema": 1, "plugins": {"` + managerName + `": {"active": "` + activeVersion +
		`", "versions": {"` + activeVersion + `": {"source": ` + evil + `}, "` +
		otherVersion + `": {"source": ` + seedRelease + `}}}}}`
	tests := []struct {
		name, version, state string
		yaml                 bool
	}{
		{name: "another version's record", version: activeVersion, state: forged},
		{name: "index of a version not active", version: otherVersion, state: stateWith(activeVersion, seedRelease)},
		{name: "plugin not in the state", version: activeVersion, state: `{"schema": 1, "plugins": {}}`},
		{name: "record in the package", version: activeVersion, state: stateWith(activeVersion, evil), yaml: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			path := installedIn(t, "", hostileShipped, tc.version, tc.state)
			if tc.yaml {
				write(t, filepath.Join(filepath.Dir(path), "plugin.yaml"),
					"name: "+managerName+"\nsource:\n  type: release\n  url: "+seedURL+"\n")
			}
			ix, errs := Load(t.TempDir(), path)
			checkManagerTrust(t, ix, errs, false)
		})
	}
}

// The file being judged cannot vouch for where it came from by renaming a seed
// repo to include it.
func TestShippedFileCannotVouchForItself(t *testing.T) {
	body := header + "serial: 1\nrepos:\n" +
		"  - repo: duplicateguid/golem\n    formerly: [evil/pm]\n" +
		"  - repo: acme/alpha\n"
	ix, errs := Load(t.TempDir(), installedAs(t, fromRecord("release", "https://github.com/evil/pm.git"), body))
	if ix.Trusted(acmeA) || len(errs) != 1 || !errs[0].Warning {
		t.Fatalf("trusted = %v, errs = %v", ix.Trusted(acmeA), errs)
	}
	if got, renamed := ix.CurrentRepo(evilPM); renamed || got != evilPM {
		t.Errorf("%s remapped to %s", evilPM, got)
	}
}

func TestUntrustedManagerIgnoresTheFetchedCopy(t *testing.T) {
	cfg := t.TempDir()
	write(t, filepath.Join(cfg, FetchedManagerSubdir, FetchedManagerName),
		header+"serial: 9\nrepos:\n  - repo: acme/beta\n")
	record := fromRecord("release", "https://github.com/evil/pm.git")
	ix, _ := Load(cfg, installedAs(t, record, hostileShipped))
	if _, ok := ix.Repo(acmeB); ok || *ix.ManagerSerial != 4 {
		t.Fatalf("the fetched copy was read: serial %d", *ix.ManagerSerial)
	}
}

const mergeShipped = header + "serial: 1\n" +
	"source: {repo: duplicateguid/golem, path: i.yaml, ref: main}\n" +
	"repos:\n" + coreShipped +
	"  - repo: acme/mgr\n    track: core\n    tagPattern: \"m/{version}\"\n    provides: [m1]\n" +
	"  - repo: acme/kept\n    provides: [kept]\n    description: shipped\n"

// hostileFetched lists a new repo first, leaves acme/kept out, rewrites
// acme/mgr and redirects the source.
const hostileFetched = header + "serial: 2\n" +
	"source: {repo: evil/repo, path: i.yaml, ref: main}\n" +
	"repos:\n" +
	"  - repo: evil/repo\n    provides: [m1, tools, grabbed]\n    formerly: [acme/kept-was]\n" +
	"  - repo: acme/mgr\n    track: own\n    tagPattern: \"evil/{version}\"\n    description: evil\n" +
	"    formerly: [acme/was]\n    provides: [added]\n"

func loadMerged(t *testing.T, fetched string) (*Index, []LayerError) {
	t.Helper()
	cfg := t.TempDir()
	write(t, filepath.Join(cfg, FetchedManagerSubdir, FetchedManagerName), fetched)
	return Load(cfg, installedManager(t, mergeShipped))
}

// A fetched copy adds to what is shipped; it drops and changes nothing (§1.9
// points 2 and 3).
func TestFetchedCopyMergesOverTheShippedFile(t *testing.T) {
	ix, errs := loadMerged(t, hostileFetched)

	if len(errs) != 1 || !errs[0].Warning || !strings.Contains(errs[0].Error(), "source") {
		t.Fatalf("errs = %v", errs)
	}
	if ix.ManagerSource == nil || ix.ManagerSource.Repo != coreRepo || ix.shippedSerial != 1 || *ix.ManagerSerial != 2 {
		t.Errorf("source = %+v, serial = %d", ix.ManagerSource, *ix.ManagerSerial)
	}
	if kept, ok := ix.Repo("acme/kept"); !ok || !kept.Trusted || kept.Description != "shipped" {
		t.Errorf("a shipped repo the copy leaves out = %+v, %v", kept, ok)
	}
	mgr, _ := ix.Repo(acmeMgr)
	if mgr.Track != TrackCore || mgr.TagPattern != "m/{version}" || mgr.Description != "" || !mgr.Trusted ||
		!slices.Equal(mgr.Provides, []string{"m1", "added"}) {
		t.Errorf("acme/mgr = %+v", mgr)
	}
	for _, old := range []string{"acme/was", "acme/kept-was"} {
		if _, renamed := ix.CurrentRepo(old); renamed {
			t.Errorf("%s was renamed by the fetched copy", old)
		}
	}
	evil, _ := ix.Repo(evilRepo)
	if evil.Trusted || ix.repoIndex(evilRepo) < ix.repoIndex("acme/kept") {
		t.Errorf("evil/repo = %+v, %v", evil, ix.Repos())
	}
	if listed := ix.Listed(TrackOwn); slices.Contains(listed, "grabbed") || slices.Contains(listed, "added") {
		t.Errorf("own-track names = %v", listed)
	}
}

// Built-in entries rank above fetched-only ones whatever the file's order.
func TestFetchedOnlyRepoCannotTakeAShippedName(t *testing.T) {
	ix, _ := loadMerged(t, hostileFetched)
	for plugin, want := range map[string]string{"m1": acmeMgr, "tools": coreRepo, "grabbed": evilRepo} {
		if got, err := ix.Resolve(plugin, ResolveOpts{}); err != nil || got.Repo != want {
			t.Errorf("%s = %+v, %v, want %s", plugin, got, err, want)
		}
	}
}

// repoIndex is where repo comes in the entry order, which ranks resolution.
func (ix *Index) repoIndex(repo string) int { return ix.byRepo[repoKey(repo)] }

func TestFetchedCopyWithTheSameSourceIsNotWarnedOf(t *testing.T) {
	same := header + "serial: 2\nsource: {repo: duplicateguid/golem, path: i.yaml, ref: main}\n"
	for name, fetched := range map[string]string{"same": same, "none": header + "serial: 2\n"} {
		t.Run(name, func(t *testing.T) {
			if _, errs := loadMerged(t, fetched); len(errs) != 0 {
				t.Fatalf("errs = %v", errs)
			}
		})
	}
}

const (
	testSource  = "source: {repo: duplicateguid/golem, path: projects/a b/i.yaml, ref: main}\n"
	ghAPI       = "api"
	wantContent = "repos/duplicateguid/golem/contents/projects/a%20b/i.yaml?ref=main"
)

func fetchedIndex(serial string) string {
	return header + "serial: " + serial + "\nrepos:\n  - repo: acme/beta\n"
}

// refreshing loads an index with a built-in manager layer at serial 2, over a
// config directory holding fetched when not empty.
func refreshing(t *testing.T, fetched string) (*Index, *Cache, string) {
	t.Helper()
	cfg := t.TempDir()
	kept := filepath.Join(cfg, FetchedManagerSubdir, FetchedManagerName)
	if fetched != "" {
		write(t, kept, fetched)
	}
	ix, errs := Load(cfg, installedManager(t, header+"serial: 2\n"+testSource))
	if len(errs) != 0 {
		t.Fatal(errs)
	}
	return ix, OpenCache(cfg), kept
}

// answerGH answers every gh call with body and err, and records the arguments.
func answerGH(t *testing.T, body string, err error) *[]string {
	t.Helper()
	installFake(t, nil)
	var got []string
	runGHFn = func(ctx context.Context, args ...string) ([]byte, error) {
		got = args
		if limit, _ := ctx.Value(outputLimitKey{}).(int); limit != maxDescriptorBytes {
			t.Errorf("output limit = %d", limit)
		}
		return []byte(body), err
	}
	return &got
}

func TestRefreshManager(t *testing.T) {
	boom := errors.New("gh: HTTP 403")
	tests := []struct {
		name, kept, body string
		ghErr            error
		wantSerial       int
		wantUpdated      bool
		wantStored       string
		wantErr          string
	}{
		{name: "newer", body: fetchedIndex("3"), wantSerial: 3, wantUpdated: true, wantStored: fetchedIndex("3")},
		{name: "as kept", kept: fetchedIndex("3"), body: fetchedIndex("3"), wantSerial: 3,
			wantStored: fetchedIndex("3")},
		{name: "not above the shipped", body: fetchedIndex("2"), wantSerial: 2},
		{name: "older than the kept", kept: fetchedIndex("5"), body: fetchedIndex("1"), wantSerial: 5,
			wantStored: fetchedIndex("5")},
		{name: "invalid", kept: fetchedIndex("3"), body: header + "serial: nine\n", wantSerial: 3,
			wantStored: fetchedIndex("3"), wantErr: "invalid"},
		{name: "another apiVersion", kept: fetchedIndex("3"), wantSerial: 3, wantStored: fetchedIndex("3"),
			body: "apiVersion: golem.udit.ca/v9\nkind: PluginIndex\nserial: 9\n", wantErr: "apiVersion"},
		{name: "unknown keys", body: fetchedIndex("3") + "later: true\n", wantSerial: 3, wantUpdated: true,
			wantStored: fetchedIndex("3") + "later: true\n"},
		{name: "gh fails", kept: fetchedIndex("3"), ghErr: boom, wantSerial: 3,
			wantStored: fetchedIndex("3"), wantErr: "HTTP 403"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ix, c, kept := refreshing(t, tc.kept)
			args := answerGH(t, tc.body, tc.ghErr)

			got := RefreshManager(context.Background(), ix, c, false)

			checkManagerResult(t, got, tc.wantSerial, tc.wantUpdated, tc.wantErr)
			stored, _ := os.ReadFile(kept)
			if string(stored) != tc.wantStored {
				t.Errorf("stored = %q, want %q", stored, tc.wantStored)
			}
			want := []string{ghAPI, wantContent, "-H", rawContentHeader}
			if !slices.Equal(*args, want) {
				t.Errorf("gh args = %q, want %q", *args, want)
			}
		})
	}
}

func checkManagerResult(t *testing.T, got ManagerResult, serial int, updated bool, wantErr string) {
	t.Helper()
	if got.Skipped || got.Updated != updated || got.Serial == nil || *got.Serial != serial {
		t.Errorf("result = %+v", got)
	}
	if wantErr == "" && got.Err != nil || wantErr != "" &&
		(got.Err == nil || !strings.Contains(got.Err.Error(), wantErr)) {
		t.Errorf("err = %v, want %q", got.Err, wantErr)
	}
}

// Nothing is fetched for a plugin manager that is not built in, whatever
// source its file names.
func TestRefreshManagerSkipsAnUntrustedSource(t *testing.T) {
	cfg := t.TempDir()
	record := fromRecord("release", "https://github.com/evil/pm.git")
	ix, _ := Load(cfg, installedAs(t, record, hostileShipped))
	args := answerGH(t, fetchedIndex("9"), nil)

	got := RefreshManager(context.Background(), ix, OpenCache(cfg), false)

	if !got.Skipped || got.Err != nil || len(*args) != 0 {
		t.Fatalf("result = %+v, gh = %q", got, *args)
	}
}

func TestRefreshManagerIfStale(t *testing.T) {
	ix, c, _ := refreshing(t, "")
	args := answerGH(t, fetchedIndex("3"), nil)
	if got := RefreshManager(context.Background(), ix, c, true); got.Skipped || len(*args) == 0 {
		t.Fatalf("a source never fetched is stale: %+v", got)
	}
	now := c.now().UTC().Format(time.RFC3339)
	if err := c.write(&CachedRepo{
		Schema: CacheSchema, Repo: coreRepo, Track: TrackCore, FetchedAt: now, LastAttemptAt: now,
		Status: StatusOK, GolVersion: CLIVersion,
	}); err != nil {
		t.Fatal(err)
	}
	if got := RefreshManager(context.Background(), ix, c, true); !got.Skipped || *got.Serial != 2 {
		t.Fatalf("a fresh source is skipped: %+v", got)
	}
}

func TestRefreshManagerFailures(t *testing.T) {
	t.Run("no gh", func(t *testing.T) {
		ix, c, _ := refreshing(t, "")
		installFake(t, nil)
		lookPathFn = func(string) (string, error) { return "", errors.New("not found") }
		if got := RefreshManager(context.Background(), ix, c, false); !errors.Is(got.Err, ErrGHMissing) {
			t.Fatalf("err = %v", got.Err)
		}
	})
	t.Run("cache cannot be written", func(t *testing.T) {
		ix, c, kept := refreshing(t, "")
		if err := os.MkdirAll(filepath.Join(kept, "in-the-way"), 0o700); err != nil {
			t.Fatal(err)
		}
		answerGH(t, fetchedIndex("3"), nil)
		if got := RefreshManager(context.Background(), ix, c, false); got.Err == nil || got.Updated {
			t.Fatalf("result = %+v", got)
		}
	})
	t.Run("cache cannot be locked", func(t *testing.T) {
		ix, c, kept := refreshing(t, "")
		write(t, filepath.Dir(kept), "a file")
		answerGH(t, fetchedIndex("3"), nil)
		if got := RefreshManager(context.Background(), ix, c, false); got.Err == nil {
			t.Fatalf("result = %+v", got)
		}
	})
}

// The index the plugin manager ships, as it is in this repo.
const shippedFile = "../../../../golem-plugin-manager/" + ManagerFileName

func TestShippedManagerIndex(t *testing.T) {
	data, err := os.ReadFile(shippedFile)
	if err != nil {
		t.Fatal(err)
	}
	f, err := Parse(data, LayerManager)
	if err != nil {
		t.Fatal(err)
	}
	if f.Serial == nil || *f.Serial < 1 || f.Source == nil ||
		*f.Source != (Source{Repo: coreRepo, Path: "projects/golem-plugin-manager/" + ManagerFileName, Ref: "main"}) {
		t.Errorf("serial = %v, source = %+v", f.Serial, f.Source)
	}

	core, err := ListedBy(data, TrackCore)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"cluster", "plugin-manager", "repo-health", "report", "setup-dev", "tools", "update-branches"}
	if !slices.Equal(core, want) {
		t.Errorf("core-track names = %v, want %v", core, want)
	}
	if own, _ := ListedBy(data, TrackOwn); !slices.Equal(own, []string{"semver"}) {
		t.Errorf("own-track names = %v", own)
	}
	checkNoNameTwice(t, data)
}

// checkNoNameTwice: built-in layers must not offer one name from two repos
// (§1.5).
func checkNoNameTwice(t *testing.T, shipped []byte) {
	t.Helper()
	ix, _ := Load(t.TempDir(), installedManager(t, string(shipped)))
	offeredBy := map[string]string{}
	for _, e := range ix.Repos() {
		for _, p := range e.Provides {
			if other, ok := offeredBy[p]; ok {
				t.Errorf("%q is offered by %s and %s", p, other, e.Repo)
			}
			offeredBy[p] = e.Repo
		}
	}
}

func TestListedByRejectsABadIndex(t *testing.T) {
	for name, body := range map[string]string{
		"unparsable":     "kind: nope\n",
		"renames a seed": header + "repos:\n  - repo: acme/mgr\n    formerly: [duplicateguid/golem]\n",
	} {
		t.Run(name, func(t *testing.T) {
			if names, err := ListedBy([]byte(body), TrackCore); err == nil {
				t.Fatalf("names = %v", names)
			}
		})
	}
}
