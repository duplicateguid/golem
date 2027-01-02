package generators

import (
	"strings"
	"testing"
)

func TestDiffOpString(t *testing.T) {
	cases := []struct {
		op   DiffOp
		want string
	}{
		{DiffEqual, "equal"},
		{DiffDelete, "delete"},
		{DiffInsert, "insert"},
		{DiffOp(99), "unknown"},
	}
	for _, tc := range cases {
		if got := tc.op.String(); got != tc.want {
			t.Errorf("DiffOp(%d).String() = %q, want %q", tc.op, got, tc.want)
		}
	}
}

func TestLineDiff(t *testing.T) {
	cases := []struct {
		name     string
		actual   string
		expected string
		want     []DiffLine
	}{
		{
			name:     "identical",
			actual:   "a\nb\nc\n",
			expected: "a\nb\nc\n",
			want: []DiffLine{
				{DiffEqual, "a"}, {DiffEqual, "b"}, {DiffEqual, "c"},
			},
		},
		{
			name:     "single line changed",
			actual:   "a\nb\nc\n",
			expected: "a\nB\nc\n",
			want: []DiffLine{
				{DiffEqual, "a"}, {DiffDelete, "b"}, {DiffInsert, "B"}, {DiffEqual, "c"},
			},
		},
		{
			name:     "insertion only",
			actual:   "a\nc\n",
			expected: "a\nb\nc\n",
			want: []DiffLine{
				{DiffEqual, "a"}, {DiffInsert, "b"}, {DiffEqual, "c"},
			},
		},
		{
			name:     "deletion only",
			actual:   "a\nb\nc\n",
			expected: "a\nc\n",
			want: []DiffLine{
				{DiffEqual, "a"}, {DiffDelete, "b"}, {DiffEqual, "c"},
			},
		},
		{
			name:     "empty actual is all inserts",
			actual:   "",
			expected: "x\ny\n",
			want: []DiffLine{
				{DiffInsert, "x"}, {DiffInsert, "y"},
			},
		},
		{
			name:     "empty expected is all deletes",
			actual:   "x\ny\n",
			expected: "",
			want: []DiffLine{
				{DiffDelete, "x"}, {DiffDelete, "y"},
			},
		},
		{
			name:     "trailing newline difference is ignored",
			actual:   "a\nb",
			expected: "a\nb\n",
			want: []DiffLine{
				{DiffEqual, "a"}, {DiffEqual, "b"},
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := LineDiff(tc.actual, tc.expected)
			if !equalDiffLines(got, tc.want) {
				t.Fatalf("LineDiff(%q, %q) = %v, want %v", tc.actual, tc.expected, got, tc.want)
			}
		})
	}
}

func TestLineDiffReconstructsInputs(t *testing.T) {
	actual := "one\ntwo\nthree\nfour\n"
	expected := "one\nTWO\nthree\nfive\nsix\n"
	lines := LineDiff(actual, expected)

	var gotActual, gotExpected []string
	for _, l := range lines {
		switch l.Op {
		case DiffEqual:
			gotActual = append(gotActual, l.Text)
			gotExpected = append(gotExpected, l.Text)
		case DiffDelete:
			gotActual = append(gotActual, l.Text)
		case DiffInsert:
			gotExpected = append(gotExpected, l.Text)
		}
	}
	if got := strings.Join(gotActual, "\n"); got != "one\ntwo\nthree\nfour" {
		t.Errorf("reconstructed actual = %q", got)
	}
	if got := strings.Join(gotExpected, "\n"); got != "one\nTWO\nthree\nfive\nsix" {
		t.Errorf("reconstructed expected = %q", got)
	}
}

func TestHasChanges(t *testing.T) {
	cases := []struct {
		name  string
		lines []DiffLine
		want  bool
	}{
		{"all equal", []DiffLine{{DiffEqual, "a"}, {DiffEqual, "b"}}, false},
		{"empty", nil, false},
		{"has insert", []DiffLine{{DiffEqual, "a"}, {DiffInsert, "b"}}, true},
		{"has delete", []DiffLine{{DiffDelete, "a"}}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := HasChanges(tc.lines); got != tc.want {
				t.Errorf("HasChanges() = %v, want %v", got, tc.want)
			}
		})
	}
}

// repeatedLines returns n copies of text joined as a newline-terminated file.
func repeatedLines(n int, text string) string {
	return strings.Repeat(text+"\n", n)
}

// repeatedDiffLines returns n DiffLine values with the given op and text.
func repeatedDiffLines(n int, op DiffOp, text string) []DiffLine {
	out := make([]DiffLine, 0, n)
	for range n {
		out = append(out, DiffLine{Op: op, Text: text})
	}
	return out
}

