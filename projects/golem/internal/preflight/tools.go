package preflight

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"

	"github.com/duplicateguid/golem/projects/golem/internal/preflight/toolreq"
)

// tools.go owns the required-tool policy: the preflight [CheckFunc] that
// verifies every tool in [toolreq] the running command needs is present AT A
// VERSION INSIDE ITS SUPPORTED RANGE, and applies the CI/local split when one is
// not — fail fast in CI, warn and continue locally.
//
// Core never installs anything. It used to auto-install through aqua,
// bootstrap aqua, sync a manifest and edit shell profiles, which made golem a
// machine manager. Now a finding prints one copy-pasteable remediation
// ([toolreq.Hint]) that names the opt-in `tools` plugin and the manual download
// of the range minimum, and the environment's owner decides.
//
// The checked set is SCOPED TO THE OPERATIONS the running command performs:
// `gol build go` is not asked for syft and grype it can never
// invoke. A caller that declares no operations gets every requirement, so
// the conservative behaviour is the default.
//
// Presence is resolved on PATH and no network call ever happens, so a
// pre-baked/offline image is a silent no-op. The version check (toolversion.go)
// is the only subprocess work, and it runs on the cache-miss path only.

// ── seams for testing ─────────────────────────────────────────────────────

// requirementsFn resolves the requirements in scope for a set of operations.
// Seam so tests drive the check against a controlled table.
var requirementsFn = toolreq.For

// toolLookPathFn resolves a tool binary on PATH. Seam so tests control which
// tools are present without installing anything.
var toolLookPathFn = exec.LookPath

// ── check ─────────────────────────────────────────────────────────────────

// ToolCheck verifies the required tools and enforces the policy on any tool
// that is missing or outside its range. Plug it into [Run] as a [CheckFunc] via
// [ToolCheck.AsCheckFunc]; because [Run] invokes the check only on a cache miss,
// verification never runs on the hot (cache-hit) path.
//
// Policy:
//   - All in range ⇒ zero output, no network.
//   - Local: missing, out-of-range, unrecognized and unverifiable tools each
//     WARN with the shared hint, and the run continues. Nothing is installed.
//   - CI: missing, out-of-range and unrecognized tools are a hard error naming
//     each tool, its range and the hint plus the runner-image guidance.
//   - Version probe did not complete (exec error, timeout) ⇒ warn in both
//     modes, never fatal: that fault is environmental and transient.
//
// Every "continues" above is a tolerated outcome ([ErrTolerated]): the command
// runs, but no success stamp is written, so the warning repeats on the next
// invocation until the environment is fixed.
type ToolCheck struct {
	// CI selects the failure policy. Callers set it from [IsCI].
	CI bool

	// Stderr receives warnings. Defaults to os.Stderr when nil.
	Stderr io.Writer

	// Operations scopes the check to the requirements of the work the running
	// command performs. An empty value checks every requirement.
	Operations []toolreq.Operation

	// Platform selects the hint's asset names and whether the plugin line is
	// offered. The zero value means the running platform.
	Platform toolreq.Platform
}

// AsCheckFunc adapts the check to the [CheckFunc] seam consumed by [Run].
func (c ToolCheck) AsCheckFunc() CheckFunc {
	return c.Check
}

// errToolsTolerated is the outcome of a tool check that let the run continue
// without every scoped tool verified in range. See [ErrTolerated].
var errToolsTolerated = fmt.Errorf("%w: required tools not all verified in range", ErrTolerated)

// Check runs required-tool verification and applies the CI/local policy.
func (c ToolCheck) Check() error {
	verdict := classifyResults(verifyTools(requirementsFn(c.Operations)))
	if verdict.satisfied() {
		return nil
	}

	// A probe that never completed is advisory in both modes, so it is reported
	// before the CI/local split decides the run's fate.
	c.warnUnverifiable(verdict.unverifiable)

	if c.CI {
		if err := verdict.ciError(c.hintOptions()); err != nil {
			return err
		}
		return errToolsTolerated
	}
	c.warnMissing(verdict.missing)
	c.warnOutOfRange(verdict.outOfRange)
	c.warnUnrecognized(verdict.unrecognized)
	return errToolsTolerated
}

// hintOptions resolves the hint rendering for this check.
func (c ToolCheck) hintOptions() toolreq.HintOptions {
	p := c.Platform
	if p == (toolreq.Platform{}) {
		p = toolreq.CurrentPlatform()
	}
	return toolreq.HintOptions{Platform: p, CI: c.CI}
}

