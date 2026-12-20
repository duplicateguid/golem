package plugin

import (
	"slices"
	"strings"

	"github.com/duplicateguid/golem/projects/golem/internal/plugin/index"
)

// AvailableRelease returns the cached release of plugin name that an install
// from cr's repo would choose here (§1.4, §6.2): for track core the one tagged
// with the running gol, else the latest; for track own the newest in the
// required range. Prereleases are passed over.
func AvailableRelease(cr *index.CachedRepo, name string) (index.CachedRelease, bool) {
	if cr == nil {
		return index.CachedRelease{}, false
	}
	i := slices.IndexFunc(cr.Plugins, func(p index.CachedPlugin) bool { return p.Name == name })
	if i < 0 {
		return index.CachedRelease{}, false
	}
	releases := cr.Plugins[i].Releases
	if cr.Track == index.TrackCore {
		return coreRelease(releases)
	}
	accepts := inRange(requiredRange(name))
	for _, r := range releases {
		if !r.Prerelease && accepts(r.Version) {
			return r, true
		}
	}
	return index.CachedRelease{}, false
}

// coreRelease picks the release tagged with the running gol, else the newest
// published one.
func coreRelease(releases []index.CachedRelease) (index.CachedRelease, bool) {
	var latest index.CachedRelease
	found := false
	for _, r := range releases {
		if index.IsReleaseVersion(index.CLIVersion) && sameTag(r.Tag, index.CLIVersion) {
			return r, true
		}
		if !r.Prerelease && (!found || r.PublishedAt > latest.PublishedAt) {
			latest, found = r, true
		}
	}
	return latest, found
}

func sameTag(a, b string) bool {
	return strings.TrimPrefix(a, "v") == strings.TrimPrefix(b, "v")
}

// Outdated reports whether an update would move a release install at version,
// recorded in source, to the release rel of a repo on track: a core-track
// plugin follows the release tag, any other its version. A release with no
// package for this platform is no update.
func Outdated(track index.Track, version string, source *SourceInfo, rel index.CachedRelease) bool {
	if _, ok := rel.Assets[currentPlatform()]; !ok && len(rel.Assets) > 0 {
		return false
	}
	if track == index.TrackCore && source != nil {
		if tag, _, _ := source.AssetRelease(); tag != "" {
			return !sameTag(tag, rel.Tag)
		}
	}
	return rel.Version != "" && compareSemver(rel.Version, version) > 0
}

// CurrentPlatform is the "<os>/<arch>" packages are chosen for.
func CurrentPlatform() string { return currentPlatform() }
