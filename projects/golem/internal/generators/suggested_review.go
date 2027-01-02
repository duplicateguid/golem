// Package generators — suggested_review.go implements the stateless
// accept/decline review engine for SUGGESTED workspace drift. It is the
// seam consumed by `gol update workspace`: given the drift report
// classified by the severity manifest, it surfaces every
// change marked SeveritySuggested for whole-change accept/decline, writes the
// accepted ones verbatim (preserving user-owned content via section
// replacement), and — crucially — persists NOTHING about declines. A
// declined change leaves the file untouched, so the next drift scan re-detects
// and re-offers it (the "nagged every time" behaviour).
//
// Three surfaces make up the contract handed to the update command:
//
//   - CollectSuggested turns a DriftReport into the []SuggestedChange to review,
//     keeping only the files a caller-supplied classifier marks as suggested
//     (so the apply layer can own mandatory-vs-suggested policy without this file depending
//     on it).
//   - ReviewAndApplySuggested drives the whole flow: --yes accepts all silently,
//     a non-TTY session prints a nag and writes nothing (stateless re-nag), and
//     an interactive TTY opens the side-by-side diff TUI (suggested_tui.go).
//   - ApplyDecisions is the pure writer used by all three paths. It resolves the
//     whole plan before writing any of it and is exhaustive over Decision, so
//     accept/decline semantics live in exactly one place and an unresolvable
//     change set leaves the tree untouched.
package generators

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// Decision is the per-change verdict produced by the review (interactive or
// otherwise). It is a typed enum; every switch over a Decision MUST be
// exhaustive (handle all three constants plus a default).
type Decision int

const (
	// DecisionPending is the initial, undecided state. An undecided change is
	// treated as declined at apply time: nothing is written, so it re-appears
	// on the next run.
	DecisionPending Decision = iota
	// DecisionAccept means the suggested change should be written to disk.
	DecisionAccept
	// DecisionDecline means the change is left untouched. No state is recorded,
	// so the same change is surfaced again next run (stateless re-nag).
	DecisionDecline
)

// String returns a short, stable identifier for the decision.
func (d Decision) String() string {
	switch d {
	case DecisionPending:
		return "pending"
	case DecisionAccept:
		return "accept"
	case DecisionDecline:
		return "decline"
	default:
		return "unknown"
	}
}

// SuggestedChange is one whole-change accept/decline unit surfaced by the
// review. Granularity is per managed artifact (not per hunk): accepting writes
// the file, declining leaves it. Expected and Actual carry the compared bytes so
// the TUI can render a side-by-side diff without re-reading the working tree.
type SuggestedChange struct {
	// Path is the repo-relative path of the drifted artifact.
	Path string
	// State is the whole-file drift classification (DriftMissing or
	// DriftModified for a real suggested change).
	State DriftState
	// Expected is the byte-exact content golem would generate.
	Expected []byte
	// Actual is the on-disk content, or nil when the file is missing.
	Actual []byte
	// Reason is an optional human-readable justification from the severity
	// manifest, shown in the nag and the TUI.
	Reason string
	// Reference holds the pristine managed sections the artifact was compared
	// against, carried through from the drift report so reconciliation restores
	// what the template requires rather than what the merge result happens to
	// contain. It is nil for artifacts whose Expected content is already a
	// genuine template render.
	Reference []ManagedSection
}

// UnreconciledSection names one managed section that accepting a change could
// not bring up to date without destroying content golem did not write.
//
// It exists so the command can say so. The whole symptom of the defect was
// `Applied 1 suggested change(s).` printed over a file whose only altered byte
// was the version stamp — work announced but not done, and the restamp then
// erased the only evidence the body was stale. A change golem cannot make must
// be reported as one, never counted as applied.
type UnreconciledSection struct {
	// Path is the repo-relative artifact.
	Path string
	// Name is the managed section that could not be reconciled.
	Name string
	// Reason states, in the file's own terms, what the reconciliation would
	// have broken.
	Reason string
}

