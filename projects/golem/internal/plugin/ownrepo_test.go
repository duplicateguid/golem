package plugin

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/plugin/index"
	"github.com/duplicateguid/golem/projects/golem/internal/plugin/vrange"
)

// Resolver tests for an own-track repo, over the seed entry
// duplicateguid/golem-plugins (§1.7): tags projects/golem-semver/vX.Y.Z,
// listed by prefix (§1.8.4).
const (
	ownName      = "semver"
	ownRepo      = "duplicateguid/golem-plugins"
	ownRefs      = "repos/" + ownRepo + "/git/matching-refs/tags/projects/golem-semver/v"
	ownTagsPath  = "repos/" + ownRepo + "/releases/tags/"
	ownRepoURL   = "https://github.com/" + ownRepo + ".git"
	ownTagPrefix = "projects/golem-semver/v"
	formerURL    = "https://github.com/duplicateguid/golem-semver.git"
)

// ownRelease fakes the releases of the plugins repo.
type ownRelease struct {
	refs      []string // tags, as matching-refs lists them
	releases  map[string]index.Release
	body      []byte
	refsErr   error
	endpoints []string
}

func newOwnRelease(t *testing.T) *ownRelease {
	t.Helper()
	r := &ownRelease{releases: map[string]index.Release{}}
	stubRunCommand(t, func(name string, args ...string) ([]byte, error) {
		if name != "gh" || len(args) < 2 {
			return nil, fmt.Errorf("unexpected command %s %q", name, args)
		}
		r.endpoints = append(r.endpoints, args[1])
		if args[1] == ownRefs {
			var out strings.Builder
			for _, tag := range r.refs {
				out.WriteString("refs/tags/" + tag + "\n")
			}
			return []byte(out.String()), r.refsErr
		}
		tag, err := url.PathUnescape(strings.TrimPrefix(args[1], ownTagsPath))
		release, ok := r.releases[tag]
		if err != nil || !ok {
			return []byte("gh: Not Found (HTTP 404)"), errors.New("exit status 1")
		}
		out, err := json.Marshal(release)
		return out, err
	})
	stubDownloadFile(t, func(_, dest string) error { return os.WriteFile(dest, r.body, 0o600) })
	stubRunGit(t, func(args ...string) (string, error) {
		t.Errorf("a bare-name install must not fall back to git: git %q", args)
		return "", errors.New("unexpected git")
	})
	return r
}

// publish adds the release of version, holding the plugin under asset. Every
// release serves the last published bytes, so a test downloading an older
// one must publish it last.
func (r *ownRelease) publish(t *testing.T, version, asset string) {
	t.Helper()
	r.publishAs(t, ownTagPrefix+version, version, asset, index.Release{})
}

// publishAs publishes tag, with release's draft and prerelease flags.
func (r *ownRelease) publishAs(t *testing.T, tag, version, asset string, release index.Release) {
	t.Helper()
	r.body = fpTarball(t, ownName, version, true, true)
	u := "https://github.com/" + ownRepo + "/releases/download/" + tag + "/" + asset
	r.refs = append(r.refs, tag)
	release.Tag = tag
	release.Assets = []index.Asset{{Name: asset, URL: u, Digest: "sha256:" + sha256Hex(r.body)}}
	r.releases[tag] = release
}

// tagEndpoint is the endpoint reading the release tagged tag.
func tagEndpoint(tag string) string { return ownTagsPath + url.PathEscape(tag) }

// ownAsset is the asset name golem looks for on this platform.
func ownAsset() string {
	return pluginAssetName(ownName, runtime.GOOS, runtime.GOARCH)
}

