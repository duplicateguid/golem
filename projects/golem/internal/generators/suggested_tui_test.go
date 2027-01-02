package generators

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

// keyPress builds a KeyPressMsg for a single rune, matching how the model reads
// msg.String().
func keyPress(s string) tea.KeyMsg {
	switch s {
	case "enter":
		return tea.KeyPressMsg{Code: tea.KeyEnter}
	case "esc":
		return tea.KeyPressMsg{Code: tea.KeyEscape}
	case "left":
		return tea.KeyPressMsg{Code: tea.KeyLeft}
	case "right":
		return tea.KeyPressMsg{Code: tea.KeyRight}
	case "up":
		return tea.KeyPressMsg{Code: tea.KeyUp}
	case "down":
		return tea.KeyPressMsg{Code: tea.KeyDown}
	}
	r := []rune(s)[0]
	msg := tea.KeyPressMsg{Code: r, Text: s}
	if r >= 'A' && r <= 'Z' {
		msg.Mod = tea.ModShift
	}
	return msg
}

// updateModel applies a key to the model and returns the concrete model type.
func updateModel(t *testing.T, m suggestedReviewModel, key string) suggestedReviewModel {
	t.Helper()
	next, _ := m.Update(keyPress(key))
	out, ok := next.(suggestedReviewModel)
	if !ok {
		t.Fatalf("Update returned %T, want suggestedReviewModel", next)
	}
	return out
}

func sampleChanges() []SuggestedChange {
	return []SuggestedChange{
		{Path: "a.yaml", State: DriftModified, Expected: []byte("A\n"), Actual: []byte("a\n")},
		{Path: "b.yaml", State: DriftModified, Expected: []byte("B\n")},
		{Path: "c.yaml", State: DriftModified, Expected: []byte("C\n"), Actual: []byte("c\n")},
	}
}

func TestNewSuggestedReviewModel(t *testing.T) {
	m := newSuggestedReviewModel(sampleChanges())
	if len(m.decisions) != 3 {
		t.Fatalf("decisions len = %d, want 3", len(m.decisions))
	}
	if len(m.diffs) != 3 {
		t.Fatalf("diffs len = %d, want 3", len(m.diffs))
	}
	for i, d := range m.decisions {
		if d != DecisionPending {
			t.Errorf("decision[%d] = %v, want pending", i, d)
		}
	}
	if m.Init() != nil {
		t.Error("Init should return nil")
	}
}

func TestModelNavigation(t *testing.T) {
	m := newSuggestedReviewModel(sampleChanges())
	m = updateModel(t, m, "right")
	if m.index != 1 {
		t.Fatalf("index after right = %d, want 1", m.index)
	}
	m = updateModel(t, m, "right")
	m = updateModel(t, m, "right") // clamp at last
	if m.index != 2 {
		t.Fatalf("index clamped = %d, want 2", m.index)
	}
	m = updateModel(t, m, "left")
	if m.index != 1 {
		t.Fatalf("index after left = %d, want 1", m.index)
	}
	m = updateModel(t, m, "left")
	m = updateModel(t, m, "left") // clamp at first
	if m.index != 0 {
		t.Fatalf("index clamped = %d, want 0", m.index)
	}
}

func TestModelDecideCurrentAdvances(t *testing.T) {
	m := newSuggestedReviewModel(sampleChanges())
	m = updateModel(t, m, "a")
	if m.decisions[0] != DecisionAccept {
		t.Fatalf("decision[0] = %v, want accept", m.decisions[0])
	}
	if m.index != 1 {
		t.Fatalf("index = %d, want 1 (advanced)", m.index)
	}
	m = updateModel(t, m, "d")
	if m.decisions[1] != DecisionDecline {
		t.Fatalf("decision[1] = %v, want decline", m.decisions[1])
	}
	if m.index != 2 {
		t.Fatalf("index = %d, want 2 (advanced)", m.index)
	}
}

func TestModelDecideAll(t *testing.T) {
	cases := []struct {
		key  string
		want Decision
	}{
		{"A", DecisionAccept},
		{"D", DecisionDecline},
	}
	for _, tc := range cases {
		t.Run(tc.key, func(t *testing.T) {
			m := newSuggestedReviewModel(sampleChanges())
			m = updateModel(t, m, tc.key)
			for i, d := range m.decisions {
				if d != tc.want {
					t.Errorf("decision[%d] = %v, want %v", i, d, tc.want)
				}
			}
		})
	}
}