// Remedy renders the user-facing line for an unreconciled section: what is
// wrong, and every way to resolve it.
func (u UnreconciledSection) Remedy() string {
	return fmt.Sprintf(
		"%s: the golem-managed section %q differs from the current template inside its markers and cannot be "+
			"reconciled automatically (%s). %s",
		u.Path, u.Name, singleLine(u.Reason), u.resolutions())
}

// resolutions lists the ways to resolve this section.
//
// It names `gol eject task` ONLY for taskfile.yml, because per-unit eject is
// registered for that kind alone (externalUnitOwners in ownership.go).
// Suggesting it for a gitignore block would print a remedy that fails
// with `Unknown task step` — a remedy that cannot work is worse than none,
// since it costs the user a round trip to discover the report is wrong about
// its own fix.
func (u UnreconciledSection) resolutions() string {
	if filepath.Base(u.Path) == taskfileFile {
		return fmt.Sprintf(
			"Restore the managed body, run `gol eject task %s` to own that task permanently, "+
				"or re-run with --force-managed-sections to replace it.", u.Name)
	}
	return fmt.Sprintf(
		"Restore the managed value, add `%s` to the file to take ownership of all of it, "+
			"or re-run with --force-managed-sections to replace it.", GolemKeepMarker)
}

// singleLine collapses a reason onto one line. A parser error is often
// multi-line, and a bulleted report that wraps mid-sentence is harder to read
// than one that does not.
func singleLine(reason string) string {
	return strings.Join(strings.Fields(reason), " ")
}

// SuggestedClassifier decides whether a drifted file is a SUGGESTED change and,
// if so, returns an optional human-readable reason. It is the seam by which
// `gol update workspace` plugs in the severity manifest
// without this file depending on that policy: mandatory changes are applied
// upstream and must be filtered out here by returning false.
type SuggestedClassifier func(fd FileDrift) (suggested bool, reason string)

// SuggestedAll is a SuggestedClassifier that treats every drifted file as
// suggested with no reason. It is the trivial default for callers that have
// already filtered mandatory changes, and keeps the review usable and testable
// without wiring the manifest.
func SuggestedAll(FileDrift) (bool, string) { return true, "" }

// CollectSuggested walks a drift report and returns the suggested changes to
// review, in the report's Path order. Only files that actually require action
// (missing or modified) and that classify as suggested are included; up-to-date
// and owned files are skipped. A nil report yields no changes.
func CollectSuggested(report *DriftReport, classify SuggestedClassifier) []SuggestedChange {
	if report == nil {
		return nil
	}
	var out []SuggestedChange
	for i := range report.Files {
		fd := report.Files[i]
		if !fd.Drifted() {
			continue
		}
		suggested, reason := classify(fd)
		if !suggested {
			continue
		}
		out = append(out, SuggestedChange{
			Path:      fd.Path,
			State:     fd.State,
			Expected:  fd.Expected,
			Actual:    fd.Actual,
			Reason:    reason,
			Reference: fd.Reference,
		})
	}
	return out
}

// ReviewOptions configures how ReviewAndApplySuggested presents changes. IsTTY
// is injected (rather than probed here) so the flow is deterministic and
// testable: a non-TTY session skips the TUI and prints a nag. Out defaults to
// os.Stdout when nil.
type ReviewOptions struct {
	// AssumeYes accepts and applies every suggested change without prompting
	// (the scriptable `--yes` fallback).
	AssumeYes bool
	// IsTTY reports whether an interactive terminal is available. When false,
	// the TUI is skipped and the changes are listed as a nag.
	IsTTY bool
	// ForceManagedSections replaces a modified managed section body with the
	// template body outright, instead of reporting that it cannot be reconciled
	// additively. It is opt-in because the managed block promises that lines the
	// user added inside the markers survive (see managed_block.go); forcing is
	// the user electing to give that up for a specific run.
	ForceManagedSections bool
	// Out receives nag output. Defaults to os.Stdout when nil.
	Out io.Writer
}

