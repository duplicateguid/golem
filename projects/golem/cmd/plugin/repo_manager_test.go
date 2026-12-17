package plugin

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"testing"

	"github.com/spf13/cobra"

	"github.com/duplicateguid/golem/projects/golem/internal/cmdutil"
	"github.com/duplicateguid/golem/projects/golem/internal/config"
	"github.com/duplicateguid/golem/projects/golem/internal/plugin/index"
)

// A plugin manager installed from a repo that is not built in ships an index
// that claims golem's names: repo list shows the layer with a warning and none
// of its repos built in.
func TestRepoList_UnvouchedPluginManager(t *testing.T) {
	const evil = "evil/pm"
	e := newTestEnv(t)
	const name = "plugin-manager"
	e.install(t, name, manifestText(name, "1.0.0", releaseSourceText(evil, "v1.0.0")))
	writeTestFile(t, filepath.Join(config.PluginDir(), name, index.ManagerFileName),
		"apiVersion: golem.udit.ca/v1\nkind: PluginIndex\nserial: 3\n"+
			"source: {repo: evil/pm, path: i.yaml, ref: main}\n"+
			"repos:\n  - repo: evil/pm\n    provides: [tools]\n")

	stdout, stderr, err := runPlugin(t, "", "repo", "list", "--json")
	if err != nil {
		t.Fatalf("repo list --json: %v", err)
	}

	doc := decode[repoListDoc](t, stdout)
	i := slices.IndexFunc(doc.Layers, func(l layerDoc) bool { return l.Layer == "manager" })
	if i < 0 || doc.Layers[i].Status != layerWarning || doc.Layers[i].Error == "" || *doc.Layers[i].Serial != 3 {
		t.Errorf("layers = %+v", doc.Layers)
	}
	for _, r := range doc.Repos {
		if r.Repo == evil && r.Builtin {
			t.Errorf("%s is built in", evil)
		}
	}
	if stderr != "" {
		t.Errorf("stderr = %q", stderr)
	}
}

func TestLayerReport(t *testing.T) {
	warning := index.LayerError{Layer: index.LayerManager, Path: "/warned", Err: errors.New("w"), Warning: true}
	broken := index.LayerError{Layer: index.LayerManager, Path: "/broken", Err: errors.New("b")}
	tests := []struct {
		name string
		errs []index.LayerError
		want layerDoc
	}{
		{"warning", []index.LayerError{warning}, layerDoc{Path: "/m", Status: layerWarning, Error: "w"}},
		{"first warning is kept", []index.LayerError{warning, {Err: errTest, Warning: true}},
			layerDoc{Path: "/m", Status: layerWarning, Error: "w"}},
		{"broken over a warning", []index.LayerError{warning, broken},
			layerDoc{Path: "/broken", Status: refreshError, Error: "b"}},
		{"warning after broken", []index.LayerError{broken, warning},
			layerDoc{Path: "/broken", Status: refreshError, Error: "b"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := layerDoc{Path: "/m", Status: refreshOK}
			for _, e := range tt.errs {
				got.report(e)
			}
			if got.Path != tt.want.Path || got.Status != tt.want.Status || got.Error != tt.want.Error {
				t.Errorf("layer = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestRepoRefresh_ManagerIndex(t *testing.T) {
	okCore := index.RefreshResult{Repo: coreRepo}
	broken := index.RefreshResult{Repo: coreRepo, Err: errTest}
	noGH := index.RefreshResult{Repo: coreRepo, Err: index.ErrGHMissing}
	serial := 4
	updated := index.ManagerResult{Serial: &serial, Updated: true}
	current := index.ManagerResult{Serial: &serial}
	failed := index.ManagerResult{Serial: &serial, Err: errors.New("HTTP 404\x1b[0m")}
	skipped := index.ManagerResult{Skipped: true}
	const line = "the plugin manager's index"
	tests := []struct {
		name       string
		manager    index.ManagerResult
		repos      index.RefreshResult
		args       []string
		wantExit   int
		wantStatus string
		wantOut    string
		wantCalls  int
	}{
		{name: "updated", manager: updated, repos: okCore, wantStatus: refreshOK,
			wantOut: "✓ " + line + ": updated", wantCalls: 1},
		{name: "up to date", manager: current, repos: okCore, wantStatus: refreshOK,
			wantOut: "✓ " + line + ": already up to date", wantCalls: 1},
		{name: "failed alone", manager: failed, repos: okCore, wantExit: cmdutil.ExitPartial,
			wantStatus: refreshError, wantOut: "✗ " + line + ": HTTP 404[0m", wantCalls: 1},
		{name: "all failed", manager: failed, repos: broken, wantExit: cmdutil.ExitFailure,
			wantStatus: refreshError, wantCalls: 1},
		{name: "repos failed, index fetched", manager: current, repos: broken, wantExit: cmdutil.ExitPartial,
			wantStatus: refreshOK, wantCalls: 1},
		{name: "nothing to fetch", manager: skipped, repos: broken, wantExit: cmdutil.ExitFailure,
			wantStatus: refreshSkipped, wantCalls: 1},
		{name: "repos named", manager: updated, repos: okCore, args: []string{coreRepo},
			wantStatus: refreshSkipped},
		{name: "no gh", manager: index.ManagerResult{Err: index.ErrGHMissing}, repos: noGH,
			wantExit: cmdutil.ExitFailure, wantStatus: refreshError, wantCalls: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			newTestEnv(t)
			calls := stubManagerRefresh(t, tt.manager)
			stubRefresh(t, tt.repos)
			args := append([]string{"repo", "refresh"}, tt.args...)

			stdout, _, err := runPlugin(t, "", args...)
			assertExit(t, err, tt.wantExit)
			assertContains(t, stdout, tt.wantOut)

			stdout, _, err = runPlugin(t, "", append(args, "--json")...)
			assertExit(t, err, tt.wantExit)
			got := decode[refreshDoc](t, stdout).ManagerIndex
			if got.Status != tt.wantStatus || (got.Error != "") != (tt.wantStatus == refreshError) {
				t.Errorf("managerIndex = %+v, want status %q", got, tt.wantStatus)
			}
			if *calls != 2*tt.wantCalls {
				t.Errorf("fetched %d times in two runs, want %d each", *calls, tt.wantCalls)
			}
		})
	}
}

// Repos a newer index adds are refreshed by the run that fetched it.
func TestRepoRefresh_ReadsTheNewerIndex(t *testing.T) {
	const added = "acme/newly-listed"
	e := newTestEnv(t)
	e.installPluginManager(t)
	origManager, origRefresh := refreshManagerFn, refreshFn
	t.Cleanup(func() { refreshManagerFn, refreshFn = origManager, origRefresh })
	refreshManagerFn = func(context.Context, *index.Index, *index.Cache, bool) index.ManagerResult {
		writeTestFile(t, filepath.Join(e.dir, index.FetchedManagerSubdir, index.FetchedManagerName),
			"apiVersion: golem.udit.ca/v1\nkind: PluginIndex\nserial: 99\nrepos:\n  - repo: "+added+"\n")
		return index.ManagerResult{Updated: true}
	}
	var listed bool
	refreshFn = func(_ context.Context, ix *index.Index, _ *index.Cache, _ []string, _ bool) []index.RefreshResult {
		_, listed = ix.Repo(added)
		return nil
	}

	cmd := &cobra.Command{}
	cmd.SetContext(context.Background())
	if err := runRepoRefresh(cmd, nil, false, false); err != nil {
		t.Fatal(err)
	}

	if !listed {
		t.Errorf("the refresh did not see %s", added)
	}
}