func TestModelScroll(t *testing.T) {
	changes := []SuggestedChange{
		{Path: "long.yaml", State: DriftModified,
			Actual:   []byte("l1\nl2\nl3\nl4\nl5\n"),
			Expected: []byte("x1\nx2\nx3\nx4\nx5\n")},
	}
	m := newSuggestedReviewModel(changes)
	m = updateModel(t, m, "up") // clamp at 0
	if m.scroll != 0 {
		t.Fatalf("scroll = %d, want 0 (clamped)", m.scroll)
	}
	m = updateModel(t, m, "down")
	if m.scroll != 1 {
		t.Fatalf("scroll = %d, want 1", m.scroll)
	}
	// Scroll far past the end; must clamp to diff length - 1.
	for i := 0; i < 50; i++ {
		m = updateModel(t, m, "down")
	}
	if m.scroll > m.currentDiffLen()-1 {
		t.Fatalf("scroll = %d exceeds max %d", m.scroll, m.currentDiffLen()-1)
	}
}

func TestModelNavigationResetsScroll(t *testing.T) {
	m := newSuggestedReviewModel(sampleChanges())
	m = updateModel(t, m, "down")
	m = updateModel(t, m, "right")
	if m.scroll != 0 {
		t.Fatalf("scroll after navigation = %d, want 0", m.scroll)
	}
}

func TestModelQuitAborts(t *testing.T) {
	for _, key := range []string{"q", "esc", "ctrl+c"} {
		t.Run(key, func(t *testing.T) {
			m := newSuggestedReviewModel(sampleChanges())
			var msg tea.KeyMsg
			if key == "ctrl+c" {
				msg = tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl}
			} else {
				msg = keyPress(key)
			}
			next, cmd := m.Update(msg)
			out := next.(suggestedReviewModel)
			if !out.Aborted() {
				t.Errorf("key %q should abort", key)
			}
			if cmd == nil {
				t.Errorf("key %q should return quit cmd", key)
			}
		})
	}
}

func TestModelEnterConfirmsWithoutAbort(t *testing.T) {
	m := newSuggestedReviewModel(sampleChanges())
	m = updateModel(t, m, "a")
	next, cmd := m.Update(keyPress("enter"))
	out := next.(suggestedReviewModel)
	if out.Aborted() {
		t.Error("enter must not abort")
	}
	if !out.done {
		t.Error("enter should mark done")
	}
	if cmd == nil {
		t.Error("enter should return quit cmd")
	}
	if out.Decisions()[0] != DecisionAccept {
		t.Error("decisions must survive confirm")
	}
}

func TestModelWindowSize(t *testing.T) {
	m := newSuggestedReviewModel(sampleChanges())
	next, _ := m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	out := next.(suggestedReviewModel)
	if out.width != 120 || out.height != 40 {
		t.Fatalf("size = %dx%d, want 120x40", out.width, out.height)
	}
}

func TestModelTally(t *testing.T) {
	m := newSuggestedReviewModel(sampleChanges())
	m.decisions = []Decision{DecisionAccept, DecisionDecline, DecisionPending}
	a, d, p := m.tally()
	if a != 1 || d != 1 || p != 1 {
		t.Fatalf("tally = %d/%d/%d, want 1/1/1", a, d, p)
	}
}

func TestModelViewRendersCurrentChange(t *testing.T) {
	m := newSuggestedReviewModel(sampleChanges())
	m.width = 120
	m.height = 40
	view := m.View().Content
	if !strings.Contains(view, "a.yaml") {
		t.Errorf("view should show current path:\n%s", view)
	}
	if !strings.Contains(view, "Suggested change") {
		t.Errorf("view should show title:\n%s", view)
	}
}

func TestModelViewEmpty(t *testing.T) {
	m := newSuggestedReviewModel(nil)
	view := m.View().Content
	if !strings.Contains(view, "No suggested changes") {
		t.Errorf("empty view should say so:\n%s", view)
	}
}

func TestDecisionBadge(t *testing.T) {
	cases := []struct {
		d    Decision
		want string
	}{
		{DecisionAccept, "accepted"},
		{DecisionDecline, "declined"},
		{DecisionPending, "pending"},
		{Decision(99), "pending"},
	}
	for _, tc := range cases {
		if got := decisionBadge(tc.d); !strings.Contains(got, tc.want) {
			t.Errorf("decisionBadge(%v) = %q, want to contain %q", tc.d, got, tc.want)
		}
	}
}

