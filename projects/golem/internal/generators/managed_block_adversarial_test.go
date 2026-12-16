package generators

import (
	"strings"
	"testing"
)

// This file holds the adversarial half of the managed-block tests. The
// SINGLE-BLOCK invariant is only interesting on input nobody generated: files a
// user hand-edited, and files an older, buggy golem poisoned. managed_block.go
// is explicitly the repair path for the latter, so the repair has to hold
// on shapes messier than the tidy "two blocks separated by one blank line" the
// happy-path tests use.

// TestDropSeparatorLeavesUnrelatedSegments covers the two guards that stop the
// duplicate-collapse from eating content it does not own. Both are reachable
// from real documents: a poisoned file whose duplicate blocks are adjacent, and
// one where user text sits between them.
func TestDropSeparatorLeavesUnrelatedSegments(t *testing.T) {
	t.Parallel()
	t.Run("empty segment list is a no-op", func(t *testing.T) {
		t.Parallel()
		// Must not panic or index past the start of the slice.
		dropSeparator(nil)
		dropSeparator([]docSegment{})
	})

	t.Run("preceding managed section is left alone", func(t *testing.T) {
		t.Parallel()
		seg := sectionSegment{section: ManagedSection{Name: "a", Version: "v1", Content: "x\n"}}
		kept := []docSegment{{section: &seg}}
		dropSeparator(kept)
		if kept[0].section == nil {
			t.Fatal("dropSeparator discarded a managed section")
		}
		if kept[0].raw != "" {
			t.Errorf("dropSeparator wrote raw text %q onto a section segment", kept[0].raw)
		}
	})

	t.Run("preceding text that is not a blank separator is left alone", func(t *testing.T) {
		t.Parallel()
		kept := []docSegment{{raw: "# user note\n"}}
		dropSeparator(kept)
		if kept[0].raw != "# user note\n" {
			t.Errorf("dropSeparator trimmed user text: got %q", kept[0].raw)
		}
	})
}

// TestSetSectionCollapsesAdversarialDuplicates drives the duplicate collapse on
// the shapes a poisoned or hand-edited file actually presents. In every case the
// result must hold exactly one block of the name and must not lose a byte of the
// user's own text.
func TestSetSectionCollapsesAdversarialDuplicates(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		existing string
		want     string
	}{
		{
			name:     "duplicates with no separator between them",
			existing: blockDoc("a", "v0", "old\n") + blockDoc("a", "v0", "delta\n"),
			want:     blockDoc("a", "v1", "new\n"),
		},
		{
			name:     "duplicates separated by user text",
			existing: blockDoc("a", "v0", "old\n") + "# mine\n" + blockDoc("a", "v0", "delta\n"),
			want:     blockDoc("a", "v1", "new\n") + "# mine\n",
		},
		{
			name: "three duplicates collapse to one",
			existing: blockDoc("a", "v0", "one\n") + "\n" +
				blockDoc("a", "v0", "two\n") + "\n" +
				blockDoc("a", "v0", "three\n"),
			want: blockDoc("a", "v1", "new\n"),
		},
		{
			name:     "an unrelated section between duplicates survives",
			existing: blockDoc("a", "v0", "old\n") + "\n" + blockDoc("b", "v0", "other\n") + "\n" + blockDoc("a", "v0", "delta\n"),
			want:     blockDoc("a", "v1", "new\n") + "\n" + blockDoc("b", "v0", "other\n"),
		},
		{
			name:     "leading user text is preserved",
			existing: "# header\n\n" + blockDoc("a", "v0", "old\n") + "\n" + blockDoc("a", "v0", "delta\n"),
			want:     "# header\n\n" + blockDoc("a", "v1", "new\n"),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			doc := ParseSectionDocument(tt.existing, MarkerStyleHash)
			if !doc.setSection("a", "v1", "new\n") {
				t.Fatal("setSection reported no match")
			}
			got := doc.Render()
			if got != tt.want {
				t.Errorf("setSection:\n got %q\nwant %q", got, tt.want)
			}
			if dup := duplicateSectionName(".gitignore", []byte(got)); dup != "" {
				t.Errorf("result still violates the single-block invariant: duplicate %q", dup)
			}
		})
	}
}

