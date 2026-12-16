package generators

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestValidateSingleBlockAttributesOrigin covers attribution: a duplicated managed
// section must be blamed on the user's file when it is already on disk (a
// merge-mode generator passed it through verbatim) and on the generator only
// when the generator genuinely produced it.
func TestValidateSingleBlockAttributesOrigin(t *testing.T) {
	t.Parallel()
	dup := blockDoc("foo", "v4", "a/\n") + "\n" + blockDoc("foo", "v4", "b/\n")
	onDiskWant := []string{".gitignore on disk already contains", "remove one of the blocks"}
	generatorWant := []string{"rendering gitignore", "the generator emitted", "golem bug"}
	tests := []struct {
		name    string
		setup   func(t *testing.T, root string)
		root    func(root string) string
		want    []string
		notWant []string
	}{
		{
			name:    "duplicate already on disk is blamed on the file",
			setup:   func(t *testing.T, root string) { writeRepoFile(t, root, ".gitignore", dup) },
			want:    onDiskWant,
			notWant: generatorWant,
		},
		{
			name: "CRLF duplicate on disk is blamed on the file",
			setup: func(t *testing.T, root string) {
				writeRepoFile(t, root, ".gitignore", strings.ReplaceAll(dup, "\n", "\r\n"))
			},
			want:    onDiskWant,
			notWant: generatorWant,
		},
		{
			name: "single block on disk means the generator duplicated it",
			setup: func(t *testing.T, root string) {
				writeRepoFile(t, root, ".gitignore", blockDoc("foo", "v4", "a/\n"))
			},
			want:    generatorWant,
			notWant: onDiskWant,
		},
		{
			name: "a different duplicate on disk does not excuse the generator",
			setup: func(t *testing.T, root string) {
				writeRepoFile(t, root, ".gitignore", blockDoc("bar", "v4", "a/\n")+blockDoc("bar", "v4", "b/\n"))
			},
			want:    generatorWant,
			notWant: onDiskWant,
		},
		{
			name:    "missing file on disk falls back to the generator",
			setup:   func(*testing.T, string) {},
			want:    generatorWant,
			notWant: onDiskWant,
		},
		{
			name: "unreadable file on disk falls back to the generator",
			setup: func(t *testing.T, root string) {
				if err := os.MkdirAll(filepath.Join(root, ".gitignore"), 0o755); err != nil {
					t.Fatalf("mkdir: %v", err)
				}
			},
			want:    generatorWant,
			notWant: onDiskWant,
		},
		{
			name:    "empty root skips the on-disk check",
			setup:   func(t *testing.T, root string) { writeRepoFile(t, root, ".gitignore", dup) },
			root:    func(string) string { return "" },
			want:    generatorWant,
			notWant: onDiskWant,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			tt.setup(t, root)
			if tt.root != nil {
				root = tt.root(root)
			}
			files := []RenderedFile{newRenderedFile(".gitignore", []byte(dup), WriteModeMerge, KindGitignore)}
			err := validateSingleBlock(root, "gitignore", files)
			if err == nil {
				t.Fatal("validateSingleBlock accepted a duplicated managed section")
			}
			assertErrorMentions(t, err, append([]string{".gitignore", `"foo"`, "exactly one block"}, tt.want...), tt.notWant)
		})
	}
}

func assertErrorMentions(t *testing.T, err error, want, notWant []string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(err.Error(), w) {
			t.Errorf("error %q is missing %q", err.Error(), w)
		}
	}
	for _, w := range notWant {
		if strings.Contains(err.Error(), w) {
			t.Errorf("error %q must not contain %q", err.Error(), w)
		}
	}
}

func TestErrDuplicateSectionOnDisk(t *testing.T) {
	t.Parallel()
	err := errDuplicateSectionOnDisk(".gitignore", "gitignore-entries")
	if err == nil {
		t.Fatal("errDuplicateSectionOnDisk returned nil")
	}
	assertErrorMentions(t, err,
		[]string{".gitignore", "gitignore-entries", "exactly one block", "remove one of the blocks"},
		[]string{"generator", "rendering"})
}

// TestUpsertManagedBlockLineEndings pins line-ending handling byte-for-byte:
// lines added to a managed block adopt the line ending of the body (or file)
// they are inserted into, so a CRLF file never acquires mixed terminators.
func TestUpsertManagedBlockLineEndings(t *testing.T) {
	t.Parallel()
	crlf := func(s string) string { return strings.ReplaceAll(s, "\n", "\r\n") }
	tests := []struct {
		name     string
		existing string
		want     string
	}{
		{name: "LF fresh block into empty file", existing: "", want: "\n" + blockDoc("entries", "v1", "a/\nb/\n")},
		{
			name:     "LF fresh block after user content",
			existing: "user/\n",
			want:     "user/\n\n" + blockDoc("entries", "v1", "a/\nb/\n"),
		},
		{
			name:     "LF append into existing block",
			existing: blockDoc("entries", "v0", "a/\n"),
			want:     blockDoc("entries", "v1", "a/\nb/\n"),
		},
		{
			name:     "CRLF fresh block after user content",
			existing: crlf("user/\n"),
			want:     crlf("user/\n\n" + blockDoc("entries", "v1", "a/\nb/\n")),
		},
		{
			name:     "CRLF fresh block after existing blank line",
			existing: crlf("user/\n\n"),
			want:     crlf("user/\n\n" + blockDoc("entries", "v1", "a/\nb/\n")),
		},
		{
			name:     "CRLF fresh block after unterminated line",
			existing: crlf("x/\n") + "user/",
			want:     crlf("x/\nuser/\n\n" + blockDoc("entries", "v1", "a/\nb/\n")),
		},
		{
			name:     "CRLF append into existing block",
			existing: crlf(blockDoc("entries", "v0", "a/\n")),
			want:     crlf(blockDoc("entries", "v1", "a/\nb/\n")),
		},
		{
			name:     "CRLF append into empty block",
			existing: crlf(blockDoc("entries", "v0", "")),
			want:     crlf(blockDoc("entries", "v1", "a/\nb/\n")),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			addLines := []string{"a/", "b/"}
			got := upsertManagedBlock(tt.existing, MarkerStyleHash, "entries", "v1", addLines)
			if got != tt.want {
				t.Fatalf("upsertManagedBlock:\n got %q\nwant %q", got, tt.want)
			}
			if again := upsertManagedBlock(got, MarkerStyleHash, "entries", "v1", addLines); again != got {
				t.Errorf("second pass changed the document:\nfirst  %q\nsecond %q", got, again)
			}
		})
	}
}

func TestMergeBlockBodyLineEndings(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		body     string
		addLines []string
		want     string
	}{
		{name: "LF body", body: "a\n", addLines: []string{"b"}, want: "a\nb\n"},
		{name: "CRLF body", body: "a\r\n", addLines: []string{"b", "c"}, want: "a\r\nb\r\nc\r\n"},
		{name: "CRLF body with unterminated last line", body: "a\r\nb", addLines: []string{"c"}, want: "a\r\nb\r\nc\r\n"},
		{name: "CRLF duplicate is not re-added", body: "a\r\n", addLines: []string{"a"}, want: "a\r\n"},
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
