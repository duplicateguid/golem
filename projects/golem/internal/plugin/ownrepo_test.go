package plugin

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"slices"
	"strings"
	"testing"
)

const (
	ownName     = "semver"
	ownEndpoint = "repos/duplicateguid/golem-semver/releases"
	ownRepoURL  = "https://github.com/duplicateguid/golem-semver.git"
)

// ownRelease fakes the releases of the semver plugin's own repository.
type ownRelease struct {
	// releases are releaseListFilter's lines, newest first.
	releases  []string
	assets    map[string]string
	body      []byte
	queryErr  error
	endpoints []string
}

func newOwnRelease(t *testing.T) *ownRelease {
	t.Helper()
	r := &ownRelease{assets: map[string]string{}}
	stubRunCommand(t, func(name string, args ...string) ([]byte, error) {
		if name != "gh" || len(args) < 2 {
			return nil, fmt.Errorf("unexpected command %s %q", name, args)
		}
		r.endpoints = append(r.endpoints, args[1])
		if args[1] == ownEndpoint {
			return []byte(strings.Join(r.releases, "\n") + "\n"), r.queryErr
		}
		return []byte(r.assets[strings.TrimPrefix(args[1], ownEndpoint+"/tags/")]), nil
	})
	stubDownloadFile(t, func(_, dest string) error { return os.WriteFile(dest, r.body, 0o600) })
	stubRunGit(t, func(args ...string) (string, error) {
		t.Errorf("a bare-name install must not fall back to git: git %q", args)
		return "", errors.New("unexpected git")
	})
	return r
}

// publish adds the release tagged tag, holding version of the plugin under the
// asset name asset. Every release serves the last published bytes, so a test
// downloading an older one must publish it last.
func (r *ownRelease) publish(t *testing.T, tag, version, asset string) {
	t.Helper()
	r.body = fpTarball(t, ownName, version, true, true)
	url := "https://github.com/duplicateguid/golem-semver/releases/download/" + tag + "/" + asset
	r.releases = append([]string{tag + " false false"}, r.releases...)
	r.assets[tag] = fpListingLine(asset, url, "sha256:"+sha256Hex(r.body), tag) + "\n"
}

// tagEndpoint is the endpoint listing the assets of the release tagged tag.
func tagEndpoint(tag string) string { return ownEndpoint + "/tags/" + tag }

// ownAsset is the asset name golem looks for on this platform.
func ownAsset() string {
	return pluginAssetName(ownName, runtime.GOOS, runtime.GOARCH)
}

func TestReleaseRepo(t *testing.T) {
	tests := []struct {
		name      string
		wantRepo  string
		wantKnown bool
	}{
		{name: "tools", wantRepo: "golem", wantKnown: true},
		{name: ownName, wantRepo: "golem-semver", wantKnown: true},
		{name: "unknown"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo, known := releaseRepo(tt.name)
			if repo != tt.wantRepo || known != tt.wantKnown {
				t.Errorf("releaseRepo(%q) = %q, %v; want %q, %v", tt.name, repo, known, tt.wantRepo, tt.wantKnown)
			}
		})
	}
	if IsFirstParty(ownName) {
		t.Error("semver is not published on the golem release")
	}
}

// TestOwnRepoInstall covers a bare-name install of a plugin with its own
// repository, and installing it again over the result.
func TestOwnRepoInstall(t *testing.T) {
	tests := []struct {
		name        string
		nextTag     string
		nextVersion string
		wantWas     string
		wantNow     string
		wantErrIn   []string
	}{
		{name: "same release is kept", nextTag: "v1.0.0", nextVersion: "1.0.0"},
		{name: "same version from a newer release is kept and reported",
			nextTag: "v1.0.1", nextVersion: "1.0.0", wantWas: "v1.0.0", wantNow: "v1.0.1"},
		{name: "another version is refused", nextTag: "v1.1.0", nextVersion: "1.1.0", wantErrIn: []string{
			"the newest 1.x duplicateguid/golem-semver release holds v1.1.0", "`gol plugin update semver`"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			pluginDir := t.TempDir()
			rel := newOwnRelease(t)
			rel.publish(t, "v1.0.0", "1.0.0", ownAsset())
			// The CLI's version does not select the plugin's release.
			opts := InstallOpts{CLIVersion: "5.1.0"}

			first, err := InstallDetailed(ownName, pluginDir, opts)
			if err != nil {
				t.Fatalf("InstallDetailed(semver) error = %v", err)
			}
			if first.Manifest.Source.URL != ownRepoURL || first.Manifest.Source.ReleaseTag != "v1.0.0" {
				t.Errorf("install record = %+v, want release v1.0.0 of %s", first.Manifest.Source, ownRepoURL)
			}

			// A release serves the same bytes until another one is published.
			if tt.nextTag != first.Manifest.Source.ReleaseTag {
				rel.publish(t, tt.nextTag, tt.nextVersion, ownAsset())
			}
			res, err := InstallDetailed(ownName, pluginDir, opts)
			want := []string{ownEndpoint, tagEndpoint("v1.0.0"), ownEndpoint, tagEndpoint(tt.nextTag)}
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
			if !res.AlreadyInstalled || res.InstalledRelease != tt.wantWas || res.ResolvedRelease != tt.wantNow {
				t.Errorf("result = %+v, want already installed, releases %q → %q", res, tt.wantWas, tt.wantNow)
			}
			if res.ReleasedBy != "golem-semver" {
				t.Errorf("ReleasedBy = %q, want golem-semver", res.ReleasedBy)
			}
		})
	}
}

