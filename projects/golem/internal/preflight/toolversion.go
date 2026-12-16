package preflight

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/duplicateguid/golem/projects/golem/internal/preflight/toolreq"
)

// toolversion.go owns the required-tool VERSION verification.
//
// Presence alone is not the contract: a tool on PATH at a version this CLI was
// never written against is how the mintaka 1.1.6-vs-1.0.0 incident happened.
// So each PRESENT tool's actual version is read from the binary and checked
// against the supported RANGE in [toolreq] — not against an exact pin. Core
// declares what it supports; the exact versions an environment ships are that
// environment's business (the `tools` plugin, the runner image), and a guard
// keeps their pins inside these ranges.
//
// ── Where the cost lands ────────────────────────────────────────────────────
// Version resolution is the only part of the preflight that must execute the
// tools it checks, so it is deliberately confined to the CACHE-MISS path:
// [Run] invokes [ToolCheck.Check] only when the success stamp is absent or
// expired (default 24h). The cache-hit hot path performs one read and nothing
// else, and perf_test.go counts [toolVersionFn] alongside the other subprocess
// seams so a future change that drags version resolution onto the hot path
// fails the budget guard rather than quietly costing every invocation.
//
// Within the cache-miss path the phase is bounded twice over: resolution runs
// concurrently (so wall clock is the slowest tool, not their sum) and the whole
// phase shares one [ToolVersionTimeout] deadline, so a wedged binary degrades to
// "version unverifiable" instead of hanging the CLI.

// ToolVersionTimeout bounds the ENTIRE version-resolution phase, not each tool.
// A binary that hangs therefore costs a bounded amount once per cache miss, and
// the tools it starves are reported as unverifiable rather than as out of
// range — the check never asserts a skew it could not observe.
const ToolVersionTimeout = 10 * time.Second

// toolVersionTimeout is the effective deadline for the version phase. It is a
// seam so the timeout path is testable without a real wait.
var toolVersionTimeout = ToolVersionTimeout

// toolVersionConcurrency caps how many version subprocesses run at once. The
// required set is small (and usually scoped smaller still by scoping), so a
// modest fan-out collapses the phase to roughly the slowest single tool without
// spawning an unbounded number of processes on a constrained runner.
const toolVersionConcurrency = 8

// toolVersionFn resolves the version a present binary reports. It is the seam —
// mirroring the established [toolLookPathFn] pattern — that keeps unit tests
// hermetic: no real binary is ever executed by a test.
var toolVersionFn = resolveToolVersion

// ── the verdict ─────────────────────────────────────────────────────────────

// Verdict classifies one required tool against its supported range.
//
// out-of-range is a FIRST-CLASS verdict, deliberately distinct from missing:
// encoding it as missing would tell the operator to install a tool they
// already have.
//
// [VerdictUnverifiable] and [VerdictUnrecognized] are separate verdicts rather
// than a silent pass, because a version that cannot be read is not evidence the
// range holds, and they mean opposite things about the check itself. A probe
// that did not complete (exec error, timeout, non-zero exit) is transient and
// environmental — a flaky probe must never block a release. A probe that
// completed cleanly but whose output the anchor did not recognise is NOT
// transient: either the tool's output format changed upstream or our anchor is
// wrong, and in both cases the range is silently unenforced for that tool. That
// is a control which keeps reporting success after it stopped verifying
// anything, so in CI it is fatal.
//
// The constants start at 1 so the ZERO VALUE is not a verdict at all: a code
// path that forgets to classify a tool can never read as in range.
//
// Every switch over a Verdict must handle all five values.
type Verdict int

const (
	// VerdictInRange marks a tool present on PATH whose observed version lies
	// inside its supported range — the only satisfied verdict.
	VerdictInRange Verdict = iota + 1
	// VerdictOutOfRange marks a tool present on PATH whose observed version
	// lies outside its supported range.
	VerdictOutOfRange
	// VerdictMissing marks a tool that does not resolve on PATH at all.
	VerdictMissing
	// VerdictUnrecognized marks a tool whose probe completed cleanly but whose
	// output the anchored pattern did not recognise. Fatal in CI.
	VerdictUnrecognized
	// VerdictUnverifiable marks a tool whose probe did not complete: the
	// process failed to start, timed out, or exited non-zero without printing a
	// version. Advisory in every mode.
	VerdictUnverifiable
)