// ciError builds the CI fail-fast error for a verdict. Missing, out-of-range
// and unrecognized tools are distinct sentinels so a caller can tell "the image
// lacks a tool" from "the image has the wrong tool" from "this check has stopped
// enforcing that range", and all are reported in one run.
//
// A probe that never completed is deliberately absent: a flaky probe must not
// block a release. [errors.Join] returns nil when nothing fatal was collected.
func (v toolVerdict) ciError(opts toolreq.HintOptions) error {
	var errs []error
	if len(v.missing) > 0 {
		errs = append(errs, newMissingToolsError(v.missing, opts))
	}
	if len(v.outOfRange) > 0 {
		errs = append(errs, newOutOfRangeError(v.outOfRange, opts))
	}
	if len(v.unrecognized) > 0 {
		errs = append(errs, newVersionUnrecognizedError(v.unrecognized))
	}
	return errors.Join(errs...)
}

// warnMissing reports missing required tools locally, with the shared hint.
func (c ToolCheck) warnMissing(missing []ToolResult) {
	if len(missing) == 0 {
		return
	}
	stderr := c.stderr()
	_, _ = fmt.Fprintf(stderr, "⚠️  preflight: %d required %s missing:\n", len(missing), pluralTools(len(missing)))
	for _, r := range missing {
		_, _ = fmt.Fprintf(stderr, "    • %s (supported: %s)\n", r.Binary, r.Range())
	}
	writeIndented(stderr, toolreq.Hint(requirementsOf(missing), c.hintOptions()), "    ")
}

// warnOutOfRange reports tools present at a version outside their range. It
// names the resolved copy so the operator can see WHICH binary is wrong.
func (c ToolCheck) warnOutOfRange(outOfRange []ToolResult) {
	if len(outOfRange) == 0 {
		return
	}
	stderr := c.stderr()
	_, _ = fmt.Fprintf(stderr, "⚠️  preflight: %d required %s outside the supported range:\n",
		len(outOfRange), pluralTools(len(outOfRange)))
	for _, r := range outOfRange {
		_, _ = fmt.Fprintf(stderr, "    • %s %s at %s (supported: %s)\n", r.Binary, r.Found, r.Path, r.Range())
	}
	writeIndented(stderr, toolreq.Hint(requirementsOf(outOfRange), c.hintOptions()), "    ")
}

// warnUnverifiable reports present tools whose version probe did not complete,
// so an unenforced range is visible rather than silently treated as satisfied.
// It is advisory in both CI and local mode.
func (c ToolCheck) warnUnverifiable(unverifiable []ToolResult) {
	if len(unverifiable) == 0 {
		return
	}
	stderr := c.stderr()
	_, _ = fmt.Fprintf(stderr,
		"⚠️  preflight: could not run the version probe for %d required %s; continuing:\n",
		len(unverifiable), pluralTools(len(unverifiable)))
	for _, r := range unverifiable {
		_, _ = fmt.Fprintf(stderr, "    • %s at %s (supported: %s): %v\n", r.Binary, r.Path, r.Range(), r.Err)
	}
}

// warnUnrecognized is the LOCAL half of the unrecognised-output policy; in CI
// the same class is fatal via [newVersionUnrecognizedError]. It is worded as a
// defect report rather than an environment warning, because the defect is in
// this repo's probe table, not in the reader's machine.
func (c ToolCheck) warnUnrecognized(unrecognized []ToolResult) {
	if len(unrecognized) == 0 {
		return
	}
	stderr := c.stderr()
	_, _ = fmt.Fprintf(stderr,
		"⚠️  preflight: the supported range of %d required %s is UNENFORCED (its version output was not recognised):\n",
		len(unrecognized), pluralTools(len(unrecognized)))
	for _, r := range unrecognized {
		_, _ = fmt.Fprintf(stderr, "    • %s at %s (supported: %s): %v\n", r.Binary, r.Path, r.Range(), r.Err)
	}
	_, _ = fmt.Fprintf(stderr, "    → %s\n", VersionUnrecognizedRemediation)
}

// stderr resolves the writer for warnings, defaulting to os.Stderr.
func (c ToolCheck) stderr() io.Writer {
	if c.Stderr == nil {
		return os.Stderr
	}
	return c.Stderr
}

// writeIndented writes each line of text to w behind indent.
func writeIndented(w io.Writer, text, indent string) {
	if text == "" {
		return
	}
	for _, line := range strings.Split(text, "\n") {
		_, _ = fmt.Fprintln(w, indent+line)
	}
}

