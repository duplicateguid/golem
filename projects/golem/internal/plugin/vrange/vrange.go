// Package vrange is the version range grammar of plugin spec §9.3, shared by
// the workspace lock, the core's plugin requirements, a plugin's supported
// golem versions and `name@range` install arguments. It has no dependencies.
//
//	range      = set *( ws "||" ws set )
//	set        = comparator *( ws comparator )
//	comparator = [ op ] version | "^" partial | "~" partial | wildcard
//
// Versions compare by semver precedence; a leading v is accepted.
package vrange

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// ErrInvalidRange is a text that is not a version range.
var ErrInvalidRange = errors.New("invalid version range")

// ErrInvalidVersion is a text that is not a version.
var ErrInvalidVersion = errors.New("invalid version")

const (
	orSeparator = "||"
	anyVersion  = "*"
)

// semver is a parsed version; build metadata is dropped, as precedence
// ignores it.
type semver struct {
	nums [3]uint64
	pre  []string
}

// parseSemver reads major.minor.patch[-prerelease][+build], with an optional
// leading v.
func parseSemver(s string) (semver, error) {
	v, ok := parseParts(strings.TrimPrefix(s, "v"), 3)
	if !ok || v.parts != 3 {
		return semver{}, fmt.Errorf("%w %q", ErrInvalidVersion, s)
	}
	return v.semver, nil
}

// CheckVersion refuses a text that is not a semver version
// (major.minor.patch[-prerelease][+build], an optional leading v).
func CheckVersion(s string) error {
	_, err := parseSemver(s)
	return err
}

// Compare orders two versions by semver precedence: negative when a is lower,
// zero when they are equal, positive when a is higher.
func Compare(a, b string) (int, error) {
	va, err := parseSemver(a)
	if err != nil {
		return 0, err
	}
	vb, err := parseSemver(b)
	if err != nil {
		return 0, err
	}
	return compareSemver(va, vb), nil
}

// partial is a version with one to three numbers given.
type partial struct {
	semver
	parts int
}

// parseParts reads a version of up to max numbers, a prerelease only after
// all three.
func parseParts(s string, maxParts int) (partial, bool) {
	s, build, hasBuild := strings.Cut(s, "+")
	if hasBuild && !validBuild(build) {
		return partial{}, false
	}
	core, pre, hasPre := strings.Cut(s, "-")
	fields := strings.Split(core, ".")
	if len(fields) > maxParts || (hasPre && len(fields) != 3) {
		return partial{}, false
	}
	var p partial
	for i, f := range fields {
		n, ok := number(f)
		if !ok {
			return partial{}, false
		}
		p.nums[i] = n
	}
	p.parts = len(fields)
	if hasPre {
		ids, ok := prerelease(pre)
		if !ok {
			return partial{}, false
		}
		p.pre = ids
	}
	return p, true
}

// number reads a numeric identifier: digits, no leading zero.
func number(s string) (uint64, bool) {
	if s == "" || (len(s) > 1 && s[0] == '0') {
		return 0, false
	}
	n, err := strconv.ParseUint(s, 10, 63)
	return n, err == nil
}

// prerelease reads dot-separated identifiers of [0-9A-Za-z-].
func prerelease(s string) ([]string, bool) {
	ids := strings.Split(s, ".")
	for _, id := range ids {
		if id == "" || strings.IndexFunc(id, notIdentRune) >= 0 {
			return nil, false
		}
		if isNumeric(id) && len(id) > 1 && id[0] == '0' {
			return nil, false
		}
	}
	return ids, true
}

// validBuild reports whether s is build metadata: non-empty dot-separated
// identifiers of [0-9A-Za-z-], so it cannot name a path or hold a space.
func validBuild(s string) bool {
	for _, id := range strings.Split(s, ".") {
		if id == "" || strings.IndexFunc(id, notIdentRune) >= 0 {
			return false
		}
	}
	return true
}

