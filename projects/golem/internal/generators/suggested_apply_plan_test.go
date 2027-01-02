package generators

// Tests for the plan/apply split in the suggested-change writer.
//
// The suggested-apply path once resolved and wrote each change in the same loop, so a
// change set that could not be resolved wrote the changes before the bad one and
// then returned an error, leaving a half-reconciled tree with no record of how
// far it got.
//
// Both failure conditions below are REACHABLE — they are contract violations
// from the review layer, not hypotheticals — and each is asserted to write
// nothing at all.

import (
	"os"
	"path/filepath"
	"testing"
)

// countFiles returns the number of regular files under root.
func countFiles(t *testing.T, root string) int {
	t.Helper()
	n := 0
	err := filepath.Walk(root, func(_ string, info os.FileInfo, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if !info.IsDir() {
			n++
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk %s: %v", root, err)
	}
	return n
}

// TestApplyDecisionsWritesNothingOnAnUnresolvablePlan drives ApplyDecisions with
// a change set whose LAST entry cannot be resolved, and requires the earlier,
// perfectly valid entries to be left unwritten too.
//
// Ordering is the whole point: the bad entry is last, so a writer that resolves
// and writes in one pass has already committed the first change by the time it
// fails.
func TestApplyDecisionsWritesNothingOnAnUnresolvablePlan(t *testing.T) {
	good := SuggestedChange{
		Path:     "docs/content/_index.md",
		State:    DriftModified,
		Expected: []byte("# generated\n"),
	}

	cases := []struct {
		name      string
		bad       SuggestedChange
		decisions []Decision
	}{
		{
			name:      "unknown drift state",
			bad:       SuggestedChange{Path: "taskfile.yml", State: DriftState(99), Expected: []byte("x\n")},
			decisions: []Decision{DecisionAccept, DecisionAccept},
		},
		{
			name:      "unknown decision",
			bad:       SuggestedChange{Path: "taskfile.yml", State: DriftModified, Expected: []byte("x\n")},
			decisions: []Decision{DecisionAccept, Decision(99)},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			before := countFiles(t, root)

			_, err := ApplyDecisions(root, []SuggestedChange{good, tc.bad}, tc.decisions)
			if err == nil {
				t.Fatal("expected an error for an unresolvable change set")
			}
			if after := countFiles(t, root); after != before {
				t.Errorf("wrote %d file(s) before failing; a rejected plan must write nothing",
					after-before)
			}
			if _, statErr := os.Stat(filepath.Join(root, filepath.FromSlash(good.Path))); !os.IsNotExist(statErr) {
				t.Errorf("%s was written even though the plan was rejected", good.Path)
			}
		})
	}
}

// TestApplyDecisionsAppliesAWholeValidPlan is the positive control: without it
// the test above would pass against a writer that simply never writes anything.
func TestApplyDecisionsAppliesAWholeValidPlan(t *testing.T) {
	root := t.TempDir()
	changes := []SuggestedChange{
		{Path: "docs/content/_index.md", State: DriftModified, Expected: []byte("# one\n")},
		{Path: "docs/hugo.toml", State: DriftModified, Expected: []byte("# two\n")},
		{Path: "taskfile.yml", State: DriftModified, Expected: []byte("# three\n")},
	}
	decisions := []Decision{DecisionAccept, DecisionDecline, DecisionAccept}

	res, err := ApplyDecisions(root, changes, decisions)
	if err != nil {
		t.Fatalf("ApplyDecisions: %v", err)
	}

	assertSameStrings(t, "applied", res.Applied, []string{"docs/content/_index.md", "taskfile.yml"})
	assertSameStrings(t, "declined", res.Declined, []string{"docs/hugo.toml"})

	if got := readRepoFile(t, root, "docs/content/_index.md"); got != "# one\n" {
		t.Errorf("accepted change not written: %q", got)
	}
	if _, err := os.Stat(filepath.Join(root, "docs", "hugo.toml")); !os.IsNotExist(err) {
		t.Error("declined change must not be written")
	}
}
