package index

import (
	"cmp"
	"regexp"
	"slices"
	"strings"
)

var (
	releaseVersionRe = regexp.MustCompile(`^v?\d+\.\d+\.\d+$`)
	versionPattern   = `(\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?)`
	versionRe        = regexp.MustCompile(`^` + versionPattern + `$`)
)

// tagPatternFor is the plugin's own pattern when it is valid, else the repo's.
func (f *fetcher) tagPatternFor(pattern string) string {
	return TagPattern(f.entry.TagPattern, pattern)
}

// tagMatcher matches name's tags; the version is the first group.
func (f *fetcher) tagMatcher(name, pattern string) *regexp.Regexp {
	return tagRegexp(f.tagPatternFor(pattern), name)
}

func tagVersion(matcher *regexp.Regexp, tag string) string {
	m := matcher.FindStringSubmatch(tag)
	if m == nil {
		return ""
	}
	return m[1]
}

func sortByTagVersion(rels []ghRelease, matcher *regexp.Regexp) {
	slices.SortStableFunc(rels, func(a, b ghRelease) int {
		return compareVersions(tagVersion(matcher, b.Tag), tagVersion(matcher, a.Tag))
	})
}

// tagIsVersion reports whether tag is version, with or without a leading v.
func tagIsVersion(tag, version string) bool {
	return strings.TrimPrefix(tag, "v") == strings.TrimPrefix(version, "v")
}

// compareVersions orders x.y.z[-pre] versions by semantic versioning
// precedence: a prerelease sorts below its release.
func compareVersions(a, b string) int {
	ac, apre, _ := strings.Cut(a, "-")
	bc, bpre, _ := strings.Cut(b, "-")
	if c := slices.CompareFunc(strings.Split(ac, "."), strings.Split(bc, "."), compareNumeric); c != 0 {
		return c
	}
	switch {
	case apre == bpre:
		return 0
	case apre == "":
		return 1
	case bpre == "":
		return -1
	}
	return slices.CompareFunc(strings.Split(apre, "."), strings.Split(bpre, "."), compareIdentifier)
}

// compareIdentifier orders prerelease identifiers: numeric ones by value and
// below the others, which compare as strings.
func compareIdentifier(a, b string) int {
	an, bn := isNumeric(a), isNumeric(b)
	switch {
	case an && bn:
		return compareNumeric(a, b)
	case an:
		return -1
	case bn:
		return 1
	}
	return strings.Compare(a, b)
}

func isNumeric(s string) bool { return s != "" && strings.Trim(s, "0123456789") == "" }

// compareNumeric orders digit strings of any length without converting them.
func compareNumeric(a, b string) int {
	a, b = strings.TrimLeft(a, "0"), strings.TrimLeft(b, "0")
	return cmp.Or(cmp.Compare(len(a), len(b)), strings.Compare(a, b))
}
