package preflight

import (
	"context"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/duplicateguid/golem/projects/golem/internal/preflight/toolreq"
)

// toolversion_test.go covers the required-tool version verification: the per-tool probe table, the five-verdict classification against
// each tool's supported RANGE, and the bounded concurrent probe phase.
//
// Every test here is hermetic: [toolVersionFn] is stubbed, so no real binary is
// ever executed (the one exception execs a tiny shell stub written into
// t.TempDir()). The per-tool OUTPUT SHAPES asserted below were captured from
// the real binaries and are exercised through the pure [parseToolVersion], which
// is what makes "the probe understands this tool" testable without running it.

// ── the resolver table ──────────────────────────────────────────────────────

// TestParseToolVersion covers every required binary's real-world output shape,
// including mintaka, which takes a subcommand rather than `--version` and so
// needs a documented per-tool strategy rather than a generic guess.
// aquaColdShimBanner is the stderr banner a COLD aqua shim prints before it
// execs the real binary, captured verbatim from a local reproduction. Its
// timestamp ("15:04:36.877") and its own "version=2.60.1" field are both
// version-shaped, which is what made it poison for an unanchored parser.
const aquaColdShimBanner = "Aug 21 15:04:36.877 INF download and unarchive the package " +
	"program=aqua version=2.60.1 env=linux/amd64 exe_name=task package_name=go-task/task " +
	"package_version=v3.52.0 registry=standard\n"

func TestParseToolVersion(t *testing.T) {
	tests := []struct {
		name    string
		binary  string
		output  string
		want    string
		wantErr bool
	}{
		{
			// REGRESSION, seen in CI: a COLD aqua shim logs an install banner
			// before handing over to the real binary. An unanchored parser
			// matched "36.877" — the seconds and milliseconds of the log
			// TIMESTAMP — and reported it as task's version. task has never had
			// a version 36.877; the check produced a confident wrong answer.
			// This fixture is the banner verbatim.
			name:   "task behind a cold aqua shim install banner",
			binary: "task",
			output: aquaColdShimBanner + "3.52.0\n",
			want:   "3.52.0",
		},
		{
			// The same banner alone must FAIL, not yield a timestamp fragment.
			name:    "task with only an aqua banner and no version line",
			binary:  "task",
			output:  aquaColdShimBanner,
			wantErr: true,
		},
		{
			// Mid-line version-shaped noise can never satisfy a line anchor.
			name:    "noise line does not satisfy the grype anchor",
			binary:  "grype",
			output:  "Aug 21 15:04:36.877 INF starting\n",
			wantErr: true,
		},
		{
			// Two different versions mean the anchor stopped being selective.
			// Guessing which one identifies the tool is the defect this check
			// exists to prevent, so ambiguity fails closed.
			name:    "ambiguous output reporting two different versions",
			binary:  "syft",
			output:  "syft 1.46.0\nsyft 1.20.0\n",
			wantErr: true,
		},
		{
			// The same version twice is not ambiguous.
			name:   "repeated identical version is not ambiguous",
			binary: "syft",
			output: "syft 1.46.0\nsyft 1.46.0\n",
			want:   "1.46.0",
		},
		{
			name:   "task modern bare version",
			binary: "task",
			output: "3.40.0\n",
			want:   "3.40.0",
		},
		{
			name:   "task legacy prefixed version",
			binary: "task",
			output: "Task version: v3.39.2\n",
			want:   "3.39.2",
		},
		{
			name:   "syft",
			binary: "syft",
			output: "syft 1.18.1\n",
			want:   "1.18.1",
		},
		{
			name:   "grype",
			binary: "grype",
			output: "grype 0.87.0\n",
			want:   "0.87.0",
		},
		{
			// Build metadata is not part of version identity, so it must not
			// defeat the comparison against the range.
			name:   "build metadata is dropped",
			binary: "grype",
			output: "grype 0.115.0+g3ad2f4a\n",
			want:   "0.115.0",
		},
		{
			name:   "mintaka reads the same marker internal/mintaka parses",
			binary: "mintaka",
			output: "mintaka version: 1.0.0\ncommit: 4223a9b\nbuilt: 2025-02-07\n",
			want:   "1.0.0",
		},
		{
			name:    "an unknown binary has no strategy and is not guessed at",
			binary:  "not-a-managed-tool",
			output:  "1.2.3",
			wantErr: true,
		},
		{
			name:    "unparseable output is an error, never a silent pass",
			binary:  "grype",
			output:  "Error: unknown flag: --version\n",
			wantErr: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseToolVersion(tc.binary, tc.output)
			// parseToolVersion only runs on output the tool produced, so every
			// failure is this check's defect. The error type is what makes that
			// fatal in CI; a plain error would be advisory.
			rangeTestAssertVersion(t, "parseToolVersion("+tc.binary+", …)", got, err,
				rangeTestVersionWant{version: tc.want, err: tc.wantErr, unrecognized: tc.wantErr})
		})
	}
}

