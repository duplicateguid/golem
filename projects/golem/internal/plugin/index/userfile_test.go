package index

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const (
	userHead  = "apiVersion: " + APIVersion + "\nkind: " + Kind + "\n"
	addedRepo = "acme/tools"
)

func listedRepos(t *testing.T, dir string) []string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, UserFileName))
	if err != nil {
		t.Fatalf("reading the user file: %v", err)
	}
	f, err := Parse(data, LayerUser)
	if err != nil {
		t.Fatalf("the written file does not parse: %v\n%s", err, data)
	}
	var repos []string
	for _, r := range f.Repos {
		repos = append(repos, r.Repo)
	}
	return repos
}

func TestAddUserRepo(t *testing.T) {
	tests := []struct {
		name      string
		content   string // "" for no file
		repo      string
		wantAdded bool
		wantRepos []string
		wantKept  string
		wantErr   bool
	}{
		{name: "new file", repo: addedRepo, wantAdded: true, wantRepos: []string{addedRepo},
			wantKept: userFileHeader},
		{name: "no repos key", content: userHead, repo: addedRepo, wantAdded: true,
			wantRepos: []string{addedRepo}},
		{name: "empty value", content: userHead + "repos: # mine\n", repo: addedRepo, wantAdded: true,
			wantRepos: []string{addedRepo}, wantKept: "# mine"},
		{
			name:    "appends keeping comments",
			content: "# keep me\n" + userHead + "repos:\n  # first\n  - repo: acme/first # trailing\n",
			repo:    addedRepo, wantAdded: true, wantRepos: []string{"acme/first", addedRepo},
			wantKept: "# first",
		},
		{name: "already listed", content: userHead + "repos:\n  - repo: Acme/Tools\n", repo: addedRepo,
			wantRepos: []string{"Acme/Tools"}},
		{name: "invalid name", repo: "nope", wantErr: true},
		{name: "malformed file", content: "nonsense: [", repo: addedRepo, wantErr: true},
		{name: "repos is no list", content: userHead + "repos: {}\n", repo: addedRepo, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, UserFileName)
			if tt.content != "" {
				write(t, path, tt.content)
			}

			added, err := AddUserRepo(dir, tt.repo)

			if (err != nil) != tt.wantErr || added != tt.wantAdded {
				t.Fatalf("AddUserRepo() = %v, %v", added, err)
			}
			if tt.wantErr {
				assertUnchanged(t, path, tt.content)
				return
			}
			assertListed(t, dir, tt.wantRepos, tt.wantKept)
		})
	}
}

// assertUnchanged asserts a refused edit left the file as content, "" for no
// file.
func assertUnchanged(t *testing.T, path, content string) {
	t.Helper()
	if got, _ := os.ReadFile(path); string(got) != content {
		t.Errorf("a refused edit changed the file: %q", got)
	}
}

// assertListed asserts the file lists repos and still holds kept.
func assertListed(t *testing.T, dir string, repos []string, kept string) {
	t.Helper()
	if got := listedRepos(t, dir); !slices.Equal(got, repos) {
		t.Errorf("repos = %v, want %v", got, repos)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, UserFileName)); !strings.Contains(string(got), kept) {
		t.Errorf("file lacks %q:\n%s", kept, got)
	}
}

func TestRemoveUserRepo(t *testing.T) {
	const listed = userHead + "repos:\n  - repo: acme/first\n  - repo: Acme/Tools\n"
	tests := []struct {
		name        string
		repo        string
		wantRemoved bool
		wantRepos   []string
		wantErr     bool
	}{
		{name: "listed in another casing", repo: addedRepo, wantRemoved: true, wantRepos: []string{"acme/first"}},
		{name: "not listed", repo: "acme/other", wantRepos: []string{"acme/first", "Acme/Tools"}},
		{name: "invalid name", repo: "nope", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			write(t, filepath.Join(dir, UserFileName), listed)

			removed, err := RemoveUserRepo(dir, tt.repo)

			if (err != nil) != tt.wantErr || removed != tt.wantRemoved {
				t.Fatalf("RemoveUserRepo() = %v, %v", removed, err)
			}
			if !tt.wantErr && !slices.Equal(listedRepos(t, dir), tt.wantRepos) {
				t.Errorf("repos = %v, want %v", listedRepos(t, dir), tt.wantRepos)
			}
		})
	}
}

// A symlinked user file is rewritten through the link.
func TestAddUserRepo_Symlink(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(t.TempDir(), "dotfiles.yaml")
	write(t, target, userHead+"repos: []\n")
	link := filepath.Join(dir, UserFileName)
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("no symlinks: %v", err)
	}
	if _, err := AddUserRepo(dir, addedRepo); err != nil {
		t.Fatalf("AddUserRepo: %v", err)
	}
	if info, err := os.Lstat(link); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Errorf("the link was replaced: %v", err)
	}
	data, err := os.ReadFile(target)
	if err != nil || !strings.Contains(string(data), "  - repo: "+addedRepo) {
		t.Errorf("target = %q, %v", data, err)
	}
}

func TestUserRepo_UnreadableFile(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, UserFileName), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := AddUserRepo(dir, addedRepo); err == nil {
		t.Error("a directory in the file's place was edited")
	}
	blocked := filepath.Join(t.TempDir(), "file")
	write(t, blocked, "x")
	if _, err := AddUserRepo(blocked, addedRepo); err == nil {
		t.Error("an edit without a lock succeeded")
	}
}

func TestCacheRemove(t *testing.T) {
	c := newTestCache(t)
	if err := c.write(&CachedRepo{Schema: CacheSchema, Repo: addedRepo}); err != nil {
		t.Fatalf("write: %v", err)
	}
	for i := range 2 { // no entry is not an error
		if err := c.Remove(addedRepo); err != nil {
			t.Fatalf("Remove() #%d: %v", i, err)
		}
	}
	if _, ok := c.Repo(addedRepo); ok {
		t.Error("the entry was kept")
	}
	if err := c.Remove("../up"); err == nil {
		t.Error("an invalid name was accepted")
	}
}

func TestOfferingAndCleanLine(t *testing.T) {
	dir := t.TempDir()
	if _, err := AddUserRepo(dir, addedRepo); err != nil {
		t.Fatal(err)
	}
	ix, errs := Load(dir, "")
	if len(errs) != 0 {
		t.Fatalf("errors = %v", errs)
	}
	offers := func(repo string) ([]string, bool) {
		if repo == addedRepo {
			return []string{"plugin-manager"}, true
		}
		return nil, false
	}
	var repos []string
	for _, e := range ix.Offering("plugin-manager", offers) {
		repos = append(repos, e.Repo)
	}
	if !slices.Equal(repos, []string{"duplicateguid/golem", addedRepo}) {
		t.Errorf("Offering() = %v", repos)
	}
	if got := CleanLine("a\x1b[2J\nsecond line"); got != "a[2J" {
		t.Errorf("CleanLine() = %q", got)
	}
}
