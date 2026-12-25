package scanpaths

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"udit.ca/golem/internal/artifactmanifest"
	"udit.ca/golem/internal/layout"
)

const (
	appDir     = "artifacts/projects/app"
	appBinary  = appDir + "/app"
	appRecord  = appDir + "/" + artifactmanifest.FileName
	listsApp   = `{"version":1,"entries":["app"]}`
	sourceFile = "projects/app/go.mod"
)

// built is when the manifests of a test repository were written; everything else
// in it is older unless a test says otherwise.
var built = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

func setTime(t *testing.T, name string, when time.Time) {
	t.Helper()
	if err := os.Chtimes(name, when, when); err != nil {
		t.Fatal(err)
	}
}

func age(t *testing.T, root string) {
	t.Helper()
	err := filepath.WalkDir(root, func(name string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		when := built.Add(-time.Hour)
		if entry.Name() == artifactmanifest.FileName {
			when = built
		}
		setTime(t, name, when)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// repo creates a directory holding files, keyed by slash-separated path.
func repo(t *testing.T, files map[string]string) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	write(t, root, files)
	age(t, root)
	return root
}

func write(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		file := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(file), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func git(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false"}, args...)...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

// gitRepo is repo with a git repository that has one commit. Settings of the
// machine running the tests do not apply to it.
func gitRepo(t *testing.T, files map[string]string) string {
	t.Helper()
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	root := repo(t, files)
	git(t, root, "init", "-q")
	git(t, root, "commit", "-q", "--allow-empty", "-m", "first")
	return root
}

func dir(rel string) Path  { return Path{Rel: rel, IsDir: true} }
func file(rel string) Path { return Path{Rel: rel} }

func assertPaths(t *testing.T, got []Path, want ...Path) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("Resolve() = %+v, want %+v", got, want)
	}
}

func TestResolveWithoutGit(t *testing.T) {
	tests := []struct {
		name  string
		files map[string]string
		want  []Path
	}{
		{"no artifacts", map[string]string{sourceFile: ""}, nil},
		{"reports", map[string]string{
			"artifacts/sboms/a.json":                  "",
			"artifacts/sarif/security/a.sarif":        "",
			"artifacts/logs/a.log":                    "",
			"artifacts/test-results/coverage.out":     "",
			appDir + "/test-results/coverage.out":     "",
			"artifacts/charts/app-1.tgz":              "",
			"logs/kept.log":                           "",
			"projects/app/test-results/kept.xml":      "",
			"artifacts/projects/test-results/binary":  "",
			"artifacts/projects/test-results/sboms/a": "",
		}, []Path{dir("artifacts/logs"), dir(appDir + "/test-results"), dir("artifacts/sarif"), dir("artifacts/sboms"), dir("artifacts/test-results")}},
		{"unlisted output is stale", map[string]string{
			appRecord:                  `{"version":1,"entries":["app","dist"]}`,
			appBinary:                  "",
			appDir + "/dist/app.js":    "",
			appDir + "/old":            "",
			appDir + "/old-dist/x/y":   "",
			appDir + "/old-dist/z":     "",
			"artifacts/projects/loose": "",
		}, []Path{file(appDir + "/old"), dir(appDir + "/old-dist")}},
		{"everything is stale when nothing was recorded", map[string]string{
			appRecord: `{"version":1,"entries":[]}`,
			appBinary: "",
		}, []Path{file(appBinary)}},
		{"no manifest keeps the output", map[string]string{appBinary: ""}, nil},
		{"unreadable manifest keeps the output", map[string]string{appBinary: "", appRecord: "{not json"}, nil},
		{"unknown manifest version keeps the output", map[string]string{appBinary: "", appRecord: `{"version":2,"entries":[]}`}, nil},
		{"output of another build in a subdirectory", map[string]string{
			appRecord:           listsApp,
			appBinary:           "",
			appDir + "/arm/app": "",
			appDir + "/arm/" + artifactmanifest.FileName: listsApp,
		}, nil},
		{"configured", map[string]string{
			layout.FileName:  "scan:\n  exclude: [testdata, testdata/old, app.lock, absent, 'a[1]']\n",
			"testdata/old/x": "",
			"app.lock":       "",
			"a[1]/go.mod":    "",
			"a1/go.mod":      "",
		}, []Path{dir("a[1]"), file("app.lock"), dir("testdata")}},
		{"rejected configuration keeps the defaults", map[string]string{
			layout.FileName:          "scan:\n  exclude: [../other, projects]\n",
			sourceFile:               "",
			"artifacts/sboms/a.json": "",
		}, []Path{dir("artifacts/sboms")}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Keeps git from finding a repository above the temporary directory.
			t.Setenv("GIT_CEILING_DIRECTORIES", os.TempDir())
			assertPaths(t, Resolve(repo(t, tt.files)), tt.want...)
		})
	}
}

func TestResolveOutputAddedAfterTheBuild(t *testing.T) {
	const added = appDir + "/gol-cov"
	tests := []struct {
		name  string
		files []string
		// times holds the offsets from the manifest's time of paths that are
		// not an hour older than it.
		times map[string]time.Duration
		want  []Path
	}{
		{"file written after the manifest", []string{added}, map[string]time.Duration{added: time.Second}, nil},
		{"file as old as the manifest", []string{added}, map[string]time.Duration{added: 0}, nil},
		{"older file", []string{added}, nil, []Path{file(added)}},
		{"directory holding one newer file", []string{added + "/old", added + "/sub/new"}, map[string]time.Duration{added + "/sub/new": time.Second}, nil},
		{"newer directory with older files", []string{added + "/old"}, map[string]time.Duration{added: time.Second}, nil},
		{"older directory", []string{added + "/sub/old"}, nil, []Path{dir(added)}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("GIT_CEILING_DIRECTORIES", os.TempDir())
			files := map[string]string{appRecord: listsApp, appBinary: ""}
			for _, name := range tt.files {
				files[name] = ""
			}
			root := repo(t, files)
			for name, offset := range tt.times {
				setTime(t, filepath.Join(root, filepath.FromSlash(name)), built.Add(offset))
			}
			assertPaths(t, Resolve(root), tt.want...)
		})
	}
}

