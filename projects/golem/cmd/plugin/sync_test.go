package plugin

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/cmdutil"
	"github.com/duplicateguid/golem/projects/golem/internal/config"
	pluginpkg "github.com/duplicateguid/golem/projects/golem/internal/plugin"
	"github.com/duplicateguid/golem/projects/golem/internal/plugin/index"
	"github.com/duplicateguid/golem/projects/golem/internal/plugin/store"
	"github.com/duplicateguid/golem/projects/golem/internal/plugin/workspace"
)

const (
	syncPlugin   = "cluster"
	syncLocked   = "1.2.0"
	syncActive   = "1.3.0"
	syncCoreRepo = "duplicateguid/golem"
	flagDirArg   = "--dir"
)

// lockedWorkspace is a workspace that declares cluster and locks it to
// syncLocked, which the store holds with the lock's bytes beside the active
// syncActive.
func lockedWorkspace(t *testing.T) workspace.Workspace {
	t.Helper()
	return lockedWorkspaceOf(t, syncPlugin, syncLocked, syncActive)
}

// releaseSource records a version as installed from the release v<version> of
// syncCoreRepo.
func releaseSource(version, sha string) *store.Source {
	return &store.Source{
		Type: "release", URL: "https://github.com/" + syncCoreRepo + ".git", ReleaseTag: "v" + version, SHA256: sha,
		AssetURL: "https://github.com/" + syncCoreRepo + "/releases/download/v" + version + "/a.tar.gz",
	}
}

