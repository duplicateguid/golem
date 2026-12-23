package stats

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/duplicateguid/golem/projects/golem/internal/live"
)

func TestRemoteID(t *testing.T) {
	tests := []struct{ name, remote, want string }{
		{"https", "https://github.com/acme/shop.git", "github.com/acme/shop"},
		{"credentials are dropped", "https://me:s3cret@github.com/acme/shop", "github.com/acme/shop"},
		{"ssh url with port", "ssh://git@git.acme.io:2222/team/shop.git", "git.acme.io/team/shop"},
		{"short ssh", "git@github.com:Acme/Shop.git", "github.com/acme/shop"},
		{"short ssh without user", "github.com:acme/shop", "github.com/acme/shop"},
		{"nested groups", "https://gitlab.com/a/b/c.git", "gitlab.com/a/b/c"},
		{"local directory", "/srv/git/shop.git", ""},
		{"file url", "file:///srv/git/shop.git", ""},
		{"windows directory", `C:\git\shop`, ""},
		{"none", "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := remoteID(tt.remote); got != tt.want {
				t.Errorf("remoteID(%q) = %q, want %q", tt.remote, got, tt.want)
			}
		})
	}
}

func TestFileName(t *testing.T) {
	if got, want := fileName("github.com/acme/my_shop"), "github.com_acme_my__shop.jsonl"; got != want {
		t.Errorf("fileName = %q, want %q", got, want)
	}
	long := "/" + strings.Repeat("deep/", 80)
	a, b := fileName(long+"a"), fileName(long+"b")
	if a == b || len(a) > 200 {
		t.Errorf("long names must stay short and differ: %q, %q", a, b)
	}
}

func git(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func TestRepoID(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if got := RepoID(dir); got != dir {
		t.Errorf("outside git: %q, want %q", got, dir)
	}
	git(t, dir, "init", "-q")
	sub := filepath.Join(dir, "sub")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := RepoID(sub); got != dir {
		t.Errorf("without a remote: %q, want the top directory %q", got, dir)
	}
	git(t, dir, "remote", "add", "origin", "git@github.com:acme/shop.git")
	other := filepath.Join(dir, "sub", "again")
	if err := os.Mkdir(other, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := RepoID(other); got != "github.com/acme/shop" {
		t.Errorf("with a remote: %q", got)
	}
}

func run(repo string, at int, seconds float64, result string, items ...string) Run {
	step := Step{Name: "Build container images", Seconds: seconds, Result: result}
	for _, name := range items {
		step.Items = append(step.Items, Item{Kind: "image", Name: name, Result: result})
	}
	return Run{Schema: Schema, Repo: repo, At: time.Unix(int64(at), 0), Command: "build", Result: result, Seconds: seconds, Steps: []Step{step}}
}

func mustAppend(t *testing.T, dir string, runs ...Run) {
	t.Helper()
	for _, r := range runs {
		if err := Append(dir, r); err != nil {
			t.Fatal(err)
		}
	}
}

// load returns the runs saved for a repository.
func load(dir, repo string) ([]Run, error) {
	return readFile(filepath.Join(dir, fileName(repo)), 0)
}

func TestAppendAndLoad(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "stats")
	mustAppend(t, dir, run("h/a", 1, 5, Passed), run("h/b", 2, 6, Failed), run("h/a", 3, 7, Passed))

	a, err := load(dir, "h/a")
	if err != nil || len(a) != 2 || a[1].Seconds != 7 {
		t.Fatalf("Load = %+v, %v", a, err)
	}
	none, err := load(dir, "h/none")
	if err != nil || len(none) != 0 {
		t.Fatalf("a repository without runs: %+v, %v", none, err)
	}
	info, err := os.Stat(filepath.Join(dir, fileName("h/a")))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("the file must be private: %v, %v", info, err)
	}
}

