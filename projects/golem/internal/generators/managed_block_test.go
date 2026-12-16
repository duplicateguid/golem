package generators

import (
	"strings"
	"testing"
)

// blockDoc renders a `# `-style managed block for test fixtures.
func blockDoc(name, version, body string) string {
	return "# golem:generated " + name + " " + version + "\n" + body + "# golem:generated-end " + name + "\n"
}

func TestUpsertManagedBlock(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		existing string
		addLines []string
		want     string
	}{
		{
			name:     "empty document gains a leading blank line and the block",
			existing: "",
			addLines: []string{"a/", "b/"},
			want:     "\n" + blockDoc("entries", "v1", "a/\nb/\n"),
		},
		{
			name:     "empty document with nothing to add stays empty",
			existing: "",
			addLines: nil,
			want:     "",
		},
		{
			name:     "unmanaged document keeps its content and gains a block",
			existing: "# user\nkeep/\n",
			addLines: []string{"a/"},
			want:     "# user\nkeep/\n\n" + blockDoc("entries", "v1", "a/\n"),
		},
		{
			name:     "unmanaged document without a trailing newline is terminated first",
			existing: "# user",
			addLines: []string{"a/"},
			want:     "# user\n\n" + blockDoc("entries", "v1", "a/\n"),
		},
		{
			name:     "existing block absorbs the missing lines and keeps its order",
			existing: blockDoc("entries", "v0", "a/\nc/\n"),
			addLines: []string{"a/", "b/"},
			want:     blockDoc("entries", "v1", "a/\nc/\nb/\n"),
		},
		{
			name:     "existing block with nothing missing is only restamped",
			existing: blockDoc("entries", "v0", "a/\n"),
			addLines: []string{"a/"},
			want:     blockDoc("entries", "v1", "a/\n"),
		},
		{
			name: "duplicated block collapses into the union",
			existing: blockDoc("entries", "v0", "a/\n") + "\n" +
				blockDoc("entries", "v0", "b/\n"),
			addLines: []string{"a/", "b/", "c/"},
			want:     blockDoc("entries", "v1", "a/\nb/\nc/\n"),
		},
		{
			name:     "user lines inside the block survive",
			existing: blockDoc("entries", "v0", "a/\n# mine\nmine/\n"),
			addLines: []string{"b/"},
			want:     blockDoc("entries", "v1", "a/\n# mine\nmine/\nb/\n"),
		},
		{
			name:     "other sections are left alone",
			existing: blockDoc("other", "v0", "x/\n") + "\n" + blockDoc("entries", "v0", "a/\n"),
			addLines: []string{"b/"},
			want:     blockDoc("other", "v0", "x/\n") + "\n" + blockDoc("entries", "v1", "a/\nb/\n"),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := upsertManagedBlock(tt.existing, MarkerStyleHash, "entries", "v1", tt.addLines)
			if got != tt.want {
				t.Errorf("upsertManagedBlock:\n got %q\nwant %q", got, tt.want)
			}
		})
	}
}

// TestUpsertManagedBlockIsIdempotent locks in the property that a second
// reconciliation of an already-reconciled document is a no-op; its absence
// let reconciliation flip a block between two states without converging.
func TestUpsertManagedBlockIsIdempotent(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		existing string
		addLines []string
	}{
		{name: "fresh block", existing: "", addLines: []string{"a/", "b/"}},
		{name: "partial block", existing: blockDoc("entries", "v0", "a/\n"), addLines: []string{"a/", "b/"}},
		{
			name:     "poisoned document",
			existing: blockDoc("entries", "v0", "a/\n") + "\n" + blockDoc("entries", "v0", "b/\n"),
			addLines: []string{"a/", "b/"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			first := upsertManagedBlock(tt.existing, MarkerStyleHash, "entries", "v1", tt.addLines)
			second := upsertManagedBlock(first, MarkerStyleHash, "entries", "v1", tt.addLines)
			if first != second {
				t.Errorf("second pass changed the document:\nfirst  %q\nsecond %q", first, second)
			}
			if dup := duplicateSectionName(".gitignore", []byte(first)); dup != "" {
				t.Errorf("result violates the single-block invariant: duplicate %q in %q", dup, first)
			}
		})
	}
}

func TestCoalesceSections(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		sections []ManagedSection
		want     []ManagedSection
	}{
		{name: "empty", sections: nil, want: []ManagedSection{}},
		{
			name:     "unique names pass through",
			sections: []ManagedSection{{Name: "a", Version: "v1", Content: "1\n"}, {Name: "b", Version: "v2", Content: "2\n"}},
			want:     []ManagedSection{{Name: "a", Version: "v1", Content: "1\n"}, {Name: "b", Version: "v2", Content: "2\n"}},
		},
		{
			name: "repeated name concatenates bodies and keeps the first version",
			sections: []ManagedSection{
				{Name: "a", Version: "v1", Content: "1\n"},
				{Name: "b", Version: "v9", Content: "2\n"},
				{Name: "a", Version: "v5", Content: "3\n"},
			},
			want: []ManagedSection{
				{Name: "a", Version: "v1", Content: "1\n3\n"},
				{Name: "b", Version: "v9", Content: "2\n"},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := coalesceSections(tt.sections)
			if len(got) != len(tt.want) {
				t.Fatalf("got %d sections, want %d: %+v", len(got), len(tt.want), got)
			}
			for i := range got {
				if got[i] != tt.want[i] {
					t.Errorf("section %d = %+v, want %+v", i, got[i], tt.want[i])
				}
			}
		})
	}
}