// rangeTestVersionWant is the expected outcome of a version resolution.
type rangeTestVersionWant struct {
	version      string
	err          bool
	unrecognized bool // the error must be a *versionUnrecognizedError
}

// rangeTestAssertVersion asserts a version-resolution outcome: the version on
// success, or an error of the expected class on failure.
func rangeTestAssertVersion(t *testing.T, label, got string, err error, want rangeTestVersionWant) {
	t.Helper()
	if !want.err {
		if err != nil {
			t.Fatalf("%s = %v, want %q", label, err, want.version)
		}
		if got != want.version {
			t.Errorf("%s = %q, want %q", label, got, want.version)
		}
		return
	}
	if err == nil {
		t.Fatalf("%s = %q, want an error", label, got)
	}
	var unrecognized *versionUnrecognizedError
	if errors.As(err, &unrecognized) != want.unrecognized {
		t.Errorf("%s error = %T (%v), want *versionUnrecognizedError: %v", label, err, err, want.unrecognized)
	}
}

// TestToolVersionProbes_CoverEveryRequiredBinary is the anti-gap guard: a tool
// added to the required table without a version probe would be gated on
// presence only — the exact defect the probe fixes — so the omission fails here
// instead of silently shipping an unenforced range. It runs against the REAL
// [toolreq] table, not a fixture. The inverse holds too: a probe for a binary
// the table does not require is dead code that hides a rename.
func TestToolVersionProbes_CoverEveryRequiredBinary(t *testing.T) {
	all := toolreq.All()
	if len(all) == 0 {
		t.Fatal("the required-tool table is empty; the fixture is wrong")
	}
	for _, r := range all {
		if _, ok := toolVersionProbes[r.Binary]; !ok {
			t.Errorf("required binary %q has no version probe in toolVersionProbes — its range %s would be unenforced",
				r.Binary, r.Range())
		}
	}
	for bin := range toolVersionProbes {
		if _, ok := toolreq.Lookup(bin); !ok {
			t.Errorf("toolVersionProbes has a probe for %q, which toolreq does not require", bin)
		}
	}
}

// TestCheckingCodeContainsNoRangeLiteral encodes the acceptance criterion that
// supported versions live in [toolreq] and nowhere else: a second hardcoded copy
// in the checking code is precisely the drift a range table exists to prevent.
//
// It inspects Go STRING LITERALS (via go/parser), not comments: prose may
// legitimately recount an incident ("mintaka 1.1.6-vs-1.0.0"), but no literal
// the checking code evaluates may carry a range bound.
func TestCheckingCodeContainsNoRangeLiteral(t *testing.T) {
	bounds := map[string]string{}
	for _, r := range toolreq.All() {
		bounds[r.Min] = r.Binary + " Min"
	}
	for _, file := range []string{"toolversion.go", "tools.go", "report.go", "report_json.go"} {
		for _, lit := range rangeTestStringLiterals(t, file) {
			if bound, what := rangeTestBoundIn(lit, bounds); bound != "" {
				t.Errorf("%s has the string literal %q containing %s %q; versions must live only in toolreq",
					file, lit, what, bound)
			}
		}
	}
}

// rangeTestBoundIn returns the first bound (and what it is) lit contains.
func rangeTestBoundIn(lit string, bounds map[string]string) (string, string) {
	for bound, what := range bounds {
		if strings.Contains(lit, bound) {
			return bound, what
		}
	}
	return "", ""
}

// rangeTestStringLiterals returns the unquoted value of every string literal in
// the Go source file.
func rangeTestStringLiterals(t *testing.T, file string) []string {
	t.Helper()
	f, err := parser.ParseFile(token.NewFileSet(), file, nil, 0)
	if err != nil {
		t.Fatalf("parse %s: %v", file, err)
	}
	var out []string
	ast.Inspect(f, func(n ast.Node) bool {
		lit, ok := n.(*ast.BasicLit)
		if !ok || lit.Kind != token.STRING {
			return true
		}
		v, unquoteErr := strconv.Unquote(lit.Value)
		if unquoteErr != nil {
			t.Fatalf("%s: unquote %s: %v", file, lit.Value, unquoteErr)
		}
		out = append(out, v)
		return true
	})
	if len(out) == 0 {
		t.Fatalf("%s has no string literals; the scan is not inspecting what it claims", file)
	}
	return out
}

// ── the five verdicts ───────────────────────────────────────────────────────

