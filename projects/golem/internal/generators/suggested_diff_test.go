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