// ReviewResult reports the outcome of a review. Accepted/Declined list the
// repo-relative paths by verdict; Applied lists the paths actually WRITTEN.
//
// Accepted and Applied are not the same set and must never be conflated. A
// change can be accepted and still leave the file untouched, because a managed
// section was modified inside its markers and reconciling it additively would
// have destroyed content golem did not write. Counting such a change as applied
// is precisely the defect: `Applied 1 suggested change(s).` over a file
// that gained nothing but a fresh version stamp. Unreconciled names those
// sections so the command reports them instead.
type ReviewResult struct {
	Applied      []string
	Accepted     []string
	Declined     []string
	Unreconciled []UnreconciledSection
	Interactive  bool
	Aborted      bool
}

// reviewRunner runs the interactive TUI and returns per-change decisions plus
// whether the user aborted. It is a package variable so tests can drive the
// orchestration without a real terminal.
var reviewRunner = runSuggestedReview

// ReviewAndApplySuggested is the top-level entry point handed to the update command. It
// presents the suggested changes according to opts and applies the accepted
// ones under root, writing nothing for declined or undecided changes. With no
// changes it is a no-op. The stateless contract holds on every path: declines
// and aborts persist nothing, so the same changes re-appear on the next scan.
func ReviewAndApplySuggested(root string, changes []SuggestedChange, opts ReviewOptions) (ReviewResult, error) {
	if len(changes) == 0 {
		return ReviewResult{}, nil
	}
	if opts.AssumeYes {
		return applyDecisions(root, changes, acceptAll(len(changes)), opts.ForceManagedSections)
	}
	if !opts.IsTTY {
		NagSuggested(resolveOut(opts.Out), changes)
		return ReviewResult{Declined: changePaths(changes)}, nil
	}
	decisions, aborted, err := reviewRunner(changes)
	if err != nil {
		return ReviewResult{}, err
	}
	if aborted {
		return ReviewResult{Interactive: true, Aborted: true, Declined: changePaths(changes)}, nil
	}
	res, err := applyDecisions(root, changes, decisions, opts.ForceManagedSections)
	res.Interactive = true
	return res, err
}

// ApplyDecisions writes the accepted changes under root and records declined and
// undecided ones without touching disk. decisions is index-aligned with changes;
// a short or over-long slice is an internal contract violation and returns an
// error rather than writing a partial, misaligned result.
//
// It follows a plan/validate/write split: EVERY change is resolved to its
// bytes first, and only once the whole set resolves does anything reach disk. An
// unresolvable change therefore leaves the tree exactly as it was found, rather
// than committing the changes that happened to precede it. Beyond that point
// only real I/O can fail, and a partial result is then reported honestly.
func ApplyDecisions(root string, changes []SuggestedChange, decisions []Decision) (ReviewResult, error) {
	return applyDecisions(root, changes, decisions, false)
}

// applyDecisions is the planner/writer shared by every review path. force elects
// the opt-in replacement of a managed section body the user modified inside its
// markers.
func applyDecisions(root string, changes []SuggestedChange, decisions []Decision, force bool) (ReviewResult, error) {
	var res ReviewResult
	if len(decisions) != len(changes) {
		return res, fmt.Errorf("decision count %d does not match change count %d", len(decisions), len(changes))
	}
	planned, declined, err := planDecisions(root, changes, decisions, force)
	if err != nil {
		return ReviewResult{}, err
	}
	res.Declined = declined
	for _, pw := range planned {
		if err := pw.apply(); err != nil {
			return res, fmt.Errorf("applying %s: %w", pw.rel, err)
		}
		res.Accepted = append(res.Accepted, pw.rel)
		res.Unreconciled = append(res.Unreconciled, pw.unreconciled...)
		if pw.write {
			res.Applied = append(res.Applied, pw.rel)
		}
	}
	return res, nil
}

// plannedWrite is one accepted change resolved to the bytes it will put on disk,
// computed before any write happens.
//
// write is false for an accepted change that needs no write, and such a change
// is NOT reported as applied. That is the contract: `Applied N` must count
// only what actually reached disk, because the whole defect was a command
// announcing a change it had not made and restamping the file to match.
// unreconciled carries what the change could not do, so the caller can say so.
type plannedWrite struct {
	// rel is the repo-relative path, used for reporting.
	rel string
	// path is the absolute on-disk path to write.
	path string
	// content is the fully resolved file content.
	content []byte
	// write reports whether content must actually be written.
	write bool
	// unreconciled names the managed sections this change could not bring up to
	// date without destroying content golem did not write.
	unreconciled []UnreconciledSection
}