// rangeTestReqs returns the real [toolreq] requirements for bins, in the order
// given, so a fixture can never drift from the table it stands in for.
func rangeTestReqs(t *testing.T, bins ...string) []toolreq.Requirement {
	t.Helper()
	out := make([]toolreq.Requirement, 0, len(bins))
	for _, b := range bins {
		r, ok := toolreq.Lookup(b)
		if !ok {
			r, ok = rangeTestExampleTools[b]
		}
		if !ok {
			t.Fatalf("toolreq has no requirement for %q", b)
		}
		out = append(out, r)
	}
	return out
}

// rangeTestExampleTools are rows core does not require, for the renderer tests
// that need more distinct tools than the table has: rendering is table-agnostic.
var rangeTestExampleTools = map[string]toolreq.Requirement{
	"helm":    rangeTestExample("helm", "3.16.3", toolreq.OpDeploy),
	"kubectl": rangeTestExample("kubectl", "1.32.0", toolreq.OpDeploy),
	"gh":      rangeTestExample("gh", "2.66.0", toolreq.OpPublish),
}

func rangeTestExample(bin, minimum string, op toolreq.Operation) toolreq.Requirement {
	return toolreq.Requirement{
		Binary: bin, Operations: []toolreq.Operation{op}, Min: minimum,
		Repo: "example/" + bin, TagFormat: "v%s", AssetPattern: bin + ".tar.gz",
	}
}

// rangeTestVerdictCase is one row of the verdict-classification table.
type rangeTestVerdictCase struct {
	name        string
	present     []string
	versions    map[string]string
	unrecognize []string // binaries whose probe completes but is not recognised
	want        map[string]Verdict
	wantFound   map[string]string // binary → expected normalized Found
}

// TestVerifyTools_ClassifiesEveryVerdict is the table-driven core: every one of
// the five verdicts is produced from the same fixture (task >=3.40.0, grype
// >=3.16.3, syft >=1.2.0) by varying only what PATH and the probe
// report.
func TestVerifyTools_ClassifiesEveryVerdict(t *testing.T) {
	all := []string{"task", "grype", "syft"}
	tests := []rangeTestVerdictCase{
		{
			// task 3.52.0 is NOT the 5.0 pin (3.40.0) and is still in range:
			// the whole point of ranges.
			name:     "inside the range, not only at its minimum",
			present:  all,
			versions: map[string]string{"task": "3.52.0", "grype": "v0.115.0+g3ad2f4a", "syft": "1.99.9"},
			want:     map[string]Verdict{"task": VerdictInRange, "grype": VerdictInRange, "syft": VerdictInRange},
			wantFound: map[string]string{
				"task": "3.52.0", "grype": "0.115.0", "syft": "1.99.9",
			},
		},
		{
			name: "absent",
			want: map[string]Verdict{"task": VerdictMissing, "grype": VerdictMissing, "syft": VerdictMissing},
		},
		{
			name:      "a newer major is never flagged and below Min (inclusive) is out of range",
			present:   all,
			versions:  map[string]string{"task": "3.40.0", "grype": "v5.0.0", "syft": "1.45.9"},
			want:      map[string]Verdict{"task": VerdictInRange, "grype": VerdictInRange, "syft": VerdictOutOfRange},
			wantFound: map[string]string{"task": "3.40.0", "grype": "5.0.0", "syft": "1.45.9"},
		},
		{
			name:     "a pre-release of the minimum is below the range",
			present:  []string{"syft"},
			versions: map[string]string{"syft": "1.46.0-rc1"},
			want:     map[string]Verdict{"task": VerdictMissing, "grype": VerdictMissing, "syft": VerdictOutOfRange},
		},
		{
			name:     "unverifiable when the probe does not complete",
			present:  all,
			versions: map[string]string{"task": "3.40.0", "grype": "v0.115.0"}, // syft unstubbed → exec error
			want:     map[string]Verdict{"task": VerdictInRange, "grype": VerdictInRange, "syft": VerdictUnverifiable},
		},
		{
			// The upstream-format-change case: the probe ran fine, we just did
			// not recognise what it printed. Distinct from the case above
			// because the range is now silently unenforced rather than unread.
			name:        "unrecognized when the probe completes but its output does not match",
			present:     all,
			versions:    map[string]string{"task": "3.40.0", "grype": "v0.115.0"},
			unrecognize: []string{"syft"},
			want:        map[string]Verdict{"task": VerdictInRange, "grype": VerdictInRange, "syft": VerdictUnrecognized},
		},
		{
			// A version the probe extracted but the comparator cannot parse
			// must never be assumed in range.
			name:     "unrecognized when the extracted version cannot be compared",
			present:  []string{"task"},
			versions: map[string]string{"task": "3"},
			want:     map[string]Verdict{"task": VerdictUnrecognized, "grype": VerdictMissing, "syft": VerdictMissing},
		},
		{
			name:     "a mix of verdicts in one sweep",
			present:  []string{"grype", "syft"},
			versions: map[string]string{"grype": "v0.100.0"}, // syft unstubbed → error
			want:     map[string]Verdict{"task": VerdictMissing, "grype": VerdictOutOfRange, "syft": VerdictUnverifiable},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			swapVar(t, &toolLookPathFn, presentSet(tc.present...))
			swapVar(t, &toolVersionFn, unrecognizedSet(versionSet(tc.versions), tc.unrecognize...))

			results := verifyTools(rangeTestReqs(t, all...))
			if len(results) != len(all) {
				t.Fatalf("verifyTools returned %d results, want %d", len(results), len(all))
			}
			for i, r := range results {
				if r.Binary != all[i] || r.Requirement.Binary != all[i] {
					t.Fatalf("result %d is %q (requirement %q), want %q: table order must be preserved",
						i, r.Binary, r.Requirement.Binary, all[i])
				}
				rangeTestAssertResult(t, r, tc)
			}
		})
	}
}

