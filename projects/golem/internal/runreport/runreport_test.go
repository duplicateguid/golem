package runreport

import (
	"strings"
	"testing"
)

// TestUnattempted covers the line a failed run owes: after a fail-fast run, the
// items that were never reached, named.
func TestUnattempted(t *testing.T) {
	tests := []struct {
		name      string
		kind      string
		all       []string
		failedIdx int
		want      string
	}{
		{
			name:      "the issue's case: first of two projects fails",
			kind:      "projects",
			all:       []string{"aaa", "zzz"},
			failedIdx: 0,
			want:      "1 of 2 projects not attempted after aaa failed: zzz",
		},
		{
			// The other half of the issue: reversing the order makes the run
			// look complete. It IS complete, so there must be no line at all —
			// an empty return is what keeps a full run's output unchanged.
			name:      "last item fails: nothing was left unattempted",
			kind:      "projects",
			all:       []string{"aaa", "zzz"},
			failedIdx: 1,
			want:      "",
		},
		{
			name:      "single item run",
			kind:      "projects",
			all:       []string{"only"},
			failedIdx: 0,
			want:      "",
		},
		{
			name:      "images use their own noun",
			kind:      "images",
			all:       []string{"svc-a", "svc-b", "svc-c"},
			failedIdx: 0,
			want:      "2 of 3 images not attempted after svc-a failed: svc-b, svc-c",
		},
		{
			name:      "empty list",
			kind:      "projects",
			all:       nil,
			failedIdx: 0,
			want:      "",
		},
		{
			name:      "index past the end reports nothing",
			kind:      "projects",
			all:       []string{"a", "b"},
			failedIdx: 5,
			want:      "",
		},
		{
			name:      "negative index reports nothing",
			kind:      "projects",
			all:       []string{"a", "b"},
			failedIdx: -1,
			want:      "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := Unattempted(tt.kind, tt.all, tt.failedIdx); got != tt.want {
				t.Errorf("Unattempted() = %q, want %q", got, tt.want)
			}
		})
	}
}

// TestUnattemptedSummarisesLongTails covers the cap: a repository with many
// items still produces one readable line, and the line still says how many were
// left out rather than quietly truncating.
func TestUnattemptedSummarisesLongTails(t *testing.T) {
	all := make([]string, 0, 15)
	for _, n := range []string{"p00", "p01", "p02", "p03", "p04", "p05", "p06", "p07", "p08", "p09", "p10", "p11", "p12", "p13", "p14"} {
		all = append(all, n)
	}

	got := Unattempted("projects", all, 0)

	if !strings.HasPrefix(got, "14 of 15 projects not attempted after p00 failed: ") {
		t.Errorf("prefix = %q, want the full count", got)
	}
	if !strings.Contains(got, "and 4 more") {
		t.Errorf("got %q, want the tail summarised as \"and 4 more\"", got)
	}
	if strings.Contains(got, "p14") {
		t.Errorf("got %q, want names beyond the cap replaced by the summary", got)
	}
	if !strings.Contains(got, "p10") {
		t.Errorf("got %q, want the first %d names listed", got, maxNamed)
	}
}

// TestSkipped covers the concurrent-run form, where the items never attempted
// are supplied directly rather than derived from an index.
func TestSkipped(t *testing.T) {
	tests := []struct {
		name       string
		kind       string
		failedName string
		skipped    []string
		total      int
		want       string
	}{
		{
			name:       "one image skipped after a failure",
			kind:       "images",
			failedName: "svc-a",
			skipped:    []string{"svc-b"},
			total:      2,
			want:       "1 of 2 images not attempted after svc-a failed: svc-b",
		},
		{
			name:       "several skipped are all named",
			kind:       "images",
			failedName: "svc-a",
			skipped:    []string{"svc-b", "svc-c"},
			total:      3,
			want:       "2 of 3 images not attempted after svc-a failed: svc-b, svc-c",
		},
		{
			// Every image was attempted, so there is nothing to add: an empty
			// return keeps a complete run's output unchanged.
			name:       "nothing skipped",
			kind:       "images",
			failedName: "svc-a",
			skipped:    nil,
			total:      2,
			want:       "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := Skipped(tt.kind, tt.failedName, tt.skipped, tt.total); got != tt.want {
				t.Errorf("Skipped() = %q, want %q", got, tt.want)
			}
		})
	}
}