// apply performs the resolved write, if there is one.
func (p plannedWrite) apply() error {
	if !p.write {
		return nil
	}
	return writePlanFile(p.path, p.content)
}

// planDecisions resolves every change/decision pair without touching disk,
// returning the writes to perform (in change order) and the declined paths. Any
// violation of the Decision or DriftState contract aborts the whole plan.
func planDecisions(
	root string,
	changes []SuggestedChange,
	decisions []Decision,
	force bool,
) ([]plannedWrite, []string, error) {
	planned := make([]plannedWrite, 0, len(changes))
	var declined []string
	for i := range changes {
		switch decisions[i] {
		case DecisionAccept:
			pw, err := planAccepted(root, changes[i], force)
			if err != nil {
				return nil, nil, err
			}
			planned = append(planned, pw)
		case DecisionDecline, DecisionPending:
			declined = append(declined, changes[i].Path)
		default:
			return nil, nil, fmt.Errorf("unknown decision %q for %s", decisions[i], changes[i].Path)
		}
	}
	return planned, declined, nil
}

// planAccepted resolves one accepted change to its write, reading nothing and
// writing nothing. A missing file is created from the expected content; a
// modified file is reconciled so user-owned regions around AND INSIDE managed
// sections survive. The switch is exhaustive over DriftState.
//
// A reconciliation that resolves to the bytes already on disk plans no write, so
// it is never counted as applied.
func planAccepted(root string, c SuggestedChange, force bool) (plannedWrite, error) {
	pw := plannedWrite{rel: c.Path, path: filepath.Join(root, filepath.FromSlash(c.Path))}
	switch c.State {
	case DriftMissing:
		pw.content, pw.write = c.Expected, true
	case DriftModified:
		content, unreconciled := reconcileAcceptedContent(c, force)
		pw.content = content
		pw.unreconciled = unreconciled
		pw.write = !bytes.Equal(content, c.Actual)
	case DriftUpToDate, DriftOwned:
		// Never offered as a change; accepting one is a no-op.
	case DriftSeeded:
		// UNREACHABLE by construction, and stated as such rather than left to
		// read like a guard: CollectSuggested only yields changes for files
		// where FileDrift.Drifted() is true, and DriftSeeded reports false. The
		// case exists so the switch is exhaustive over DriftState by hand — the
		// `default:` below would otherwise swallow it silently. The real
		// preservation happens upstream in classifyFile.
	default:
		return plannedWrite{}, fmt.Errorf("unknown drift state %q for %s", c.State, c.Path)
	}
	return pw, nil
}

// NagSuggested prints a compact, non-interactive list of the suggested changes
// to w. It records nothing: it is the non-TTY fallback whose entire purpose is
// to remind the user that changes are pending so they re-appear until adopted.
func NagSuggested(w io.Writer, changes []SuggestedChange) {
	_, _ = fmt.Fprintf(w, "%d suggested workspace update(s) available — run `gol update workspace` to review:\n", len(changes))
	for i := range changes {
		c := changes[i]
		_, _ = fmt.Fprintf(w, "  • %s (%s)%s\n", c.Path, c.State, reasonSuffix(c.Reason))
	}
}

// reasonSuffix renders a parenthetical reason for the nag, or the empty string
// when no reason is set.
func reasonSuffix(reason string) string {
	if reason == "" {
		return ""
	}
	return " — " + reason
}

// acceptAll returns a decision slice of length n with every entry accepted.
func acceptAll(n int) []Decision {
	decisions := make([]Decision, n)
	for i := range decisions {
		decisions[i] = DecisionAccept
	}
	return decisions
}

// changePaths returns the repo-relative paths of the changes in order.
func changePaths(changes []SuggestedChange) []string {
	paths := make([]string, len(changes))
	for i := range changes {
		paths[i] = changes[i].Path
	}
	return paths
}

// resolveOut returns w, or os.Stdout when w is nil.
func resolveOut(w io.Writer) io.Writer {
	if w == nil {
		return os.Stdout
	}
	return w
}