func TestLineDiffBound(t *testing.T) {
	over := maxDiffLines + 1
	cases := []struct {
		name      string
		actual    string
		expected  string
		wantLines int
		wantFirst DiffOp
	}{
		{
			name:      "at bound on actual side uses LCS",
			actual:    repeatedLines(maxDiffLines, "x"),
			expected:  "x\n",
			wantLines: maxDiffLines,
			wantFirst: DiffEqual,
		},
		{
			name:      "over bound on actual side is a replace",
			actual:    repeatedLines(over, "x"),
			expected:  "x\n",
			wantLines: over + 1,
			wantFirst: DiffDelete,
		},
		{
			name:      "over bound on expected side is a replace",
			actual:    "x\n",
			expected:  repeatedLines(over, "x"),
			wantLines: over + 1,
			wantFirst: DiffDelete,
		},
		{
			name:      "identical inputs over bound still replace",
			actual:    repeatedLines(over, "same"),
			expected:  repeatedLines(over, "same"),
			wantLines: 2 * over,
			wantFirst: DiffDelete,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := LineDiff(tc.actual, tc.expected)
			if len(got) != tc.wantLines {
				t.Fatalf("len(LineDiff) = %d, want %d", len(got), tc.wantLines)
			}
			if tc.wantLines > 0 && got[0].Op != tc.wantFirst {
				t.Errorf("first op = %v, want %v", got[0].Op, tc.wantFirst)
			}
		})
	}
}

func TestLineDiffOverBoundIsWholeFileReplace(t *testing.T) {
	actual := repeatedLines(maxDiffLines+1, "old")
	expected := repeatedLines(2, "new")
	got := LineDiff(actual, expected)

	want := append(repeatedDiffLines(maxDiffLines+1, DiffDelete, "old"),
		repeatedDiffLines(2, DiffInsert, "new")...)
	if !equalDiffLines(got, want) {
		t.Fatalf("over-bound LineDiff is not a whole-file replace: got %d lines, want %d",
			len(got), len(want))
	}
}

func TestExceedsDiffBound(t *testing.T) {
	cases := []struct {
		name string
		a    int
		b    int
		want bool
	}{
		{"both empty", 0, 0, false},
		{"both at bound", maxDiffLines, maxDiffLines, false},
		{"a over bound", maxDiffLines + 1, 0, true},
		{"b over bound", 0, maxDiffLines + 1, true},
		{"both over bound", maxDiffLines + 1, maxDiffLines + 1, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a := make([]string, tc.a)
			b := make([]string, tc.b)
			if got := exceedsDiffBound(a, b); got != tc.want {
				t.Errorf("exceedsDiffBound(%d, %d) = %v, want %v", tc.a, tc.b, got, tc.want)
			}
		})
	}
}

func TestReplaceDiff(t *testing.T) {
	cases := []struct {
		name string
		a    []string
		b    []string
		want []DiffLine
	}{
		{"both empty", nil, nil, nil},
		{"only deletes", []string{"x"}, nil, []DiffLine{{DiffDelete, "x"}}},
		{"only inserts", nil, []string{"y"}, []DiffLine{{DiffInsert, "y"}}},
		{
			name: "deletes then inserts",
			a:    []string{"a", "b"},
			b:    []string{"c"},
			want: []DiffLine{{DiffDelete, "a"}, {DiffDelete, "b"}, {DiffInsert, "c"}},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := replaceDiff(tc.a, tc.b); !equalDiffLines(got, tc.want) {
				t.Errorf("replaceDiff() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestLCSTableBound(t *testing.T) {
	t.Run("nil past the bound", func(t *testing.T) {
		if got := lcsTable(make([]string, maxDiffLines+1), nil); got != nil {
			t.Errorf("lcsTable over bound = %d rows, want nil", len(got))
		}
	})
	t.Run("sized within the bound", func(t *testing.T) {
		a := []string{"p", "q"}
		b := []string{"q"}
		got := lcsTable(a, b)
		if len(got) != len(a)+1 || len(got[0]) != len(b)+1 {
			t.Fatalf("lcsTable shape = %dx%d, want %dx%d",
				len(got), len(got[0]), len(a)+1, len(b)+1)
		}
	})
}

func TestBacktrackDiffBound(t *testing.T) {
	a := make([]string, maxDiffLines+1)
	for i := range a {
		a[i] = "l"
	}
	b := []string{"m"}
	got := backtrackDiff(a, b, nil)
	if len(got) != len(a)+len(b) {
		t.Fatalf("backtrackDiff over bound = %d lines, want %d", len(got), len(a)+len(b))
	}
	if got[len(got)-1].Op != DiffInsert {
		t.Errorf("last op = %v, want insert", got[len(got)-1].Op)
	}
}

func equalDiffLines(a, b []DiffLine) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
