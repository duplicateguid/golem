// Package cmd — drift_scope.go decides which commands may print the
// UNSOLICITED local drift nag.
//
// This file is a deliberate re-entry into the territory that once broke --fail-on-drift, so
// the shape of it matters more than its size.
//
// A defect was caused by gating drift DETECTION on skipPreflightCommands: the four
// commands on that list advertised --fail-on-drift and were structurally unable
// to honour it, because the detection that feeds the gate never ran. The fix was
// to detect everywhere. The cost of that fix: the nag now reaches more
// commands than it once did, including `gol version`.
//
// So the suppression here applies to the NAG ALONE, and it applies at the point
// of RENDER, never at the point of detection. Detection still runs on every
// command, DriftActionWarn still warns in CI, and DriftActionFail still exits
// non-zero under --fail-on-drift, everywhere — including on every command listed
// below. A user or a CI pipeline that ASKED about drift always gets an answer;
// only the unrequested interruption is withheld.
//
// The list is a deny-list and that direction is load-bearing. A command absent
// from it nags, so a command added tomorrow inherits the noisy behaviour rather
// than the silent one. Noise gets reported; silence does not — an inherited
// suppression would be a defect nobody ever files.
package cmd

import "github.com/spf13/cobra"

// nagSuppressedCommands lists the command PATHS that never print the unsolicited
// local drift nag or the CI-migration nag: they cannot act on managed-file drift, so the nag is pure interruption
// there and is printed BEFORE the output the user actually asked for.
//
// Two groups:
//
//   - Utility/metadata commands (version, help, completion, preflight,
//     ci detect). These are exactly the commands expected to stay quiet;
//     they were quiet only as a side effect of that defect, and this restores
//     that behaviour deliberately rather than accidentally.
//   - Commands whose subject is unrelated to generated files (plugin, config,
//     explain, repo-version).
//
// Everything else — generate, eject, build, deploy, publish, test, docs — nags.
// `update` is handled separately by isUpdateSubcommand: it exists to reconcile
// the drift, so nagging about it while running it is circular.
//
// Keys are command paths (see [commandPath]), matched against the whole parent
// chain, so an entry covers its subtree — `plugin list` is covered by `plugin` —
// and a leaf name can never silence an unrelated command elsewhere in the tree.
var nagSuppressedCommands = map[string]bool{
	"version":      true,
	"help":         true,
	"completion":   true,
	"preflight":    true,
	"ci detect":    true,
	"plugin":       true,
	"config":       true,
	"explain":      true,
	"repo-version": true,
}

// suppressesDriftNag reports whether cmd or any of its ancestors is listed in
// [nagSuppressedCommands].
//
// It governs DriftActionNag and the CI-migration nag only. Callers must not use it to skip detection: see
// the package comment above for why that would be that defect rather than a
// tidier implementation of this one.
func suppressesDriftNag(cmd *cobra.Command) bool {
	for c := cmd; c != nil; c = c.Parent() {
		if nagSuppressedCommands[commandPath(c)] {
			return true
		}
		if !c.HasParent() {
			break
		}
	}
	return false
}