// lockedWorkspaceOf is lockedWorkspace for any plugin and versions: the store
// holds both, the last one installed is the active one.
func lockedWorkspaceOf(t *testing.T, name, locked, active string) workspace.Workspace {
	t.Helper()
	installVersions(t, name, locked, active)
	sha := strings.Repeat("a", 64)
	s, err := store.Open(pluginpkg.StoreDirFor(config.PluginDir()))
	if err != nil {
		t.Fatal(err)
	}
	w := workspace.Workspace{Root: t.TempDir()}
	// The user has synced this workspace, so its lock chooses (§8.9), and
	// the plugin is installed from the repo the lock names.
	if err := s.Update(func(st *store.State) error {
		p := st.Plugin(name)
		p.Repo = syncCoreRepo
		p.Versions[locked].Source = releaseSource(locked, sha)
		p.Versions[active].Source = releaseSource(active, strings.Repeat("c", 64))
		st.Pin(w.Root, name, locked)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	decl := "apiVersion: golem.udit.ca/v1\nkind: WorkspacePlugins\nplugins:\n  " + name +
		":\n    version: ^1.0.0\n    repo: " + syncCoreRepo + "\n"
	writeTestFile(t, w.DeclarationPath(), decl)
	l := workspace.NewLock(workspace.Digest([]byte(decl)), testGol)
	l.Plugins[name] = workspace.LockedPlugin{
		Version: locked, Repo: syncCoreRepo, ReleaseTag: locked,
		Assets: map[string]workspace.LockedAsset{testPlatform: {Name: workspace.AssetName(name, testPlatform), SHA256: sha}},
	}
	if err := workspace.WriteLock(w, l); err != nil {
		t.Fatal(err)
	}
	return w
}

// TestSyncJSON_MatchesContract checks the real output of a sync the store
// already satisfies against the golden document.
func TestSyncJSON_MatchesContract(t *testing.T) {
	newTestEnv(t)
	w := lockedWorkspace(t)

	stdout, stderr, err := runPlugin(t, "", "sync", flagDirArg, w.Root, flagJSON)
	if err != nil {
		t.Fatalf("sync: %v\n%s", err, stderr)
	}
	checkSchemaFirst(t, stdout)
	doc := decode[syncDoc](t, stdout)
	want := syncResultDoc{Name: syncPlugin, Status: resultSynced, To: syncLocked, Repo: syncCoreRepo,
		Message: "already installed, checksum matches; cluster is locked to 1.2.0, older than the active 1.3.0: " +
			"this workspace runs 1.2.0"}
	if doc.Action != actionSync || doc.Workspace != w.Root || doc.LockFile != w.LockPath() || doc.LockUpdated ||
		len(doc.Results) != 1 || doc.Results[0] != want {
		t.Errorf("document = %+v, want the one result %+v", doc, want)
	}
	if !strings.Contains(stderr, "note: cluster is locked to 1.2.0, older than the active 1.3.0") {
		t.Errorf("stderr = %q, want the downgrade note", stderr)
	}
	// A synced result has no error; the golden's failed one shows its shape.
	matchContract(t, "sync.json", []byte(stdout), nil, ".results[].error")
}

func TestSync_HumanOutput(t *testing.T) {
	newTestEnv(t)
	w := lockedWorkspace(t)
	stdout, _, err := runPlugin(t, "", "sync", flagDirArg, w.Root)
	if err != nil {
		t.Fatal(err)
	}
	assertContains(t, stdout, "✓ cluster 1.2.0: already installed, checksum matches")
}

// stubSync replaces the sync the command runs.
func stubSync(t *testing.T, res pluginpkg.SyncResult, err error) *pluginpkg.SyncOpts {
	t.Helper()
	var got pluginpkg.SyncOpts
	orig := syncFn
	syncFn = func(_ string, opts pluginpkg.SyncOpts) (pluginpkg.SyncResult, error) {
		got = opts
		return res, err
	}
	t.Cleanup(func() { syncFn = orig })
	return &got
}

func TestSync_ExitCodes(t *testing.T) {
	tests := []struct {
		name     string
		runErr   error
		pluginEr error
		wantExit int
		wantCode string
	}{
		{name: "synced", wantExit: 0},
		{name: "no workspace", runErr: pluginpkg.ErrNoWorkspace, wantExit: cmdutil.ExitFailure, wantCode: codeNoWorkspace},
		{name: "stale lock", runErr: pluginpkg.ErrLockStale, wantExit: cmdutil.ExitIntegrity, wantCode: codeLockStale},
		{name: "invalid lock", runErr: pluginpkg.ErrInvalidLock, wantExit: cmdutil.ExitIntegrity, wantCode: codeInvalidLock},
		{name: "invalid declaration", runErr: pluginpkg.ErrInvalidDeclaration, wantExit: cmdutil.ExitFailure, wantCode: codeInvalidDeclaration},
		{name: "unresolvable", runErr: pluginpkg.ErrLockUnresolvable, wantExit: cmdutil.ExitFailure, wantCode: codeLockUnresolvable},
		{name: "undeclared name", runErr: pluginpkg.ErrNotDeclared, wantExit: cmdutil.ExitFailure, wantCode: codeNotDeclared},
		{name: "repo mismatch", runErr: pluginpkg.ErrRepoMismatch, wantExit: cmdutil.ExitFailure, wantCode: codeRepoMismatch},
		{name: "invalid name", runErr: store.ErrInvalidName, wantExit: cmdutil.ExitInvalidName, wantCode: codeInvalidName},
		{name: "reserved name", runErr: index.ErrReservedName, wantExit: cmdutil.ExitFailure, wantCode: codeReservedName},
		{name: "checksum", pluginEr: pluginpkg.ErrChecksumMismatch, wantExit: cmdutil.ExitIntegrity, wantCode: codeChecksumMismatch},
		{name: "not prebuilt", pluginEr: pluginpkg.ErrNotPrebuilt, wantExit: cmdutil.ExitFailure, wantCode: codeNotPrebuilt},
		{name: "other failure", pluginEr: errors.New("disk full"), wantExit: cmdutil.ExitFailure},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			newTestEnv(t)
			res := pluginpkg.SyncResult{Workspace: "/ws", LockFile: "/ws/.golem/plugins.lock"}
			if tt.runErr == nil {
				res.Plugins = []pluginpkg.SyncPluginResult{{Name: syncPlugin, Version: syncLocked, Repo: syncCoreRepo,
					Message: "installed", Err: tt.pluginEr}}
			}
			stubSync(t, res, tt.runErr)
			stdout, _, err := runPlugin(t, "", "sync", flagJSON)
			if got := exitCodeOf(err); got != tt.wantExit {
				t.Errorf("exit = %d (%v), want %d", got, err, tt.wantExit)
			}
			if code := syncCodeOf(t, decode[syncDoc](t, stdout)); tt.wantCode != "" && code != tt.wantCode {
				t.Errorf("code = %q, want %q", code, tt.wantCode)
			}
		})
	}
}

// syncCodeOf is the error code of a sync document: the run's, else its one
// failed result's.
func syncCodeOf(t *testing.T, doc syncDoc) string {
	t.Helper()
	switch {
	case doc.Error != nil:
		return doc.Error.Code
	case len(doc.Results) == 1 && doc.Results[0].Error != nil:
		if doc.Results[0].Status != resultFailed {
			t.Errorf("status = %s", doc.Results[0].Status)
		}
		return doc.Results[0].Error.Code
	}
	return ""
}