func TestOwnRepoUpdate(t *testing.T) {
	t.Chdir(t.TempDir())
	pluginDir := t.TempDir()
	rel := newOwnRelease(t)
	rel.publish(t, "v1.0.0", "1.0.0", ownAsset())
	if _, err := Install(ownName, pluginDir, InstallOpts{}); err != nil {
		t.Fatalf("Install(semver) error = %v", err)
	}
	rel.publish(t, "v1.1.0", "1.1.0", ownAsset())

	res, err := UpdateWithOpts(ownName, pluginDir, UpdateOpts{CLIVersion: "5.1.0"})
	if err != nil {
		t.Fatalf("UpdateWithOpts(semver) error = %v", err)
	}
	if res.UpToDate || res.Skipped || res.NewVersion != "1.1.0" {
		t.Errorf("result = %+v, want an update to 1.1.0", res)
	}
	if got := installedSourceOf(t, pluginDir, ownName); got.ReleaseTag != "v1.1.0" {
		t.Errorf("recorded release = %q, want v1.1.0", got.ReleaseTag)
	}
}

// TestOwnRepoUpdate_StaysOnTheCompatibleMajor keeps a newer major, which the
// repository marks as its latest, from being installed or updated to.
func TestOwnRepoUpdate_StaysOnTheCompatibleMajor(t *testing.T) {
	t.Chdir(t.TempDir())
	pluginDir := t.TempDir()
	rel := newOwnRelease(t)
	rel.publish(t, "v1.0.0", "1.0.0", ownAsset())
	rel.releases = append([]string{"v2.0.0 false false"}, rel.releases...)

	res, err := InstallDetailed(ownName, pluginDir, InstallOpts{})
	if err != nil || res.Manifest.Version != "1.0.0" {
		t.Fatalf("InstallDetailed(semver) = %+v, %v; want 1.0.0", res, err)
	}
	updated, err := UpdateWithOpts(ownName, pluginDir, UpdateOpts{})
	if err != nil || !updated.UpToDate {
		t.Errorf("UpdateWithOpts(semver) = %+v, %v; want up to date", updated, err)
	}
}

func TestHighestStableTag(t *testing.T) {
	tests := []struct {
		name, listing, want string
	}{
		{name: "none", listing: ""},
		{name: "by version, not by listing order",
			listing: "1.0.1 false false\n1.10.0 false false\n1.9.0 false false\n", want: "1.10.0"},
		{name: "other majors are passed over", listing: "v2.0.0 false false\nv1.0.0 false false", want: "v1.0.0"},
		{name: "drafts and prereleases are passed over", listing: "v1.2.0 true false\nv1.1.0 false true"},
		{name: "tags that are not versions are passed over",
			listing: "plugins/semver/1.0.0 false false\nv1.0.0-rc.1 false false\n1.99999999999999999999.0 false false\n"},
		{name: "short lines are passed over", listing: "v1.0.0\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := highestStableTag(tt.listing, SemverCompatibleMajor); got != tt.want {
				t.Errorf("highestStableTag(%q) = %q, want %q", tt.listing, got, tt.want)
			}
		})
	}
}

// TestOwnRepoInstall_NoUsableRelease covers the state before the repository
// publishes a release golem can install: the refusal says how to get the
// plugin, and leaves nothing behind.
func TestOwnRepoInstall_NoUsableRelease(t *testing.T) {
	hint := []string{
		"gol plugin install <golem-semver checkout>/projects/golem-semver",
		"--from-source duplicateguid/golem-semver",
	}
	tests := []struct {
		name    string
		arrange func(t *testing.T, rel *ownRelease)
		wantIn  []string
	}{
		{
			name:    "no release",
			arrange: func(_ *testing.T, rel *ownRelease) { rel.queryErr = errors.New("HTTP 404: Not Found") },
			wantIn:  []string{"listing duplicateguid/golem-semver releases", "404"},
		},
		{
			name: "only other majors, drafts and prereleases",
			arrange: func(_ *testing.T, rel *ownRelease) {
				rel.releases = []string{"v2.0.0 false false", "v1.2.0 true false", "v1.1.0 false true"}
			},
			wantIn: []string{"duplicateguid/golem-semver has no 1.x release"},
		},
		{
			name: "release without the plugin asset",
			arrange: func(t *testing.T, rel *ownRelease) {
				rel.publish(t, "v1.0.0", "1.0.0", "golem-semver_1.0.0_linux_amd64.tar.gz")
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

// TestOwnRepoSourceResolution keeps a plugin directory named like the plugin a
// local install.
func TestOwnRepoSourceResolution(t *testing.T) {
	t.Chdir(t.TempDir())
	if !isFirstPartySource(ownName) {
		t.Error("isFirstPartySource(semver) = false, want true")
	}
	writePluginFiles(t, ownName, ownName, "1.0.0", "semver")
	if isFirstPartySource(ownName) {
		t.Error("a plugin directory named semver must stay a local install")
	}
	if isFirstPartyRelease(ownName, &SourceInfo{URL: firstPartyRepoURL}) {
		t.Error("a semver install from the golem repository is not one golem resolves")
	}
	if isFirstPartyRelease(ownName, nil) {
		t.Error("isFirstPartyRelease(nil source) = true")
	}
	if got := offeredBy("tools"); !strings.Contains(got, "this golem") {
		t.Errorf("offeredBy(tools) = %q", got)
	}
}
