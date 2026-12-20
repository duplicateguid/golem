package plugin

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/plugin/index"
	"github.com/duplicateguid/golem/projects/golem/internal/plugin/vrange"
	"github.com/duplicateguid/golem/projects/golem/internal/plugin/workspace"
)

// stubLockRefresh records the repos --update refreshes, without the network.
func stubLockRefresh(t *testing.T, err error) *[]string {
	t.Helper()
	var repos []string
	orig := lockRefreshFn
	lockRefreshFn = func(_ *index.Index, _ *index.Cache, repo string) []index.RefreshResult {
		repos = append(repos, repo)
		return []index.RefreshResult{{Repo: repo, Err: err}}
	}
	t.Cleanup(func() { lockRefreshFn = orig })
	return &repos
}

// updateWorkspace declares plugins in a new workspace and runs
// `sync --update` over it.
func updateWorkspace(t *testing.T, pluginDir, plugins, cliVersion string, names ...string) (workspace.Workspace, SyncResult, error) {
	t.Helper()
	w := workspace.Workspace{Root: t.TempDir()}
	declare(t, w, plugins)
	res, err := Sync(pluginDir, SyncOpts{Dir: w.Root, Update: true, CLIVersion: cliVersion, Names: names})
	return w, res, err
}

func readTestLock(t *testing.T, w workspace.Workspace) *workspace.Lock {
	t.Helper()
	l, err := workspace.ReadLock(w)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

// TestSyncUpdate_OwnTrack locks the newest release in range of an own-track
// plugin, with the package of every platform it publishes, and installs it.
func TestSyncUpdate_OwnTrack(t *testing.T) {
	t.Chdir(t.TempDir())
	stubSyncHome(t)
	pluginDir := t.TempDir()
	rel := newOwnRelease(t)
	rel.publish(t, "1.1.0", ownAsset())
	rel.publish(t, "1.0.0", ownAsset())
	otherOS, otherArch := fpOtherPlatform()
	other := pluginAssetName(ownName, otherOS, otherArch)
	r := rel.releases[ownTagPrefix+"1.0.0"]
	r.Assets = append(r.Assets, index.Asset{Name: other, URL: "https://example.com/" + other, Digest: "sha256:" + strings.Repeat("d", 64)},
		index.Asset{Name: "unrelated.txt", URL: "https://example.com/u"})
	rel.releases[ownTagPrefix+"1.0.0"] = r
	refreshed := stubLockRefresh(t, errors.New("offline"))
	ran := fpHooks(t)
	var stderr strings.Builder
	origErr := indexStderr
	indexStderr = &stderr
	t.Cleanup(func() { indexStderr = origErr })

	w, res, err := updateWorkspace(t, pluginDir, "  semver: ~1.0\n", "dev")
	if err != nil {
		t.Fatal(err)
	}
	if !res.LockUpdated || res.Failed() {
		t.Fatalf("result = %+v", res)
	}
	lp := readTestLock(t, w).Plugins[ownName]
	if lp.Version != "1.0.0" || lp.Repo != ownRepo || lp.ReleaseTag != ownTagPrefix+"1.0.0" {
		t.Errorf("locked %+v", lp)
	}
	if got := lp.Platforms(); !slices.Equal(got, sortedOf(currentPlatform(), otherOS+"/"+otherArch)) {
		t.Errorf("platforms = %v", got)
	}
	if a, _ := lp.Asset(currentPlatform()); a.SHA256 != sha256Hex(rel.body) {
		t.Errorf("this platform's sha = %s", a.SHA256)
	}
	if a, _ := lp.Asset(otherOS + "/" + otherArch); a.SHA256 != strings.Repeat("d", 64) {
		t.Errorf("the other platform's sha = %s, want the published digest", a.SHA256)
	}
	if !slices.Equal(*refreshed, []string{ownRepo}) || !strings.Contains(stderr.String(), "could not refresh the plugin cache of "+ownRepo) {
		t.Errorf("refreshed %v, stderr %q", *refreshed, stderr.String())
	}
	if len(*ran) != 0 {
		t.Errorf("hooks ran: %v", *ran)
	}
	if activeVersionOf(t, pluginDir, ownName) != "1.0.0" {
		t.Error("the locked version was not installed")
	}
}

func sortedOf(s ...string) []string {
	slices.Sort(s)
	return s
}

// TestSyncUpdate_CoreTrack locks the release of the running gol.
func TestSyncUpdate_CoreTrack(t *testing.T) {
	t.Chdir(t.TempDir())
	stubSyncHome(t)
	stubLockRefresh(t, nil)
	rel := newFPRelease(t)
	pluginDir := locatePluginDirFn()
	body := fpTarball(t, "tools", "1.4.0", true, true)
	rel.publish("1.4.0", runtime.GOOS, runtime.GOARCH, body)
	orig := downloadAsset
	downloadAsset = func(a releaseAsset, dest string) error {
		if a.URL == "" {
			a.URL = "https://github.com/duplicateguid/golem/releases/download/" + a.Tag + "/" + a.Name
		}
		return orig(a, dest)
	}
	t.Cleanup(func() { downloadAsset = orig })

	w, res, err := updateWorkspace(t, pluginDir, "  tools: ^1.0.0\n", "1.4.0")
	if err != nil {
		t.Fatal(err)
	}
	if r := onlyResult(t, res); r.Err != nil || len(r.Notes) != 0 {
		t.Fatalf("result = %+v", r)
	}
	lp := readTestLock(t, w).Plugins["tools"]
	if lp.Version != "1.4.0" || lp.Repo != firstPartyRepo || lp.ReleaseTag != "1.4.0" {
		t.Errorf("locked %+v", lp)
	}
	if a, _ := lp.Asset(currentPlatform()); a.SHA256 != sha256Hex(body) {
		t.Errorf("sha = %s", a.SHA256)
	}
	if l := readTestLock(t, w); l.GeneratedBy != "1.4.0" {
		t.Errorf("generatedBy = %s", l.GeneratedBy)
	}

	// The release of another gol has no package of it.
	_, _, err = updateWorkspace(t, pluginDir, "  tools: ^1.0.0\n", "1.9.0")
	if err == nil || !strings.Contains(err.Error(), "resolving tools") {
		t.Errorf("a missing core release = %v", err)
	}
}

func TestSyncUpdate_Refusals(t *testing.T) {
	tests := []struct {
		name    string
		decl    string
		names   []string
		setup   func(t *testing.T, rel *ownRelease)
		wantErr error
		wantMsg string
	}{
		{
			name: "a name that is not declared", decl: "  semver: ^1.0.0\n", names: []string{"other"},
			wantErr: ErrNotDeclared, wantMsg: "other is not declared",
		},
		{
			name: "a first-party name from another repo", decl: "  semver:\n    version: ^1.0.0\n    repo: acme/tools\n",
			wantErr: index.ErrReservedName,
		},
		{
			name: "no release in range", decl: "  semver: ^1.5.0\n",
			wantErr: ErrLockUnresolvable, wantMsg: "has no published release of semver",
		},
		{
			name: "outside the required range", decl: "  semver: ^2.0.0\n",
			wantErr: ErrInvalidLock, wantMsg: "leaves nothing of the required",
		},
		{
			name: "not prebuilt", decl: "  semver: ^1.0.0\n",
			setup:   func(t *testing.T, rel *ownRelease) { repackage(t, rel, fpTarball(t, ownName, "1.0.0", false, true)) },
			wantErr: ErrNotPrebuilt,
		},
		{
			name: "a package outside the range", decl: "  semver: ~1.0\n",
			setup:   func(t *testing.T, rel *ownRelease) { repackage(t, rel, fpTarball(t, ownName, "1.1.0", true, true)) },
			wantErr: ErrLockUnresolvable, wantMsg: "which is not in",
		},
		{
			name: "no package for any platform", decl: "  semver: ^1.0.0\n",
			setup: func(t *testing.T, rel *ownRelease) {
				r := rel.releases[ownTagPrefix+"1.0.0"]
				r.Assets = nil
				rel.releases[ownTagPrefix+"1.0.0"] = r
			},
			wantErr: ErrLockUnresolvable,
		},
		{
			name: "only prereleases", decl: "  semver: ^1.0.0\n",
			setup: func(t *testing.T, rel *ownRelease) {
				r := rel.releases[ownTagPrefix+"1.0.0"]
				r.Prerelease = true
				rel.releases[ownTagPrefix+"1.0.0"] = r
			},
			wantErr: ErrLockUnresolvable,
		},
		{
			name: "listing fails", decl: "  semver: ^1.0.0\n",
			setup:   func(t *testing.T, rel *ownRelease) { rel.refsErr = errors.New("HTTP 500") },
			wantErr: ErrDownloadFailed,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			stubSyncHome(t)
			stubLockRefresh(t, nil)
			rel := newOwnRelease(t)
			rel.publish(t, "1.0.0", ownAsset())
			if tt.setup != nil {
				tt.setup(t, rel)
			}
			w, _, err := updateWorkspace(t, t.TempDir(), tt.decl, "dev", tt.names...)
			assertSyncErr(t, err, tt.wantErr, tt.wantMsg)
			if w.HasLock() {
				t.Error("a failed --update wrote the lock")
			}
		})
	}
}