func TestSync_PassesItsOptions(t *testing.T) {
	newTestEnv(t)
	got := stubSync(t, pluginpkg.SyncResult{LockUpdated: true, LockFile: "/ws/.golem/plugins.lock"}, nil)
	stdout, _, err := runPlugin(t, "", "sync", "--update", flagDirArg, "/ws", "semver")
	if err != nil {
		t.Fatal(err)
	}
	if !got.Update || got.Dir != "/ws" || len(got.Names) != 1 || got.Names[0] != "semver" || got.CLIVersion != testGol {
		t.Errorf("opts = %+v", *got)
	}
	assertContains(t, stdout, "✓ wrote /ws/.golem/plugins.lock")
}

func TestSync_RefusesItsArguments(t *testing.T) {
	tests := []struct {
		name     string
		args     []string
		wantExit int
		wantMsg  string
	}{
		{name: "names without --update", args: []string{"semver"}, wantExit: cmdutil.ExitFailure, wantMsg: errNamesNeedUpdate.Error()},
		{name: "a path for a name", args: []string{"--update", "../x"}, wantExit: cmdutil.ExitInvalidName},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			newTestEnv(t)
			got := stubSync(t, pluginpkg.SyncResult{}, nil)
			stdout, _, err := runPlugin(t, "", append([]string{"sync"}, tt.args...)...)
			if exitCodeOf(err) != tt.wantExit {
				t.Errorf("exit = %d (%v), want %d", exitCodeOf(err), err, tt.wantExit)
			}
			if tt.wantMsg != "" && !strings.Contains(fmt.Sprint(err)+stdout, tt.wantMsg) {
				t.Errorf("err = %v, want %q", err, tt.wantMsg)
			}
			if got.Dir != "" || got.Update {
				t.Error("sync ran")
			}
		})
	}
}

func TestSync_HumanFailure(t *testing.T) {
	newTestEnv(t)
	stubSync(t, pluginpkg.SyncResult{Plugins: []pluginpkg.SyncPluginResult{
		{Name: syncPlugin, Version: syncLocked, Err: errors.New("bad\nthing"), Notes: []string{"from elsewhere"}},
	}}, nil)
	stdout, stderr, err := runPlugin(t, "", "sync")
	if !errors.Is(err, errSyncFailed) {
		t.Errorf("err = %v", err)
	}
	assertContains(t, stdout, "✗ cluster 1.2.0: bad")
	assertContains(t, stderr, "note: from elsewhere")
}

// TestList_SaysTheLockIsOff: GOLEM_PLUGIN_LOCK=off is said where the plugins
// are listed (§8.5).
func TestList_SaysTheLockIsOff(t *testing.T) {
	newTestEnv(t)
	t.Setenv(workspace.EnvLock, workspace.LockOff)
	_, stderr, err := runPlugin(t, "", "list")
	if err != nil {
		t.Fatal(err)
	}
	assertContains(t, stderr, "GOLEM_PLUGIN_LOCK=off: workspace locks are ignored")
}

// TestListJSON_LockState: inside a workspace, list and info say what the lock
// does to each plugin.
func TestListJSON_LockState(t *testing.T) {
	newTestEnv(t)
	w := lockedWorkspace(t)
	t.Chdir(w.Root)
	stdout, _, err := runPlugin(t, "", "list", flagJSON)
	if err != nil {
		t.Fatal(err)
	}
	assertContains(t, stdout, `"status": "satisfied"`, `"workspace": "`+w.Root+`"`)
	stdout, _, err = runPlugin(t, "", "info", syncPlugin, flagJSON)
	if err != nil {
		t.Fatal(err)
	}
	assertContains(t, stdout, w.Root)

	// Without the lock, list warns that the declaration has none.
	if err := os.Remove(filepath.Join(w.Root, workspace.DirName, workspace.LockFileName)); err != nil {
		t.Fatal(err)
	}
	stdout, _, err = runPlugin(t, "", "list", flagJSON)
	if err != nil {
		t.Fatal(err)
	}
	assertContains(t, stdout, `"status": "unlocked"`)
}