func TestResolveUnreadableOutputIsKept(t *testing.T) {
	t.Setenv("GIT_CEILING_DIRECTORIES", os.TempDir())
	root := repo(t, map[string]string{appRecord: listsApp, appDir + "/locked/old": ""})
	locked := filepath.Join(root, filepath.FromSlash(appDir), "locked")
	if err := os.Chmod(locked, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o700) })
	if _, err := os.ReadDir(locked); err == nil {
		t.Skip("permissions are not enforced for this user")
	}
	assertPaths(t, Resolve(root))
}

func TestResolveMissingRoot(t *testing.T) {
	assertPaths(t, Resolve(filepath.Join(t.TempDir(), "absent")))
}

func TestResolveWithoutGitInstalled(t *testing.T) {
	root := repo(t, map[string]string{"artifacts/sboms/a.json": ""})
	t.Setenv("PATH", t.TempDir())
	assertPaths(t, Resolve(root), dir("artifacts/sboms"))
}

func TestResolveWorktrees(t *testing.T) {
	root := gitRepo(t, map[string]string{sourceFile: ""})
	outside := filepath.Join(repo(t, nil), "outside")
	nested := filepath.Join(root, ".agents", "work trees", "one")
	replaced := filepath.Join(root, "replaced")
	gone := filepath.Join(root, "gone")
	for _, path := range []string{outside, nested, replaced, gone} {
		git(t, root, "worktree", "add", "-q", "--detach", path)
	}
	for _, path := range []string{replaced, gone} {
		if err := os.RemoveAll(path); err != nil {
			t.Fatal(err)
		}
	}
	// Source now lives where a worktree is still registered.
	write(t, root, map[string]string{"replaced/go.mod": ""})

	t.Run("main worktree", func(t *testing.T) {
		assertPaths(t, Resolve(root), dir(".agents/work trees/one"), dir(".git"))
	})
	t.Run("through a symlink", func(t *testing.T) {
		link := filepath.Join(t.TempDir(), "link")
		if err := os.Symlink(root, link); err != nil {
			t.Skip(err)
		}
		assertPaths(t, Resolve(link), dir(".agents/work trees/one"), dir(".git"))
	})
	t.Run("linked worktree as the root", func(t *testing.T) {
		assertPaths(t, Resolve(nested), file(".git"))
	})
}

