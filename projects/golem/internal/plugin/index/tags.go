package index

import (
	"context"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Finding an own-track plugin's releases by tag (§1.8.4). Refresh and install
// share this one resolver (§1.7); the gh runner is the caller's.

const (
	// MaxTagCandidates is how many tagged releases are read for one plugin.
	MaxTagCandidates = 5

	// maxListingBytes bounds a tag listing or a release read by tag.
	maxListingBytes = 4 << 20
)

// GH runs gh with args and returns its output. The error of a request that
// answered 404 wraps ErrNotFound.
type GH func(ctx context.Context, args ...string) ([]byte, error)

// ErrNotFound: gh answered 404.
var ErrNotFound = errNotFound

// Release and Asset are a release read from GitHub.
type (
	Release = ghRelease
	Asset   = ghAsset
)

// IsNotFound reports whether gh's output says the request answered 404. It
// matches gh's status text, not the number, which a tag or a name may hold.
func IsNotFound(output string) bool {
	return strings.Contains(output, notFoundMarker) || strings.Contains(output, releaseNotFound)
}

// IsReleaseVersion reports whether v is x.y.z, with or without a leading v.
func IsReleaseVersion(v string) bool { return releaseVersionRe.MatchString(v) }

// TagPattern is the plugin's own tag pattern when it is valid, else the
// repo's, else the default (§1.1).
func TagPattern(repoPattern, pluginPattern string) string {
	if pluginPattern != "" && validateTagPattern(pluginPattern) == nil {
		return pluginPattern
	}
	if repoPattern != "" {
		return repoPattern
	}
	return DefaultTagPattern
}

// tagPrefix is the literal start of name's tags under pattern, "" when the
// pattern begins with the version.
func tagPrefix(pattern, name string) string {
	before, _, _ := strings.Cut(pattern, versionPlaceholder)
	return strings.ReplaceAll(before, namePlaceholder, name)
}

// tagRegexp matches name's tags under pattern; the version is the first group.
func tagRegexp(pattern, name string) *regexp.Regexp {
	before, after, _ := strings.Cut(pattern, versionPlaceholder)
	fill := func(s string) string {
		return regexp.QuoteMeta(strings.ReplaceAll(s, namePlaceholder, name))
	}
	return regexp.MustCompile(`^` + fill(before) + versionPattern + fill(after) + `$`)
}

// validVersion reports whether each number of v has no leading zero and fits
// an int, so that it can be compared and constrained.
func validVersion(v string) bool {
	core, _, _ := strings.Cut(v, "-")
	for _, part := range strings.Split(core, ".") {
		n, err := strconv.Atoi(part)
		if err != nil || strconv.Itoa(n) != part {
			return false
		}
	}
	return true
}

// CandidateTags lists name's tags under pattern, by prefix on the server when
// the pattern has one, and returns those whose version keep accepts (nil
// accepts all), newest first. Callers read at most MaxTagCandidates.
func CandidateTags(ctx context.Context, gh GH, repo, name, pattern string, keep func(version string) bool) ([]string, error) {
	args := []string{"api", "repos/" + repo + "/releases", "--paginate", "--jq", `.[] | "` + refsTagsPrefix + `" + .tag_name`}
	if prefix := tagPrefix(pattern, name); prefix != "" {
		args = []string{"api", "repos/" + repo + "/git/matching-refs/tags/" + escapePath(prefix),
			"--paginate", "--jq", ".[].ref"}
	}
	out, err := callGH(ctx, gh, args...)
	if err != nil {
		return nil, err
	}
	return candidateTags(out, tagRegexp(pattern, name), keep), nil
}

// candidateTags parses refs and keeps the safe tags matching the pattern with
// an accepted version, newest first.
func candidateTags(out []byte, matcher *regexp.Regexp, keep func(string) bool) []string {
	var tags []string
	for _, line := range strings.Split(string(out), "\n") {
		tag, ok := strings.CutPrefix(strings.TrimSpace(line), refsTagsPrefix)
		if ok && acceptTag(tag, matcher, keep) && !slices.Contains(tags, tag) {
			tags = append(tags, tag)
		}
	}
	slices.SortStableFunc(tags, func(a, b string) int {
		return compareVersions(tagVersion(matcher, b), tagVersion(matcher, a))
	})
	return tags
}

func acceptTag(tag string, matcher *regexp.Regexp, keep func(string) bool) bool {
	v := tagVersion(matcher, tag)
	return safeTag(tag) && v != "" && validVersion(v) && (keep == nil || keep(v))
}

// ReleaseByTag reads one release; a tag without one, or a draft, is not ok.
func ReleaseByTag(ctx context.Context, gh GH, repo, tag string) (Release, bool, error) {
	out, err := callGH(ctx, gh, "api", "repos/"+repo+"/releases/tags/"+url.PathEscape(tag), "--jq", releaseJQ)
	if ignoreNotFound(err) == nil && err != nil {
		return Release{}, false, nil
	}
	if err != nil {
		return Release{}, false, err
	}
	rels, err := parseReleases(out)
	if err != nil || len(rels) != 1 || rels[0].Tag != tag {
		return Release{}, false, err
	}
	return rels[0], true, nil
}

// callGH runs gh, refusing more than maxListingBytes of output.
func callGH(ctx context.Context, gh GH, args ...string) ([]byte, error) {
	out, err := gh(withOutputLimit(ctx, maxListingBytes), args...)
	if err == nil && len(out) > maxListingBytes {
		return nil, fmt.Errorf("gh output is %w of %d bytes", errTooLarge, maxListingBytes)
	}
	return out, err
}

// escapePath escapes each segment of a slash-separated path.
func escapePath(p string) string {
	parts := strings.Split(p, "/")
	for i, s := range parts {
		parts[i] = url.PathEscape(s)
	}
	return strings.Join(parts, "/")
}