// rangeTestAssertResult asserts one classified result against its table row,
// including the per-verdict invariants on Path, Found and Err.
func rangeTestAssertResult(t *testing.T, r ToolResult, tc rangeTestVerdictCase) {
	t.Helper()
	if want := tc.want[r.Binary]; r.Verdict != want {
		t.Errorf("%s verdict = %s, want %s (found=%q range=%s err=%v)", r.Binary, r.Verdict, want, r.Found, r.Range(), r.Err)
	}
	if want, ok := tc.wantFound[r.Binary]; ok && r.Found != want {
		t.Errorf("%s Found = %q, want %q", r.Binary, r.Found, want)
	}
	switch r.Verdict {
	case VerdictMissing:
		if r.Path != "" || r.Found != "" || r.Err != nil {
			t.Errorf("missing %s carries path=%q found=%q err=%v, want none", r.Binary, r.Path, r.Found, r.Err)
		}
	case VerdictInRange, VerdictOutOfRange:
		if r.Path == "" || r.Found == "" || r.Err != nil {
			t.Errorf("%s %s: path=%q found=%q err=%v, want a path and a version and no error",
				r.Verdict, r.Binary, r.Path, r.Found, r.Err)
		}
	case VerdictUnrecognized, VerdictUnverifiable:
		if r.Path == "" || r.Err == nil {
			t.Errorf("%s %s: path=%q err=%v, want the resolved path and the cause", r.Verdict, r.Binary, r.Path, r.Err)
		}
	default:
		t.Errorf("%s left unclassified (verdict %d)", r.Binary, int(r.Verdict))
	}
}

// TestVerdict_StringAndSatisfied covers every label, including the zero value
// and an out-of-range value, so a new verdict cannot render as an empty cell —
// and only in-range ever satisfies.
func TestVerdict_StringAndSatisfied(t *testing.T) {
	tests := []struct {
		v         Verdict
		want      string
		satisfied bool
	}{
		{VerdictInRange, "in-range", true},
		{VerdictOutOfRange, "out-of-range", false},
		{VerdictMissing, "missing", false},
		{VerdictUnrecognized, "unrecognized", false},
		{VerdictUnverifiable, "unverifiable", false},
		{Verdict(0), "unclassified", false},
		{Verdict(42), "unclassified", false},
	}
	for _, tc := range tests {
		t.Run(tc.want+"/"+strconv.Itoa(int(tc.v)), func(t *testing.T) {
			if got := tc.v.String(); got != tc.want {
				t.Errorf("Verdict(%d).String() = %q, want %q", int(tc.v), got, tc.want)
			}
			if got := tc.v.Satisfied(); got != tc.satisfied {
				t.Errorf("Verdict(%d).Satisfied() = %v, want %v", int(tc.v), got, tc.satisfied)
			}
		})
	}
}

// TestVerdict_ZeroValueIsNeverSatisfied pins the fail-safe: a result a code path
// forgot to classify must never read as in range, at any layer.
func TestVerdict_ZeroValueIsNeverSatisfied(t *testing.T) {
	var zero Verdict
	if zero == VerdictInRange || zero.Satisfied() {
		t.Fatal("the zero Verdict must not be in range")
	}
	if (ToolStatus{}).Satisfied() {
		t.Fatal("an unclassified ToolStatus must not be satisfied")
	}
	v := classifyResults([]ToolResult{{Binary: "task"}})
	if v.satisfied() {
		t.Fatal("an unclassified result must not let the check pass silently")
	}
	if len(v.unverifiable) != 1 {
		t.Fatalf("an unclassified result is grouped as %+v, want unverifiable", v)
	}
}