// String returns the stable, machine-readable label used by `gol preflight
// --json`. The switch is exhaustive over the Verdict enum.
func (v Verdict) String() string {
	switch v {
	case VerdictInRange:
		return "in-range"
	case VerdictOutOfRange:
		return "out-of-range"
	case VerdictMissing:
		return "missing"
	case VerdictUnrecognized:
		return "unrecognized"
	case VerdictUnverifiable:
		return "unverifiable"
	default:
		return "unclassified"
	}
}

// Satisfied reports whether the verdict requires no action from the operator.
// Only [VerdictInRange] does.
func (v Verdict) Satisfied() bool { return v == VerdictInRange }

// ToolResult is the verification verdict for one required tool.
type ToolResult struct {
	// Requirement is the range entry this verdict is about.
	Requirement toolreq.Requirement
	// Binary is the executable looked up on PATH, e.g. "gh".
	Binary string
	// Path is the copy [toolLookPathFn] resolved — the one Golem would run.
	// Empty when the verdict is [VerdictMissing].
	Path string
	// Found is the normalized version the binary reported. Empty unless the
	// verdict is [VerdictInRange] or [VerdictOutOfRange].
	Found string
	// Verdict is the classification.
	Verdict Verdict
	// Err carries why the version could not be resolved, for
	// [VerdictUnrecognized] and [VerdictUnverifiable]. Nil otherwise.
	Err error
}

// Range renders the supported range, e.g. ">=1.0.0".
func (r ToolResult) Range() string { return r.Requirement.Range() }

// ── per-tool resolution strategy ────────────────────────────────────────────

// versionCorePattern matches a version core with an optional leading "v", an
// optional patch component and an optional pre-release suffix. Build metadata
// (`+g3ad2f4a`) is deliberately excluded: it is not part of version identity, so
// "v1.2.3+g3ad2f4a" is version 1.2.3.
const versionCorePattern = `v?(\d+\.\d+(?:\.\d+)?(?:-[0-9A-Za-z.\-]+)?)`

// versionProbe is one tool's version-resolution strategy: the argument vector
// that makes it print its version, and the anchored pattern that extracts it.
// There is no generic strategy on purpose — these binaries do not agree on
// either the flag or the output shape.
type versionProbe struct {
	// args is the argument vector appended to the resolved binary path.
	args []string
	// pattern extracts the version into capture group 1.
	pattern *regexp.Regexp
}

// probePattern compiles an anchored version pattern: the literal/regex anchor
// that must precede the version, followed by [versionCorePattern].
//
// The pattern is ALWAYS anchored to the START OF A LINE. That is not cosmetic —
// it is the fix for a real defect. Version probes run against aqua's shim dir,
// and a COLD shim installs the package on first use, logging to stderr:
//
//	Aug 21 15:04:36.877 INF download and unarchive the package program=aqua …
//	3.52.0
//
// An unanchored search over that text matches "36.877" — the seconds and
// milliseconds of the log TIMESTAMP — and reports it as the tool's version. A
// parser that silently yields garbage is worse than one that fails, because it
// produces confident wrong answers: this one claimed a version of task that has
// never existed. Requiring the version to BEGIN a line (after the tool's own
// documented prefix) makes such a line unmatchable rather than merely unlikely.
//
// Leading horizontal whitespace is tolerated because some tools indent their
// version fields; a newline never is.
func probePattern(anchor string) *regexp.Regexp {
	return regexp.MustCompile(`(?m)^[ \t]*` + anchor + versionCorePattern)
}

// The two ways a probed tool is asked for its version. The split is not
// cosmetic: mintaka takes a subcommand, so the table cannot use a single uniform
// argument. Naming both forms makes the minority case visible at every call site
// rather than hidden in a bare string.
const (
	versionFlag       = "--version"
	versionSubcommand = "version"
)

