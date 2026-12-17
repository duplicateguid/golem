package plugin

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/duplicateguid/golem/projects/golem/internal/cmdutil"
	"github.com/duplicateguid/golem/projects/golem/internal/plugin/index"
	"github.com/spf13/cobra"
)

func readUserLayer(t *testing.T, e testEnv) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(e.dir, index.UserFileName))
	if errors.Is(err, os.ErrNotExist) {
		return ""
	}
	if err != nil {
		t.Fatalf("reading the user layer: %v", err)
	}
	return string(data)
}

func TestRepoAdd(t *testing.T) {
	refused := errors.New("gh: HTTP 404\x1b[2J")
	tests := []struct {
		name      string
		args      []string
		listed    []string // repos already added
		refresh   error
		wantOut   string
		wantExit  int
		wantCalls int
		wantAdded bool
	}{
		{name: "new repo", args: []string{extrasRepo}, wantOut: "✓ Added " + extrasRepo, wantCalls: 1,
			wantAdded: true},
		{name: "no refresh", args: []string{extrasRepo, "--no-refresh"}, wantOut: "it offers: -", wantAdded: true},
		{name: "already added", args: []string{extrasRepo}, listed: []string{extrasRepo},
			wantOut: "already in the plugin index", wantAdded: true},
		{name: "built in", args: []string{coreRepo}, wantOut: "already in the plugin index"},
		{name: "refresh fails", args: []string{extrasRepo}, refresh: refused, wantOut: "✓ Added",
			wantExit: cmdutil.ExitPartial, wantCalls: 1, wantAdded: true},
		{name: "invalid", args: []string{"not-a-repo"}, wantExit: cmdutil.ExitFailure},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newTestEnv(t)
			if len(tt.listed) > 0 {
				e.addRepos(t, tt.listed...)
			}
			calls := stubRefresh(t, index.RefreshResult{Repo: extrasRepo, Err: tt.refresh})

			stdout, _, err := runPlugin(t, "", append([]string{"repo", "add"}, tt.args...)...)

			assertExit(t, err, tt.wantExit)
			assertContains(t, stdout, tt.wantOut)
			if len(*calls) != tt.wantCalls {
				t.Errorf("refreshes = %v, want %d", *calls, tt.wantCalls)
			}
			if got := strings.Contains(readUserLayer(t, e), extrasRepo); got != tt.wantAdded {
				t.Errorf("listed = %v, want %v", got, tt.wantAdded)
			}
			assertPrintable(t, err)
		})
	}
}

// assertPrintable asserts an error's text cannot drive the terminal.
func assertPrintable(t *testing.T, err error) {
	t.Helper()
	if err != nil && strings.ContainsRune(err.Error(), 0x1b) {
		t.Errorf("error holds control characters: %q", err)
	}
}

func TestRepoAddJSON(t *testing.T) {
	tests := []struct {
		name        string
		repo        string
		refresh     error
		wantCode    string
		wantPresent bool
	}{
		{name: "refresh fails", repo: extrasRepo, refresh: errTest, wantCode: codeRefreshFailed},
		{name: "built in", repo: coreRepo, wantPresent: true},
		{name: "invalid", repo: "nope", wantCode: codeInvalidRepo},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			newTestEnv(t)
			stubRefresh(t, index.RefreshResult{Repo: tt.repo, Err: tt.refresh})

			stdout, _, err := runPlugin(t, "", "repo", "add", tt.repo, "--json")

			if (err != nil) != (tt.wantCode != "") {
				t.Fatalf("err = %v", err)
			}
			doc := decode[repoAddDoc](t, stdout)
			if tt.wantCode != "" && (doc.Error == nil || doc.Error.Code != tt.wantCode) {
				t.Errorf("error = %+v, want code %q", doc.Error, tt.wantCode)
			}
			if doc.AlreadyPresent != tt.wantPresent {
				t.Errorf("alreadyPresent = %v, want %v", doc.AlreadyPresent, tt.wantPresent)
			}
		})
	}
}

// A repo that was never fetched says so.
func TestRepoAddJSON_NoRefresh(t *testing.T) {
	newTestEnv(t)
	stdout, _, err := runPlugin(t, "", "repo", "add", extrasRepo, "--no-refresh", "--json")
	if err != nil {
		t.Fatalf("repo add: %v", err)
	}
	doc := decode[repoAddDoc](t, stdout)
	want := repoCacheDoc{Status: cacheNone, Stale: true}
	if doc.Repo.Cache != want || doc.Repo.Hooks != hookConsentAsk || !doc.Repo.Removable ||
		doc.Repo.Track != string(index.TrackOwn) || doc.Repo.Plugins == nil {
		t.Errorf("repo = %+v", doc.Repo)
	}
}

func TestRepoAdd_UnwritableLayer(t *testing.T) {
	e := newTestEnv(t)
	writeTestFile(t, filepath.Join(e.dir, index.UserFileName), "repos: not-a-list\n")
	if _, _, err := runPlugin(t, "", "repo", "add", extrasRepo); err == nil {
		t.Error("adding to a malformed user layer succeeded")
	}
}

