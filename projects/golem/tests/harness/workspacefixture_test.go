package harness

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDecodeWorkspaceArchive(t *testing.T) {
	tests := []struct {
		name    string
		archive string
		want    map[string]string
		wantErr bool
	}{
		{name: "only a header", archive: "# only a header\n", wantErr: true},
		{
			name:    "header dropped, order and blank lines kept",
			archive: "# header\n-- .github/a.yaml --\nname: a\n\n-- b.txt --\n-- not a file line\n--x --\n",
			want:    map[string]string{".github/a.yaml": "name: a\n\n", "b.txt": "-- not a file line\n--x --\n"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := DecodeWorkspaceArchive(tc.archive)
			if (err != nil) != tc.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tc.wantErr)
			}
			if len(got) != len(tc.want) {
				t.Fatalf("decoded %d files, want %d", len(got), len(tc.want))
			}
			for p, want := range tc.want {
				if got[p] != want {
					t.Errorf("%s = %q, want %q", p, got[p], want)
				}
			}
		})
	}
}

func TestPreviousNameFixtureAssembles(t *testing.T) {
	files, err := ReadWorkspaceArchive(filepath.Join("..", "..", PreviousNameFixture))
	if err != nil {
		t.Fatalf("ReadWorkspaceArchive: %v", err)
	}
	root := t.TempDir()
	if err := WriteRepoFiles(root, files); err != nil {
		t.Fatalf("WriteRepoFiles: %v", err)
	}
	for _, rel := range []string{"version.yaml", "taskfile.yml", ".github/workflows/ci.yaml", ".gitignore"} {
		if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(rel))); err != nil {
			t.Errorf("%s: %v", rel, err)
		}
	}
}

func TestReadWorkspaceArchiveReportsAMissingFile(t *testing.T) {
	if _, err := ReadWorkspaceArchive(filepath.Join(t.TempDir(), "absent")); err == nil {
		t.Fatal("ReadWorkspaceArchive accepted a missing file")
	}
}

func TestWriteRepoFilesReportsAnUnwritablePath(t *testing.T) {
	root := t.TempDir()
	blocker := filepath.Join(root, "taken")
	if err := os.WriteFile(blocker, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	for _, rel := range []string{"taken/child", "."} {
		if err := WriteRepoFiles(root, map[string]string{rel: ""}); err == nil {
			t.Errorf("WriteRepoFiles(%q) succeeded", rel)
		}
	}
}