// TestUpsertManagedBlockRepairsAdversarialDocuments is the property the repair
// turns on: whatever shape the document arrives in, one reconciliation must
// produce a document that holds exactly one block of the name, contains every
// required line exactly once, and preserves the user's own lines. A second
// reconciliation must then change nothing, because a merge that never converges
// is what flipped users' files back and forth.
func TestUpsertManagedBlockRepairsAdversarialDocuments(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		existing string
		addLines []string
		wantUser []string
	}{
		{
			name:     "crlf document",
			existing: "# user\r\nkeep/\r\n",
			addLines: []string{"a/", "b/"},
			wantUser: []string{"keep/"},
		},
		{
			name:     "crlf document with an existing block",
			existing: "# golem:generated entries v0\r\na/\r\n# golem:generated-end entries\r\n",
			addLines: []string{"a/", "b/"},
		},
		{
			name:     "whitespace only",
			existing: "   \n\t\n",
			addLines: []string{"a/"},
		},
		{
			name:     "no trailing newline anywhere",
			existing: "# user\nkeep/",
			addLines: []string{"a/"},
			wantUser: []string{"keep/"},
		},
		{
			name:     "duplicated blocks with no separator",
			existing: blockDoc("entries", "v0", "a/\n") + blockDoc("entries", "v0", "b/\n"),
			addLines: []string{"a/", "b/", "c/"},
		},
		{
			name: "three duplicated blocks",
			existing: blockDoc("entries", "v0", "a/\n") + "\n" +
				blockDoc("entries", "v0", "b/\n") + "\n" +
				blockDoc("entries", "v0", "# note\nc/\n"),
			addLines: []string{"a/", "b/", "c/", "d/"},
			wantUser: []string{"# note"},
		},
		{
			name:     "user lines interleaved inside the block",
			existing: blockDoc("entries", "v0", "# why\na/\nmine/\n"),
			addLines: []string{"a/", "b/"},
			wantUser: []string{"# why", "mine/"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			first := upsertManagedBlock(tt.existing, MarkerStyleHash, "entries", "v1", tt.addLines)

			if dup := duplicateSectionName(".gitignore", []byte(first)); dup != "" {
				t.Errorf("result violates the single-block invariant: duplicate %q in %q", dup, first)
			}
			for _, line := range tt.addLines {
				if got := countTrimmedLines(first, line); got != 1 {
					t.Errorf("required line %q appears %d times, want exactly 1, in %q", line, got, first)
				}
			}
			for _, line := range tt.wantUser {
				if countTrimmedLines(first, line) == 0 {
					t.Errorf("user line %q was lost; result is %q", line, first)
				}
			}
			if second := upsertManagedBlock(first, MarkerStyleHash, "entries", "v1", tt.addLines); second != first {
				t.Errorf("reconciliation does not converge:\nfirst  %q\nsecond %q", first, second)
			}
		})
	}
}

// countTrimmedLines counts the lines of content equal to want once both sides
// are whitespace-trimmed, which is how containsLine compares them. Trimming is
// what makes the count meaningful across CRLF and LF documents alike.
func countTrimmedLines(content, want string) int {
	n := 0
	for _, l := range strings.Split(content, "\n") {
		if strings.TrimSpace(l) == strings.TrimSpace(want) {
			n++
		}
	}
	return n
}

// TestUpsertManagedBlockNoOpIsByteIdentical pins the "callers can detect a no-op
// by comparing the result with their input" contract that both merge generators
// rely on to decide whether to write at all. A merge that returned an equivalent
// but not identical document would rewrite the file on every run.
func TestUpsertManagedBlockNoOpIsByteIdentical(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		existing string
		addLines []string
	}{
		{name: "empty document with nothing to add", existing: "", addLines: nil},
		{name: "unmanaged document with nothing to add", existing: "# user\nkeep/\n", addLines: nil},
		{name: "crlf document with nothing to add", existing: "# user\r\nkeep/\r\n", addLines: nil},
		{name: "whitespace only with nothing to add", existing: "   \n\t\n", addLines: nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := upsertManagedBlock(tt.existing, MarkerStyleHash, "entries", "v1", tt.addLines); got != tt.existing {
				t.Errorf("no-op merge rewrote the document:\n got %q\nwant %q", got, tt.existing)
			}
		})
	}
}

// TestCoalesceSectionsPreservesFirstVersionAcrossManyDuplicates extends the
// coalesce contract past the two-block case: the union is assembled in document
// order and the FIRST stamp wins, because that is the version the file was
// originally generated at and therefore what the severity manifest must classify
// against.
func TestCoalesceSectionsPreservesFirstVersionAcrossManyDuplicates(t *testing.T) {
	t.Parallel()
	got := coalesceSections([]ManagedSection{
		{Name: "a", Version: "v1", Content: "1\n"},
		{Name: "a", Version: "v2", Content: "2\n"},
		{Name: "b", Version: "v9", Content: "x\n"},
		{Name: "a", Version: "v3", Content: "3\n"},
	})
	want := []ManagedSection{
		{Name: "a", Version: "v1", Content: "1\n2\n3\n"},
		{Name: "b", Version: "v9", Content: "x\n"},
	}
	if len(got) != len(want) {
		t.Fatalf("got %d sections, want %d: %+v", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("section %d = %+v, want %+v", i, got[i], want[i])
		}
	}
}