// TestListJSON_ShowsTheCopyThatRuns: inside a locked workspace the row is the
// locked version, with its path, and the active version is a fact of its own;
// outside, the active one.
func TestListJSON_ShowsTheCopyThatRuns(t *testing.T) {
	newTestEnv(t)
	w := lockedWorkspace(t)
	row := func() pluginEntry {
		t.Helper()
		stdout, _, err := runPlugin(t, "", "list", flagJSON)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range decode[[]pluginEntry](t, stdout) {
			if r.Name == syncPlugin {
				return r
			}
		}
		t.Fatalf("no row for %s in %s", syncPlugin, stdout)
		return pluginEntry{}
	}

	t.Chdir(w.Root)
	got := row()
	if got.Version != syncLocked || got.ActiveVersion != syncActive || got.Lock.Version != syncLocked {
		t.Errorf("inside the workspace: version %s, active %s, lock %s; want %s, %s", got.Version, got.ActiveVersion,
			got.Lock.Version, syncLocked, syncActive)
	}
	if want := filepath.Join(syncPlugin, syncLocked); !strings.HasSuffix(got.Path, want) {
		t.Errorf("path = %s, want the locked version's directory %s", got.Path, want)
	}

	t.Chdir(t.TempDir())
	got = row()
	if got.Version != syncActive || got.ActiveVersion != syncActive || !strings.HasSuffix(got.Path, filepath.Join(syncPlugin, syncActive)) {
		t.Errorf("outside the workspace: %+v, want the active version", got)
	}
}

// TestListJSON_UpdateAvailableFollowsTheActiveVersion is the semver row of
// §4.7: locked to 1.0.3 with 1.0.2 active and 1.0.3 available, an update is
// available, as it replaces the active version and not the locked copy.
func TestListJSON_UpdateAvailableFollowsTheActiveVersion(t *testing.T) {
	e := newTestEnv(t)
	w := lockedWorkspaceOf(t, semverPlugin, "1.0.3", "1.0.2")
	e.cache(t, cached(syncCoreRepo, index.TrackCore, offering(semverPlugin, release("1.0.3", "v1.0.3", ""))))
	t.Chdir(w.Root)

	stdout, _, err := runPlugin(t, "", "list", flagJSON)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range decode[[]pluginEntry](t, stdout) {
		if r.Name != semverPlugin {
			continue
		}
		if r.Version != "1.0.3" || r.ActiveVersion != "1.0.2" || r.Available == nil || r.Available.Version != "1.0.3" ||
			!r.UpdateAvailable {
			t.Errorf("row = %+v, want version 1.0.3, active 1.0.2, available 1.0.3 and updateAvailable", r)
		}
		return
	}
	t.Fatalf("no row for %s in %s", semverPlugin, stdout)
}

// TestListJSON_LockedPluginThatIsNotInstalled: a plugin the lock names and the
// store does not hold is a row of its own that says it is missing (§8.9).
func TestListJSON_LockedPluginThatIsNotInstalled(t *testing.T) {
	newTestEnv(t)
	w := workspace.Workspace{Root: t.TempDir()}
	decl := "apiVersion: golem.udit.ca/v1\nkind: WorkspacePlugins\nplugins:\n  ghost:\n    version: ^1.0.0\n    repo: " +
		syncCoreRepo + "\n"
	writeTestFile(t, w.DeclarationPath(), decl)
	l := workspace.NewLock(workspace.Digest([]byte(decl)), testGol)
	l.Plugins["ghost"] = workspace.LockedPlugin{
		Version: "1.0.0", Repo: syncCoreRepo, ReleaseTag: "1.0.0",
		Assets: map[string]workspace.LockedAsset{testPlatform: {Name: workspace.AssetName("ghost", testPlatform), SHA256: strings.Repeat("b", 64)}},
	}
	if err := workspace.WriteLock(w, l); err != nil {
		t.Fatal(err)
	}
	t.Chdir(w.Root)
	stdout, _, err := runPlugin(t, "", "list", flagJSON)
	if err != nil {
		t.Fatal(err)
	}
	var ghost *pluginEntry
	rows := decode[[]pluginEntry](t, stdout)
	for i := range rows {
		if rows[i].Name == "ghost" {
			ghost = &rows[i]
		}
	}
	if ghost == nil {
		t.Fatalf("rows = %+v, want a row for the locked plugin that is not installed", rows)
	}
	if ghost.Lock.Status != "missing" || ghost.Lock.Version != "1.0.0" || !strings.Contains(ghost.Problem, "gol plugin sync") {
		t.Errorf("row = %+v", ghost)
	}
}
