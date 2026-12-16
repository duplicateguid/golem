package plugin

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// The fixtures in testdata/installed_manifests are installed plugin.yaml files
// written by real code, not built from HEAD's types:
//
//   - 5.0.2-release.yaml was written by the release install path of golem
//     5.0.2 (origin tag 5.0.2, 7b7e7665), which recorded no asset at all.
//   - 1069-url-record.yaml was written by the release install path as it
//     left it, which recorded the asset URL and SHA-256 but not the release
//     tag or platform.
//
// Both were produced by installing from a local server, whose address is
// replaced by assetHostPlaceholder so a test can serve the asset again.
const assetHostPlaceholder = "{{ASSET_HOST}}"

// legacyFixtureTag is the release tag in 1069-url-record.yaml's asset URL.
const legacyFixtureTag = "plugins/prov/1.0.0"

// installLegacyFixture lays out provenanceName in pluginDir with the named
// fixture as its installed manifest, recorded against assetRoot.
func installLegacyFixture(t *testing.T, pluginDir, fixture, assetRoot string) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "installed_manifests", fixture))
	if err != nil {
		t.Fatalf("reading fixture: %v", err)
	}
	dir := filepath.Join(pluginDir, provenanceName)
	if err := os.MkdirAll(filepath.Join(dir, "bin"), 0o755); err != nil {
		t.Fatalf("creating plugin dir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "bin", "b"), []byte("#!/bin/sh\ntrue\n"), 0o755); err != nil {
		t.Fatalf("writing plugin binary: %v", err)
	}
	manifest := strings.ReplaceAll(string(data), assetHostPlaceholder, assetRoot)
	if err := os.WriteFile(filepath.Join(dir, ManifestFileName), []byte(manifest), 0o644); err != nil {
		t.Fatalf("writing installed manifest: %v", err)
	}
}

// TestUpdateFromRelease_LegacyInstallRecords drives updates of plugins whose
// install record was written by an older golem. Neither may be broken by the
// change of key: a 5.0.x install has nothing to compare against and is
// disclosed rather than refused, and a URL-only record — asset URL only — still
// refuses a substitution, because its URL names the release tag.
func TestUpdateFromRelease_LegacyInstallRecords(t *testing.T) {
	recordedPath := releaseAssetPath(legacyFixtureTag, "golem-plugin-prov-linux-amd64.tar.gz")
	tests := []struct {
		name    string
		fixture string
		// nextPath and nextTag place the served asset; nextVersion and
		// nextExtra build it.
		nextPath, nextTag      string
		nextVersion, nextExtra string

		wantChangedErr bool
		wantUpToDate   bool
		wantVersion    string
		wantLog        string
	}{
		{
			name:        "5.0.x install is disclosed and recorded on its next update",
			fixture:     "5.0.2-release.yaml",
			nextPath:    releaseAssetPath("plugins/prov/1.0.1", renamedAsset()),
			nextTag:     "plugins/prov/1.0.1",
			nextVersion: "1.0.1",
			wantVersion: "1.0.1",
			wantLog:     "no record",
		},
		{
			name:         "5.0.x install at the same version is disclosed, not refused",
			fixture:      "5.0.2-release.yaml",
			nextPath:     recordedPath,
			nextTag:      legacyFixtureTag,
			nextVersion:  "1.0.0",
			nextExtra:    "payload",
			wantUpToDate: true,
			wantVersion:  "1.0.0",
			wantLog:      "no record",
		},
		{
			name:           "1069 record refuses other bytes at the recorded URL",
			fixture:        "1069-url-record.yaml",
			nextPath:       recordedPath,
			nextTag:        legacyFixtureTag,
			nextVersion:    "1.0.0",
			nextExtra:      "payload",
			wantChangedErr: true,
			wantVersion:    "1.0.0",
		},
		{
			// The record has no tag, but its URL names one.
			name:           "1069 record refuses a rename within the recorded release",
			fixture:        "1069-url-record.yaml",
			nextPath:       releaseAssetPath(legacyFixtureTag, renamedAsset()),
			nextTag:        legacyFixtureTag,
			nextVersion:    "1.0.1",
			nextExtra:      "payload",
			wantChangedErr: true,
			wantVersion:    "1.0.0",
		},
		{
			name:        "1069 record updates to a new release tag and gains its slot",
			fixture:     "1069-url-record.yaml",
			nextPath:    releaseAssetPath("plugins/prov/1.1.0", "golem-plugin-prov-linux-amd64.tar.gz"),
			nextTag:     "plugins/prov/1.1.0",
			nextVersion: "1.1.0",
			wantVersion: "1.1.0",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pluginDir := t.TempDir()
			next := provenanceTar(t, tt.nextVersion, tt.nextExtra)
			asset := newMutableAsset(t, next)
			installLegacyFixture(t, pluginDir, tt.fixture, asset.root)
			before := takeSnapshot(t, pluginDir)
			asset.moveTo(tt.nextPath, tt.nextTag)
			asset.replace(t, next)

			logs := captureLog(t)
			result, err := Update(provenanceName, pluginDir)

			assertSubstitutionOutcome(t, err, tt.wantChangedErr)
			if got := installedVersion(t, pluginDir, provenanceName); got != tt.wantVersion {
				t.Errorf("installed version = %q, want %q", got, tt.wantVersion)
			}
			if tt.wantLog != "" && !strings.Contains(strings.ToLower(logs()), tt.wantLog) {
				t.Errorf("log does not contain %q:\n%s", tt.wantLog, logs())
			}
			if err != nil || tt.wantUpToDate {
				assertUntouched(t, pluginDir, before)
				return
			}
			assertUpdateResult(t, result, false, false)
			assertRecorded(t, pluginDir, asset.url, sha256Hex(next), tt.nextTag)
		})
	}
}

