package workspace

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/plugin/store"
)

const testDecl = `apiVersion: golem.udit.ca/v1
kind: WorkspacePlugins
plugins:
  semver: "^1.0.0"
  cluster:
    version: "~1.2"
  lint:
    version: ">=0.4.0 <0.5.0"
    repo: acme/golem-extras
repos:
  - acme/golem-extras
  - acme/golem-extras
`

func mkdir(t *testing.T, parts ...string) string {
	t.Helper()
	dir := filepath.Join(parts...)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

func writeFile(t *testing.T, path, body string) {
	t.Helper()
	mkdir(t, filepath.Dir(path))
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestFind(t *testing.T) {
	root := t.TempDir()
	home := mkdir(t, root, "home")
	ws := mkdir(t, home, "src", "app")
	writeFile(t, filepath.Join(ws, DirName, LockFileName), "x")
	deep := mkdir(t, ws, "a", "b")
	declOnly := mkdir(t, home, "src", "decl")
	writeFile(t, filepath.Join(declOnly, DirName, DeclarationFileName), "x")
	repo := mkdir(t, home, "src", "repo")
	mkdir(t, repo, gitDirName)
	inRepo := mkdir(t, repo, "sub")
	writeFile(t, filepath.Join(home, DirName, LockFileName), "x") // home is never a workspace
	plain := mkdir(t, home, "plain")
	linked := mkdir(t, home, "src", "linked")
	mkdir(t, linked, DirName)
	if err := os.Symlink(filepath.Join(ws, DirName, LockFileName), filepath.Join(linked, DirName, LockFileName)); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name  string
		start string
		home  string
		want  string
	}{
		{name: "at the root", start: ws, home: home, want: ws},
		{name: "below the root", start: deep, home: home, want: ws},
		{name: "a declaration alone", start: declOnly, home: home, want: declOnly},
		{name: "stops at .git", start: inRepo, home: home},
		{name: "stops at home", start: plain, home: home},
		{name: "a linked lock is not one", start: linked, home: home},
		{name: "no home", start: deep, want: ws},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w, found, err := Find(tc.start, tc.home)
			if err != nil {
				t.Fatal(err)
			}
			if found != (tc.want != "") || w.Root != tc.want {
				t.Errorf("Find = %q, %v; want %q", w.Root, found, tc.want)
			}
		})
	}
}

func TestFindStopsAtTheRoot(t *testing.T) {
	if _, found, err := Find("/", ""); err != nil || found {
		t.Errorf("Find(/) = %v, %v", found, err)
	}
}

func TestWorkspaceFiles(t *testing.T) {
	w := Workspace{Root: t.TempDir()}
	if w.HasDeclaration() || w.HasLock() {
		t.Fatal("an empty directory has neither file")
	}
	writeFile(t, w.DeclarationPath(), "x")
	if !w.HasDeclaration() || w.HasLock() {
		t.Error("the declaration is there, the lock is not")
	}
	// A .golem that is a link is not read.
	other := Workspace{Root: t.TempDir()}
	if err := os.Symlink(filepath.Join(w.Root, DirName), filepath.Join(other.Root, DirName)); err != nil {
		t.Fatal(err)
	}
	if other.HasDeclaration() {
		t.Error("a linked .golem directory must not count")
	}
	if _, err := readFile(other.DeclarationPath()); !errors.Is(err, ErrNotRegular) {
		t.Errorf("readFile through a link = %v, want ErrNotRegular", err)
	}
}

func TestReadFileLimits(t *testing.T) {
	w := Workspace{Root: t.TempDir()}
	if _, err := readFile(w.LockPath()); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("missing file = %v", err)
	}
	writeFile(t, w.LockPath(), strings.Repeat("a", maxFileBytes+1))
	if _, err := readFile(w.LockPath()); err == nil || !strings.Contains(err.Error(), "larger than") {
		t.Errorf("oversized file = %v", err)
	}
	if err := os.Remove(w.LockPath()); err != nil {
		t.Fatal(err)
	}
	mkdir(t, w.LockPath())
	if _, err := readFile(w.LockPath()); !errors.Is(err, ErrNotRegular) {
		t.Errorf("a directory = %v, want ErrNotRegular", err)
	}
}

// A link in the place of the file is refused, both when it is there for the
// check and when it replaces the file between the check and the open.
func TestOpenCheckedRefusesALink(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "target")
	writeFile(t, target, "x")
	link := filepath.Join(root, "link")
	if err := os.Symlink(target, link); err != nil {
		t.Skip("no symlinks:", err)
	}
	if f, err := openChecked(link); !errors.Is(err, ErrNotRegular) {
		_ = f.Close()
		t.Errorf("a link = %v, want ErrNotRegular", err)
	}
	if _, err := openChecked(filepath.Join(root, "missing")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("missing = %v", err)
	}
	f, err := openChecked(target)
	if err != nil {
		t.Fatalf("a regular file = %v", err)
	}
	_ = f.Close()
}

