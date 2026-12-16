package preflight

import "fmt"

// This file owns the report-only *policy* for workspace drift: given a drift
// verdict and the current environment (CI vs local, gate opt-in), decide what
// the preflight should do and render the user-facing message.
//
// Drift *detection* lives in internal/generators (DetectDrift); this
// package deliberately depends on neither generators nor any wizard type, so the
// policy stays a pure, table-testable mapping from booleans to an action. The
// composition root (cmd) runs the detection, then feeds the verdict here and
// renders the returned message. The check never mutates the workspace — the
// only remediation is the user running DriftRemediationCmd.

// DriftRemediationCmd is the command a user runs to reconcile a workspace whose
// managed files have drifted. The preflight drift check is report-only and never
// runs it.
const DriftRemediationCmd = "gol update workspace"

// GenerateRemediationCmd is the command a user runs to create managed files that
// have never been generated.
//
// This is a DIFFERENT remedy from [DriftRemediationCmd] and pointing at the
// wrong one was half of the problem: a repository that has adopted version.yaml without
// ever running `gol generate` has no managed files to reconcile, so
// `update workspace` has nothing to do there. The file must be created first.
const GenerateRemediationCmd = "gol generate all"

// RefreshRemediationCmd refreshes existing overwrite-guarded templates in place.
//
// It is named alongside [DriftRemediationCmd] in the drift message because the
// nag previously mentioned only `update workspace`, so the tool repeatedly
// recommended one of the two reconciling commands and never disclosed that the
// other existed.
const RefreshRemediationCmd = "gol generate all --update"

// DriftCounts is the per-state breakdown of a drift verdict.
//
// The split exists because "missing" and "modified" are not two shades of one
// condition — they have DIFFERENT REMEDIES, and collapsing them into a single
// total is what made the preflight tell users that files which had never
// existed were "out of date".
//
// This is deliberately two ints rather than a richer per-file cause. Carrying a
// cause here would require this package to name a generators type, and the whole
// point of the file (see the header comment) is that the policy layer depends on
// neither generators nor any wizard type.
type DriftCounts struct {
	// Missing counts managed artifacts that are absent from the workspace —
	// never generated. Not stale: nonexistent.
	Missing int
	// Modified counts managed artifacts that exist and have diverged from what
	// the current CLI would generate. This is drift proper, and
	// an unreconcilable managed section report here persistently by design.
	Modified int
}

// Total returns the number of managed artifacts requiring action.
func (c DriftCounts) Total() int {
	return c.Missing + c.Modified
}

// Any reports whether any managed artifact requires action.
func (c DriftCounts) Any() bool {
	return c.Total() > 0
}

// DriftAction is the report-only action the preflight takes for a workspace
// whose golem-managed files have drifted from what the current CLI version
// would generate. It is a typed enum; every switch over a DriftAction must
// handle all cases.
type DriftAction int

const (
	// DriftActionNone means no managed files have drifted — do nothing.
	DriftActionNone DriftAction = iota
	// DriftActionNag is the local (non-CI) action: print a one-line nag
	// pointing the user at DriftRemediationCmd. Non-fatal.
	DriftActionNag
	// DriftActionWarn is the CI action: print a non-fatal warning so stale
	// managed files surface in build logs without failing the build.
	DriftActionWarn
	// DriftActionFail is the opt-in gate (--fail-on-drift / config): treat
	// drift as a hard failure so a team can enforce up-to-date workspaces.
	DriftActionFail
)

// String returns a short, stable identifier for the drift action.
func (a DriftAction) String() string {
	switch a {
	case DriftActionNone:
		return "none"
	case DriftActionNag:
		return "nag"
	case DriftActionWarn:
		return "warn"
	case DriftActionFail:
		return "fail"
	default:
		return "unknown"
	}
}

// IsFatal reports whether the action must abort the run with a non-zero exit.
// Only the opt-in DriftActionFail gate is fatal; nag and warn are report-only.
func (a DriftAction) IsFatal() bool {
	return a == DriftActionFail
}

// DecideDriftAction maps a drift verdict and the current environment to the
// report-only action the preflight should take:
//
//   - no drift            → DriftActionNone
//   - drift + failOnDrift → DriftActionFail  (opt-in gate; wins everywhere)
//   - drift + CI          → DriftActionWarn  (non-fatal warning)
//   - drift (local)       → DriftActionNag   (nag pointing at update workspace)
//
// It performs no I/O, so it is trivially table-testable.
func DecideDriftAction(hasDrift, isCI, failOnDrift bool) DriftAction {
	if !hasDrift {
		return DriftActionNone
	}
	if failOnDrift {
		return DriftActionFail
	}
	if isCI {
		return DriftActionWarn
	}
	return DriftActionNag
}

// DriftMessage renders the user-facing one-line message for a drift action, or
// "" for DriftActionNone. counts carries the per-state breakdown; the sentence
// names the remedy appropriate to the states actually present. The caller
// applies terminal styling.
func DriftMessage(action DriftAction, counts DriftCounts) string {
	if !counts.Any() {
		return ""
	}
	body := driftBody(counts)
	switch action {
	case DriftActionNone:
		return ""
	case DriftActionNag:
		return "⚠  " + body
	case DriftActionWarn:
		return "⚠  " + body + " (CI)"
	case DriftActionFail:
		return "✗  " + body + " (--fail-on-drift)"
	default:
		return ""
	}
}

// driftBody renders the subject and remedy for a drift verdict.
//
// Each branch names only the command that can actually resolve the states
// present. A workspace with nothing but missing files is never pointed at
// `update workspace`, which would have nothing to reconcile there.
func driftBody(counts DriftCounts) string {
	switch {
	case counts.Modified == 0:
		return fmt.Sprintf("%s not been generated yet. Run `%s` to create them.",
			driftFilesPhrase(counts.Missing), GenerateRemediationCmd)
	case counts.Missing == 0:
		return fmt.Sprintf("%s drifted from the current CLI. Run `%s` to reconcile, or `%s` to refresh templates.",
			driftFilesPhrase(counts.Modified), DriftRemediationCmd, RefreshRemediationCmd)
	default:
		return fmt.Sprintf("%s out of sync: %d not generated yet, %d drifted. Run `%s` to create, then `%s` to reconcile.",
			driftFilesPhrase(counts.Total()), counts.Missing, counts.Modified,
			GenerateRemediationCmd, DriftRemediationCmd)
	}
}

// driftFilesPhrase returns a pluralized subject for count managed files,
// agreeing with the verb "have" that every driftBody branch follows it with.
func driftFilesPhrase(count int) string {
	if count == 1 {
		return "1 golem-managed file has"
	}
	return fmt.Sprintf("%d golem-managed files have", count)
}

// CIMigrationMessage renders the report-only one-line mention that a fat→thin CI
// migration is available, pointing the user at DriftRemediationCmd. It is purely
// informational: the migration is applied only on an explicit
// `gol update workspace` acceptance, never by the preflight.
func CIMigrationMessage() string {
	return fmt.Sprintf("⚠  A single-entry CI migration is available. Run `%s` to migrate.", DriftRemediationCmd)
}