// TestRangeVerdict compares observed versions with a requirement directly,
// including the defensive branch: an extracted version (or a table minimum) the
// comparator cannot parse is unrecognized, never assumed in range.
func TestRangeVerdict(t *testing.T) {
	mintakaReq := rangeTestReqs(t, "mintaka")[0]
	broken := toolreq.Requirement{Binary: "broken", Min: "not-a-version"}
	tests := []struct {
		name    string
		req     toolreq.Requirement
		found   string
		want    Verdict
		wantErr bool
	}{
		{name: "at the inclusive minimum", req: mintakaReq, found: "1.2.0", want: VerdictInRange},
		{name: "the 5.0 incident version is below the range", req: mintakaReq, found: "1.1.6", want: VerdictOutOfRange},
		{name: "a newer major has no upper bound", req: mintakaReq, found: "2.0.0", want: VerdictInRange},
		{name: "a far newer version has no upper bound", req: mintakaReq, found: "40.2.1", want: VerdictInRange},
		{name: "below the minimum", req: mintakaReq, found: "0.9.9", want: VerdictOutOfRange},
		{name: "a pre-release of the minimum", req: mintakaReq, found: "1.2.0-rc1", want: VerdictOutOfRange},
		{name: "a two-component version", req: mintakaReq, found: "1.7", want: VerdictInRange},
		{name: "too many components", req: mintakaReq, found: "1.2.3.4", want: VerdictUnrecognized, wantErr: true},
		{name: "a bare major", req: mintakaReq, found: "1", want: VerdictUnrecognized, wantErr: true},
		{name: "an unparseable table minimum", req: broken, found: "1.0.0", want: VerdictUnrecognized, wantErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := rangeVerdict(tc.req, tc.found)
			if got != tc.want {
				t.Errorf("rangeVerdict(%s, %q) = %s, want %s", tc.req.Range(), tc.found, got, tc.want)
			}
			rangeTestAssertRangeErr(t, err, tc.wantErr, tc.req, tc.found)
		})
	}
}

// rangeTestAssertRangeErr asserts a range comparison failed exactly when
// expected, as an unrecognized error naming the tool, the value and the range.
func rangeTestAssertRangeErr(t *testing.T, err error, wantErr bool, req toolreq.Requirement, found string) {
	t.Helper()
	if !wantErr {
		if err != nil {
			t.Errorf("rangeVerdict(%q) error = %v, want nil", found, err)
		}
		return
	}
	var unrecognized *versionUnrecognizedError
	if !errors.As(err, &unrecognized) {
		t.Fatalf("rangeVerdict(%q) error = %T (%v), want *versionUnrecognizedError", found, err, err)
	}
	for _, want := range []string{req.Binary, found, req.Range(), "range comparison"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q should name %q", err.Error(), want)
		}
	}
}

// TestClassifyResults_IsExhaustive asserts every verdict lands in exactly the
// group the policy acts on, and an unknown verdict is treated as unverifiable,
// never dropped and never passed.
func TestClassifyResults_IsExhaustive(t *testing.T) {
	results := []ToolResult{
		{Binary: "in", Verdict: VerdictInRange},
		{Binary: "out", Verdict: VerdictOutOfRange},
		{Binary: "missing", Verdict: VerdictMissing},
		{Binary: "unrecognized", Verdict: VerdictUnrecognized},
		{Binary: "unverifiable", Verdict: VerdictUnverifiable},
		{Binary: "unknown", Verdict: Verdict(99)},
	}
	v := classifyResults(results)
	groups := []struct {
		name string
		got  []ToolResult
		want []string
	}{
		{"missing", v.missing, []string{"missing"}},
		{"outOfRange", v.outOfRange, []string{"out"}},
		{"unrecognized", v.unrecognized, []string{"unrecognized"}},
		{"unverifiable", v.unverifiable, []string{"unverifiable", "unknown"}},
	}
	for _, g := range groups {
		names := make([]string, 0, len(g.got))
		for _, r := range g.got {
			names = append(names, r.Binary)
		}
		if strings.Join(names, ",") != strings.Join(g.want, ",") {
			t.Errorf("%s group = %v, want %v", g.name, names, g.want)
		}
	}
	if v.satisfied() {
		t.Error("a verdict with findings reports satisfied")
	}

	for _, ok := range [][]ToolResult{nil, {{Binary: "in", Verdict: VerdictInRange}}} {
		if !classifyResults(ok).satisfied() {
			t.Errorf("classifyResults(%v).satisfied() = false, want true", ok)
		}
	}
}