func TestDisabled(t *testing.T) {
	env := map[string]string{}
	getenv := func(k string) string { return env[k] }
	if Disabled(getenv) {
		t.Error("unset is enabled")
	}
	env[EnvLock] = "OFF"
	if Disabled(getenv) {
		t.Error("only the exact value off disables")
	}
	env[EnvLock] = LockOff
	if !Disabled(getenv) {
		t.Error("off disables")
	}
}

func TestParseDeclaration(t *testing.T) {
	d, err := ParseDeclaration([]byte(testDecl))
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(d.Names(), ","); got != "cluster,lint,semver" {
		t.Errorf("Names = %s", got)
	}
	if d.Plugins["lint"].Repo != "acme/golem-extras" || d.Plugins["semver"].Repo != "" {
		t.Errorf("repos = %+v", d.Plugins)
	}
	if d.Plugins["cluster"].Range.String() != "~1.2" {
		t.Errorf("cluster range = %s", d.Plugins["cluster"].Range)
	}
	if len(d.Repos) != 1 {
		t.Errorf("repos are listed once: %v", d.Repos)
	}
	if d.SHA256 != Digest([]byte(testDecl)) || len(d.SHA256) != 64 {
		t.Errorf("SHA256 = %s", d.SHA256)
	}
}

func TestParseDeclarationEmptyPlugins(t *testing.T) {
	d, err := ParseDeclaration([]byte("apiVersion: golem.udit.ca/v1\nkind: WorkspacePlugins\n"))
	if err != nil || len(d.Plugins) != 0 {
		t.Errorf("no plugins = %v, %v", d, err)
	}
}

func TestParseDeclarationRefuses(t *testing.T) {
	head := "apiVersion: golem.udit.ca/v1\nkind: WorkspacePlugins\n"
	cases := map[string]string{
		"wrong apiVersion":   "apiVersion: v2\nkind: WorkspacePlugins\n",
		"wrong kind":         "apiVersion: golem.udit.ca/v1\nkind: Other\n",
		"unknown key":        head + "extra: 1\n",
		"not yaml":           ":::\n\t-",
		"plugins a list":     head + "plugins: [a]\n",
		"path name":          head + "plugins:\n  ../evil: ^1.0.0\n",
		"upper-case name":    head + "plugins:\n  Semver: ^1.0.0\n",
		"bad range":          head + "plugins:\n  semver: nope\n",
		"bad repo":           head + "plugins:\n  lint:\n    version: ^1.0.0\n    repo: ../x\n",
		"no version":         head + "plugins:\n  lint:\n    repo: acme/x\n",
		"unknown plugin key": head + "plugins:\n  lint:\n    version: ^1.0.0\n    hook: rm\n",
		"nested value":       head + "plugins:\n  lint:\n    version: [1]\n",
		"list value":         head + "plugins:\n  lint: [1]\n",
		"bad repos entry":    head + "repos:\n  - not a repo\n",
		"duplicate plugin":   head + "plugins:\n  a: ^1.0.0\n  a: ^2.0.0\n",
		"duplicate key":      head + "plugins:\n  a:\n    version: ^1.0.0\n    version: ^2.0.0\n",
		"alias plugin key":   head + "plugins:\n  &x a: ^1.0.0\n  *x : ^2.0.0\n",
		"alias field key":    head + "plugins:\n  a:\n    &k version: ^1.0.0\n    *k : ^2.0.0\n",
		"structured key":     head + "plugins:\n  ? [a]\n  : ^1.0.0\n",
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := ParseDeclaration([]byte(body)); !errors.Is(err, ErrInvalidDeclaration) {
				t.Errorf("ParseDeclaration = %v, want ErrInvalidDeclaration", err)
			}
		})
	}
}

func TestParseDeclarationNameIsInvalidName(t *testing.T) {
	_, err := ParseDeclaration([]byte("apiVersion: golem.udit.ca/v1\nkind: WorkspacePlugins\nplugins:\n  ../x: ^1.0.0\n"))
	if !errors.Is(err, store.ErrInvalidName) {
		t.Errorf("err = %v, want store.ErrInvalidName", err)
	}
}

func TestReadDeclaration(t *testing.T) {
	w := Workspace{Root: t.TempDir()}
	if _, err := ReadDeclaration(w); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("missing = %v", err)
	}
	writeFile(t, w.DeclarationPath(), "kind: nope\n")
	if _, err := ReadDeclaration(w); !errors.Is(err, ErrInvalidDeclaration) || !strings.Contains(err.Error(), w.DeclarationPath()) {
		t.Errorf("invalid = %v", err)
	}
	writeFile(t, w.DeclarationPath(), testDecl)
	if d, err := ReadDeclaration(w); err != nil || len(d.Plugins) != 3 {
		t.Errorf("valid = %v, %v", d, err)
	}
}
