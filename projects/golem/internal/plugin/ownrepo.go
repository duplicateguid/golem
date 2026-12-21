package plugin

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/duplicateguid/golem/projects/golem/internal/plugin/index"
	"github.com/duplicateguid/golem/projects/golem/internal/plugin/vrange"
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
	r, constrained, err := installRange(p.name, p.want)
	if err != nil {
		return releaseAsset{}, err
	}
	tags, err := index.CandidateTags(ctx, ownGH, p.entry.Repo, p.name,
		index.TagPattern(p.entry.TagPattern, p.tagPattern), inRange(r, constrained))
	if err != nil {
		// A source build would be refused the same way, so the token hint
		// replaces that one.
		hint := cmp.Or(runTokenHint(p.entry.Repo, errors.Is(err, index.ErrNotFound)), ownRepoHint(p))
		return releaseAsset{}, asKind(fmt.Errorf("listing %s releases of %s: %w; %s",
			p.entry.Repo, p.name, err, hint), ErrDownloadFailed)
	}
	for _, tag := range tags[:min(len(tags), index.MaxTagCandidates)] {
		release, ok, err := index.ReleaseByTag(ctx, ownGH, p.entry.Repo, tag)
		if err != nil {
			return releaseAsset{}, asKind(fmt.Errorf("fetching %s release %s: %w; %s",
				p.entry.Repo, tag, err, ownRepoHint(p)), ErrDownloadFailed)
		}
		if !ok || (release.Prerelease && (!constrained || !namesPrerelease(r))) {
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
		ErrNoRelease, p.entry.Repo, rangeLabel(r, constrained), p.name, newestTried(tags), ownRepoHint(p))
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

// inRange accepts the stable versions r holds, or every stable version when
// unconstrained. A prerelease is accepted only when r itself names one (§1.4).
func inRange(r vrange.Range, constrained bool) func(string) bool {
	prereleases := constrained && namesPrerelease(r)
	return func(version string) bool {
		if strings.Contains(version, "-") && !prereleases {
			return false
		}
		if !constrained {
			return true
		}
		ok, err := r.Contains(version)
		return err == nil && ok
	}
}

// prereleaseNamedRe is a version with a prerelease part in a range's text.
var prereleaseNamedRe = regexp.MustCompile(`\d-([0-9A-Za-z.-]+)`)

// namesPrerelease reports whether the text of r writes a prerelease version.
// The "-0" a caret, tilde or major range puts on its upper bound only
// excludes the prereleases of that bound, so it names none.
func namesPrerelease(r vrange.Range) bool {
	for _, m := range prereleaseNamedRe.FindAllStringSubmatch(r.String(), -1) {
		if m[1] != "0" {
			return true
		}
	}
	return false
}

// wholeMajorRe is a caret range over one whole major: "^N", "^N.0" or "^N.0.0".
var wholeMajorRe = regexp.MustCompile(`^\^(0|[1-9][0-9]*)(?:\.0){0,2}$`)

// rangeLabel names r for a message: "N.x" for a whole major, else the range.
func rangeLabel(r vrange.Range, constrained bool) string {
	if !constrained {
		return "stable"
	}
	if m := wholeMajorRe.FindStringSubmatch(r.String()); m != nil && m[1] != "0" {
		return m[1] + ".x"
	}
	return r.Display()
}

func newestTried(tags []string) string {
	if len(tags) == 0 {
		return ""
	}
	return " (newest tag tried: " + tags[0] + ")"
}

// requiredRange is the range a required plugin's Range allows (§6.1); ok is
// false for a plugin with no Range. A Range that does not parse allows
// nothing (a unit test keeps every Range valid).
func requiredRange(name string) (vrange.Range, bool) {
	req, ok := FindRequirement(name)
	if !ok || req.Range == "" {
		return vrange.Range{}, false
	}
	r, err := vrange.Parse(req.Range)
	if err != nil {
		return vrange.Range{}, true
	}
	return r, true
}

// installRange is the range an install or update of name chooses from: the
// required Range intersected with want, the range the user asked for
// (`name@range`, zero for none). ok is false when nothing constrains it; an
// empty intersection is ErrNoRelease.
func installRange(name string, want vrange.Range) (r vrange.Range, constrained bool, err error) {
	req, required := requiredRange(name)
	switch {
	case !required && want.IsZero():
		return vrange.Range{}, false, nil
	case !required:
		return want, true, nil
	case want.IsZero():
		return req, true, nil
	}
	both, ok := vrange.Intersect(req, want)
	if !ok {
		return vrange.Range{}, true, fmt.Errorf("%w: %s asks for %s, and gol accepts only %s of it",
			ErrNoRelease, name, want, req)
	}
	return both, true, nil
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
	if r, constrained, err := installRange(p.name, p.want); err == nil && constrained {
		return fmt.Sprintf("the newest %s %s release holds", rangeLabel(r, true), p.entry.Repo)
	}
	return fmt.Sprintf("the newest %s release holds", p.entry.Repo)
}