func TestDuplicateSectionName(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		path    string
		content string
		want    string
	}{
		{name: "no sections", path: ".gitignore", content: "a/\n", want: ""},
		{name: "unique sections", path: ".gitignore", content: blockDoc("a", "v1", "1\n") + blockDoc("b", "v1", "2\n"), want: ""},
		{name: "repeated section", path: ".gitignore", content: blockDoc("a", "v1", "1\n") + blockDoc("a", "v1", "2\n"), want: "a"},
		{
			name:    "repeated section in a yaml file",
			path:    "taskfile.yml",
			content: blockDoc("t", "v1", "1\n") + blockDoc("t", "v1", "2\n"),
			want:    "t",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := duplicateSectionName(tt.path, []byte(tt.content)); got != tt.want {
				t.Errorf("duplicateSectionName = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestErrDuplicateSection(t *testing.T) {
	t.Parallel()
	err := errDuplicateSection("gitignore", ".gitignore", "gitignore-entries")
	if err == nil {
		t.Fatal("errDuplicateSection returned nil")
	}
	for _, want := range []string{"gitignore", ".gitignore", "gitignore-entries", "exactly one block"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q missing %q", err.Error(), want)
		}
	}
}

func TestSetSection(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		existing string
		want     string
		wantOK   bool
	}{
		{
			name:     "missing section reports false and changes nothing",
			existing: "# user\n",
			want:     "# user\n",
			wantOK:   false,
		},
		{
			name:     "single section is replaced in place",
			existing: blockDoc("a", "v0", "old\n"),
			want:     blockDoc("a", "v1", "new\n"),
			wantOK:   true,
		},
		{
			name:     "duplicate section is collapsed, separator included",
			existing: blockDoc("a", "v0", "old\n") + "\n" + blockDoc("a", "v0", "delta\n"),
			want:     blockDoc("a", "v1", "new\n"),
			wantOK:   true,
		},
		{
			name:     "trailing user content survives the collapse",
			existing: blockDoc("a", "v0", "old\n") + "\n" + blockDoc("a", "v0", "delta\n") + "# tail\n",
			want:     blockDoc("a", "v1", "new\n") + "# tail\n",
			wantOK:   true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			doc := ParseSectionDocument(tt.existing, MarkerStyleHash)
			if ok := doc.setSection("a", "v1", "new\n"); ok != tt.wantOK {
				t.Fatalf("setSection ok = %v, want %v", ok, tt.wantOK)
			}
			if got := doc.Render(); got != tt.want {
				t.Errorf("setSection:\n got %q\nwant %q", got, tt.want)
			}
		})
	}
}

func TestSectionBodies(t *testing.T) {
	t.Parallel()
	doc := ParseSectionDocument(
		blockDoc("a", "v0", "1\n")+"\n"+blockDoc("b", "v0", "x\n")+"\n"+blockDoc("a", "v0", "2\n"),
		MarkerStyleHash)
	got := doc.sectionBodies("a")
	want := []string{"1\n", "2\n"}
	if len(got) != len(want) {
		t.Fatalf("sectionBodies = %q, want %q", got, want)
	}
	for i := range got {
		if got[i] != want[i] {
			t.Errorf("body %d = %q, want %q", i, got[i], want[i])
		}
	}
	if bodies := doc.sectionBodies("missing"); bodies != nil {
		t.Errorf("sectionBodies(missing) = %q, want nil", bodies)
	}
}

func TestAppendManagedBlock(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		content string
		want    string
	}{
		{name: "empty content", content: "", want: "\nBLOCK"},
		{name: "no trailing newline", content: "a", want: "a\n\nBLOCK"},
		{name: "one trailing newline", content: "a\n", want: "a\n\nBLOCK"},
		{name: "blank line already present", content: "a\n\n", want: "a\n\nBLOCK"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := appendManagedBlock(tt.content, "BLOCK"); got != tt.want {
				t.Errorf("appendManagedBlock(%q) = %q, want %q", tt.content, got, tt.want)
			}
		})
	}
}

func TestMergeBlockBody(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		body     string
		addLines []string
		want     string
	}{
		{name: "empty body", body: "", addLines: []string{"a"}, want: "a\n"},
		{name: "unterminated body is terminated", body: "a", addLines: []string{"b"}, want: "a\nb\n"},
		{name: "duplicates are not re-added", body: "a\n", addLines: []string{"a"}, want: "a\n"},
		{name: "nothing to add", body: "a\n", addLines: nil, want: "a\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := mergeBlockBody(tt.body, tt.addLines); got != tt.want {
				t.Errorf("mergeBlockBody(%q, %q) = %q, want %q", tt.body, tt.addLines, got, tt.want)
			}
		})
	}
}
