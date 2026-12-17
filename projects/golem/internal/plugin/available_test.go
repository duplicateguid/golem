package plugin

import (
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/plugin/index"
)

func setCLIVersion(t *testing.T, version string) {
	t.Helper()
	orig := index.CLIVersion
	index.CLIVersion = version
	t.Cleanup(func() { index.CLIVersion = orig })
}

func rel(version, tag, published string, prerelease bool) index.CachedRelease {
	return index.CachedRelease{Version: version, Tag: tag, PublishedAt: published, Prerelease: prerelease}
}

func TestAvailableRelease(t *testing.T) {
	const name = "probe"
	core := []index.CachedRelease{
		rel("3.0.0-rc", "v3.0.0-rc", "2026-03-01", true),
		rel("2.0.0", "v2.0.0", "2026-02-01", false),
		rel("1.0.0", "v1.0.0", "2026-01-01", false),
	}
	own := []index.CachedRelease{
		rel("2.0.0-rc.1", "rc", "2026-03-01", true),
		rel("1.2.0", "b", "2026-02-01", false),
		rel("1.0.0", "a", "2026-01-01", false),
	}
	tests := []struct {
		name     string
		running  string
		track    index.Track
		releases []index.CachedRelease
		plugin   string
		want     string // tag, "" for none
	}{
		{name: "core follows the running gol", running: "1.0.0", track: index.TrackCore, releases: core,
			plugin: name, want: "v1.0.0"},
		{name: "core falls back to the latest", running: "dev", track: index.TrackCore, releases: core,
			plugin: name, want: "v2.0.0"},
		{name: "core with prereleases only", running: "dev", track: index.TrackCore, releases: core[:1],
			plugin: name},
		{name: "own takes the newest", track: index.TrackOwn, releases: own, plugin: name, want: "b"},
		{name: "own with nothing", track: index.TrackOwn, releases: own[:1], plugin: name},
		{name: "not offered", track: index.TrackOwn, releases: own, plugin: "other"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setCLIVersion(t, tt.running)
			cr := &index.CachedRepo{Track: tt.track,
				Plugins: []index.CachedPlugin{{Name: name, Releases: tt.releases}}}
			got, ok := AvailableRelease(cr, tt.plugin)
			if ok != (tt.want != "") || got.Tag != tt.want {
				t.Errorf("AvailableRelease() = %q, %v; want %q", got.Tag, ok, tt.want)
			}
		})
	}
	if _, ok := AvailableRelease(nil, name); ok {
		t.Error("no cache offers a release")
	}
}

func TestOutdated(t *testing.T) {
	here := map[string]index.CachedAsset{CurrentPlatform(): {}}
	elsewhere := map[string]index.CachedAsset{"plan9/arm": {}}
	installed := &SourceInfo{
		Type: sourceTypeRelease, ReleaseTag: "v1.4.0", Platform: CurrentPlatform(), SHA256: "aa",
		AssetURL: "https://github.com/acme/tools/releases/download/v1.4.0/a.tar.gz",
	}
	tests := []struct {
		name    string
		track   index.Track
		version string
		source  *SourceInfo
		rel     index.CachedRelease
		want    bool
	}{
		{name: "core other tag", track: index.TrackCore, version: "1.0.0", source: installed,
			rel: index.CachedRelease{Tag: "v1.5.0", Assets: here}, want: true},
		{name: "core same tag", track: index.TrackCore, version: "1.0.0", source: installed,
			rel: index.CachedRelease{Tag: "1.4.0", Version: "9.0.0", Assets: here}},
		{name: "newer version", track: index.TrackOwn, version: "1.0.0",
			rel: index.CachedRelease{Version: "1.1.0"}, want: true},
		{name: "older version", track: index.TrackOwn, version: "1.2.0",
			rel: index.CachedRelease{Version: "1.1.0", Assets: here}},
		{name: "unknown version", track: index.TrackOwn, version: "1.0.0", rel: index.CachedRelease{}},
		{name: "no package here", track: index.TrackOwn, version: "1.0.0",
			rel: index.CachedRelease{Version: "2.0.0", Assets: elsewhere}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Outdated(tt.track, tt.version, tt.source, tt.rel); got != tt.want {
				t.Errorf("Outdated() = %v, want %v", got, tt.want)
			}
		})
	}
}