// TestUnresolvedVerdict pins the split that decides whether CI goes red: only a
// [versionUnrecognizedError] (even wrapped) is unrecognized; every other probe
// failure is environmental and therefore unverifiable.
func TestUnresolvedVerdict(t *testing.T) {
	unrec := &versionUnrecognizedError{binary: "task", pattern: "p", reason: "r"}
	tests := []struct {
		name string
		err  error
		want Verdict
	}{
		{"unrecognized output", unrec, VerdictUnrecognized},
		{"wrapped unrecognized output", fmt.Errorf("probe: %w", unrec), VerdictUnrecognized},
		{"exec failure", errors.New("exec format error"), VerdictUnverifiable},
		{"timeout", context.DeadlineExceeded, VerdictUnverifiable},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := unresolvedVerdict(tc.err); got != tc.want {
				t.Errorf("unresolvedVerdict(%v) = %s, want %s", tc.err, got, tc.want)
			}
		})
	}
}

// TestVerifyTools_ProbesOnlyPresentTools pins the cost property: every
// requirement is looked up once, only present tools are probed, each at the
// RESOLVED path, and an all-absent environment spawns no subprocess at all.
func TestVerifyTools_ProbesOnlyPresentTools(t *testing.T) {
	tests := []struct {
		name    string
		present []string
	}{
		{name: "all absent", present: nil},
		{name: "some present", present: []string{"grype", "mintaka"}},
		{name: "all present", present: []string{"task", "grype", "syft", "mintaka"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var mu sync.Mutex
			lookups := map[string]int{}
			probed := map[string]string{}
			look := presentSet(tc.present...)
			swapVar(t, &toolLookPathFn, func(bin string) (string, error) {
				mu.Lock()
				lookups[bin]++
				mu.Unlock()
				return look(bin)
			})
			swapVar(t, &toolVersionFn, func(_ context.Context, bin, path string) (string, error) {
				mu.Lock()
				probed[bin] = path
				mu.Unlock()
				return "1.0.0", nil
			})

			reqs := rangeTestReqs(t, "task", "grype", "syft", "mintaka")
			verifyTools(reqs)
			rangeTestAssertSweep(t, reqs, lookups, probed, tc.present)
		})
	}
}

// rangeTestAssertSweep asserts one lookup per requirement and one probe, at the
// resolved path, for exactly the present tools.
func rangeTestAssertSweep(t *testing.T, reqs []toolreq.Requirement, lookups map[string]int,
	probed map[string]string, present []string,
) {
	t.Helper()
	for _, r := range reqs {
		if lookups[r.Binary] != 1 {
			t.Errorf("%s looked up %d times, want 1", r.Binary, lookups[r.Binary])
		}
	}
	if len(probed) != len(present) {
		t.Errorf("probed %v, want exactly %v", probed, present)
	}
	for _, bin := range present {
		if probed[bin] != "/fake/bin/"+bin {
			t.Errorf("%s probed at %q, want the resolved path", bin, probed[bin])
		}
	}
}

// TestResolveVersions_TimeoutIsBounded proves the version phase cannot hang the
// CLI: a wedged probe is cut off by the shared deadline and degrades to
// unverifiable, which is advisory rather than a fabricated out-of-range.
func TestResolveVersions_TimeoutIsBounded(t *testing.T) {
	swapVar(t, &toolLookPathFn, presentSet("task"))
	swapVar(t, &toolVersionTimeout, 20*time.Millisecond)
	swapVar(t, &toolVersionFn, func(ctx context.Context, _, _ string) (string, error) {
		<-ctx.Done()
		return "", ctx.Err()
	})

	results := verifyTools(rangeTestReqs(t, "task"))
	if len(results) != 1 {
		t.Fatalf("verifyTools returned %d results, want 1", len(results))
	}
	if results[0].Verdict != VerdictUnverifiable {
		t.Fatalf("verdict = %s, want %s", results[0].Verdict, VerdictUnverifiable)
	}
	if !errors.Is(results[0].Err, context.DeadlineExceeded) {
		t.Fatalf("Err = %v, want the deadline as the cause", results[0].Err)
	}
}

// TestProbeConcurrently_SharesOneDeadline proves the bound is on the PHASE, not
// per tool: every probe receives the very same deadline, so N wedged tools cost
// one timeout rather than N.
func TestProbeConcurrently_SharesOneDeadline(t *testing.T) {
	swapVar(t, &toolVersionTimeout, time.Hour)
	var mu sync.Mutex
	deadlines := map[time.Time]int{}
	probes := 0
	probeConcurrently(len(toolreq.All()), func(int) bool { return true }, func(ctx context.Context, _ int) {
		d, ok := ctx.Deadline()
		mu.Lock()
		defer mu.Unlock()
		probes++
		if ok {
			deadlines[d]++
		}
	})
	if probes != len(toolreq.All()) {
		t.Fatalf("ran %d probes, want %d", probes, len(toolreq.All()))
	}
	if len(deadlines) != 1 {
		t.Fatalf("probes saw %d distinct deadlines (%v), want exactly one shared deadline", len(deadlines), deadlines)
	}
}