func TestResolveSubmoduleAtFormerWorktree(t *testing.T) {
	library := gitRepo(t, map[string]string{sourceFile: ""})
	git(t, library, "add", "-A")
	git(t, library, "commit", "-q", "-m", "source")
	root := gitRepo(t, nil)
	replaced := filepath.Join(root, "vendor", "lib")
	git(t, root, "worktree", "add", "-q", "--detach", replaced)
	if err := os.RemoveAll(replaced); err != nil {
		t.Fatal(err)
	}
	git(t, root, "-c", "protocol.file.allow=always", "submodule", "add", "-q", library, "vendor/lib")

	assertPaths(t, Resolve(root), dir(".git"))
}

// In this layout the repository folder has no checkout of its own, so the
// worktrees in it are the source.
func TestResolveBareRepositoryLayout(t *testing.T) {
	origin := gitRepo(t, nil)
	root := repo(t, map[string]string{".git": "gitdir: ./.bare\n"})
	git(t, root, "clone", "-q", "--bare", origin, ".bare")
	for _, name := range []string{"main", "feat"} {
		git(t, root, "worktree", "add", "-q", "--detach", name)
	}

	assertPaths(t, Resolve(root), file(".git"))
}

func TestIsLinkedWorktree(t *testing.T) {
	root := repo(t, map[string]string{
		"admin/one/HEAD":      "",
		"admin/one/deep/HEAD": "",
		"modules/lib/HEAD":    "",
		"relative/.git":       "gitdir: ../admin/one\n",
		"crlf/.git":           "gitdir: ../admin/one\r\n",
		"submodule/.git":      "gitdir: ../modules/lib\n",
		"deeper/.git":         "gitdir: ../admin/one/deep\n",
		"dangling/.git":       "gitdir: ../admin/absent\n",
		"garbage/.git":        "../admin/one\n",
		"main/.git/HEAD":      "",
		"plain/go.mod":        "",
	})
	adminDir := filepath.Join(root, "admin")
	write(t, root, map[string]string{"absolute/.git": "gitdir: " + filepath.ToSlash(filepath.Join(adminDir, "one")) + "\n"})
	tests := []struct {
		name string
		want bool
	}{
		{"relative", true},
		{"absolute", true},
		{"crlf", true},
		{"submodule", false},
		{"deeper", false},
		{"dangling", false},
		{"garbage", false},
		{"main", false},
		{"plain", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := isLinkedWorktree(filepath.Join(root, tt.name), adminDir); got != tt.want {
				t.Errorf("isLinkedWorktree() = %t, want %t", got, tt.want)
			}
		})
	}
}

func TestExclusionsUnreliable(t *testing.T) {
	tests := []struct {
		name string
		want bool
	}{
		{"plain name", false},
		{"star*and?mark", false},
		{"a[1", true},
		{"a]1", false},
		{"a{1", true},
		{"a}1", false},
		{"a]b}c", false},
		{`a\1`, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := filepath.Join(repo(t, nil), tt.name)
			if err := os.Mkdir(root, 0o750); err != nil {
				t.Skip(err)
			}
			if got := ExclusionsUnreliable(root); got != tt.want {
				t.Errorf("ExclusionsUnreliable(%q) = %t, want %t", root, got, tt.want)
			}
			link := filepath.Join(t.TempDir(), "link")
			if err := os.Symlink(root, link); err != nil {
				t.Skip(err)
			}
			if got := ExclusionsUnreliable(link); got != tt.want {
				t.Errorf("ExclusionsUnreliable(link to %q) = %t, want %t", root, got, tt.want)
			}
		})
	}
	t.Run("missing root", func(t *testing.T) {
		if ExclusionsUnreliable(filepath.Join(t.TempDir(), "a[1]")) {
			t.Error("ExclusionsUnreliable() = true, want false")
		}
	})
}

func TestGlob(t *testing.T) {
	tests := []struct {
		path Path
		want string
	}{
		{dir("artifacts/sboms"), "./artifacts/sboms/**"},
		{file("app.lock"), "./app.lock"},
		{dir("app/[id]"), `./app/\[id\]/**`},
		{file(`*?{a,b}\`), `./\*\?\{a,b\}\\`},
	}
	for _, tt := range tests {
		t.Run(tt.want, func(t *testing.T) {
			if got := tt.path.Glob(); got != tt.want {
				t.Errorf("Glob() = %q, want %q", got, tt.want)
			}
		})
	}
}
