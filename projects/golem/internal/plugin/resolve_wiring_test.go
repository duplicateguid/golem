package plugin

import (
	"errors"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/plugin/index"
)

// countRefreshes counts the refreshes a resolution asks for.
func countRefreshes(t *testing.T) *int {
	t.Helper()
	var n int
	orig := refreshIndexFn
	refreshIndexFn = func(*index.Index, *index.Cache) { n++ }
	t.Cleanup(func() { refreshIndexFn = orig })
	return &n
}

// TestResolveIndexed_UnknownName: a name no layer offers refreshes once, then
// is the local directory of that name when there is one, else an error.
func TestResolveIndexed_UnknownName(t *testing.T) {
	const unknown = "nosuchplugin"
	tests := []struct {
		name          string
		source        string
		localDir      bool
		wantIndexed   bool
		wantErr       error
		wantRefreshes int
	}{
		{name: "unknown", source: unknown, wantErr: index.ErrUnknownPlugin, wantRefreshes: 1},
		{name: "unknown with a directory of that name", source: unknown, localDir: true, wantRefreshes: 1},
		{name: "known", source: "tools", wantIndexed: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			useIndexConfigDir(t)
			refreshes := countRefreshes(t)
			if tt.localDir {
				if err := os.Mkdir(tt.source, 0o750); err != nil {
					t.Fatal(err)
				}
			}

			_, indexed, err := resolveIndexed(tt.source, t.TempDir())

			if indexed != tt.wantIndexed || !errors.Is(err, tt.wantErr) {
				t.Errorf("resolveIndexed = %v, %v; want %v, %v", indexed, err, tt.wantIndexed, tt.wantErr)
			}
			if *refreshes != tt.wantRefreshes {
				t.Errorf("refreshed %d times, want %d", *refreshes, tt.wantRefreshes)
			}
		})
	}
}

// TestResolveIndexed_FollowsTheRecordedRepo: a bare name already installed
// from an indexed repo resolves to it, not to the name's usual repo (§1.5).
func TestResolveIndexed_FollowsTheRecordedRepo(t *testing.T) {
	const fork = "acme/forks"
	t.Chdir(t.TempDir())
	writeConfigFile(t, filepath.Join(useIndexConfigDir(t), index.UserFileName),
		"apiVersion: golem.udit.ca/v1\nkind: PluginIndex\nrepos:\n  - repo: "+fork+"\n")
	pluginDir := t.TempDir()
	dest := filepath.Join(pluginDir, ownName)
	writePluginFiles(t, dest, ownName, "1.0.0", ownName)
	fpRecordSource(t, dest, &SourceInfo{Type: sourceTypeRelease, URL: repoURL(fork)})

	p, ok, err := resolveIndexed(ownName, pluginDir)

	if err != nil || !ok || p.entry.Repo != fork {
		t.Errorf("resolveIndexed = %+v, %v, %v; want %s", p, ok, err, fork)
	}
}

// TestMandatoryPluginsResolveByBareName: preflight suggests installing each
// mandatory plugin by name, so the name has to resolve to its repo.
func TestMandatoryPluginsResolveByBareName(t *testing.T) {
	for _, req := range MandatoryPlugins() {
		t.Run(req.Name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			useIndexConfigDir(t)

			p, ok, err := resolveIndexed(req.Name, t.TempDir())

			if err != nil || !ok || p.entry.Repo != req.Repo {
				t.Errorf("resolveIndexed = %+v, %v, %v; want %s", p, ok, err, req.Repo)
			}
		})
	}
}

// TestInstall_OtherReposCopyIsNotAlreadyInstalled: the same version of tools
// installed from another repo's release is not the plugin being installed.
func TestInstall_OtherReposCopyIsNotAlreadyInstalled(t *testing.T) {
	t.Chdir(t.TempDir())
	root := t.TempDir()
	pluginDir := filepath.Join(root, "plugins")
	rel := newFPRelease(t)
	rel.publish("5.1.0", runtime.GOOS, runtime.GOARCH, fpTarball(t, "tools", "5.1.0", true, true))
	fpHooks(t)
	opts := InstallOpts{CLIVersion: "5.1.0"}
	first, err := InstallDetailed("tools", pluginDir, opts)
	if err != nil {
		t.Fatal(err)
	}
	record := *first.Manifest.Source
	record.URL = repoURL("acme/elsewhere")
	fpRecordSource(t, filepath.Join(pluginDir, "tools"), &record)
	before := fpSnapshot(t, root)

	res, err := InstallDetailed("tools", pluginDir, opts)

	if err == nil || res.AlreadyInstalled {
		t.Errorf("InstallDetailed = %+v, %v; want a refusal", res, err)
	}
	if !maps.Equal(fpSnapshot(t, root), before) {
		t.Error("the refused install changed the existing plugin")
	}
}

// TestUpdateFromLocal_MissingSourceHint: a required plugin installed from a
// checkout that is gone is told how to install it again (§1.8.5).
func TestUpdateFromLocal_MissingSourceHint(t *testing.T) {
	pluginDir, sourceDir := installedLocalPlugin(t, ownName, "")
	if err := os.RemoveAll(sourceDir); err != nil {
		t.Fatal(err)
	}
	hint := requiredLocalHint(ownName)
	logged := captureLog(t)

	res, err := Update(ownName, pluginDir)

	if err != nil || !res.Skipped {
		t.Fatalf("Update = %+v, %v; want skipped", res, err)
	}
	if hint == "" || !strings.Contains(logged(), hint) {
		t.Errorf("log = %q, want the hint %q", logged(), hint)
	}
}

// TestLoadIndexPassesNoManagerPath: the manager layer is not wired until the
// plugin-manager block does it (§1.9 point 5).
func TestLoadIndexPassesNoManagerPath(t *testing.T) {
	dir := useIndexConfigDir(t)
	var configDirs, managerPaths []string
	orig := indexLoadFn
	indexLoadFn = func(configDir, managerIndexPath string) (*index.Index, []index.LayerError) {
		configDirs = append(configDirs, configDir)
		managerPaths = append(managerPaths, managerIndexPath)
		return orig(configDir, managerIndexPath)
	}
	t.Cleanup(func() { indexLoadFn = orig })

	LoadIndex()

	if len(managerPaths) != 1 || managerPaths[0] != "" || configDirs[0] != dir {
		t.Errorf("index.Load called with %q, %q; want %q and no manager path", configDirs, managerPaths, dir)
	}
}