// repackage serves body as the 1.0.0 release, with its digest.
func repackage(t *testing.T, rel *ownRelease, body []byte) {
	t.Helper()
	rel.body = body
	r := rel.releases[ownTagPrefix+"1.0.0"]
	r.Assets[0].Digest = "sha256:" + sha256Hex(body)
	rel.releases[ownTagPrefix+"1.0.0"] = r
}

func TestKeptEntry(t *testing.T) {
	rng, _ := vrange.Parse("^1.0.0")
	d := workspace.Declared{Name: "acme-tool", Range: rng, Repo: syncRepo}
	prev := workspace.NewLock(strings.Repeat("a", 64), syncCLI)
	prev.Plugins["acme-tool"] = lockedEntry("acme-tool", "1.2.0", syncRepo, strings.Repeat("b", 64))
	outOfRange := workspace.NewLock(strings.Repeat("a", 64), syncCLI)
	outOfRange.Plugins["acme-tool"] = lockedEntry("acme-tool", "2.0.0", syncRepo, strings.Repeat("b", 64))
	otherRepo := workspace.NewLock(strings.Repeat("a", 64), syncCLI)
	otherRepo.Plugins["acme-tool"] = lockedEntry("acme-tool", "1.2.0", "acme/other", strings.Repeat("b", 64))
	tests := []struct {
		name  string
		prev  *workspace.Lock
		names []string
		want  bool
	}{
		{name: "kept when others are updated", prev: prev, names: []string{"other"}, want: true},
		{name: "every plugin updated", prev: prev},
		{name: "this plugin updated", prev: prev, names: []string{"acme-tool"}},
		{name: "no previous lock", names: []string{"other"}},
		{name: "not locked before", prev: workspace.NewLock(strings.Repeat("a", 64), syncCLI), names: []string{"other"}},
		{name: "out of the range now", prev: outOfRange, names: []string{"other"}},
		{name: "from another repo now", prev: otherRepo, names: []string{"other"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, ok := keptEntry(tt.prev, d, tt.names); ok != tt.want {
				t.Errorf("keptEntry = %v, want %v", ok, tt.want)
			}
		})
	}
}