// TestProbeConcurrently_SkipsUnselected asserts only the selected indices are
// probed, which is how an absent tool costs no subprocess.
func TestProbeConcurrently_SkipsUnselected(t *testing.T) {
	var mu sync.Mutex
	var got []int
	probeConcurrently(6, func(i int) bool { return i%2 == 0 }, func(_ context.Context, i int) {
		mu.Lock()
		got = append(got, i)
		mu.Unlock()
	})
	if len(got) != 3 {
		t.Fatalf("probed %v, want exactly the even indices", got)
	}
	for _, i := range got {
		if i%2 != 0 {
			t.Errorf("probed unselected index %d", i)
		}
	}
}

// TestProbeConcurrently_CapsConcurrency proves the fan-out is bounded: with
// more probes than the cap, exactly [toolVersionConcurrency] run at once and
// the rest wait for a slot.
func TestProbeConcurrently_CapsConcurrency(t *testing.T) {
	n := toolVersionConcurrency + 3
	var mu sync.Mutex
	inFlight, peak, done := 0, 0, 0
	release := make(chan struct{})
	reachedCap := make(chan struct{})
	var capOnce sync.Once

	finished := make(chan struct{})
	go func() {
		defer close(finished)
		probeConcurrently(n, func(int) bool { return true }, func(context.Context, int) {
			mu.Lock()
			inFlight++
			peak = max(peak, inFlight)
			if inFlight == toolVersionConcurrency {
				capOnce.Do(func() { close(reachedCap) })
			}
			mu.Unlock()
			<-release
			mu.Lock()
			inFlight--
			done++
			mu.Unlock()
		})
	}()

	select {
	case <-reachedCap:
	case <-time.After(5 * time.Second):
		close(release)
		<-finished
		t.Fatalf("only %d probes ran concurrently, want %d", peak, toolVersionConcurrency)
	}
	// Give an uncapped implementation every chance to start the extra probes.
	time.Sleep(50 * time.Millisecond)
	close(release)
	<-finished

	if peak != toolVersionConcurrency {
		t.Errorf("peak concurrency = %d, want exactly %d", peak, toolVersionConcurrency)
	}
	if done != n {
		t.Errorf("%d probes completed, want %d", done, n)
	}
}

// TestRequirementsOf_PreservesOrder covers the projection the hint relies on.
func TestRequirementsOf_PreservesOrder(t *testing.T) {
	reqs := rangeTestReqs(t, "mintaka", "task")
	got := requirementsOf([]ToolResult{{Requirement: reqs[0]}, {Requirement: reqs[1]}})
	if len(got) != 2 || got[0].Binary != "mintaka" || got[1].Binary != "task" {
		t.Fatalf("requirementsOf = %+v, want mintaka then task", got)
	}
	if got := requirementsOf(nil); got == nil || len(got) != 0 {
		t.Fatalf("requirementsOf(nil) = %#v, want an empty, non-nil slice", got)
	}
}

// TestToolResult_Range delegates to the requirement's rendering.
func TestToolResult_Range(t *testing.T) {
	r := ToolResult{Requirement: rangeTestReqs(t, "mintaka")[0]}
	if got := r.Range(); got != ">=1.2.0" {
		t.Errorf("Range() = %q, want %q", got, ">=1.2.0")
	}
}

// TestResolveToolVersion_UnknownBinary covers the default resolver's guard for a
// binary with no documented strategy, without executing anything.
//
// The error TYPE is the whole severity decision: a
// [versionUnrecognizedError] is fatal in CI, anything else is advisory. This
// fallback only fires when TestToolVersionProbes_CoverEveryRequiredBinary has
// been bypassed, so nothing else would notice it silently downgrading a
// required tool with no probe from fatal to advisory.
func TestResolveToolVersion_UnknownBinary(t *testing.T) {
	_, err := resolveToolVersion(context.Background(), "not-a-managed-tool", "/nonexistent")
	if err == nil {
		t.Fatal("resolveToolVersion for an unknown binary = nil, want an error")
	}
	if !strings.Contains(err.Error(), "no version probe") {
		t.Errorf("error = %v, want it to name the missing probe", err)
	}
	var unrecognized *versionUnrecognizedError
	if !errors.As(err, &unrecognized) {
		t.Errorf("error = %T (%v), want *versionUnrecognizedError", err, err)
	}
	if got := unresolvedVerdict(err); got != VerdictUnrecognized {
		t.Errorf("unresolvedVerdict = %v, want %v (fatal in CI)", got, VerdictUnrecognized)
	}
}