// TestOwnRepoInstall covers a bare-name install of an own-track plugin, and
// installing it again over the result.
func TestOwnRepoInstall(t *testing.T) {
	tests := []struct {
		name        string
		nextVersion string
		// nextHolds is the version the next release's manifest holds, when it
		// is not the tag's.
		nextHolds string
		wantErrIn []string
		wantWas   string
		wantNow   string
	}{
		{name: "same release is kept", nextVersion: "1.0.0"},
		{name: "same version from a newer release is kept and reported", nextVersion: "1.0.1", nextHolds: "1.0.0",
			wantWas: ownTagPrefix + "1.0.0", wantNow: ownTagPrefix + "1.0.1"},
		{name: "another version is refused", nextVersion: "1.1.0", wantErrIn: []string{
			"the newest 1.x " + ownRepo + " release holds v1.1.0", "`gol plugin update semver`"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			pluginDir := t.TempDir()
			rel := newOwnRelease(t)
			rel.publish(t, "1.0.0", ownAsset())
			// The CLI's version does not select the plugin's release.
			opts := InstallOpts{CLIVersion: "5.1.0"}

			first, err := InstallDetailed(ownName, pluginDir, opts)
			if err != nil {
				t.Fatalf("InstallDetailed(semver) error = %v", err)
			}
			if first.Manifest.Source.URL != ownRepoURL || first.Manifest.Source.ReleaseTag != ownTagPrefix+"1.0.0" {
				t.Errorf("install record = %+v, want release 1.0.0 of %s", first.Manifest.Source, ownRepoURL)
			}

			if tt.nextVersion != "1.0.0" {
				rel.publishAs(t, ownTagPrefix+tt.nextVersion, cmp.Or(tt.nextHolds, tt.nextVersion), ownAsset(), index.Release{})
			}
			res, err := InstallDetailed(ownName, pluginDir, opts)
			newest := ownTagPrefix + tt.nextVersion
			want := []string{ownRefs, tagEndpoint(ownTagPrefix + "1.0.0"), ownRefs, tagEndpoint(newest)}
			if !slices.Equal(rel.endpoints, want) {
				t.Errorf("queried %q, want %q", rel.endpoints, want)
			}
			if tt.wantErrIn != nil {
				assertErrParts(t, err, tt.wantErrIn)
				return
			}
			if err != nil {
				t.Fatalf("second InstallDetailed(semver) error = %v", err)
			}
			if !res.AlreadyInstalled || res.ReleasedBy != ownRepo {
				t.Errorf("result = %+v, want already installed from %s", res, ownRepo)
			}
			if res.InstalledRelease != tt.wantWas || res.ResolvedRelease != tt.wantNow {
				t.Errorf("drift = %q to %q, want %q to %q",
					res.InstalledRelease, res.ResolvedRelease, tt.wantWas, tt.wantNow)
			}
		})
	}
}

func TestOwnRepoUpdate(t *testing.T) {
	t.Chdir(t.TempDir())
	pluginDir := t.TempDir()
	rel := newOwnRelease(t)
	rel.publish(t, "1.0.0", ownAsset())
	if _, err := Install(ownName, pluginDir, InstallOpts{}); err != nil {
		t.Fatalf("Install(semver) error = %v", err)
	}
	rel.publish(t, "1.1.0", ownAsset())

	res, err := UpdateWithOpts(ownName, pluginDir, UpdateOpts{CLIVersion: "5.1.0"})
	if err != nil {
		t.Fatalf("UpdateWithOpts(semver) error = %v", err)
	}
	if res.UpToDate || res.Skipped || res.NewVersion != "1.1.0" {
		t.Errorf("result = %+v, want an update to 1.1.0", res)
	}
	if got := installedSourceOf(t, pluginDir, ownName); got.ReleaseTag != ownTagPrefix+"1.1.0" {
		t.Errorf("recorded release = %q, want 1.1.0", got.ReleaseTag)
	}
}

