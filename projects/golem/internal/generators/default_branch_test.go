package generators

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// gitRepoWithOriginHead returns a new repository whose origin/HEAD names the
// existing remote-tracking branch.
func gitRepoWithOriginHead(t *testing.T, branch string) string {
	t.Helper()
	root := gitRepoWithRefs(t, originRefPrefix+branch)
	setOriginHead(t, root, originRefPrefix+branch)
	return root
}

// gitRepo returns a new repository with no branch.
func gitRepo(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	runGitIn(t, root, "init", "--quiet", "--initial-branch=unborn")
	return root
}

// gitRepoWithRefs returns a new repository with each of refs on one commit.
func gitRepoWithRefs(t *testing.T, refs ...string) string {
	t.Helper()
	root := gitRepo(t)
	runGitIn(t, root, "-c", "user.name=t", "-c", "user.email=t@example.com",
		"-c", "commit.gpgsign=false", "commit", "--quiet", "--allow-empty", "-m", "init")
	for _, ref := range refs {
		runGitIn(t, root, "update-ref", ref, "HEAD")
	}
	return root
}

func setOriginHead(t *testing.T, root, target string) {
	t.Helper()
	runGitIn(t, root, "symbolic-ref", originRefPrefix+"HEAD", target)
}

// runGitIn runs git with args in root.
func runGitIn(t *testing.T, root string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", root}, args...)...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func TestDetectDefaultBranch(t *testing.T) {
	const (
		originMain   = originRefPrefix + fallbackDefaultBranch
		originMaster = originRefPrefix + legacyDefaultBranch
		localMaster  = headRefPrefix + legacyDefaultBranch
		localMain    = headRefPrefix + fallbackDefaultBranch
	)
	refs := func(names ...string) func(*testing.T) string {
		return func(t *testing.T) string { return gitRepoWithRefs(t, names...) }
	}
	originHead := func(target string, names ...string) func(*testing.T) string {
		return func(t *testing.T) string {
			root := gitRepoWithRefs(t, names...)
			setOriginHead(t, root, target)
			return root
		}
	}
	tests := []struct {
		name     string
		root     func(t *testing.T) string
		want     string
		fallback bool
	}{
		{"no root", func(*testing.T) string { return "" }, fallbackDefaultBranch, true},
		{"not a repository", func(t *testing.T) string { return t.TempDir() }, fallbackDefaultBranch, true},
		{"no branches", gitRepo, fallbackDefaultBranch, true},
		{"origin HEAD", func(t *testing.T) string { return gitRepoWithOriginHead(t, "trunk") }, "trunk", false},
		{"slashed branch", func(t *testing.T) string { return gitRepoWithOriginHead(t, "release/next") }, "release/next", false},
		{"dangling origin HEAD", originHead(originRefPrefix+"gone", originMaster), legacyDefaultBranch, true},
		{"origin HEAD outside origin", originHead("refs/heads/local", "refs/heads/local"), fallbackDefaultBranch, true},
		{"only origin master", refs(originMaster, localMain), legacyDefaultBranch, true},
		{"both on origin, one local", refs(originMain, originMaster, localMaster), legacyDefaultBranch, true},
		{"only local master", refs(localMaster), legacyDefaultBranch, true},
		{"both local", refs(localMain, localMaster), fallbackDefaultBranch, true},
		{
			"inside a parent repository",
			func(t *testing.T) string {
				sub := filepath.Join(gitRepoWithOriginHead(t, "trunk"), "sub")
				if err := os.Mkdir(sub, 0o755); err != nil {
					t.Fatal(err)
				}
				return sub
			},
			fallbackDefaultBranch, true,
		},
		{
			"through a symlink",
			func(t *testing.T) string {
				link := filepath.Join(t.TempDir(), "link")
				if err := os.Symlink(gitRepoWithOriginHead(t, "trunk"), link); err != nil {
					t.Fatal(err)
				}
				return link
			},
			"trunk", false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			want := defaultBranch{name: tt.want, fallback: tt.fallback}
			if got := detectDefaultBranch(tt.root(t)); got != want {
				t.Errorf("detectDefaultBranch = %+v, want %+v", got, want)
			}
		})
	}
}

func TestDetectDefaultBranchCachesPerRoot(t *testing.T) {
	root := gitRepoWithOriginHead(t, "trunk")
	first := DetectDefaultBranch(root)
	setOriginHead(t, root, originRefPrefix+"gone")
	if got := DetectDefaultBranch(root); got != first {
		t.Errorf("DetectDefaultBranch = %q after the refs changed, want the cached %q", got, first)
	}
}

func TestReportDefaultBranch(t *testing.T) {
	report := func(root string) string {
		var buf bytes.Buffer
		SetOutput(&buf)
		defer ResetOutput()
		reportDefaultBranch(root)
		return buf.String()
	}
	if got := report(gitRepoWithOriginHead(t, "trunk")); got != "" {
		t.Errorf("reported %q for a branch origin/HEAD decided", got)
	}
	assertContains(t, report(gitRepoWithRefs(t, headRefPrefix+legacyDefaultBranch)), `triggers on "master"`)
}

func TestYAMLScalar(t *testing.T) {
	tests := map[string]string{
		"main":         "main",
		"release/next": "release/next",
		"on":           `"on"`,
		"123":          `"123"`,
	}
	for in, want := range tests {
		if got := yamlScalar(in); got != want {
			t.Errorf("yamlScalar(%q) = %q, want %q", in, got, want)
		}
	}
}
