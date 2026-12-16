package toolreq

import (
	"fmt"
	"strconv"
	"strings"
	"unicode"
)

// Normalize reduces a reported version or a release tag to the form versions
// are compared in: any leading non-digit prefix is dropped ("v1.2.3" and jq's
// "jq-1.2.3" both become "1.2.3") and build metadata is discarded
// ("1.2.3+g3ad2f4a" → "1.2.3"). A pre-release suffix is PRESERVED, because
// "1.2.3-rc1" is genuinely not "1.2.3".
func Normalize(v string) string {
	s := strings.TrimSpace(v)
	s = strings.TrimLeftFunc(s, func(r rune) bool { return !unicode.IsDigit(r) })
	if i := strings.IndexByte(s, '+'); i >= 0 {
		s = s[:i]
	}
	return s
}

// version is a parsed MAJOR.MINOR[.PATCH][-PRERELEASE]. A missing patch is 0,
// so jq-style "1.7" compares equal to "1.7.0".
type version struct {
	core [3]int
	pre  []string
}

// parseVersion parses a [Normalize]d version. It accepts two or three numeric
// components and an optional pre-release, validated per SemVer 2.0 (no leading
// zeroes in numeric parts, non-empty [0-9A-Za-z-] pre-release identifiers), and
// rejects everything else rather than guessing: a comparator that invents a
// number produces a confident, wrong verdict.
func parseVersion(s string) (version, error) {
	var v version
	coreStr, pre, hasPre := strings.Cut(s, "-")
	parts := strings.Split(coreStr, ".")
	if len(parts) < 2 || len(parts) > 3 {
		return v, fmt.Errorf("version %q: want MAJOR.MINOR[.PATCH]", s)
	}
	for i, p := range parts {
		if !isNumericIdentifier(p) {
			return v, fmt.Errorf("version %q: component %q is not a non-negative integer without leading zeroes", s, p)
		}
		n, err := strconv.Atoi(p)
		if err != nil {
			return v, fmt.Errorf("version %q: component %q: %w", s, p, err)
		}
		v.core[i] = n
	}
	if !hasPre {
		return v, nil
	}
	ids := strings.Split(pre, ".")
	for _, id := range ids {
		if !isPreReleaseIdentifier(id) {
			return v, fmt.Errorf("version %q: invalid pre-release identifier %q", s, id)
		}
	}
	v.pre = ids
	return v, nil
}

// isNumericIdentifier reports whether s is "0" or a digit string without a
// leading zero.
func isNumericIdentifier(s string) bool {
	if s == "" || !allDigits(s) {
		return false
	}
	return s == "0" || s[0] != '0'
}

// isPreReleaseIdentifier reports whether s is a valid SemVer pre-release
// identifier: non-empty [0-9A-Za-z-], and numeric ones without a leading zero.
func isPreReleaseIdentifier(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if !isAlnumOrHyphen(r) {
			return false
		}
	}
	return !allDigits(s) || isNumericIdentifier(s)
}

func isAlnumOrHyphen(r rune) bool {
	return r == '-' || ('0' <= r && r <= '9') || ('a' <= r && r <= 'z') || ('A' <= r && r <= 'Z')
}

func allDigits(s string) bool {
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// Compare orders two versions per SemVer 2.0 precedence after [Normalize]:
// it returns -1 when a < b, 0 when equal and +1 when a > b. Build metadata is
// ignored and a pre-release sorts before its release. It errors when either
// side is not a version.
func Compare(a, b string) (int, error) {
	va, err := parseVersion(Normalize(a))
	if err != nil {
		return 0, err
	}
	vb, err := parseVersion(Normalize(b))
	if err != nil {
		return 0, err
	}
	return compareVersions(va, vb), nil
}

// compareVersions orders two parsed versions: the numeric core first, then the
// pre-release, where a version WITHOUT one has the higher precedence.
func compareVersions(a, b version) int {
	for i := range a.core {
		if c := compareInt(a.core[i], b.core[i]); c != 0 {
			return c
		}
	}
	switch {
	case len(a.pre) == 0 && len(b.pre) == 0:
		return 0
	case len(a.pre) == 0:
		return 1
	case len(b.pre) == 0:
		return -1
	default:
		return comparePre(a.pre, b.pre)
	}
}

// comparePre orders two pre-release identifier lists: numeric identifiers
// compare numerically and sort before alphanumeric ones, alphanumerics compare
// lexically, and a shorter list that is a prefix of a longer one sorts first.
func comparePre(a, b []string) int {
	for i := 0; i < len(a) && i < len(b); i++ {
		if c := compareIdentifier(a[i], b[i]); c != 0 {
			return c
		}
	}
	return compareInt(len(a), len(b))
}

// compareIdentifier orders one pre-release identifier pair.
func compareIdentifier(a, b string) int {
	na, errA := strconv.Atoi(a)
	nb, errB := strconv.Atoi(b)
	switch {
	case errA == nil && errB == nil:
		return compareInt(na, nb)
	case errA == nil:
		return -1
	case errB == nil:
		return 1
	default:
		return strings.Compare(a, b)
	}
}

func compareInt(a, b int) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	default:
		return 0
	}
}