// TestOwnRepoUpdate_FollowsTheRename: an install recording the repo's former
// name resolves through the seed's formerly, updates from the new repo, says
// so and records it (§1.5 point 1, §1.8.5).
func TestOwnRepoUpdate_FollowsTheRename(t *testing.T) {
	t.Chdir(t.TempDir())
	pluginDir := t.TempDir()
	rel := newOwnRelease(t)
	rel.publish(t, "1.0.0", ownAsset())
	if _, err := Install(ownName, pluginDir, InstallOpts{}); err != nil {
		t.Fatal(err)
	}
	setTestSource(t, pluginDir, ownName, &SourceInfo{Type: sourceTypeRelease, URL: formerURL})
	var stderr strings.Builder
	orig := indexStderr
	indexStderr = &stderr
	t.Cleanup(func() { indexStderr = orig })

	res, err := UpdateWithOpts(ownName, pluginDir, UpdateOpts{})
	if err != nil || res.Skipped {
		t.Fatalf("UpdateWithOpts = %+v, %v", res, err)
	}
	if got := installedSourceOf(t, pluginDir, ownName); got.URL != ownRepoURL {
		t.Errorf("recorded repo = %q, want %q", got.URL, ownRepoURL)
	}
	if want := "semver: duplicateguid/golem-semver is now " + ownRepo; !strings.Contains(stderr.String(), want) {
		t.Errorf("stderr = %q, want %q", stderr.String(), want)
	}
}

// TestOwnRepoUpdate_StaysOnTheCompatibleMajor keeps a newer major from being
// installed or updated to.
func TestOwnRepoUpdate_StaysOnTheCompatibleMajor(t *testing.T) {
	t.Chdir(t.TempDir())
	pluginDir := t.TempDir()
	rel := newOwnRelease(t)
	rel.publish(t, "1.0.0", ownAsset())
	rel.refs = append(rel.refs, ownTagPrefix+"2.0.0")

	res, err := InstallDetailed(ownName, pluginDir, InstallOpts{})
	if err != nil || res.Manifest.Version != "1.0.0" {
		t.Fatalf("InstallDetailed(semver) = %+v, %v; want 1.0.0", res, err)
	}
	updated, err := UpdateWithOpts(ownName, pluginDir, UpdateOpts{})
	if err != nil || !updated.UpToDate {
		t.Errorf("UpdateWithOpts(semver) = %+v, %v; want up to date", updated, err)
	}
	if slices.Contains(rel.endpoints, tagEndpoint(ownTagPrefix+"2.0.0")) {
		t.Error("a release of another major was read")
	}
}

func TestCandidateTags(t *testing.T) {
	tests := []struct {
		name, listing string
		want          []string
	}{
		{name: "none"},
		{name: "by version, not by listing order",
			listing: "refs/tags/projects/golem-semver/v1.0.1\nrefs/tags/projects/golem-semver/v1.10.0\nrefs/tags/projects/golem-semver/v1.9.0\n",
			want:    []string{"projects/golem-semver/v1.10.0", "projects/golem-semver/v1.9.0", "projects/golem-semver/v1.0.1"}},
		{name: "other majors are passed over",
			listing: "refs/tags/projects/golem-semver/v2.0.0\nrefs/tags/projects/golem-semver/v1.0.0",
			want:    []string{"projects/golem-semver/v1.0.0"}},
		{name: "prereleases and foreign tags are passed over",
			listing: "refs/tags/projects/golem-semver/v1.1.0-rc.1\nrefs/tags/v1.0.0\nrefs/tags/projects/golem-other/v1.0.0\n" +
				"refs/tags/projects/golem-semver/v1.0.0;rm\nrefs/tags/projects/golem-semver/v1.0.0/../x"},
		{name: "duplicates are listed once",
			listing: "projects/golem-semver/v1.0.0\nrefs/tags/projects/golem-semver/v1.0.0\nrefs/tags/projects/golem-semver/v1.0.0",
			want:    []string{"projects/golem-semver/v1.0.0"}},
		{name: "versions that overflow or have leading zeros are passed over",
			listing: "refs/tags/projects/golem-semver/v1.99999999999999999999.0\nrefs/tags/projects/golem-semver/v01.3.0\n" +
				"refs/tags/projects/golem-semver/v1.03.0\nrefs/tags/projects/golem-semver/v1.0.0",
			want: []string{"projects/golem-semver/v1.0.0"}},
		{name: "tags that are not versions are passed over",
			listing: "refs/tags/plugins/semver/1.0.0\nrefs/tags/v1.0.0-rc.1\nrefs/tags/projects/golem-semver/vnext\n" +
				"refs/tags/projects/golem-semver/v1.0"},
		{name: "short lines are passed over", listing: "v1.0.0\n\nrefs/tags/\nrefs\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ownCandidates(t, tt.listing, inRange(vrange.FromMajor(SemverCompatibleMajor), true))
			if !slices.Equal(got, tt.want) {
				t.Errorf("CandidateTags = %q, want %q", got, tt.want)
			}
		})
	}
	if got := ownCandidates(t, "refs/tags/projects/golem-semver/v2.0.0", inRange(vrange.Range{}, false)); len(got) != 1 {
		t.Errorf("unconstrained CandidateTags = %q, want the 2.0.0 tag", got)
	}
}

