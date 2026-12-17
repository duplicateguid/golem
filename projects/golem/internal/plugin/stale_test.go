package plugin

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/duplicateguid/golem/projects/golem/internal/plugin/index"
)

const (
	staleRepo  = "acme/tools"
	beforeText = "the data is from before the upgrade"
)

// stubIndexEnv reads the index of a temp config directory that lists
// staleRepo, and returns that directory and what the index code writes to
// stderr.
func stubIndexEnv(t *testing.T) (string, *bytes.Buffer) {
	t.Helper()
	dir := t.TempDir()
	if _, err := index.AddUserRepo(dir, staleRepo); err != nil {
		t.Fatalf("adding the repo: %v", err)
	}
	var stderr bytes.Buffer
	origDir, origErr := indexConfigDirFn, indexStderr
	indexConfigDirFn, indexStderr = func() string { return dir }, &stderr
	t.Cleanup(func() { indexConfigDirFn, indexStderr = origDir, origErr })
	return dir, &stderr
}

// writeOldCache puts a cache entry of staleRepo that another gol fetched and
// the last refresh could not replace.
func writeOldCache(t *testing.T, dir string) {
	t.Helper()
	setCLIVersion(t, "1.5.0")
	stamp := time.Now().UTC().Format(time.RFC3339)
	data, err := json.Marshal(index.CachedRepo{
		Schema: index.CacheSchema, Repo: staleRepo, Track: index.TrackCore, Status: index.StatusError,
		GolVersion: "1.4.0", FetchedAt: stamp, LastAttemptAt: stamp,
	})
	if err != nil {
		t.Fatal(err)
	}
	cacheDir := index.OpenCache(dir).Dir()
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cacheDir, "acme__tools.json"), data, 0o644); err != nil {
		t.Fatal(err)
	}
}

// stubRepoRefresh records the repos refreshed and fails each with err.
func stubRepoRefresh(t *testing.T, err error) *[]string {
	t.Helper()
	var refreshed []string
	orig := refreshRepoFn
	refreshRepoFn = func(_ *index.Index, _ *index.Cache, repo string) []index.RefreshResult {
		refreshed = append(refreshed, repo)
		return []index.RefreshResult{{Repo: repo, Err: err}}
	}
	t.Cleanup(func() { refreshRepoFn = orig })
	return &refreshed
}

func TestRefreshResolved(t *testing.T) {
	tests := []struct {
		name    string
		repo    string
		err     error
		old     bool
		calls   []string
		wantOut []string
	}{
		{name: "not indexed", repo: "org/direct"},
		{name: "refreshed", repo: staleRepo, calls: []string{staleRepo}},
		{
			name: "failed", repo: staleRepo, err: errors.New("HTTP 500\x1b[2J"), old: true,
			calls:   []string{staleRepo},
			wantOut: []string{"could not refresh the plugin cache of " + staleRepo + ": HTTP 500[2J", beforeText},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir, stderr := stubIndexEnv(t)
			if tt.old {
				writeOldCache(t, dir)
			}
			calls := stubRepoRefresh(t, tt.err)
			ix, c := LoadIndex()

			refreshResolved(ix, c, tt.repo)

			if !slices.Equal(*calls, tt.calls) {
				t.Errorf("refreshed %v, want %v", *calls, tt.calls)
			}
			assertWarnings(t, stderr.String(), tt.wantOut)
		})
	}
}

// assertWarnings asserts stderr holds every one of wants, and nothing when
// there are none.
func assertWarnings(t *testing.T, stderr string, wants []string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(stderr, want) {
			t.Errorf("stderr = %q, want %q", stderr, want)
		}
	}
	if len(wants) == 0 && stderr != "" {
		t.Errorf("stderr = %q, want nothing", stderr)
	}
}

func TestLoadIndexWithErrors(t *testing.T) {
	dir, _ := stubIndexEnv(t)
	if _, _, errs := LoadIndexWithErrors(); len(errs) != 0 {
		t.Fatalf("errors = %v", errs)
	}
	if err := os.WriteFile(filepath.Join(dir, index.UserFileName), []byte("nonsense: ["), 0o644); err != nil {
		t.Fatal(err)
	}
	ix, c, errs := LoadIndexWithErrors()
	if ix == nil || c == nil || len(errs) != 1 || errs[0].Layer != index.LayerUser {
		t.Errorf("errors = %v", errs)
	}
}

// Naming a repo keeps the installed copy's record only when it is that repo,
// and brings its cache up to date.
func TestResolveExplicit(t *testing.T) {
	tests := []struct {
		name         string
		installed    string // repo the installed copy records
		wantRecorded string
	}{
		{name: "nothing installed"},
		{name: "same repo", installed: staleRepo, wantRecorded: staleRepo},
		{name: "another repo", installed: "duplicateguid/golem"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stubIndexEnv(t)
			calls := stubRepoRefresh(t, nil)
			pluginDir := t.TempDir()
			if tt.installed != "" {
				writeReleaseManifest(t, filepath.Join(pluginDir, "lint"), "lint", tt.installed)
			}

			p, ok, err := resolveExplicit("lint", staleRepo, pluginDir)

			if err != nil || !ok {
				t.Fatalf("resolveExplicit() = %v, %v", ok, err)
			}
			assertExplicit(t, p, tt.wantRecorded, *calls)
		})
	}
}

func assertExplicit(t *testing.T, p *indexedPlugin, recorded string, refreshed []string) {
	t.Helper()
	if p.entry.Repo != staleRepo || p.recorded != recorded {
		t.Errorf("repo %q, recorded %q; want %q", p.entry.Repo, p.recorded, recorded)
	}
	if !slices.Equal(refreshed, []string{staleRepo}) {
		t.Errorf("refreshed %v", refreshed)
	}
}

func writeReleaseManifest(t *testing.T, dir, name, repo string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeSourceManifest(t, dir, name, "1.0.0", "")
	path := filepath.Join(dir, ManifestFileName)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	data = append(data, "source:\n  type: release\n  url: https://github.com/"+repo+".git\n"...)
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
}
