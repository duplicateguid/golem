package cmd

import (
	"strings"
	"testing"
)

// the two commands that reconcile a workspace were named and documented
// in a way that inverted their apparent risk. `generate all --update` said
// "Refresh from the latest templates (upgrade)" — words that sound like they
// replace your file — while `update workspace` said "Reconcile files that have
// drifted", which sounds conservative. A user reasoning from the docs picked
// the one that, at the time, overwrote user content.
//
// RE-DERIVED BEHAVIOUR, since two later fixes changed it:
// one introduced DriftSeeded so `update workspace` no longer rewrites a
// create-mode scaffold the user has written into, and another made an
// unreconcilable managed section REPORT rather than be replaced. The data-loss
// half of the original report is therefore fixed and no longer reproduces.
//
// What survives is the documentation defect: neither help page stated its
// safety property, and neither mentioned the other command existed. These
// assertions cover that, and deliberately do NOT assert a safety RANKING
// between the two — claiming one is safer than the other would restate the
// stale premise this issue is about.
//
// Asserted failing without the production change: the `--update`
// flag help was "Refresh existing generated files from the latest templates
// (upgrade)" with no mention of golem:keep, create-mode files, or
// `update workspace`; `gol update`'s Long documented only the self-updater.

// TestReconcilingCommandsDocumentTheirScope asserts that each command's help
// states what it will not touch and cross-references its sibling, so a user
// landing on either page learns both exist.
func TestReconcilingCommandsDocumentTheirScope(t *testing.T) {
	updateWorkspaceHelp := updateWorkspaceCmd.Short + "\n" + updateWorkspaceCmd.Long

	tests := []struct {
		name    string
		help    string
		wantAll []string
	}{
		{
			name: "update workspace states its exclusions and names the sibling",
			help: updateWorkspaceHelp,
			wantAll: []string{
				"golem:keep",
				"create mode",
				"gol generate all --update",
				"never touches the binary",
			},
		},
		{
			name: "update parent disambiguates the overloaded verb",
			help: updateCmd.Long,
			wantAll: []string{
				"gol update workspace",
				"never modify your repository",
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			for _, want := range tc.wantAll {
				if !strings.Contains(tc.help, want) {
					t.Errorf("help does not mention %q\n---\n%s", want, tc.help)
				}
			}
		})
	}
}

// TestUpdateWorkspaceHelpDropsTheStaleUpgradeFraming asserts the specific
// wording defect is gone rather than merely that the text changed.
func TestUpdateWorkspaceHelpDropsTheStaleUpgradeFraming(t *testing.T) {
	short := updateWorkspaceCmd.Short

	// The old Short described only the trigger ("files that have drifted") and
	// said nothing about what survives, which is the information a user needs
	// in order to choose between the two commands.
	if !strings.Contains(strings.ToLower(short), "keeps your edits") {
		t.Errorf("update workspace Short does not state what it preserves: %q", short)
	}
	if strings.Contains(short, "drifted from the current CLI") {
		t.Errorf("update workspace Short still uses the old framing: %q", short)
	}
}