// ownCandidates are the candidate tags of listing under the seed's pattern.
func ownCandidates(t *testing.T, listing string, keep func(string) bool) []string {
	t.Helper()
	gh := func(context.Context, ...string) ([]byte, error) { return []byte(listing), nil }
	got, err := index.CandidateTags(context.Background(), gh, ownRepo, ownName,
		"projects/golem-{name}/v{version}", keep)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// TestOwnRepoInstall_ReadsAtMostFiveReleases: the cap counts usable versions
// only, newest first, and junk tags take none of it (§1.8.4).
func TestOwnRepoInstall_ReadsAtMostFiveReleases(t *testing.T) {
	junk := []string{"v1.99999999999999999999.0", "v01.9.0", "vnext", "v1.9", "v1.9.0-rc.1", "v2.0.0"}
	tests := []struct {
		name      string
		published string
		wantErrIn string
	}{
		{name: "the fifth newest is read", published: "1.2.0"},
		{name: "the sixth is not", published: "1.1.0", wantErrIn: "newest tag tried: " + ownTagPrefix + "1.6.0"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			rel := newOwnRelease(t)
			for _, v := range junk {
				rel.refs = append(rel.refs, "projects/golem-semver/"+v)
			}
			rel.publish(t, tt.published, ownAsset())
			for _, v := range []string{"1.1.0", "1.2.0", "1.3.0", "1.4.0", "1.5.0", "1.6.0"} {
				if v != tt.published {
					rel.refs = append(rel.refs, ownTagPrefix+v)
				}
			}

			_, err := Install(ownName, t.TempDir(), InstallOpts{})

			if tt.wantErrIn == "" && err != nil {
				t.Fatalf("Install(semver) error = %v", err)
			}
			if tt.wantErrIn != "" {
				assertErrParts(t, err, []string{tt.wantErrIn})
			}
			// One listing and MaxTagCandidates releases.
			if len(rel.endpoints) != 1+index.MaxTagCandidates {
				t.Errorf("queried %q, want the listing and %d releases", rel.endpoints, index.MaxTagCandidates)
			}
		})
	}
}

// TestOwnRepoInstall_CachedPluginPattern takes the tag pattern from the cached
// plugin entry when it has a valid one (§1.1).
func TestOwnRepoInstall_CachedPluginPattern(t *testing.T) {
	t.Chdir(t.TempDir())
	configDir := useIndexConfigDir(t)
	writeConfigFile(t, filepath.Join(index.OpenCache(configDir).Dir(), "duplicateguid__golem-plugins.json"),
		fmt.Sprintf(`{"schema":%d,"repo":%q,"track":"own","fetchedAt":"2026-01-01T00:00:00Z",`+
			`"plugins":[{"name":"semver","tagPattern":"tools/{name}-{version}"}]}`, index.CacheSchema, ownRepo))
	var listed []string
	stubRunCommand(t, func(_ string, args ...string) ([]byte, error) {
		listed = append(listed, args[1])
		return nil, nil
	})

	_, err := Install(ownName, t.TempDir(), InstallOpts{})

	assertErrParts(t, err, []string{"no 1.x release of semver"})
	want := []string{"repos/" + ownRepo + "/git/matching-refs/tags/tools/semver-"}
	if !slices.Equal(listed, want) {
		t.Errorf("queried %q, want %q", listed, want)
	}
}