// ── errors ──────────────────────────────────────────────────────────────────

// ErrMandatoryToolsMissing is returned (wrapped) when one or more required
// tools are absent in CI. Callers may test for it with [errors.Is].
var ErrMandatoryToolsMissing = errors.New("required tools missing")

// ErrMandatoryToolOutOfRange is returned (wrapped) when one or more required
// tools are present in CI at a version outside their supported range. It is a
// separate sentinel from [ErrMandatoryToolsMissing] because the tool is there;
// it is simply a build this CLI does not support.
var ErrMandatoryToolOutOfRange = errors.New("required tool outside its supported range")

// ErrMandatoryToolVersionUnrecognized is returned (wrapped) when a probe
// completed cleanly in CI but this check did not recognise its output, so the
// range is no longer being enforced for that tool.
//
// It is fatal rather than advisory because a control that keeps reporting
// success after it has stopped verifying anything is worse than a missing
// control: it is believed.
var ErrMandatoryToolVersionUnrecognized = errors.New("required tool version could not be verified")

// VersionUnrecognizedRemediation is the fix shared by the local warning and the
// CI error. Both causes are named because the log alone cannot distinguish them.
const VersionUnrecognizedRemediation = "this is a defect in the preflight, not in your environment: the tool ran but " +
	"its version output was not recognised, so its supported range is UNENFORCED. Fix the probe's anchor in " +
	"internal/preflight/toolversion.go (toolVersionProbes) to match the output shown above."

// errWithDetail is the shape every required-tool failure takes: a sentinel that
// callers match with [errors.Is], followed by a multi-line operator report.
const errWithDetail = "%w: %s"

// newMissingToolsError builds the actionable CI fail-fast error for missing
// tools, with the shared hint (which, in CI, ends with the image guidance).
func newMissingToolsError(missing []ToolResult, opts toolreq.HintOptions) error {
	var b strings.Builder
	_, _ = fmt.Fprintf(&b, "%d required %s missing in CI:\n", len(missing), pluralTools(len(missing)))
	for _, r := range missing {
		_, _ = fmt.Fprintf(&b, "  • %s (supported: %s)\n", r.Binary, r.Range())
	}
	writeIndented(&b, toolreq.Hint(requirementsOf(missing), opts), "  ")
	return fmt.Errorf(errWithDetail, ErrMandatoryToolsMissing, strings.TrimSuffix(b.String(), "\n"))
}

// newOutOfRangeError builds the CI fail-fast error for tools outside their
// range: the version found, the range and the copy that resolved, so a runner
// image shipping its own build of a tool is diagnosable from the log alone.
func newOutOfRangeError(outOfRange []ToolResult, opts toolreq.HintOptions) error {
	var b strings.Builder
	_, _ = fmt.Fprintf(&b, "%d required %s outside the supported range in CI:\n",
		len(outOfRange), pluralTools(len(outOfRange)))
	for _, r := range outOfRange {
		_, _ = fmt.Fprintf(&b, "  • %s is %s but this CLI supports %s (resolved %s)\n",
			r.Binary, r.Found, r.Range(), r.Path)
	}
	writeIndented(&b, toolreq.Hint(requirementsOf(outOfRange), opts), "  ")
	return fmt.Errorf(errWithDetail, ErrMandatoryToolOutOfRange, strings.TrimSuffix(b.String(), "\n"))
}

// newVersionUnrecognizedError builds the CI fail-fast error for probes that ran
// but produced output this check could not interpret. It quotes the underlying
// error, which carries the failing anchor and the raw output.
func newVersionUnrecognizedError(unrecognized []ToolResult) error {
	var b strings.Builder
	_, _ = fmt.Fprintf(&b, "%d required %s whose version could not be verified in CI:\n",
		len(unrecognized), pluralTools(len(unrecognized)))
	for _, r := range unrecognized {
		_, _ = fmt.Fprintf(&b, "  • %s (supported: %s, resolved %s): %v\n", r.Binary, r.Range(), r.Path, r.Err)
	}
	_, _ = fmt.Fprintf(&b, "  → %s", VersionUnrecognizedRemediation)
	return fmt.Errorf(errWithDetail, ErrMandatoryToolVersionUnrecognized, b.String())
}

// pluralTools returns "tool" or "tools" for a count so messages read naturally.
func pluralTools(n int) string {
	if n == 1 {
		return "tool"
	}
	return "tools"
}
