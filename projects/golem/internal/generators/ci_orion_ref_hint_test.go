package generators

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestHintOldSharedRefs(t *testing.T) {
	const (
		workflow = ".github/workflows/release.yaml"
		action   = ".github/actions/x/action.yml"
		call     = "jobs:\n  a:\n    uses: someone/orion-workflows/.github/workflows/golem-ci.yaml@v1\n"
	)
	tests := []struct {
		name  string
		files map[string]string
		skip  []string
		want  string
	}{
		{name: "no .github directory"},
		{name: "a shared workflow", files: map[string]string{workflow: call}, want: workflow},
		{
			name:  "a local action using the shared actions",
			files: map[string]string{action: "- uses: a/orion-actions/actions/x@v2\n"},
			want:  action,
		},
		{
			name:  "a checkout of the old organisation actions",
			files: map[string]string{workflow: "      repository: someone/org-actions\n"},
			want:  workflow,
		},
		{
			name:  "several files in one line",
			files: map[string]string{action: call, workflow: call},
			want:  action + ", " + workflow,
		},
		{name: "a file being replaced", files: map[string]string{workflow: call}, skip: []string{workflow}},
		{
			name: "comments, other files and look-alike names",
			files: map[string]string{
				workflow:                   "# was orion-workflows\n  a: 1 # orion-actions\n  b: my-org-actions\n",
				".github/notes.txt":        call,
				".github/workflows/x.yaml": "uses: " + reusableWorkflowRef(ciKind) + "\n",
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			for rel, content := range tc.files {
				writeRepoFile(t, root, rel, content)
			}
			var out strings.Builder

			HintOldSharedRefs(&out, root, tc.skip)

			assertHint(t, out.String(), tc.want)
		})
	}
}

// assertHint checks that got is one line naming files and the docs page, or
// nothing when files is empty.
func assertHint(t *testing.T, got, files string) {
	t.Helper()
	if files == "" {
		if got != "" {
			t.Errorf("hint = %q, want none", got)
		}
		return
	}
	if !strings.Contains(got, " "+files+" still") || !strings.Contains(got, ciDocsPageURL) ||
		strings.Count(got, "\n") != 1 {
		t.Errorf("hint = %q, want one line naming %q and the docs page", got, files)
	}
}

func TestHintOldSharedRefsNilWriter(t *testing.T) {
	HintOldSharedRefs(nil, t.TempDir(), nil)
}

func TestHintOldSharedRefsIgnoresWhatItCannotRead(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, ".github", "workflows")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "missing"), filepath.Join(dir, "broken.yaml")); err != nil {
		t.Fatal(err)
	}
	var out strings.Builder

	HintOldSharedRefs(&out, root, nil)

	if out.Len() != 0 {
		t.Errorf("hint = %q, want none", out.String())
	}
}

// The page the hint names is one the repository has.
func TestCIDocsPageExists(t *testing.T) {
	_, page, found := strings.Cut(ciDocsPageURL, "/blob/main/")
	if !found {
		t.Fatalf("%s does not name a page on main", ciDocsPageURL)
	}
	if !FileExists(filepath.Join(repoRootRel, filepath.FromSlash(page))) {
		t.Errorf("%s is not in the repository", page)
	}
}
