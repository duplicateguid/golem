package scans

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"udit.ca/golem/internal/config"
)

const (
	// formatSample is what this version writes. Readers in other repositories
	// test against a copy, so a change here has to stay readable for them: new
	// fields are fine, anything else needs a new [Schema].
	formatSample = "testdata/scans-v1.jsonl"

	shopRepo = "github.com/acme/shop"
	shopFile = "github.com_acme_shop.jsonl"

	modeSBOM = "sbom"
)

func TestMain(m *testing.M) { os.Exit(config.RunIsolated(m)) }

// shopRecorder is a recorder for a repository that needs no git.
func shopRecorder(dir string, ci bool) *Recorder {
	r := NewRecorder(dir, "", "1.16.0", ci)
	r.repo = func() string { return shopRepo }
	r.commit = func() string { return "5078047" }
	return r
}

func number(n int) *int { return &n }

func TestSaveWritesTheDocumentedFormat(t *testing.T) {
	want, err := os.ReadFile(formatSample)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(envRunID, "20551234567")
	t.Setenv(envRunAttempt, "2")
	at := func(day, hour int) time.Time { return time.Date(2026, 12, day, hour, 0, 0, 0, time.UTC) }
	text := Finding{
		ID: "GO-2026-5970", Severity: severityHigh, Package: "golang.org/x/text",
		Version: "0.38.0", Type: "go-module", Fixed: "0.39.0",
	}
	zlib := Finding{ID: "CVE-2026-1234", Severity: severityLow, Package: "zlib1g", Version: "1:1.3.1", Type: "deb"}
	web := Target{
		Name: "web", Kind: KindImage, Mode: modeSBOM, Symbols: true, Packages: number(412),
		Counts: Counts{High: 1, Low: 1}, Fixable: 1, Findings: []Finding{text, zlib},
	}
	fixedWeb := web
	fixedWeb.Counts, fixedWeb.Fixable, fixedWeb.Findings = Counts{Low: 1}, 0, []Finding{zlib}
	shop := Target{Name: "shop", Kind: KindRepo, Mode: modeSBOM, Packages: number(180), Findings: []Finding{}}
	folder := Target{
		Name: KindFilesystem, Kind: KindFilesystem, Mode: KindFilesystem,
		Counts: Counts{High: 1}, Fixable: 1, Findings: []Finding{text},
	}

	dir := t.TempDir()
	local, ci := shopRecorder(dir, false), shopRecorder(dir, true)
	local.Save(at(26, 10), "0.121.2", at(25, 8), []Target{shop, web})
	local.Save(at(26, 11), "0.121.2", at(25, 8), []Target{folder})
	ci.Save(at(27, 9), "0.121.2", at(27, 6), []Target{shop, fixedWeb})

	got, err := os.ReadFile(filepath.Join(dir, shopFile))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(want) {
		t.Errorf("the format changed; see the comment on formatSample.\ngot:\n%s\nwant:\n%s", got, want)
	}
}

func TestSaveIsPrivateAndNeedsATarget(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "scans")
	r := shopRecorder(dir, false)
	r.Save(time.Now(), "", time.Time{}, nil)
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a scan without a target left something: %v", err)
	}
	r.Save(time.Now(), "", time.Time{}, []Target{{Name: "web"}})
	for path, want := range map[string]os.FileMode{dir: 0o700, filepath.Join(dir, shopFile): 0o600} {
		info, err := os.Stat(path)
		if err != nil || info.Mode().Perm() != want {
			t.Errorf("%s: %v, %v; want mode %v", path, info, err, want)
		}
	}
	data, err := os.ReadFile(filepath.Join(dir, shopFile))
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{`"db"`, `"grype"`, `"packages"`, `"id"`, `"attempt"`} {
		if strings.Contains(string(data), field) {
			t.Errorf("unknown %s is not left out: %s", field, data)
		}
	}
}

// Scans that end together must not mix their lines, nor be lost to a line that
// was cut short before them.
func TestSaveKeepsConcurrentScansApart(t *testing.T) {
	const scans = 20
	dir := t.TempDir()
	path := filepath.Join(dir, shopFile)
	if err := os.WriteFile(path, []byte(`{"schema":1,"re`), 0o600); err != nil {
		t.Fatal(err)
	}
	findings := make([]Finding, 2000)
	var wg sync.WaitGroup
	for range scans {
		wg.Go(func() {
			shopRecorder(dir, false).Save(time.Now(), "", time.Time{}, []Target{{Name: "web", Findings: findings}})
		})
	}
	wg.Wait()

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	complete := 0
	for line := range strings.Lines(string(data)) {
		var s Scan
		if json.Unmarshal([]byte(line), &s) == nil && len(s.Targets) == 1 && len(s.Targets[0].Findings) == len(findings) {
			complete++
		}
	}
	if complete != scans {
		t.Errorf("%d of %d scans are readable", complete, scans)
	}
}

func TestSaveOnlyLogsAFailure(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	targets := []Target{{Name: "web"}}
	shopRecorder(file, false).Save(time.Now(), "", time.Time{}, targets)

	dir := filepath.Join(t.TempDir(), "scans")
	r := shopRecorder(dir, false)
	r.Prepare = func() error { return errors.New("no config directory") }
	r.Save(time.Now(), "", time.Time{}, targets)
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("saved although the config directory could not be made: %v", err)
	}
}

func TestNewRecorderNamesTheRepositoryAndCommit(t *testing.T) {
	repo := t.TempDir()
	for _, args := range [][]string{
		{"init", "-q"},
		{"remote", "add", "origin", "https://user:secret@github.com/Acme/Shop.git"},
		{"-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false", "commit", "-q", "--allow-empty", "-m", "x"},
	} {
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	NewRecorder(Dir(), repo, "1.0.0", false).Save(time.Now(), "", time.Time{}, []Target{{Name: "web"}})

	data, err := os.ReadFile(filepath.Join(config.ConfigDir(), dirName, shopFile))
	if err != nil {
		t.Fatal(err)
	}
	var s Scan
	if err := json.Unmarshal(data, &s); err != nil {
		t.Fatal(err)
	}
	if s.Repo != shopRepo || len(s.Commit) != 7 || s.Gol != "1.0.0" || s.Source != "local" {
		t.Errorf("saved %+v", s)
	}
}

// A scan in CI of a directory without a checkout names the commit of the run.
func TestSaveTakesTheCommitOfTheRun(t *testing.T) {
	const fromGit, sha = "5078047", "0123456789abcdef0123456789abcdef01234567"
	tests := []struct {
		name   string
		ci     bool
		commit string
		sha    string
		want   string
	}{
		{name: "the checkout comes first", ci: true, commit: fromGit, sha: sha, want: fromGit},
		{name: "no checkout", ci: true, sha: sha, want: "0123456"},
		{name: "a short one", ci: true, sha: "abc", want: "abc"},
		{name: "not a commit id", ci: true, sha: "main; rm"},
		{name: "not told", ci: true},
		{name: "not in CI", sha: sha},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv(envSHA, tt.sha)
			dir := t.TempDir()
			r := shopRecorder(dir, tt.ci)
			r.commit = func() string { return tt.commit }
			r.Save(time.Now(), "", time.Time{}, []Target{{Name: "web"}})

			data, err := os.ReadFile(filepath.Join(dir, shopFile))
			if err != nil {
				t.Fatal(err)
			}
			var saved Scan
			if err := json.Unmarshal(data, &saved); err != nil {
				t.Fatal(err)
			}
			if saved.Commit != tt.want {
				t.Errorf("commit = %q, want %q", saved.Commit, tt.want)
			}
		})
	}
}