// toolVersionProbes maps a required binary name to its version-resolution
// strategy. It is keyed by binary, so the table reads the way an operator would
// run the command by hand.
//
// Every [toolreq] binary must appear here;
// TestToolVersionProbes_CoverEveryRequiredBinary enforces that, so adding a
// required tool without a probe fails the build rather than silently leaving
// that tool's range unenforced.
//
// The observed output shapes are documented per entry. Their version numbers are
// deliberately written as the obviously-fake "1.2.3": the supported versions
// live in [toolreq] and nowhere else.
var toolVersionProbes = map[string]versionProbe{
	// task <=3.39 prints "Task version: v1.2.3"; >=3.40 prints a bare "1.2.3".
	// Both forms START the line, which is what keeps a cold aqua shim's stderr
	// log banner (whose timestamp is version-shaped) from being matched instead.
	"task": {args: []string{versionFlag}, pattern: probePattern(`(?:Task version:[ \t]*)?`)},

	// "syft 1.2.3".
	"syft": {args: []string{versionFlag}, pattern: probePattern(`syft\s+`)},

	// "grype 1.2.3".
	"grype": {args: []string{versionFlag}, pattern: probePattern(`grype\s+`)},

	// "mintaka version: 1.2.3\ncommit: ...\nbuilt: ..." — deliberately the same
	// subcommand and marker internal/mintaka parses, so this check and the
	// major-skew check can never disagree about which version is installed.
	"mintaka": {args: []string{versionSubcommand}, pattern: probePattern(`mintaka version:\s*`)},
}

// ── resolution ──────────────────────────────────────────────────────────────

// versionUnrecognizedError reports that a probe COMPLETED CLEANLY but its output
// was not recognised by the tool's anchored pattern. It is a distinct type
// because it drives a distinct verdict: unlike an exec failure or a timeout,
// this means the check itself has stopped enforcing the range, which is fatal in
// CI.
//
// It carries the failing anchor and the raw output because those are exactly
// what the fix needs: whoever sees it must decide whether upstream changed its
// format or our pattern was wrong, and neither is decidable from "could not
// parse a version".
type versionUnrecognizedError struct {
	binary  string
	pattern string
	output  string
	reason  string
}

func (e *versionUnrecognizedError) Error() string {
	return fmt.Sprintf("could not determine the version of %s: %s; pattern %s did not recognise the output, got: %q",
		e.binary, e.reason, e.pattern, truncateOutput(e.output))
}

// resolveToolVersion is the default [toolVersionFn]: it runs the tool's probe
// against the RESOLVED PATH (not the bare name) so the version reported is the
// copy Golem would actually run, then extracts the version from STDOUT.
//
// Only stdout is parsed. Every required tool prints its version to stdout, while the noise that can be mistaken for a version arrives on stderr:
// a cold aqua shim logs an install banner there before handing over to the real
// binary. Parsing the combined streams once caused a task version to be read out
// of that banner's timestamp. Stderr is still captured, but only to make a
// failure diagnosable — never to source a version from.
//
// The two failure modes are deliberately distinguishable by the caller:
//
//   - the process did not complete successfully (start failure, timeout, or a
//     non-zero exit with nothing parseable on stdout) — an environmental fault,
//     returned as a plain wrapped error;
//   - the process exited 0 and stdout was not recognised — a fault in this
//     check, returned as a [versionUnrecognizedError].
//
// A non-zero exit is tolerated when stdout still yielded a version: several of
// these tools print their version and exit non-zero, and the goal is the
// version, not the exit code. When nothing parseable was printed the exit error
// is preferred as the cause, because a tool that failed to run tells us nothing
// about whether our anchor is still correct.
func resolveToolVersion(ctx context.Context, binary, path string) (string, error) {
	probe, ok := toolVersionProbes[binary]
	if !ok {
		// A required tool with no probe is a range this check cannot enforce,
		// which is the unrecognized class, not a transient fault.
		return "", &versionUnrecognizedError{binary: binary, pattern: "(none)", reason: "no version probe is defined"}
	}

	var stdout, stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, path, probe.args...)
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	runErr := cmd.Run()

	version, parseErr := parseToolVersion(binary, stdout.String())
	if parseErr == nil {
		return version, nil
	}
	if runErr != nil {
		return "", fmt.Errorf("%s %s: %w (stderr: %q)", binary, strings.Join(probe.args, " "),
			runErr, truncateOutput(stderr.String()))
	}
	return "", parseErr
}

