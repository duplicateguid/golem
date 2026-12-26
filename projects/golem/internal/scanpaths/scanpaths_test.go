package scanpaths

import (
	"cmp"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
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

func TestResolvePnpmStore(t *testing.T) {
	const (
		web       = "projects/web"
		store     = web + "/" + PnpmStoreDir
		blob      = store + "/v11/files/00/a"
		modules   = web + "/" + nodeModulesDir
		installed = modules + "/.pnpm/ms@1.0.0/node_modules/ms/package.json"
		// api is a second project folder.
		api    = "projects/api"
		linked = PnpmStoreDir + "/v11/links/@/ms/1.0.0/node_modules/ms"
		record = modules + "/" + modulesFile
		// outside and inStore are records as pnpm writes them.
		outside = `{"layoutVersion":5,"virtualStoreDir":".pnpm"}`
		inStore = `{"layoutVersion":5,"virtualStoreDir":"../.pnpm-store/v11/links"}`
		// exclude starts a layout file with one scan.exclude entry.
		exclude = "scan:\n  exclude: ["
	)
	tests := []struct {
		name  string
		files []string
		// record is the content of every .modules.yaml in files; outside when empty.
		record string
		// config is the content of the layout file; none is written when empty.
		config string
		// links holds symlink targets by the path of the link.
		links map[string]string
		want  []Path
	}{
		{name: "beside node_modules", files: []string{blob, record, installed}, want: []Path{dir(store)}},
		{name: "empty node_modules", files: []string{blob, modules + "/.vite/cache"}},
		{name: "record in YAML", files: []string{blob, record, installed}, record: "layoutVersion: 5\nvirtualStoreDir: .pnpm\n", want: []Path{dir(store)}},
		{name: "record with a key too long for YAML", files: []string{blob, record, installed},
			record: `{"` + strings.Repeat("k", 2000) + `":1,"virtualStoreDir":".pnpm"}`, want: []Path{dir(store)}},
		{name: "packages in the store without a link", files: []string{blob, record}, record: inStore},
		{name: "packages in the store, recorded in YAML", files: []string{blob, record},
			record: "virtualStoreDir: ../.pnpm-store/v11/links\n"},
		{name: "packages in the store, recorded on Windows", files: []string{blob, record},
			record: `{"virtualStoreDir":"..\\.pnpm-store\\v11\\links"}`},
		{name: "packages in a store elsewhere", files: []string{blob, record},
			record: `{"virtualStoreDir":"/app/.pnpm-store/v11/links"}`},
		{name: "virtual store elsewhere in the repository", files: []string{blob, record, "vs/a"},
			record: `{"virtualStoreDir":"../../../vs"}`, want: []Path{dir(store)}},
		{name: "virtual store recorded as an absolute path outside the repository", files: []string{blob, record, installed},
			record: `{"virtualStoreDir":"` + filepath.ToSlash(t.TempDir()) + `"}`},
		{name: "virtual store recorded as a relative path outside the repository", files: []string{blob, record},
			record: `{"virtualStoreDir":"../../../.."}`},
		{name: "virtual store missing", files: []string{blob, record},
			record: `{"virtualStoreDir":"/tmp/golem-absent/vs"}`},
		{name: "virtual store is a file", files: []string{blob, record, modules + "/.pnpm"}},
		{name: "virtual store is a link out of the repository", files: []string{blob, record},
			links: map[string]string{modules + "/.pnpm": t.TempDir()}},
		{name: "virtual store is a link into a store", files: []string{blob, record},
			links: map[string]string{modules + "/.pnpm": "../" + PnpmStoreDir + "/v11"}},
		{name: "virtual store inside the store", files: []string{blob, record, store + "/virtual/a"},
			record: `{"virtualStoreDir":"../.pnpm-store/virtual"}`},
		{name: "virtual store inside a sibling store", files: []string{blob, record, api + "/.pnpm-store/virtual/a"},
			record: `{"virtualStoreDir":"../../api/.pnpm-store/virtual"}`},
		{name: "global virtual store of a sibling project", files: []string{blob, record, installed,
			store + "/v11/links/@/ms/1.0.0/node_modules/ms/package.json"}},
		{name: "links file in the store", files: []string{blob, record, installed, store + "/v11/files/links", store + "/links"},
			want: []Path{dir(store)}},
		{name: "record without a virtual store", files: []string{blob, record}, record: `{"layoutVersion":5}`},
		{name: "unparsable record", files: []string{blob, record}, record: "{not: [json"},
		{name: "record is a directory", files: []string{blob, record + "/a"}},
		{name: "no node_modules", files: []string{blob, web + "/package.json"}},
		{name: "node_modules without a store", files: []string{installed}},
		{name: "node_modules in another project", files: []string{blob, "projects/api/node_modules/" + modulesFile}},
		{name: "node_modules is a file", files: []string{blob, modules}},
		{name: "store is a file", files: []string{store, record}},
		{name: "store at the repository root", files: []string{PnpmStoreDir + "/v11/files/a", "node_modules/" + modulesFile}},
		{name: "store deeper in a project", files: []string{web + "/sub/.pnpm-store/a", web + "/sub/node_modules/" + modulesFile}},
		{name: "file beside the projects", files: []string{blob, record, installed, "projects/README.md"}, want: []Path{dir(store)}},
		{name: "custom projects directory",
			files: []string{"src/apps/web/.pnpm-store/a", "src/apps/web/node_modules/" + modulesFile,
				"src/apps/web/node_modules/.pnpm/a", blob, record},
			config: "dirs:\n  projects: src/apps\n", want: []Path{dir("src/apps/web/.pnpm-store")}},
		{name: "invalid layout", files: []string{blob, record}, config: "dirs:\n  projects: ../apps\n"},
		{name: "links within node_modules", files: []string{blob, record, installed},
			links: map[string]string{modules + "/ms": ".pnpm/ms@1.0.0/node_modules/ms"}, want: []Path{dir(store)}},
		{name: "links from the store do not count", files: []string{blob, record, installed},
			links: map[string]string{store + "/v11/projects": "../../.pnpm-store/v11/files"}, want: []Path{dir(store)}},
		{name: "node_modules is a link into the store", files: []string{blob, store + "/v11/" + modulesFile, store + "/v11/.pnpm/a"},
			links: map[string]string{modules: PnpmStoreDir + "/v11"}},
		{name: "store is a link", files: []string{record, installed, "cache/a"},
			links: map[string]string{store: "../../cache"}},
		{name: "package linked into the store", files: []string{blob, record, installed},
			links: map[string]string{modules + "/ms": "../" + linked}},
		{name: "workspace package linked into the store", files: []string{blob, record, installed, web + "/packages/a/node_modules/x"},
			links: map[string]string{web + "/packages/a/node_modules/ms": "../../../" + linked}},
		{name: "link made in a container", files: []string{blob, record, installed},
			links: map[string]string{modules + "/ms": "/app/" + linked}},
		{name: "node_modules excluded by the layout", files: []string{blob, record, installed},
			config: exclude + modules + "]\n", want: []Path{dir(modules)}},
		{name: "virtual store excluded by the layout", files: []string{blob, record, installed},
			config: exclude + modules + "/.pnpm]\n", want: []Path{dir(modules + "/.pnpm")}},
		{name: "virtual store elsewhere below an excluded path", files: []string{blob, record, "vs/a/b"},
			record: `{"virtualStoreDir":"../../../vs/a"}`, config: exclude + "vs]\n", want: []Path{dir("vs")}},
		{name: "virtual store linked into an excluded path", files: []string{blob, record, "vs/a"},
			links: map[string]string{modules + "/.pnpm": "../../../vs"}, config: exclude + "vs]\n",
			want: []Path{dir("vs")}},
		{name: "path below the virtual store excluded", files: []string{blob, record, installed},
			config: exclude + modules + "/.pnpm/ms@1.0.0]\n",
			want:   []Path{dir(store), dir(modules + "/.pnpm/ms@1.0.0")}},
		{name: "excluded path that only starts like the virtual store", files: []string{blob, record, installed, modules + "/.pn/a"},
			config: exclude + modules + "/.pn]\n", want: []Path{dir(store), dir(modules + "/.pn")}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("GIT_CEILING_DIRECTORIES", os.TempDir())
			files := map[string]string{}
			content := cmp.Or(tt.record, outside)
			for _, name := range tt.files {
				files[name] = ""
				if path.Base(name) == modulesFile {
					files[name] = content
				}
			}
			if tt.config != "" {
				files[layout.FileName] = tt.config
			}
			root := repo(t, files)
			for name, target := range tt.links {
				if err := os.Symlink(filepath.FromSlash(target), filepath.Join(root, filepath.FromSlash(name))); err != nil {
					t.Skip(err)
				}
			}
			assertPaths(t, Resolve(root), tt.want...)
		})
	}
}