func notIdentRune(r rune) bool {
	return (r < '0' || r > '9') && (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && r != '-'
}

func isNumeric(s string) bool {
	return strings.IndexFunc(s, func(r rune) bool { return r < '0' || r > '9' }) < 0
}

// compareSemver orders a and b by semver precedence.
func compareSemver(a, b semver) int {
	for i := range a.nums {
		if a.nums[i] != b.nums[i] {
			if a.nums[i] < b.nums[i] {
				return -1
			}
			return 1
		}
	}
	switch {
	case len(a.pre) == 0 && len(b.pre) == 0:
		return 0
	case len(a.pre) == 0:
		return 1
	case len(b.pre) == 0:
		return -1
	}
	return comparePre(a.pre, b.pre)
}

func comparePre(a, b []string) int {
	for i := 0; i < len(a) && i < len(b); i++ {
		if c := compareIdent(a[i], b[i]); c != 0 {
			return c
		}
	}
	return len(a) - len(b)
}

func compareIdent(a, b string) int {
	aNumeric, bNumeric := isNumeric(a), isNumeric(b)
	switch {
	case aNumeric && bNumeric:
		if len(a) != len(b) {
			return len(a) - len(b)
		}
		return strings.Compare(a, b)
	case aNumeric:
		return -1
	case bNumeric:
		return 1
	default:
		return strings.Compare(a, b)
	}
}

func (v semver) String() string {
	s := fmt.Sprintf("%d.%d.%d", v.nums[0], v.nums[1], v.nums[2])
	if len(v.pre) > 0 {
		s += "-" + strings.Join(v.pre, ".")
	}
	return s
}

// floor is the lowest version of major.minor.patch: its "-0" prerelease.
func floor(major, minor, patch uint64) semver {
	return semver{nums: [3]uint64{major, minor, patch}, pre: []string{"0"}}
}

type op int

const (
	opEQ op = iota
	opGE
	opGT
	opLE
	opLT
)

var opText = map[op]string{opEQ: "=", opGE: ">=", opGT: ">", opLE: "<=", opLT: "<"}

// comparator is one condition on a version.
type comparator struct {
	op op
	v  semver
}

func (c comparator) matches(v semver) bool {
	d := compareSemver(v, c.v)
	switch c.op {
	case opEQ:
		return d == 0
	case opGE:
		return d >= 0
	case opGT:
		return d > 0
	case opLE:
		return d <= 0
	case opLT:
		return d < 0
	default:
		return false
	}
}

func (c comparator) String() string { return opText[c.op] + c.v.String() }

// Range is a parsed version range: any of its sets, each all of its
// comparators. A set with no comparators holds every version.
type Range struct {
	sets [][]comparator
	text string
}

// IsZero reports a Range that was never parsed: it holds no set at all.
func (r Range) IsZero() bool { return len(r.sets) == 0 }

// Parse reads a range (§9.3).
func Parse(s string) (Range, error) {
	text := strings.Join(strings.Fields(s), " ")
	if text == "" {
		return Range{}, fmt.Errorf("%w: empty", ErrInvalidRange)
	}
	var r Range
	for _, part := range strings.Split(text, orSeparator) {
		set, err := parseSet(strings.TrimSpace(part))
		if err != nil {
			return Range{}, fmt.Errorf("%w %q: %w", ErrInvalidRange, s, err)
		}
		r.sets = append(r.sets, set)
	}
	r.text = text
	return r, nil
}

func parseSet(s string) ([]comparator, error) {
	fields := strings.Fields(s)
	if len(fields) == 0 {
		return nil, errors.New("an empty set")
	}
	out := []comparator{}
	for _, f := range fields {
		cs, err := parseComparator(f)
		if err != nil {
			return nil, err
		}
		out = append(out, cs...)
	}
	return out, nil
}

// parseComparator reads one comparator as the conditions it means.
func parseComparator(s string) ([]comparator, error) {
	switch {
	case s == anyVersion:
		return nil, nil
	case strings.HasPrefix(s, "^"):
		return caretOrTilde(s[1:], true)
	case strings.HasPrefix(s, "~"):
		return caretOrTilde(s[1:], false)
	case isWildcard(s):
		return wildcard(s)
	}
	o, rest := splitOp(s)
	v, err := parseSemver(rest)
	if err != nil {
		return nil, err
	}
	return []comparator{{op: o, v: v}}, nil
}

func splitOp(s string) (op, string) {
	for _, o := range []op{opGE, opLE, opGT, opLT, opEQ} {
		if rest, ok := strings.CutPrefix(s, opText[o]); ok {
			return o, rest
		}
	}
	return opEQ, s
}

// caretOrTilde reads ^partial or ~partial.
func caretOrTilde(s string, caret bool) ([]comparator, error) {
	p, ok := parseParts(strings.TrimPrefix(s, "v"), 3)
	if !ok {
		return nil, fmt.Errorf("%w %q", ErrInvalidVersion, s)
	}
	lower := p.semver
	upper := tildeUpper(p)
	if caret {
		upper = caretUpper(p)
	}
	return []comparator{{op: opGE, v: lower}, {op: opLT, v: upper}}, nil
}

// caretUpper is the first version a caret range excludes: the next version
// of the leftmost non-zero number given.
func caretUpper(p partial) semver {
	major, minor, patch := p.nums[0], p.nums[1], p.nums[2]
	switch {
	case major > 0 || p.parts == 1:
		return floor(major+1, 0, 0)
	case minor > 0 || p.parts == 2:
		return floor(0, minor+1, 0)
	default:
		return floor(0, 0, patch+1)
	}
}

// tildeUpper is the first version a tilde range excludes: the next minor, or
// the next major when only the major is given.
func tildeUpper(p partial) semver {
	if p.parts == 1 {
		return floor(p.nums[0]+1, 0, 0)
	}
	return floor(p.nums[0], p.nums[1]+1, 0)
}

func isWildcardRune(s string) bool { return s == "x" || s == "X" || s == anyVersion }

// isWildcard reports N.x or N.N.x.
func isWildcard(s string) bool {
	fields := strings.Split(s, ".")
	return (len(fields) == 2 || len(fields) == 3) && isWildcardRune(fields[len(fields)-1])
}

func wildcard(s string) ([]comparator, error) {
	fields := strings.Split(s, ".")
	nums := make([]uint64, 0, 2)
	for _, f := range fields[:len(fields)-1] {
		n, ok := number(strings.TrimPrefix(f, "v"))
		if !ok {
			return nil, fmt.Errorf("%w %q", ErrInvalidVersion, s)
		}
		nums = append(nums, n)
	}
	if len(nums) == 1 {
		return []comparator{{op: opGE, v: semver{nums: [3]uint64{nums[0]}}}, {op: opLT, v: floor(nums[0]+1, 0, 0)}}, nil
	}
	lower := semver{nums: [3]uint64{nums[0], nums[1], 0}}
	return []comparator{{op: opGE, v: lower}, {op: opLT, v: floor(nums[0], nums[1]+1, 0)}}, nil
}

// Contains reports whether version is in the range.
func (r Range) Contains(version string) (bool, error) {
	v, err := parseSemver(version)
	if err != nil {
		return false, err
	}
	for _, set := range r.sets {
		if setMatches(set, v) {
			return true, nil
		}
	}
	return false, nil
}

func setMatches(set []comparator, v semver) bool {
	for _, c := range set {
		if !c.matches(v) {
			return false
		}
	}
	return true
}

// String is the range as written, whitespace collapsed.
func (r Range) String() string { return r.text }

// floorSuffixRe is the "-0" prerelease floor on a comparator's version.
var floorSuffixRe = regexp.MustCompile(`(\d+\.\d+\.\d+)-0(\s|$)`)

// Display is the range as a user would write it, for messages only: the "-0"
// floor that caret, tilde and major ranges put on their bounds is left out. A
// real prerelease such as "-rc.1" is kept. Comparing uses String.
func (r Range) Display() string { return floorSuffixRe.ReplaceAllString(r.text, "$1$2") }

// FromMajor is every version of major n: ">=N.0.0-0 <N+1.0.0-0".
func FromMajor(n int) Range {
	major := uint64(max(n, 0)) //nolint:gosec // clamped to non-negative
	set := []comparator{{op: opGE, v: floor(major, 0, 0)}, {op: opLT, v: floor(major+1, 0, 0)}}
	return Range{sets: [][]comparator{set}, text: setText(set)}
}

// Intersect is the versions both ranges hold; false when no version can be in
// both. Emptiness is judged by bounds, so a gap no version fits (such as
// ">1.0.0 <1.0.1-0") counts as not empty; Contains is still exact.
func Intersect(a, b Range) (Range, bool) {
	var out Range
	var texts []string
	for _, x := range a.sets {
		for _, y := range b.sets {
			set := append(append([]comparator{}, x...), y...)
			if !satisfiable(set) {
				continue
			}
			out.sets = append(out.sets, set)
			texts = append(texts, setText(set))
		}
	}
	if len(out.sets) == 0 {
		return Range{}, false
	}
	out.text = strings.Join(texts, " "+orSeparator+" ")
	return out, true
}

func setText(set []comparator) string {
	if len(set) == 0 {
		return anyVersion
	}
	parts := make([]string, len(set))
	for i, c := range set {
		parts[i] = c.String()
	}
	return strings.Join(parts, " ")
}

// bound is one end of the versions a set holds.
type bound struct {
	v         semver
	inclusive bool
	set       bool
}

// satisfiable reports whether the set's tightest lower bound is below its
// tightest upper bound.
func satisfiable(set []comparator) bool {
	var lo, hi bound
	for _, c := range set {
		if c.op == opEQ || c.op == opGE || c.op == opGT {
			lo = tighter(lo, bound{v: c.v, inclusive: c.op != opGT, set: true}, 1)
		}
		if c.op == opEQ || c.op == opLE || c.op == opLT {
			hi = tighter(hi, bound{v: c.v, inclusive: c.op != opLT, set: true}, -1)
		}
	}
	if !lo.set || !hi.set {
		return true
	}
	d := compareSemver(lo.v, hi.v)
	return d < 0 || (d == 0 && lo.inclusive && hi.inclusive)
}

// tighter is whichever bound holds fewer versions: the higher lower bound
// (dir 1) or the lower upper bound (dir -1).
func tighter(cur, next bound, dir int) bound {
	if !cur.set {
		return next
	}
	d := compareSemver(next.v, cur.v) * dir
	if d > 0 || (d == 0 && !next.inclusive) {
		return next
	}
	return cur
}