// TestVersionUnrecognizedError_Message asserts the error carries exactly what
// the fix needs: the tool, why, the failing anchor and the (truncated) output.
func TestVersionUnrecognizedError_Message(t *testing.T) {
	err := &versionUnrecognizedError{
		binary: "syft", pattern: `(?m)^GitVersion:`, reason: "no match", output: strings.Repeat("x", 300),
	}
	msg := err.Error()
	for _, want := range []string{"syft", "no match", "(?m)^GitVersion:", "…"} {
		if !strings.Contains(msg, want) {
			t.Errorf("message %q should contain %q", msg, want)
		}
	}
	if strings.Contains(msg, strings.Repeat("x", 300)) {
		t.Error("the raw output must be truncated in the message")
	}
}

// TestTruncateOutput keeps a tool that prints a help screen from flooding the
// terminal through an error message.
func TestTruncateOutput(t *testing.T) {
	long := strings.Repeat("x", 500)
	got := truncateOutput(long)
	if len(got) >= len(long) {
		t.Fatalf("truncateOutput did not shorten a %d-char output", len(long))
	}
	if !strings.HasSuffix(got, "…") {
		t.Errorf("truncated output = %q, want an ellipsis marker", got)
	}
	if got := truncateOutput("  short  "); got != "short" {
		t.Errorf("truncateOutput(%q) = %q, want %q", "  short  ", got, "short")
	}
}

// TestResolveToolVersion_ParsesStdoutOnly is the second half of that CI
// regression. Line anchoring alone would have fixed the observed symptom, but
// the deeper mistake was reading a version out of a stream the tool does not
// report its version on. Every required tool prints its version to
// stdout; a cold aqua shim's install banner arrives on stderr. This writes a
// stub that reproduces exactly that split and asserts stderr cannot contribute a
// version — including when stderr is the ONLY thing carrying a version-shaped
// token, where the correct answer is to fail rather than to invent one.
//
// It also pins the boundary between the two unresolved states, which is what
// decides whether CI goes red: an exit-0 probe whose stdout we did not
// understand is a defect in THIS check (fatal in CI), while a probe that did not
// complete cleanly is an environmental fault (advisory everywhere).
//
// It deliberately does NOT call t.Parallel, at either level. It writes an
// executable stub and immediately execs it, and on Linux a fork from any other
// goroutine while that file still has an open write descriptor makes the exec
// fail with ETXTBSY. Several tests in this package write stubs, so running this
// one sequentially is what keeps the race out of the suite rather than making it
// rare enough to look green.
func TestResolveToolVersion_ParsesStdoutOnly(t *testing.T) {
	tests := []struct {
		name             string
		stdout           string
		stderr           string
		exit             int
		want             string
		wantErr          bool
		wantUnrecognized bool
	}{
		{
			name:   "banner on stderr is ignored in favour of stdout",
			stdout: "3.52.0",
			stderr: aquaColdShimBanner,
			want:   "3.52.0",
		},
		{
			name:             "a version only on stderr is not adopted",
			stdout:           "",
			stderr:           "3.52.0",
			wantErr:          true,
			wantUnrecognized: true,
		},
		{
			name:             "timestamp only on stderr never becomes a version",
			stdout:           "",
			stderr:           aquaColdShimBanner,
			wantErr:          true,
			wantUnrecognized: true,
		},
		{
			// A tool that prints its version and exits non-zero is common
			// enough that the exit code must not veto a version we did read.
			name:   "a non-zero exit that still printed a version is trusted",
			stdout: "3.52.0",
			exit:   1,
			want:   "3.52.0",
		},
		{
			// The other side of the boundary: nothing parseable AND the process
			// failed. Blaming our anchor would be wrong, so this stays advisory
			// rather than turning CI red.
			name:             "a non-zero exit with nothing parseable is environmental, not a check defect",
			stdout:           "",
			stderr:           "task: command not usable here",
			exit:             127,
			wantErr:          true,
			wantUnrecognized: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			stub := filepath.Join(t.TempDir(), "task")
			body := fmt.Sprintf("#!/bin/sh\nprintf '%%s' %s\nprintf '%%s' %s >&2\nexit %d\n",
				shellQuote(tc.stdout), shellQuote(tc.stderr), tc.exit)
			if err := os.WriteFile(stub, []byte(body), 0o755); err != nil {
				t.Fatalf("writing stub: %v", err)
			}

			got, err := resolveToolVersion(context.Background(), "task", stub)
			rangeTestAssertVersion(t, "resolveToolVersion(task)", got, err,
				rangeTestVersionWant{version: tc.want, err: tc.wantErr, unrecognized: tc.wantUnrecognized})
			// Failing closed is only useful if the operator can see what was
			// rejected, so the error must name the tool.
			if err != nil && !strings.Contains(err.Error(), "task") {
				t.Errorf("error should name the tool, got: %v", err)
			}
		})
	}
}

// shellQuote wraps s in single quotes for the /bin/sh stubs above.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