// TestSyncUpdate_KeepsTheOthers: --update naming one plugin re-resolves only
// that one.
func TestSyncUpdate_KeepsTheOthers(t *testing.T) {
	t.Chdir(t.TempDir())
	stubSyncHome(t)
	stubLockRefresh(t, nil)
	f := newSyncFixture(t)
	rel := newOwnRelease(t) // serves every download from here on
	rel.publish(t, "1.0.0", ownAsset())
	decl := declare(t, f.ws, "  acme-tool:\n    version: ^1.0.0\n    repo: acme/tools\n  semver: ^1.0.0\n")
	kept := lockedEntry(syncName, syncVersion, syncRepo, shaOf(f.tarball))
	old := workspace.NewLock(decl.SHA256, syncCLI)
	old.Plugins[syncName] = kept
	old.Plugins[ownName] = lockedEntry(ownName, "1.0.0", ownRepo, strings.Repeat("e", 64))
	if err := workspace.WriteLock(f.ws, old); err != nil {
		t.Fatal(err)
	}
	if _, err := Sync(f.pluginDir, SyncOpts{Dir: f.ws.Root, Update: true, Names: []string{ownName}, CLIVersion: "dev"}); err != nil {
		t.Fatal(err)
	}
	l := readTestLock(t, f.ws)
	if a, _ := l.Plugins[ownName].Asset(currentPlatform()); a.SHA256 != sha256Hex(rel.body) {
		t.Errorf("semver was not re-resolved: %+v", l.Plugins[ownName])
	}
	if a, _ := l.Plugins[syncName].Asset(currentPlatform()); a.SHA256 != shaOf(f.tarball) {
		t.Errorf("acme-tool was not kept: %+v", l.Plugins[syncName])
	}
}

func TestGeneratedBy(t *testing.T) {
	for in, want := range map[string]string{"1.4.0": "1.4.0", "dev": "dev", "": unknownVersion, "a b": unknownVersion} {
		if got := generatedBy(in); got != want {
			t.Errorf("generatedBy(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestAssetDigest(t *testing.T) {
	body := []byte("package bytes")
	stubSyncDownload(t, body)
	tmp := t.TempDir()
	got, err := assetDigest(releaseAsset{Name: "a.tar.gz", Repo: syncRepo, Tag: "v1"}, tmp)
	if err != nil || got != shaOf(body) {
		t.Errorf("assetDigest = %s, %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(tmp, "a.tar.gz")); !errors.Is(err, os.ErrNotExist) {
		t.Error("the download to hash was left behind")
	}
	if got, _ := assetDigest(releaseAsset{Name: "a.tar.gz", Digest: "sha256:" + strings.Repeat("F", 64)}, tmp); got != strings.Repeat("f", 64) {
		t.Errorf("a published digest = %s", got)
	}
	orig := downloadAsset
	downloadAsset = func(releaseAsset, string) error { return errors.New("offline") }
	t.Cleanup(func() { downloadAsset = orig })
	if _, err := assetDigest(releaseAsset{Name: "a.tar.gz", Digest: "md5:x"}, tmp); !errors.Is(err, ErrDownloadFailed) {
		t.Errorf("a failed download = %v", err)
	}
}

func TestFirstTagOfNothing(t *testing.T) {
	if firstTag(nil) != "" {
		t.Error("firstTag(nil) is empty")
	}
}