// useIndexConfigDir points the index and its cache at a new directory.
func useIndexConfigDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	orig := indexConfigDirFn
	indexConfigDirFn = func() string { return dir }
	t.Cleanup(func() { indexConfigDirFn = orig })
	return dir
}

func writeConfigFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// TestOwnRepoUpdate_RenameKeepsAssetProvenance: after a rename the same bytes
// under the new URL are the installed asset and the new URL is recorded;
// anything else is still an asset change.
func TestOwnRepoUpdate_RenameKeepsAssetProvenance(t *testing.T) {
	tag := ownTagPrefix + "1.0.0"
	oldDownload := "https://github.com/duplicateguid/golem-semver/releases/download/" + tag + "/"
	tests := []struct {
		name     string
		record   func(s *SourceInfo)
		wantMove bool
	}{
		{name: "same digest is accepted", record: func(*SourceInfo) {}, wantMove: true},
		{name: "another digest is refused", record: func(s *SourceInfo) { s.SHA256 = strings.Repeat("a", 64) }},
		{name: "another asset file is refused", record: func(s *SourceInfo) { s.AssetURL = oldDownload + "other.tar.gz" }},
		{name: "a move that is no rename is refused", record: func(s *SourceInfo) {
			s.URL = firstPartyRepoURL
			s.AssetURL = "https://github.com/" + firstPartyRepo + "/releases/download/" + tag + "/" + ownAsset()
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			pluginDir := t.TempDir()
			rel := newOwnRelease(t)
			rel.publish(t, "1.0.0", ownAsset())
			first, err := InstallDetailed(ownName, pluginDir, InstallOpts{})
			if err != nil {
				t.Fatal(err)
			}
			newURL := first.Manifest.Source.AssetURL
			record := *first.Manifest.Source
			record.URL = formerURL
			record.AssetURL = oldDownload + ownAsset()
			tt.record(&record)
			setTestSource(t, pluginDir, ownName, &record)

			res, err := UpdateWithOpts(ownName, pluginDir, UpdateOpts{})

			got := installedSourceOf(t, pluginDir, ownName)
			if !tt.wantMove {
				if !errors.Is(err, ErrAssetChanged) || got.URL != record.URL || got.AssetURL != record.AssetURL {
					t.Errorf("update = %v, record = %+v; want ErrAssetChanged and no change", err, got)
				}
				return
			}
			if err != nil || res.AssetChanged || res.Skipped {
				t.Fatalf("UpdateWithOpts = %+v, %v", res, err)
			}
			if got.URL != ownRepoURL || got.AssetURL != newURL || got.SHA256 != record.SHA256 {
				t.Errorf("record = %+v, want the new URLs and the same digest", got)
			}
		})
	}
}