// TestIsAssetChange pins the key of the substitution check: the release tag
// and platform, read from the record, the listing, or failing those the asset
// URL; and the URL alone only when no tag can be read on one side.
func TestIsAssetChange(t *testing.T) {
	const (
		urlA   = "https://github.com/o/r/releases/download/v1/golem-plugin-a-linux-amd64.tar.gz"
		urlB   = "https://github.com/o/r/releases/download/v1/golem-plugin-b-linux-amd64.tar.gz"
		urlV2  = "https://github.com/o/r/releases/download/v2/golem-plugin-a-linux-amd64.tar.gz"
		urlCDN = "https://cdn.example.com/a.tar.gz"
		shaA   = "aaaa"
		shaB   = "bbbb"
	)
	here := runtime.GOOS + "/" + runtime.GOARCH
	tests := []struct {
		name      string
		installed SourceInfo
		asset     releaseAsset
		got       string
		want      bool
	}{
		{name: "same slot, URL and bytes", installed: SourceInfo{AssetURL: urlA, SHA256: shaA, ReleaseTag: "v1", Platform: here}, asset: releaseAsset{URL: urlA, Tag: "v1"}, got: shaA, want: false},
		{name: "same slot, other bytes", installed: SourceInfo{AssetURL: urlA, SHA256: shaA, ReleaseTag: "v1", Platform: here}, asset: releaseAsset{URL: urlA, Tag: "v1"}, got: shaB, want: true},
		{name: "same slot, other URL", installed: SourceInfo{AssetURL: urlA, SHA256: shaA, ReleaseTag: "v1", Platform: here}, asset: releaseAsset{URL: urlB, Tag: "v1"}, got: shaA, want: true},
		{name: "new tag", installed: SourceInfo{AssetURL: urlA, SHA256: shaA, ReleaseTag: "v1", Platform: here}, asset: releaseAsset{URL: urlV2, Tag: "v2"}, got: shaB, want: false},
		{name: "another platform's record", installed: SourceInfo{AssetURL: urlA, SHA256: shaA, ReleaseTag: "v1", Platform: "plan9/386"}, asset: releaseAsset{URL: urlB, Tag: "v1"}, got: shaB, want: false},
		{name: "1069 record, tag from its URL, renamed", installed: SourceInfo{AssetURL: urlA, SHA256: shaA}, asset: releaseAsset{URL: urlB, Tag: "v1"}, got: shaB, want: true},
		{name: "1069 record, tag from its URL, new tag", installed: SourceInfo{AssetURL: urlA, SHA256: shaA}, asset: releaseAsset{URL: urlV2, Tag: "v2"}, got: shaB, want: false},
		{name: "listing without a tag, read from the URL", installed: SourceInfo{AssetURL: urlA, SHA256: shaA, ReleaseTag: "v1", Platform: here}, asset: releaseAsset{URL: urlB}, got: shaA, want: true},
		{name: "no tag either side, same URL, other bytes", installed: SourceInfo{AssetURL: urlCDN, SHA256: shaA}, asset: releaseAsset{URL: urlCDN}, got: shaB, want: true},
		{name: "no tag either side, other URL", installed: SourceInfo{AssetURL: urlCDN, SHA256: shaA}, asset: releaseAsset{URL: urlCDN + "?v=2"}, got: shaB, want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := isAssetChange(&tt.installed, tt.asset, tt.got); got != tt.want {
				t.Errorf("isAssetChange() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestTagFromAssetURL(t *testing.T) {
	tests := []struct {
		name, url, want string
	}{
		{name: "plain tag", url: "https://github.com/o/r/releases/download/v1.0.0/a.tar.gz", want: "v1.0.0"},
		{name: "plugin tag with slashes", url: "https://github.com/o/r/releases/download/plugins/prov/1.0.0/a.tar.gz", want: "plugins/prov/1.0.0"},
		{name: "escaped tag", url: "https://github.com/o/r/releases/download/plugins%2Fprov%2F1.0.0/a.tar.gz", want: "plugins/prov/1.0.0"},
		{name: "invalid escape", url: "https://github.com/o/r/releases/download/v%zz/a.tar.gz", want: ""},
		{name: "no tag segment", url: "https://github.com/o/r/releases/download/a.tar.gz", want: ""},
		{name: "not a release URL", url: "https://cdn.example.com/a.tar.gz", want: ""},
		{name: "empty", url: "", want: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tagFromAssetURL(tt.url); got != tt.want {
				t.Errorf("tagFromAssetURL(%q) = %q, want %q", tt.url, got, tt.want)
			}
		})
	}
}

func TestSourceInfo_AssetRelease(t *testing.T) {
	here := runtime.GOOS + "/" + runtime.GOARCH
	tests := []struct {
		name                  string
		src                   *SourceInfo
		wantTag, wantPlatform string
		wantRecorded          bool
	}{
		{name: "nil", src: nil},
		{name: "no record", src: &SourceInfo{Type: "release"}},
		{name: "recorded slot", src: &SourceInfo{SHA256: "a", ReleaseTag: "v1", Platform: "darwin/arm64"}, wantTag: "v1", wantPlatform: "darwin/arm64", wantRecorded: true},
		{name: "1069 record", src: &SourceInfo{SHA256: "a", AssetURL: "https://x/releases/download/v1/a.tar.gz"}, wantTag: "v1", wantPlatform: here},
		{name: "no tag to infer", src: &SourceInfo{SHA256: "a", AssetURL: "https://x/a.tar.gz"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tag, platform, recorded := tt.src.AssetRelease()
			if tag != tt.wantTag || platform != tt.wantPlatform || recorded != tt.wantRecorded {
				t.Errorf("AssetRelease() = (%q, %q, %v), want (%q, %q, %v)",
					tag, platform, recorded, tt.wantTag, tt.wantPlatform, tt.wantRecorded)
			}
		})
	}
}

func TestParseReleaseAsset(t *testing.T) {
	tests := []struct {
		name string
		line string
		want releaseAsset
	}{
		{name: "name and URL", line: "n u", want: releaseAsset{Name: "n", URL: "u"}},
		{name: "with digest", line: "n u sha256:ab", want: releaseAsset{Name: "n", URL: "u", Digest: "sha256:ab"}},
		{name: "digest and tag", line: "n u sha256:ab v1", want: releaseAsset{Name: "n", URL: "u", Digest: "sha256:ab", Tag: "v1"}},
		{name: "no digest placeholder and tag", line: "n u - plugins/x/1.0.0", want: releaseAsset{Name: "n", URL: "u", Tag: "plugins/x/1.0.0"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := parseReleaseAsset(strings.Fields(tt.line)); got != tt.want {
				t.Errorf("parseReleaseAsset(%q) = %+v, want %+v", tt.line, got, tt.want)
			}
		})
	}
}
