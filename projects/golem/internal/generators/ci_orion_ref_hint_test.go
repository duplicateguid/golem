package generators

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeWorkflowFixtures writes each name→content pair under root's workflows dir.
func writeWorkflowFixtures(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		path := filepath.Join(root, ".github", "workflows", name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatalf("write: %v", err)
		}
	}
}

// assertStaleHint checks got is empty when wantHint is, else a single line
// naming wantHint and the migration guide.
func assertStaleHint(t *testing.T, got, wantHint string) {
	t.Helper()
	if wantHint == "" {
		if got != "" {
			t.Fatalf("hint = %q, want none", got)
		}
		return
	}
	if !strings.Contains(got, wantHint) || !strings.Contains(got, orionMigrationGuidesURL) || strings.Count(got, "\n") != 1 {
		t.Errorf("hint = %q, want one line naming %q and the migration guides", got, wantHint)
	}
}

func TestHintStaleOrionRefs(t *testing.T) {
	const ejected = "jobs:\n  build:\n    uses: duplicateguid/orion-workflows/.github/workflows/golem-build-projects.yaml@v1\n"
	withRef := func(ref string) string { return strings.ReplaceAll(ejected, "@v1", "@"+ref) }
	tests := []struct {
		name     string
		files    map[string]string
		skip     []string
		wantHint string
	}{
		{name: "no workflows dir prints nothing"},
		{
			name:     "ejected v1 ci.yaml gets the hint",
			files:    map[string]string{"ci.yaml": ejected},
			wantHint: ".github/workflows/ci.yaml",
		},
		{
			name:  "a file being migrated is skipped",
			files: map[string]string{"ci.yaml": ejected},
			skip:  []string{CIWorkflowPath},
		},
		{
			name:  "the current ref and unrelated files print nothing",
			files: map[string]string{"ci.yaml": withRef(ReusableWorkflowsVersion), "notes.txt": ejected},
		},
		{
			name:     "a 1.x exact pin gets the hint",
			files:    map[string]string{"ci.yaml": withRef("1.1.1")},
			wantHint: ".github/workflows/ci.yaml",
		},
		{
			name:     "an ejected 2-latest ci.yaml gets the hint",
			files:    map[string]string{"ci.yaml": withRef("2-latest")},
			wantHint: ".github/workflows/ci.yaml",
		},
		{
			name:     "a 2.x exact pin gets the hint",
			files:    map[string]string{"ci.yaml": withRef("2.0.1")},
			wantHint: ".github/workflows/ci.yaml",
		},
		{
			name:     "a v3 floating pin gets the hint",
			files:    map[string]string{"ci.yaml": withRef("v3")},
			wantHint: ".github/workflows/ci.yaml",
		},
		{
			name:  "a 4.x exact pin prints nothing",
			files: map[string]string{"ci.yaml": withRef("4.1.1")},
		},
		{
			name:  "a 14-latest pin is not mistaken for an older line",
			files: map[string]string{"ci.yaml": withRef("14-latest")},
		},
		{
			name:     "several files are named in a single line",
			files:    map[string]string{"a.yaml": ejected, "b.yml": ejected},
			wantHint: ".github/workflows/a.yaml, .github/workflows/b.yml",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			writeWorkflowFixtures(t, root, tt.files)
			var out strings.Builder
			HintStaleOrionRefs(&out, root, tt.skip)
			assertStaleHint(t, out.String(), tt.wantHint)
		})
	}
}

func TestHintStaleOrionRefsNilWriter(t *testing.T) {
	HintStaleOrionRefs(nil, t.TempDir(), nil)
}

func TestOlderOrionLineRefRe(t *testing.T) {
	const ref = "duplicateguid/orion-workflows/.github/workflows/golem-ci.yaml\x40"
	tests := []struct {
		current string
		target  string
		want    bool
	}{
		{current: "4-latest", target: "3-latest", want: true},
		{current: "4-latest", target: "4-latest"},
		{current: "1-latest", target: "v1"},
		{current: "not-a-version", target: "v1"},
	}
	for _, tt := range tests {
		t.Run(tt.current+"/"+tt.target, func(t *testing.T) {
			if got := olderOrionLineRefRe(tt.current).MatchString(ref + tt.target + "\n"); got != tt.want {
				t.Errorf("match = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestHintStaleOrionRefsSkipsDirAndUnreadable(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, ".github", "workflows")
	if err := os.MkdirAll(filepath.Join(dir, "nested.yaml"), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.Symlink(filepath.Join(root, "missing"), filepath.Join(dir, "broken.yaml")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	var out strings.Builder
	HintStaleOrionRefs(&out, root, nil)
	if out.Len() != 0 {
		t.Fatalf("hint = %q, want none", out.String())
	}
}
