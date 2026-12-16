// Package generators — suggested_diff.go implements the pure line-diff
// primitive that backs the suggested-change review TUI. It answers a
// single question with no side effects: given the on-disk ("actual") bytes and
// the expected bytes of a drifted artifact, what is the minimal sequence of
// equal/deleted/inserted lines between them? The bubbletea model in
// suggested_tui.go turns that sequence into a side-by-side (or unified) hunk
// view; keeping the computation here means the diff can be unit-tested
// table-driven without a terminal.
package generators

import "strings"

// DiffOp classifies a single line in a computed line diff. It is a typed enum;
// every switch over a DiffOp MUST be exhaustive (handle all three constants
// plus a default).
type DiffOp int

const (
	// DiffEqual marks a line present, unchanged, in both the actual and the
	// expected content.
	DiffEqual DiffOp = iota
	// DiffDelete marks a line present only in the actual (on-disk) content —
	// it would be removed by accepting the change.
	DiffDelete
	// DiffInsert marks a line present only in the expected content — it would
	// be added by accepting the change.
	DiffInsert
)

// String returns a short, stable identifier for the diff op.
func (o DiffOp) String() string {
	switch o {
	case DiffEqual:
		return "equal"
	case DiffDelete:
		return "delete"
	case DiffInsert:
		return "insert"
	default:
		return "unknown"
	}
}

// DiffLine is one line of a computed diff: its operation and the line text
// (without the trailing newline).
type DiffLine struct {
	Op   DiffOp
	Text string
}

// LineDiff computes the line-level diff transforming actual into expected. The
// result is an ordered sequence of DiffLine values whose DiffEqual/DiffInsert
// lines, read together, reproduce expected, and whose DiffEqual/DiffDelete
// lines reproduce actual. It uses a classic longest-common-subsequence table so
// the diff is minimal and deterministic.
func LineDiff(actual, expected string) []DiffLine {
	a := diffSplitLines(actual)
	b := diffSplitLines(expected)
	return backtrackDiff(a, b, lcsTable(a, b))
}

// HasChanges reports whether the diff contains at least one inserted or deleted
// line (i.e. the two inputs actually differ line-for-line).
func HasChanges(lines []DiffLine) bool {
	for _, l := range lines {
		if l.Op != DiffEqual {
			return true
		}
	}
	return false
}

// diffSplitLines splits s into lines for diffing, dropping the trailing empty
// element produced by a final newline so a newline-terminated file and its
// unterminated twin diff identically. An empty string yields no lines.
func diffSplitLines(s string) []string {
	if s == "" {
		return nil
	}
	lines := strings.Split(s, "\n")
	if n := len(lines); n > 0 && lines[n-1] == "" {
		lines = lines[:n-1]
	}
	return lines
}

// lcsTable builds the (len(a)+1)×(len(b)+1) longest-common-subsequence length
// table for line slices a and b. Cell [i][j] holds the LCS length of a[i:] and
// b[j:], filled from the bottom-right so backtrackDiff can walk it forward.
func lcsTable(a, b []string) [][]int {
	table := make([][]int, len(a)+1)
	for i := range table {
		table[i] = make([]int, len(b)+1)
	}
	for i := len(a) - 1; i >= 0; i-- {
		for j := len(b) - 1; j >= 0; j-- {
			if a[i] == b[j] {
				table[i][j] = table[i+1][j+1] + 1
			} else if table[i+1][j] >= table[i][j+1] {
				table[i][j] = table[i+1][j]
			} else {
				table[i][j] = table[i][j+1]
			}
		}
	}
	return table
}

// backtrackDiff walks the LCS table from the top-left, emitting DiffEqual for
// matched lines, DiffDelete for lines only in a, and DiffInsert for lines only
// in b. Ties prefer deletion before insertion so output ordering is stable.
func backtrackDiff(a, b []string, table [][]int) []DiffLine {
	out := make([]DiffLine, 0, len(a)+len(b))
	i, j := 0, 0
	for i < len(a) && j < len(b) {
		switch {
		case a[i] == b[j]:
			out = append(out, DiffLine{Op: DiffEqual, Text: a[i]})
			i, j = i+1, j+1
		case table[i+1][j] >= table[i][j+1]:
			out = append(out, DiffLine{Op: DiffDelete, Text: a[i]})
			i++
		default:
			out = append(out, DiffLine{Op: DiffInsert, Text: b[j]})
			j++
		}
	}
	for ; i < len(a); i++ {
		out = append(out, DiffLine{Op: DiffDelete, Text: a[i]})
	}
	for ; j < len(b); j++ {
		out = append(out, DiffLine{Op: DiffInsert, Text: b[j]})
	}
	return out
}