// parseToolVersion extracts binary's version from its probe's STDOUT. It is
// pure, so every tool's real-world output shape is table-testable without
// executing anything.
//
// It fails closed, and deliberately reports the raw output it could not
// interpret: a version check that invents a number is worse than one that admits
// defeat, because the invented number is compared against a range and produces a
// confident, wrong verdict. Ambiguity is treated as failure for the same reason
// — if the output carries two different versions, the probe's anchor is no
// longer selective enough to know which one identifies the tool, and guessing is
// exactly the behaviour being prevented.
func parseToolVersion(binary, output string) (string, error) {
	probe, ok := toolVersionProbes[binary]
	if !ok {
		return "", &versionUnrecognizedError{binary: binary, pattern: "(none)", reason: "no version probe is defined"}
	}
	matches := probe.pattern.FindAllStringSubmatch(output, -1)
	if len(matches) == 0 {
		return "", &versionUnrecognizedError{
			binary:  binary,
			pattern: probe.pattern.String(),
			output:  output,
			reason:  "no version-shaped token began a line after the tool's marker",
		}
	}
	found := matches[0][1]
	for _, m := range matches[1:] {
		if toolreq.Normalize(m[1]) != toolreq.Normalize(found) {
			return "", &versionUnrecognizedError{
				binary:  binary,
				pattern: probe.pattern.String(),
				output:  output,
				reason: fmt.Sprintf("ambiguous: the output reports both %q and %q, so the anchor no longer identifies the tool",
					found, m[1]),
			}
		}
	}
	return found, nil
}

// truncateOutput shortens probe output for an error message so a tool that
// prints a help screen (or an ASCII-art banner) cannot flood the terminal.
func truncateOutput(s string) string {
	const maxChars = 120
	s = strings.TrimSpace(s)
	if len(s) <= maxChars {
		return s
	}
	return s[:maxChars] + "…"
}

// ── verification sweep ──────────────────────────────────────────────────────

// verifyTools classifies every requirement against its range, preserving table
// order. It is a LookPath sweep followed by a bounded, concurrent
// version-resolution pass over the tools that are present.
//
// An all-absent environment therefore performs no subprocess at all, and an
// all-present one performs at most one short-lived subprocess per in-scope
// tool, once per cache miss.
func verifyTools(reqs []toolreq.Requirement) []ToolResult {
	results := sweepPresence(reqs)
	resolveVersions(results)
	return results
}

// sweepPresence resolves each requirement's binary on PATH and seeds its
// result: missing when it does not resolve, otherwise unclassified until
// [resolveVersions] reads its version.
func sweepPresence(reqs []toolreq.Requirement) []ToolResult {
	results := make([]ToolResult, len(reqs))
	for i, req := range reqs {
		r := ToolResult{Requirement: req, Binary: req.Binary}
		if path, err := toolLookPathFn(req.Binary); err != nil {
			r.Verdict = VerdictMissing
		} else {
			r.Path = path
		}
		results[i] = r
	}
	return results
}

// resolveVersions fills in the verdict for every present result, in place. It
// runs the probes concurrently under a single shared deadline so the phase
// costs roughly the slowest tool rather than the sum of all of them.
func resolveVersions(results []ToolResult) {
	probeConcurrently(len(results),
		func(i int) bool { return results[i].Path != "" },
		func(ctx context.Context, i int) { classifyVersion(ctx, &results[i]) })
}