func TestRepoRemove(t *testing.T) {
	tests := []struct {
		name     string
		repo     string
		wantCode string
		wantText string
	}{
		{name: "added", repo: extrasRepo, wantText: "These stay installed and keep updating from it: " + notesPlugin},
		{name: "other casing", repo: "ACME/Golem-Extras", wantText: "✓ Removed " + extrasRepo},
		{name: "built in", repo: coreRepo, wantCode: codeBuiltinRepo},
		{name: "not added", repo: otherRepo, wantCode: codeUnknownRepo},
		{name: "invalid", repo: "nope", wantCode: codeInvalidRepo},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newTestEnv(t)
			e.addRepos(t, extrasRepo)
			e.cache(t, cached(extrasRepo, index.TrackOwn, offering(notesPlugin)))
			e.install(t, notesPlugin, manifestText(notesPlugin, "0.2.0", releaseSourceText(extrasRepo, "v0.2.0")))

			stdout, _, err := runPlugin(t, "", "repo", "remove", tt.repo)

			if tt.wantCode != "" {
				assertRemoveRefused(t, tt.repo, tt.wantCode, err)
				return
			}
			if err != nil {
				t.Fatalf("repo remove: %v", err)
			}
			assertContains(t, stdout, tt.wantText)
			assertRepoGone(t, e)
		})
	}
}

// assertRemoveRefused checks a refused removal in text and in JSON.
func assertRemoveRefused(t *testing.T, repo, code string, err error) {
	t.Helper()
	if err == nil || errorCode(err) != code {
		t.Fatalf("err = %v, want code %q", err, code)
	}
	jsonOut, _, _ := runPlugin(t, "", "repo", "remove", repo, "--json")
	if doc := decode[failureDoc](t, jsonOut); doc.Error == nil || doc.Error.Code != code {
		t.Errorf("document = %+v", doc)
	}
}

// assertRepoGone checks that neither the user layer nor the cache keeps the
// added repo.
func assertRepoGone(t *testing.T, e testEnv) {
	t.Helper()
	if strings.Contains(readUserLayer(t, e), extrasRepo) {
		t.Error("the repo is still listed")
	}
	if _, ok := index.OpenCache(e.dir).Repo(extrasRepo); ok {
		t.Error("the repo's cache was kept")
	}
}

func TestRepoRemove_UnreadableStore(t *testing.T) {
	e := newTestEnv(t)
	e.addRepos(t, extrasRepo)
	writeTestFile(t, filepath.Join(e.dir, "plugins"), "not a directory")
	if _, _, err := runPlugin(t, "", "repo", "remove", extrasRepo); err == nil {
		t.Fatal("removal without knowing what is installed succeeded")
	}
	if !strings.Contains(readUserLayer(t, e), extrasRepo) {
		t.Error("the repo was removed by a failed command")
	}
}

func TestRepoCompletions(t *testing.T) {
	e := newTestEnv(t)
	e.addRepos(t, extrasRepo)
	added, directive := completeAddedRepos(nil, nil, "")
	if !slices.Equal(added, []string{extrasRepo}) || directive != cobra.ShellCompDirectiveNoFileComp {
		t.Errorf("completeAddedRepos() = %v, %v", added, directive)
	}
	all, _ := completeRepos(nil, nil, "")
	if !slices.Contains(all, coreRepo) || !slices.Contains(all, extrasRepo) {
		t.Errorf("completeRepos() = %v", all)
	}
}

func TestRepoListText(t *testing.T) {
	seedContractEnv(t)
	stdout, _, err := runPlugin(t, "", "repo", "list")
	if err != nil {
		t.Fatalf("repo list: %v", err)
	}
	assertContains(t, stdout,
		"REPO", "REFRESHED", coreRepo, extrasRepo, lintPlugin+", "+notesPlugin, "(last refresh failed)", "never")
}

func TestRepoList_BrokenUserLayer(t *testing.T) {
	e := newTestEnv(t)
	writeTestFile(t, filepath.Join(e.dir, index.UserFileName), "repos: not-a-list\n")
	stdout, _, err := runPlugin(t, "", "repo", "list")
	if err != nil {
		t.Fatalf("repo list: %v", err)
	}
	if !strings.Contains(stdout, "plugin index user layer") {
		t.Errorf("stdout does not name the broken layer:\n%s", stdout)
	}
}

func TestLayerDocs(t *testing.T) {
	serial := 3
	tests := []struct {
		name      string
		manager   string
		errs      []index.LayerError
		wantNames []string
		wantError string // layer with an error
	}{
		{name: "no manager", wantNames: []string{"seed", "user"}},
		{name: "manager file", manager: "/m/index.yaml", wantNames: []string{"seed", "manager", "user"}},
		{
			name:      "broken manager",
			errs:      []index.LayerError{{Layer: index.LayerManager, Path: "/m/index.yaml", Err: errTest}},
			wantNames: []string{"seed", "manager", "user"}, wantError: "manager",
		},
		{
			name:      "broken user",
			errs:      []index.LayerError{{Layer: index.LayerUser, Path: "/u", Err: errTest}},
			wantNames: []string{"seed", "user"}, wantError: "user",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := catalog{ix: &index.Index{ManagerSerial: &serial}, layerErrs: tt.errs}
			var names []string
			for _, l := range layerDocs("/cfg", tt.manager, c) {
				names = append(names, l.Layer)
				assertLayer(t, l, tt.wantError, serial)
			}
			if !slices.Equal(names, tt.wantNames) {
				t.Errorf("layers = %v, want %v", names, tt.wantNames)
			}
		})
	}
}

