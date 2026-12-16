// Package semver compares tool versions the way core's preflight does
// (projects/golem/internal/preflight/toolreq/semver.go), so the plugin's skew
// check and core's verdicts agree. A plugin cannot import core's internal
// packages, hence the small port.
package semver

import (
	"fmt"
	"strconv"
	"strings"
	"unicode"
)

// Normalize drops a leading non-digit prefix ("v1.2.3", "jq-1.7.1") and build
// metadata, keeping a pre-release.
func Normalize(v string) string {
	s := strings.TrimSpace(v)
	s = strings.TrimLeftFunc(s, func(r rune) bool { return !unicode.IsDigit(r) })
	if i := strings.IndexByte(s, '+'); i >= 0 {
		s = s[:i]
	}
	return s
}

type version struct {
	core [3]int
	pre  []string
}

func parse(s string) (version, error) {
	var v version
	coreStr, pre, hasPre := strings.Cut(Normalize(s), "-")
	parts := strings.Split(coreStr, ".")
	if len(parts) < 2 || len(parts) > 3 {
		return v, fmt.Errorf("version %q: want MAJOR.MINOR[.PATCH]", s)
	}
	for i, p := range parts {
		n, err := numeric(p)
		if err != nil {
			return v, fmt.Errorf("version %q: %w", s, err)
		}
		v.core[i] = n
	}
	if hasPre {
		if pre == "" {
			return v, fmt.Errorf("version %q: empty pre-release", s)
		}
		v.pre = strings.Split(pre, ".")
		for _, id := range v.pre {
			if !preReleaseIdentifier(id) {
				return v, fmt.Errorf("version %q: invalid pre-release identifier %q", s, id)
			}
		}
	}
	return v, nil
}

// preReleaseIdentifier reports a valid SemVer pre-release identifier:
// non-empty ASCII [0-9A-Za-z-], numeric ones without a leading zero.
func preReleaseIdentifier(id string) bool {
	if id == "" {
		return false
	}
	digits := true
	for _, r := range id {
		switch {
		case r >= '0' && r <= '9':
		case r == '-' || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z'):
			digits = false
		default:
			return false
		}
	}
	return !digits || id == "0" || id[0] != '0'
}

func numeric(p string) (int, error) {
	if p == "" || (len(p) > 1 && p[0] == '0') {
		return 0, fmt.Errorf("component %q is not a non-negative integer without leading zeroes", p)
	}
	n, err := strconv.Atoi(p)
	if err != nil || n < 0 {
		return 0, fmt.Errorf("component %q is not a non-negative integer", p)
	}
	return n, nil
}

// Compare returns -1, 0 or +1 as a is lower than, equal to or higher than b
// per SemVer precedence.
func Compare(a, b string) (int, error) {
	va, err := parse(a)
	if err != nil {
		return 0, err
	}
	vb, err := parse(b)
	if err != nil {
		return 0, err
	}
	return compare(va, vb), nil
}

func compare(a, b version) int {
	for i := range a.core {
		if c := cmpInt(a.core[i], b.core[i]); c != 0 {
			return c
		}
	}
	return comparePre(a.pre, b.pre)
}

func comparePre(a, b []string) int {
	switch {
	case len(a) == 0 && len(b) == 0:
		return 0
	case len(a) == 0:
		return 1
	case len(b) == 0:
		return -1
	}
	for i := 0; i < len(a) && i < len(b); i++ {
		if c := compareIdentifier(a[i], b[i]); c != 0 {
			return c
		}
	}
	return cmpInt(len(a), len(b))
}

func compareIdentifier(a, b string) int {
	na, errA := strconv.Atoi(a)
	nb, errB := strconv.Atoi(b)
	switch {
	case errA == nil && errB == nil:
		return cmpInt(na, nb)
	case errA == nil:
		return -1
	case errB == nil:
		return 1
	default:
		return strings.Compare(a, b)
	}
}

func cmpInt(a, b int) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	default:
		return 0
	}
}

// InRange reports whether v lies in [minimum, below). An empty below leaves the
// range unbounded above, which is what core's preflight now reports for every
// tool. Like core, a pre-release of the excluded bound itself (2.0.0-rc.1 for
// below 2.0.0) is out of range: it previews the release the range exists to
// keep out.
func InRange(v, minimum, below string) (bool, error) {
	pv, err := parse(v)
	if err != nil {
		return false, err
	}
	pmin, err := parse(minimum)
	if err != nil {
		return false, err
	}
	if strings.TrimSpace(below) == "" {
		return compare(pv, pmin) >= 0, nil
	}
	pbelow, err := parse(below)
	if err != nil {
		return false, err
	}
	if compare(pv, pmin) < 0 || compare(pv, pbelow) >= 0 {
		return false, nil
	}
	return len(pv.pre) == 0 || pv.core != pbelow.core, nil
}