// probeConcurrently runs probe for each index in [0,n) that want selects, under
// one shared [toolVersionTimeout] deadline and a [toolVersionConcurrency] cap.
//
// It is shared by the gate ([resolveVersions]) and by the report
// ([BuildReport]) so the two can never drift in how they bound the only phase
// of the preflight that must execute the tools it checks.
func probeConcurrently(n int, want func(int) bool, probe func(context.Context, int)) {
	ctx, cancel := context.WithTimeout(context.Background(), toolVersionTimeout)
	defer cancel()

	sem := make(chan struct{}, toolVersionConcurrency)
	var wg sync.WaitGroup
	for i := range n {
		if !want(i) {
			continue
		}
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			probe(ctx, i)
		}(i)
	}
	wg.Wait()
}

// classifyVersion resolves one present tool's version and settles its verdict.
func classifyVersion(ctx context.Context, r *ToolResult) {
	found, err := toolVersionFn(ctx, r.Binary, r.Path)
	if err != nil {
		r.Verdict = unresolvedVerdict(err)
		r.Err = err
		return
	}
	normalized := toolreq.Normalize(found)
	r.Verdict, r.Err = rangeVerdict(r.Requirement, normalized)
	if r.Verdict != VerdictUnrecognized {
		r.Found = normalized
	}
}

// rangeVerdict compares an observed version with the requirement. A version the
// probe extracted but the comparator cannot parse is unrecognized, never
// assumed in range.
func rangeVerdict(req toolreq.Requirement, found string) (Verdict, error) {
	ok, err := req.Satisfies(found)
	switch {
	case err != nil:
		return VerdictUnrecognized, &versionUnrecognizedError{
			binary: req.Binary, pattern: "(range comparison)", output: found,
			reason: "the reported version could not be compared with " + req.Range(),
		}
	case ok:
		return VerdictInRange, nil
	default:
		return VerdictOutOfRange, nil
	}
}

// unresolvedVerdict decides which of the two unresolved verdicts an error
// means: a probe this check could not interpret (fatal in CI, because the range
// is silently unenforced) versus a probe that never completed (advisory,
// because the fault is environmental and transient).
func unresolvedVerdict(err error) Verdict {
	var unrecognized *versionUnrecognizedError
	if errors.As(err, &unrecognized) {
		return VerdictUnrecognized
	}
	return VerdictUnverifiable
}

// ── verdict grouping ────────────────────────────────────────────────────────

// toolVerdict groups a verification sweep by the action each verdict requires.
type toolVerdict struct {
	missing      []ToolResult
	outOfRange   []ToolResult
	unverifiable []ToolResult
	unrecognized []ToolResult
}

// classifyResults groups results by verdict. The switch is exhaustive over
// [Verdict] so a newly added verdict cannot be silently dropped from the
// policy; an unclassified result is treated as unverifiable, never as a pass.
func classifyResults(results []ToolResult) toolVerdict {
	var v toolVerdict
	for _, r := range results {
		switch r.Verdict {
		case VerdictInRange:
			// Satisfied: nothing to do.
		case VerdictMissing:
			v.missing = append(v.missing, r)
		case VerdictOutOfRange:
			v.outOfRange = append(v.outOfRange, r)
		case VerdictUnrecognized:
			v.unrecognized = append(v.unrecognized, r)
		case VerdictUnverifiable:
			v.unverifiable = append(v.unverifiable, r)
		default:
			v.unverifiable = append(v.unverifiable, r)
		}
	}
	return v
}

// satisfied reports whether nothing at all needs reporting, which is the silent
// fast path the all-in-range environment takes.
func (v toolVerdict) satisfied() bool {
	return len(v.missing) == 0 && len(v.outOfRange) == 0 &&
		len(v.unverifiable) == 0 && len(v.unrecognized) == 0
}

// requirementsOf projects results back to their requirements, for the hint.
func requirementsOf(results []ToolResult) []toolreq.Requirement {
	reqs := make([]toolreq.Requirement, 0, len(results))
	for _, r := range results {
		reqs = append(reqs, r.Requirement)
	}
	return reqs
}