func TestResolvePnpmStoreKeptWhenProjectIsUnreadable(t *testing.T) {
	t.Setenv("GIT_CEILING_DIRECTORIES", os.TempDir())
	root := repo(t, map[string]string{
		"projects/web/.pnpm-store/a":                "",
		"projects/web/node_modules/" + modulesFile:  `{"virtualStoreDir":".pnpm"}`,
		"projects/web/node_modules/ms/package.json": "",
		"projects/web/node_modules/.pnpm/a":         "",
	})
	locked := filepath.Join(root, "projects", "web", nodeModulesDir, "ms")
	if err := os.Chmod(locked, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o700) })
	if _, err := os.ReadDir(locked); err == nil {
		t.Skip("permissions are not enforced for this user")
	}
	assertPaths(t, Resolve(root))
}

func TestHasGlobalVirtualStoreUnreadableStore(t *testing.T) {
	// The store is not there, so it cannot be read.
	if !hasGlobalVirtualStore(t.TempDir(), PnpmStoreDir) {
		t.Error("hasGlobalVirtualStore() = false, want true")
	}
}

func TestNamesStoreUnreadableLink(t *testing.T) {
	tests := []struct {
		name string
		mode fs.FileMode
		// want is true for a symlink, whose unknown target may be in a store.
		want bool
	}{
		{"symlink", fs.ModeSymlink, true},
		{"other irregular file", fs.ModeIrregular, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			entries, err := fs.ReadDir(fstest.MapFS{"gone": {Mode: tt.mode}}, ".")
			if err != nil {
				t.Fatal(err)
			}
			// The directory holds no such entry, so reading the link fails.
			if got := namesStore(t.TempDir(), "gone", entries[0]); got != tt.want {
				t.Errorf("namesStore() = %v, want %v", got, tt.want)
			}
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
