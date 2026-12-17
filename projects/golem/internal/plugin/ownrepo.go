package plugin

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/duplicateguid/golem/projects/golem/internal/plugin/index"
)

// SemverCompatibleMajor is the major version of the semver plugin this golem
// is built against: the `repo-version` JSON contract it consumes. The
// requirement's Range is built from it (spec §6.1).
const SemverCompatibleMajor = 1

// ownGH runs the own-track resolver's gh calls through runCommandFn.
func ownGH(_ context.Context, args ...string) ([]byte, error) {
	out, err := runCommandFn("gh", args...)
	if err != nil && index.IsNotFound(string(out)) {
		return nil, fmt.Errorf("%w: %w", index.ErrNotFound, withReason(out, err))
	}
	return out, withReason(out, err)
}

// fetchOwnAsset resolves the asset of an own-track plugin: the newest
// published release whose tag matches the plugin's pattern and whose version
// is in range (§1.4, §1.8.4). It never falls back to a git clone.
func fetchOwnAsset(p *indexedPlugin) (releaseAsset, error) {
	ctx := context.Background()
	major, constrained := requiredMajor(p.name)
	tags, err := index.CandidateTags(ctx, ownGH, p.entry.Repo, p.name,
		index.TagPattern(p.entry.TagPattern, p.tagPattern), inRange(major, constrained))
	if err != nil {
		return releaseAsset{}, asKind(fmt.Errorf("listing %s releases of %s: %w; %s",
			p.entry.Repo, p.name, err, ownRepoHint(p)), ErrDownloadFailed)
	}
	for _, tag := range tags[:min(len(tags), index.MaxTagCandidates)] {
		release, ok, err := index.ReleaseByTag(ctx, ownGH, p.entry.Repo, tag)
		if err != nil {
			return releaseAsset{}, asKind(fmt.Errorf("fetching %s release %s: %w; %s",
				p.entry.Repo, tag, err, ownRepoHint(p)), ErrDownloadFailed)
		}
		if !ok || release.Prerelease {
			continue
		}
		asset, err := selectAsset(releaseAssets(release), p.name, true)
		if err != nil {
			return releaseAsset{}, fmt.Errorf("%w; %s", err, ownRepoHint(p))
		}
		asset.Repo = p.entry.Repo
		return asset, nil
	}
	return releaseAsset{}, fmt.Errorf("%w: %s has no %s release of %s%s; %s",
		ErrNoRelease, p.entry.Repo, rangeLabel(major, constrained), p.name, newestTried(tags), ownRepoHint(p))
}

// releaseAssets are the assets of release whose names are plain file names.
func releaseAssets(release index.Release) []releaseAsset {
	var out []releaseAsset
	for _, a := range release.Assets {
		if safeAssetName(a.Name) && a.URL != "" {
			out = append(out, releaseAsset{Name: a.Name, URL: a.URL, Digest: a.Digest, Tag: release.Tag})
		}
	}
	return out
}

// inRange accepts the stable versions of major, or every stable version when
// unconstrained.
func inRange(major int, constrained bool) func(string) bool {
	return func(version string) bool {
		if strings.Contains(version, "-") {
			return false
		}
		if !constrained {
			return true
		}
		v, _, _ := strings.Cut(version, ".")
		n, err := strconv.Atoi(v)
		return err == nil && n == major
	}
}

func rangeLabel(major int, constrained bool) string {
	if !constrained {
		return "stable"
	}
	return strconv.Itoa(major) + ".x"
}

func newestTried(tags []string) string {
	if len(tags) == 0 {
		return ""
	}
	return " (newest tag tried: " + tags[0] + ")"
}

// requiredMajor is the major a required plugin's Range allows (until the
// range grammar lands, "^N.0.0" is the only form, §6.1).
func requiredMajor(name string) (int, bool) {
	req, ok := FindRequirement(name)
	if !ok || req.Range == "" {
		return 0, false
	}
	v, _, _ := strings.Cut(strings.TrimPrefix(req.Range, "^"), ".")
	major, err := strconv.Atoi(v)
	return major, err == nil
}

// ownRepoHint says how to get an own-track plugin when no release can be
// installed.
func ownRepoHint(p *indexedPlugin) string {
	_, short, _ := strings.Cut(p.entry.Repo, "/")
	return fmt.Sprintf("install it from a checkout with `gol plugin install <%s checkout>/projects/golem-%s`, "+
		"or build it from source with %s", short, p.name, fromSourceHint(p.name, p.entry.Repo, ""))
}

// offeredBy says where the version an install of p would take comes from.
func offeredBy(p *indexedPlugin) string {
	if p.entry.Track != index.TrackOwn {
		return "this golem would install"
	}
	major, constrained := requiredMajor(p.name)
	if constrained {
		return fmt.Sprintf("the newest %d.x %s release holds", major, p.entry.Repo)
	}
	return fmt.Sprintf("the newest %s release holds", p.entry.Repo)
}