// assertLayer checks one layer: broken is the layer that has an error, and
// serial the manager layer's.
func assertLayer(t *testing.T, l layerDoc, broken string, serial int) {
	t.Helper()
	if (l.Status == refreshError) != (l.Layer == broken) {
		t.Errorf("layer %+v, want the error on %q", l, broken)
	}
	if l.Layer == "manager" && (l.Path != "/m/index.yaml" || *l.Serial != serial) {
		t.Errorf("manager layer = %+v", l)
	}
}

func TestRefreshed(t *testing.T) {
	const at, shown = "2026-12-17T09:12:44Z", "2026-12-17 09:12Z"
	tests := []struct {
		cache repoCacheDoc
		want  string
	}{
		{cache: repoCacheDoc{Stale: true}, want: "never"},
		{cache: repoCacheDoc{FetchedAt: at}, want: shown},
		{cache: repoCacheDoc{FetchedAt: at, Stale: true}, want: shown + " (stale)"},
		{cache: repoCacheDoc{Status: index.StatusError, Stale: true}, want: "never (last refresh failed)"},
	}
	for _, tt := range tests {
		if got := refreshed(tt.cache); got != tt.want {
			t.Errorf("refreshed(%+v) = %q, want %q", tt.cache, got, tt.want)
		}
	}
}

func TestRepoRefresh(t *testing.T) {
	okCore := index.RefreshResult{Repo: coreRepo}
	skipped := index.RefreshResult{Repo: extrasRepo, Skipped: true}
	broken := index.RefreshResult{Repo: pluginsRepo, Err: errors.New("HTTP 403\x1b[0m")}
	noGH := func(repo string) index.RefreshResult {
		return index.RefreshResult{Repo: repo, Err: index.ErrGHMissing}
	}
	tests := []struct {
		name     string
		results  []index.RefreshResult
		wantExit int
		wantOut  []string
		notOut   string
		wantErr  string
	}{
		{name: "all ok", results: []index.RefreshResult{okCore, skipped},
			wantOut: []string{"✓ " + coreRepo + ": 1 plugins", "⊘ " + extrasRepo}},
		{name: "partial", results: []index.RefreshResult{okCore, broken}, wantExit: cmdutil.ExitPartial,
			wantOut: []string{"✗ " + pluginsRepo + ": HTTP 403[0m"}},
		{name: "all failed", results: []index.RefreshResult{broken}, wantExit: cmdutil.ExitFailure},
		{name: "no gh", results: []index.RefreshResult{noGH(coreRepo), noGH(pluginsRepo)},
			wantExit: cmdutil.ExitFailure, notOut: "✗", wantErr: index.ErrGHMissing.Error()},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newTestEnv(t)
			e.cache(t, cached(coreRepo, index.TrackCore, offering(clusterPlugin)))
			stubRefresh(t, tt.results...)

			stdout, stderr, err := runPlugin(t, "", "repo", "refresh")

			assertExit(t, err, tt.wantExit)
			assertContains(t, stdout, tt.wantOut...)
			if tt.notOut != "" && strings.Contains(stdout, tt.notOut) {
				t.Errorf("stdout = %q, want no %q", stdout, tt.notOut)
			}
			if tt.wantErr != "" && strings.Count(stderr, tt.wantErr) != 1 {
				t.Errorf("stderr = %q, want %q once", stderr, tt.wantErr)
			}
		})
	}
}

// Data another gol fetched, kept by a failed refresh, is said to be so.
func TestRepoRefresh_BeforeUpgradeWarning(t *testing.T) {
	e := newTestEnv(t)
	old := cached(coreRepo, index.TrackCore, offering(clusterPlugin))
	old.GolVersion, old.Status = "1.4.0", index.StatusError
	old.FetchedAt = time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)
	e.cache(t, old)
	stubRefresh(t, index.RefreshResult{Repo: coreRepo, Err: errTest})

	_, stderr, err := runPlugin(t, "", "repo", "refresh", coreRepo)

	if err == nil || !strings.Contains(stderr, "the data is from before the upgrade") {
		t.Errorf("err = %v, stderr = %q", err, stderr)
	}
}

func TestPrintReposWriteError(t *testing.T) {
	if err := printRepos(brokenWriter{}, nil, nil); err == nil {
		t.Error("a failed write was not reported")
	}
	var out bytes.Buffer
	if err := printRepos(&out, nil, nil); err != nil || !strings.HasPrefix(out.String(), "REPO") {
		t.Errorf("printRepos() = %q, %v", out.String(), err)
	}
}

func TestCommandContext(t *testing.T) {
	if commandContext(&cobra.Command{}) == nil {
		t.Error("no context")
	}
}
