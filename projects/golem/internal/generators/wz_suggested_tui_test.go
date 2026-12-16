package generators

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

// wzBogusReviewMsg is an arbitrary message type used to drive the default
// (ignored) branches of the review model's message handlers.
type wzBogusReviewMsg struct{}

// wzEmptyDiffChanges returns a single change whose actual and expected content
// are both empty, so its precomputed diff has zero lines.
func wzEmptyDiffChanges() []SuggestedChange {
	return []SuggestedChange{
		{Path: "empty.yaml", State: DriftModified, Actual: []byte(""), Expected: []byte("")},
	}
}

// ---------- Update / handleKey default branches ----------

func TestWzUpdateIgnoresUnknownMessage(t *testing.T) {
	m := newSuggestedReviewModel(sampleChanges())
	res, cmd := m.Update(wzBogusReviewMsg{})
	rm, ok := res.(suggestedReviewModel)
	if !ok {
		t.Fatalf("Update returned %T, want suggestedReviewModel", res)
	}
	if cmd != nil {
		t.Fatal("expected nil cmd for unknown message")
	}
	if rm.index != 0 || rm.aborted || rm.done {
		t.Fatal("expected model state unchanged by unknown message")
	}
}

func TestWzHandleKeyIgnoresUnknownKey(t *testing.T) {
	m := newSuggestedReviewModel(sampleChanges())
	res, cmd := m.handleKey(keyPress("z").(tea.KeyPressMsg))
	rm := res.(suggestedReviewModel)
	if cmd != nil {
		t.Fatal("expected nil cmd for unmapped key")
	}
	if rm.index != 0 {
		t.Fatalf("expected index unchanged, got %d", rm.index)
	}
	if rm.decisions[0] != DecisionPending {
		t.Fatal("expected no decision recorded for unmapped key")
	}
}

// ---------- moveTo / decideCurrent on empty change sets ----------

func TestWzMoveToClampsWithNoChanges(t *testing.T) {
	m := newSuggestedReviewModel(nil)
	// With no changes, len-1 is negative; both clamps must run and settle at 0.
	got := m.moveTo(5)
	if got.index != 0 {
		t.Fatalf("expected clamped index 0, got %d", got.index)
	}
	got = m.moveTo(-3)
	if got.index != 0 {
		t.Fatalf("expected clamped index 0 for negative input, got %d", got.index)
	}
}

func TestWzDecideCurrentNoChangesIsNoop(t *testing.T) {
	m := newSuggestedReviewModel(nil)
	got := m.decideCurrent(DecisionAccept)
	if len(got.decisions) != 0 {
		t.Fatalf("expected no decisions recorded, got %d", len(got.decisions))
	}
	if got.index != 0 {
		t.Fatalf("expected index 0, got %d", got.index)
	}
}

// ---------- scrollBy with an empty diff ----------

func TestWzScrollByClampsToZeroWhenDiffEmpty(t *testing.T) {
	m := newSuggestedReviewModel(wzEmptyDiffChanges())
	if m.currentDiffLen() != 0 {
		t.Fatalf("expected empty diff, got %d lines", m.currentDiffLen())
	}
	got := m.scrollBy(1)
	if got.scroll != 0 {
		t.Fatalf("expected scroll clamped to 0 for empty diff, got %d", got.scroll)
	}
}

// ---------- currentDiffLen out of range ----------

func TestWzCurrentDiffLenOutOfRange(t *testing.T) {
	m := newSuggestedReviewModel(sampleChanges())
	m.index = len(m.diffs) + 5 // past the end
	if got := m.currentDiffLen(); got != 0 {
		t.Fatalf("expected 0 for out-of-range index, got %d", got)
	}
	m.index = -1
	if got := m.currentDiffLen(); got != 0 {
		t.Fatalf("expected 0 for negative index, got %d", got)
	}
}

// ---------- tally default (invalid decision) ----------

func TestWzTallyCountsInvalidDecisionAsPending(t *testing.T) {
	m := newSuggestedReviewModel(sampleChanges())
	m.decisions[0] = DecisionAccept
	m.decisions[1] = DecisionDecline
	m.decisions[2] = Decision(99) // invalid → default → pending
	accepted, declined, pending := m.tally()
	if accepted != 1 {
		t.Fatalf("accepted = %d, want 1", accepted)
	}
	if declined != 1 {
		t.Fatalf("declined = %d, want 1", declined)
	}
	if pending != 1 {
		t.Fatalf("pending = %d, want 1 (invalid decision counts as pending)", pending)
	}
}

// ---------- diffViewportHeight floor ----------

func TestWzDiffViewportHeightFloor(t *testing.T) {
	m := newSuggestedReviewModel(sampleChanges())
	m.height = 5 // 5 - 10 = -5 → floored to 3
	if got := m.diffViewportHeight(); got != 3 {
		t.Fatalf("expected floored height 3, got %d", got)
	}
	m.height = 40 // 40 - 10 = 30 → unchanged
	if got := m.diffViewportHeight(); got != 30 {
		t.Fatalf("expected height 30, got %d", got)
	}
}

// ---------- viewDiff with no textual difference ----------

func TestWzViewDiffNoTextualDifference(t *testing.T) {
	m := newSuggestedReviewModel(wzEmptyDiffChanges())
	got := m.viewDiff()
	if !strings.Contains(got, "no textual difference") {
		t.Fatalf("expected the no-diff placeholder, got %q", got)
	}
}

// ---------- renderSideBySide minimum column width ----------

func TestWzRenderSideBySideMinColumn(t *testing.T) {
	lines := []DiffLine{
		{Op: DiffEqual, Text: "same"},
		{Op: DiffDelete, Text: "old"},
		{Op: DiffInsert, Text: "new"},
	}
	// width 10 → col = 5, below the floor of 8, so col is bumped to 8.
	out := renderSideBySide(lines, 10)
	if len(out) == 0 {
		t.Fatal("expected rendered rows")
	}
	// Every row pairs a left and right cell separated by a single space, so
	// with a floored 8-column cell each row is comfortably wider than 8.
	for i, row := range out {
		if len(row) == 0 {
			t.Fatalf("row %d is empty", i)
		}
	}
}

// ---------- pairDiffRows default op branch ----------

func TestWzPairDiffRowsIgnoresUnknownOp(t *testing.T) {
	lines := []DiffLine{
		{Op: DiffOp(99), Text: "mystery"}, // unknown op → default → skipped
	}
	rows := pairDiffRows(lines)
	if len(rows) != 0 {
		t.Fatalf("expected unknown-op line to be skipped, got %d rows", len(rows))
	}
}

// ---------- pairChangeBlock inserts-longer-than-deletes ----------

func TestWzPairChangeBlockMoreInsertsThanDeletes(t *testing.T) {
	block := []DiffLine{
		{Op: DiffDelete, Text: "a"},
		{Op: DiffInsert, Text: "b"},
		{Op: DiffInsert, Text: "c"},
	}
	rows := pairChangeBlock(block)
	if len(rows) != 2 {
		t.Fatalf("expected 2 rows (max of dels/ins), got %d", len(rows))
	}
	// First row pairs the single deletion with the first insertion.
	if rows[0].left != "a" || rows[0].right != "b" {
		t.Fatalf("row 0 = %+v, want left=a right=b", rows[0])
	}
	// Second row has no deletion left, so its left cell is blank padding.
	if rows[1].left != "" || rows[1].right != "c" {
		t.Fatalf("row 1 = %+v, want left='' right=c", rows[1])
	}
	if rows[1].leftOp != DiffEqual {
		t.Fatal("expected padded left cell to render as DiffEqual (plain)")
	}
}
