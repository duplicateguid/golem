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
// "" for DriftActionNone or when nothing has drifted. count is the number of
// generated files that have drifted. The caller applies terminal styling.
//
// The remedy is `gol update workspace` alone: it changes only files golem
// generated, where a generate command would also create ones the repository
// does without.
func DriftMessage(action DriftAction, count int) string {
	if count == 0 {
		return ""
	}
	body := driftBody(count)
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

// driftBody renders the subject and remedy for count drifted files.
func driftBody(count int) string {
	return fmt.Sprintf("%s drifted from the current CLI. Run `%s` to reconcile.",
		driftFilesPhrase(count), DriftRemediationCmd)
}

// driftFilesPhrase returns a pluralized subject for count managed files,
// agreeing with the verb "have" that driftBody follows it with.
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