func TestLoadSkipsLinesItCannotRead(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, fileName("h/a"))
	if err := os.WriteFile(path, []byte("{\"schema\":99,\"repo\":\"h/a\"}\nnonsense\n{\"schema\":1,\"rep"), 0o600); err != nil {
		t.Fatal(err)
	}
	mustAppend(t, dir, run("h/a", 1, 5, Passed))
	runs, err := load(dir, "h/a")
	if err != nil || len(runs) != 1 || runs[0].Seconds != 5 {
		t.Fatalf("a line after a broken one must survive: %+v, %v", runs, err)
	}
}

func TestUsual(t *testing.T) {
	dir, work := t.TempDir(), t.TempDir()
	repo := RepoID(work)
	mustAppend(t, dir,
		run(repo, 1, 900, Passed, "api", "web"), // older than the last five
		run(repo, 2, 10, Passed, "api", "web"),
		run(repo, 3, 11, Passed, "web", "api"),
		run(repo, 4, 500, Passed, "api", "web"), // one odd run
		run(repo, 5, 12, Passed, "api", "web"),
		run(repo, 6, 1, Failed, "api", "web"),
		run(repo, 7, 13, Passed, "api", "web"),
		run(repo, 8, 4, Passed, "api"),
	)
	h := NewHistory(dir, work, "build", "1.0.0")
	tests := []struct {
		name  string
		step  string
		items []string
		want  time.Duration
		known bool
	}{
		{"median of the last five that passed", "Build container images", []string{"web", "api"}, 12 * time.Second, true},
		{"one item is timed on its own", "Build container images", []string{"api"}, 4 * time.Second, true},
		{"other items are unknown", "Build container images", []string{"api", "new"}, 0, false},
		{"another step is unknown", "Build projects", nil, 0, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, known := h.Usual(tt.step, tt.items)
			if got != tt.want || known != tt.known {
				t.Errorf("Usual = %v, %v, want %v, %v", got, known, tt.want, tt.known)
			}
		})
	}
}

func TestUsualReadsOnlyTheEndOfALongFile(t *testing.T) {
	dir, work := t.TempDir(), t.TempDir()
	repo := RepoID(work)
	filler := strings.Repeat("x", recentBytes+10)
	mustAppend(t, dir, run(repo, 1, 5, Passed, "old"))
	mustAppend(t, dir, run(repo, 2, 5, Passed, filler))
	mustAppend(t, dir, run(repo, 3, 5, Passed, "new"))
	h := NewHistory(dir, work, "build", "")
	if _, known := h.Usual("Build container images", []string{"old"}); known {
		t.Error("the start of a long file must not be read")
	}
	if _, known := h.Usual("Build container images", []string{"new"}); !known {
		t.Error("the last run must be read")
	}
}

func TestSave(t *testing.T) {
	dir, work := filepath.Join(t.TempDir(), "stats"), t.TempDir()
	h := NewHistory(dir, work, "build", "1.4.0")
	prepared := false
	h.Prepare = func() error { prepared = true; return nil }
	h.Save(live.Record{
		Started: time.Date(2026, 1, 2, 3, 4, 5, 6, time.UTC), Took: 1234 * time.Millisecond, Status: live.Failed,
		Steps: []live.StepRecord{{Name: "Build projects", Took: time.Second, Status: live.Failed, Items: []live.ItemRecord{
			{Kind: live.KindProject, Name: "api", Took: time.Second, Status: live.Failed},
			{Kind: live.KindProject, Name: "web", Took: time.Second, Status: live.Skipped},
		}}},
	})
	runs, err := load(dir, RepoID(work))
	if err != nil || len(runs) != 1 || !prepared {
		t.Fatalf("Load = %+v, %v, prepared %v", runs, err, prepared)
	}
	r := runs[0]
	if r.Command != "build" || r.Gol != "1.4.0" || r.Source != SourceLocal || r.Result != Failed || r.Seconds != 1.23 {
		t.Errorf("run = %+v", r)
	}
	if items := r.Steps[0].Items; items[0].Result != Failed || items[1].Result != Stopped || items[1].Kind != "project" {
		t.Errorf("items = %+v", items)
	}
}
