// Package floatingtags refreshes Artifactory "floating" Docker tags (e.g.
// "latest", "2-latest", "2.0-latest" and their prerelease/dev variants) so they
// resolve to the current immutable target manifest. It works around an
// Artifactory issue where a floating tag keeps resolving to a stale manifest
// digest even after a newer image was pushed: for each floating tag it deletes
// the tag and immediately re-PUTs the captured target manifest by reference,
// then verifies the resulting digest.
package floatingtags

import "regexp"

// DefaultTagPattern matches the floating tags golem publishes plus the bare
// "latest" and "-prerelease"/"-dev" variants.
const DefaultTagPattern = `^(latest|[0-9]+-latest|[0-9]+\.[0-9]+-latest)(-prerelease|-dev)?$`

// defaultTagPatternRe is the pre-compiled form of DefaultTagPattern. Compiled
// once at package init so that IsFloating and Options.pattern() never pay the
// regexp.MustCompile cost in a per-tag or per-image loop.
var defaultTagPatternRe = regexp.MustCompile(DefaultTagPattern)

// CompileDefaultPattern compiles DefaultTagPattern. It never fails for the
// constant above but returns an error to keep the API honest for callers that
// pass user-provided patterns through the same path.
func CompileDefaultPattern() (*regexp.Regexp, error) {
	return regexp.Compile(DefaultTagPattern)
}

// IsFloating reports whether tag matches pattern. A nil pattern falls back to
// the default floating-tag regex.
func IsFloating(pattern *regexp.Regexp, tag string) bool {
	if pattern == nil {
		pattern = defaultTagPatternRe
	}
	return pattern.MatchString(tag)
}

// FilterFloating returns the subset of tags that match pattern, excluding the
// immutable target tag itself (which must never be deleted).
func FilterFloating(pattern *regexp.Regexp, tags []string, targetTag string) []string {
	out := make([]string, 0, len(tags))
	for _, t := range tags {
		if t == targetTag {
			continue
		}
		if IsFloating(pattern, t) {
			out = append(out, t)
		}
	}
	return out
}