func TestPairDiffRows(t *testing.T) {
	lines := []DiffLine{
		{DiffEqual, "same"},
		{DiffDelete, "old1"},
		{DiffDelete, "old2"},
		{DiffInsert, "new1"},
		{DiffEqual, "tail"},
	}
	rows := pairDiffRows(lines)
	// Expect: equal row, then paired (old1/new1), then (old2/blank), then equal.
	if len(rows) != 4 {
		t.Fatalf("rows = %d, want 4: %+v", len(rows), rows)
	}
	if rows[0].left != "same" || rows[0].right != "same" {
		t.Errorf("row0 = %+v", rows[0])
	}
	if rows[1].left != "old1" || rows[1].right != "new1" {
		t.Errorf("row1 = %+v", rows[1])
	}
	if rows[2].left != "old2" || rows[2].right != "" {
		t.Errorf("row2 = %+v (right should be blank pad)", rows[2])
	}
	if rows[2].rightOp != DiffEqual {
		t.Errorf("blank pad op = %v, want equal (plain)", rows[2].rightOp)
	}
	if rows[3].left != "tail" {
		t.Errorf("row3 = %+v", rows[3])
	}
}

func TestFitCell(t *testing.T) {
	cases := []struct {
		in    string
		width int
		want  string
	}{
		{"abc", 5, "abc  "},
		{"abcde", 5, "abcde"},
		{"abcdef", 5, "abcd…"},
	}
	for _, tc := range cases {
		if got := fitCell(tc.in, tc.width); got != tc.want {
			t.Errorf("fitCell(%q, %d) = %q, want %q", tc.in, tc.width, got, tc.want)
		}
	}
}

func TestClipLines(t *testing.T) {
	lines := []string{"0", "1", "2", "3", "4"}
	cases := []struct {
		offset, height int
		want           string
	}{
		{0, 2, "0\n1"},
		{2, 2, "2\n3"},
		{3, 10, "3\n4"},
		{10, 2, ""},
	}
	for _, tc := range cases {
		if got := clipLines(lines, tc.offset, tc.height); got != tc.want {
			t.Errorf("clipLines(offset=%d, height=%d) = %q, want %q", tc.offset, tc.height, got, tc.want)
		}
	}
}

func TestDiffGutter(t *testing.T) {
	cases := []struct {
		op   DiffOp
		want string
	}{
		{DiffInsert, "+ "},
		{DiffDelete, "- "},
		{DiffEqual, "  "},
		{DiffOp(99), "  "},
	}
	for _, tc := range cases {
		if got := diffGutter(tc.op); got != tc.want {
			t.Errorf("diffGutter(%v) = %q, want %q", tc.op, got, tc.want)
		}
	}
}

func TestRenderDiffLinesUnifiedAndSideBySide(t *testing.T) {
	lines := []DiffLine{{DiffDelete, "old"}, {DiffInsert, "new"}}
	unified := renderDiffLines(lines, 40, false)
	if len(unified) != 2 {
		t.Fatalf("unified rows = %d, want 2", len(unified))
	}
	side := renderDiffLines(lines, 120, true)
	if len(side) != 1 {
		t.Fatalf("side-by-side rows = %d, want 1 (paired)", len(side))
	}
}

func TestModelViewShowsReasonAndDecision(t *testing.T) {
	changes := []SuggestedChange{
		{Path: "a.yaml", State: DriftModified, Expected: []byte("A\n"), Actual: []byte("a\n"), Reason: "faster builds"},
	}
	m := newSuggestedReviewModel(changes)
	m.width = 120
	m.height = 40
	m = updateModel(t, m, "a")
	// After accepting the only change, index clamps back to it.
	view := m.View().Content
	if !strings.Contains(view, "faster builds") {
		t.Errorf("view should show reason:\n%s", view)
	}
}

func TestFitCellNarrow(t *testing.T) {
	if got := fitCell("abc", 1); got != "" {
		t.Errorf("fitCell narrow = %q, want empty", got)
	}
}

func TestStyleDiffLineDefault(t *testing.T) {
	// Unknown op renders text unchanged (no styling wrapper text loss).
	if got := styleDiffLine(DiffOp(99), "plain"); got != "plain" {
		t.Errorf("styleDiffLine default = %q, want plain", got)
	}
}

func TestRenderUnifiedGutters(t *testing.T) {
	lines := []DiffLine{{DiffEqual, "same"}, {DiffInsert, "add"}, {DiffDelete, "rm"}}
	rows := renderUnified(lines)
	if len(rows) != 3 {
		t.Fatalf("rows = %d, want 3", len(rows))
	}
}