// TestOwnRepoInstall_NoUsableRelease covers the state before the repository
// publishes a release golem can install: the refusal says how to get the
// plugin, and leaves nothing behind.
func TestOwnRepoInstall_NoUsableRelease(t *testing.T) {
	hint := []string{
		"gol plugin install <golem-plugins checkout>/projects/golem-semver",
		"--from-source " + ownRepo,
	}
	tests := []struct {
		name    string
		arrange func(t *testing.T, rel *ownRelease)
		wantIn  []string
	}{
		{
			name:    "tags cannot be listed",
			arrange: func(_ *testing.T, rel *ownRelease) { rel.refsErr = errors.New("HTTP 403: rate limited") },
			wantIn:  []string{"listing " + ownRepo + " releases of semver", "403"},
		},
		{
			name: "a failure naming a tag that holds 404 is not a missing release",
			arrange: func(t *testing.T, rel *ownRelease) {
				rel.refs = []string{ownTagPrefix + "1.404.0"}
				stubRunCommand(t, func(_ string, args ...string) ([]byte, error) {
					if args[1] == ownRefs {
						return []byte("refs/tags/" + rel.refs[0]), nil
					}
					return []byte("gh: " + args[1] + ": HTTP 502"), errors.New("exit status 1")
				})
			},
			wantIn: []string{"fetching " + ownRepo + " release " + ownTagPrefix + "1.404.0"},
		},
		{
			name: "only other majors, drafts, prereleases and tags without a release",
			arrange: func(t *testing.T, rel *ownRelease) {
				rel.refs = []string{ownTagPrefix + "2.0.0", ownTagPrefix + "1.3.0"}
				rel.publishAs(t, ownTagPrefix+"1.2.0", "1.2.0", ownAsset(), index.Release{Draft: true})
				rel.publishAs(t, ownTagPrefix+"1.1.0", "1.1.0", ownAsset(), index.Release{Prerelease: true})
			},
			wantIn: []string{ownRepo + " has no 1.x release of semver (newest tag tried: " + ownTagPrefix + "1.3.0)"},
		},
		{
			name: "release without the plugin asset",
			arrange: func(t *testing.T, rel *ownRelease) {
				rel.publish(t, "1.0.0", "golem-semver_1.0.0_linux_amd64.tar.gz")
			},
			wantIn: []string{"no matching release asset found"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			pluginDir := t.TempDir()
			rel := newOwnRelease(t)
			tt.arrange(t, rel)

			_, err := Install(ownName, pluginDir, InstallOpts{})

			assertErrParts(t, err, append(slices.Clone(tt.wantIn), hint...))
			if entries, _ := os.ReadDir(pluginDir); len(entries) != 0 {
				t.Errorf("refused install left %d entries in the plugin dir", len(entries))
			}
		})
	}
}

// TestOwnRepoSourceResolution keeps a bare name on the index though a plugin
// directory is named like it, and a semver install recorded from the golem repo
// on the own-track resolver.
func TestOwnRepoSourceResolution(t *testing.T) {
	t.Chdir(t.TempDir())
	if !isFirstPartySource(ownName) {
		t.Error("semver does not resolve through the index")
	}
	writePluginFiles(t, ownName, ownName, "1.0.0", "semver")
	if !isFirstPartySource(ownName) {
		t.Error("a plugin directory named semver must not turn the name into a local install")
	}
	if isFirstPartySource("./" + ownName) {
		t.Error("a path to the semver directory must stay a local install")
	}
	if p, ok := indexedRelease(ownName, &SourceInfo{URL: firstPartyRepoURL}); !ok || p.entry.Repo != ownRepo || !p.moved() {
		t.Errorf("a semver install from the golem repo resolves to %+v, %v; want the move to %s", p, ok, ownRepo)
	}
	if _, ok := indexedRelease(ownName, nil); ok {
		t.Error("indexedRelease(nil source) = true")
	}
	if _, ok := indexedRelease(ownName, &SourceInfo{URL: "https://github.com/acme/elsewhere.git"}); ok {
		t.Error("an install from a repo the index does not list resolved through it")
	}
	tools := &indexedPlugin{name: "tools", entry: index.RepoEntry{Repo: firstPartyRepo, Track: index.TrackCore}}
	if got := offeredBy(tools); !strings.Contains(got, "this golem") {
		t.Errorf("offeredBy(tools) = %q", got)
	}
	other := &indexedPlugin{name: "x", entry: index.RepoEntry{Repo: "acme/x", Track: index.TrackOwn}}
	if got := offeredBy(other); got != "the newest acme/x release holds" {
		t.Errorf("offeredBy(x) = %q", got)
	}
}
