package plugin

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/duplicateguid/golem/projects/golem/internal/cmdutil"
	"github.com/duplicateguid/golem/projects/golem/internal/plugin/index"
	"github.com/duplicateguid/golem/projects/golem/internal/plugin/store"
	"github.com/duplicateguid/golem/projects/golem/internal/plugin/vrange"
	"github.com/duplicateguid/golem/projects/golem/internal/plugin/workspace"
)

const (
	otherRepo  = "other/tools"
	markerFile = "marker"
)

// versionDirOf is where the store keeps version of syncName.
func versionDirOf(pluginDir, version string) string {
	return filepath.Join(StoreDirFor(pluginDir), syncName, version)
}

// lockedInstallOf is the install of the fixture's locked package.
func (f syncFixture) lockedInstallOf() lockedInstall {
	return lockedInstall{pluginDir: f.pluginDir, w: f.ws, name: syncName, lp: f.entry(), canon: strings.ToLower}
}

// TestSync_RefusesAVersionFromAnotherRepo: a plugin installed from one repo
// does not take a version of another repo's lock, whatever its name.
func TestSync_RefusesAVersionFromAnotherRepo(t *testing.T) {
	f := newSyncFixture(t)
	installTestPlugin(t, f.pluginDir, syncName, "1.3.0")
	setTestRepo(t, f.pluginDir, syncName, otherRepo)

	res, err := f.sync(t)
	if err != nil {
		t.Fatal(err)
	}
	got := onlyResult(t, res).Err
	if !errors.Is(got, ErrRepoMismatch) {
		t.Fatalf("err = %v, want ErrRepoMismatch", got)
	}
	for _, want := range []string{otherRepo, syncRepo, "gol plugin remove " + syncName} {
		if !strings.Contains(got.Error(), want) {
			t.Errorf("err = %q, want it to name %q", got, want)
		}
	}
	if len(*f.downloads) != 0 {
		t.Errorf("downloaded %v for a plugin that was refused", *f.downloads)
	}
	if p := testState(t, f.pluginDir).Plugin(syncName); p.Versions[syncVersion] != nil || len(testState(t, f.pluginDir).Pins) != 0 {
		t.Errorf("a version from another repo was recorded: %+v", p)
	}
	if _, err := os.Stat(versionDirOf(f.pluginDir, syncVersion)); err == nil {
		t.Error("a version directory was left behind")
	}
}

// TestRollback_RefusesAVersionFromAnotherRepo: a version another repo put in
// the store is never made the active one of a plugin installed from elsewhere.
func TestRollback_RefusesAVersionFromAnotherRepo(t *testing.T) {
	pluginDir := t.TempDir()
	installTestPlugin(t, pluginDir, syncName, "1.0.0")
	setTestSource(t, pluginDir, syncName, releaseSource(repoURL(otherRepo), "t", releaseAsset{Name: "a"}, strings.Repeat("a", 64)))
	installTestPlugin(t, pluginDir, syncName, "1.1.0")
	setTestSource(t, pluginDir, syncName, releaseSource(repoURL(syncRepo), "t", releaseAsset{Name: "a"}, strings.Repeat("b", 64)))
	// 1.0.0 still records the other repo's source, as a synced version would.
	updateTestState(t, pluginDir, func(st *store.State) {
		p := st.Plugin(syncName)
		p.Versions["1.0.0"].Source = toStoreSource(releaseSource(repoURL(otherRepo), "t", releaseAsset{Name: "a"}, strings.Repeat("a", 64)))
	})

	_, err := Rollback(pluginDir, syncName, "1.0.0")
	if !errors.Is(err, ErrRepoMismatch) {
		t.Fatalf("Rollback = %v, want ErrRepoMismatch", err)
	}
	if got := activeVersionOf(t, pluginDir, syncName); got != "1.1.0" {
		t.Errorf("active = %s, want it unchanged", got)
	}
}

// TestSync_PinsOnlyWhatTheStoreStillHolds: the version is pruned after the
// store answered that it holds it and before the pin; sync fetches it rather
// than pinning a directory that is gone.
func TestSync_PinsOnlyWhatTheStoreStillHolds(t *testing.T) {
	f := newSyncFixture(t)
	installTestPlugin(t, f.pluginDir, syncName, "1.3.0")
	installTestPlugin(t, f.pluginDir, syncName, syncVersion)
	setTestRepo(t, f.pluginDir, syncName, syncRepo)
	setTestSource(t, f.pluginDir, syncName, &SourceInfo{Type: sourceTypeRelease, URL: repoURL(syncRepo), SHA256: shaOf(f.tarball)})
	updateTestState(t, f.pluginDir, func(st *store.State) { st.Plugin(syncName).Active = "1.3.0" })

	orig := afterHoldsFn
	afterHoldsFn = func() {
		updateTestState(t, f.pluginDir, func(st *store.State) { delete(st.Plugin(syncName).Versions, syncVersion) })
		if err := os.RemoveAll(versionDirOf(f.pluginDir, syncVersion)); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { afterHoldsFn = orig })

	res, err := f.sync(t)
	if err != nil || res.Failed() {
		t.Fatalf("sync = %+v, %v", res, err)
	}
	if len(*f.downloads) != 1 {
		t.Errorf("downloads = %v, want the pruned version fetched again", *f.downloads)
	}
	st := testState(t, f.pluginDir)
	if st.Plugin(syncName).Versions[syncVersion] == nil || len(st.PinnedBy(syncName, syncVersion)) != 1 {
		t.Errorf("state = %+v, pins %v", st.Plugin(syncName), st.Pins)
	}
}

// failingPlacement makes the commit of every placement fail.
func failingPlacement(t *testing.T) {
	t.Helper()
	orig := beginPlacementFn
	beginPlacementFn = func(pluginDir, name string, replace bool) (*placement, error) {
		pl, err := orig(pluginDir, name, replace)
		if err != nil {
			return nil, err
		}
		pl.commit = func(string) error { return errors.New("simulated commit failure") }
		return pl, nil
	}
	t.Cleanup(func() { beginPlacementFn = orig })
}

// strayVersion puts a directory where the locked version goes, which the
// store's state does not record: another process's version in the middle of
// its own install.
func strayVersion(t *testing.T, f syncFixture) {
	t.Helper()
	dir := versionDirOf(f.pluginDir, syncVersion)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, markerFile), []byte("theirs"), 0o644); err != nil {
		t.Fatal(err)
	}
}

// requireStrayIntact fails unless the stray directory is as it was and the
// store records nothing for the locked version.
func requireStrayIntact(t *testing.T, f syncFixture) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(versionDirOf(f.pluginDir, syncVersion), markerFile))
	if err != nil || string(b) != "theirs" {
		t.Errorf("the other process's directory = %q, %v; want it intact", b, err)
	}
	st := testState(t, f.pluginDir)
	if p := st.Plugin(syncName); p != nil && p.Versions[syncVersion] != nil {
		t.Errorf("a failed sync recorded the version: %+v", p)
	}
	if len(st.Pins) != 0 {
		t.Errorf("a failed sync pinned: %v", st.Pins)
	}
}

// TestSync_FailuresLeaveTheStoreAsTheyFoundIt covers every way the placement
// can fail after the staged package was moved or while it is recorded.
func TestSync_FailuresLeaveTheStoreAsTheyFoundIt(t *testing.T) {
	tests := []struct {
		name    string
		inject  func(t *testing.T, f syncFixture)
		wantErr string
	}{
		{"commit fails", func(t *testing.T, _ syncFixture) { failingPlacement(t) }, "simulated commit failure"},
		{"fill fails", func(t *testing.T, _ syncFixture) { failFill(t) }, "simulated fill failure"},
		{"recording fails", func(t *testing.T, _ syncFixture) {
			orig := updateStoreFn
			updateStoreFn = func(*store.Store, func(*store.State) error) error { return errors.New("simulated state failure") }
			t.Cleanup(func() { updateStoreFn = orig })
		}, "simulated state failure"},
		{"another process recorded the version first", func(t *testing.T, f syncFixture) {
			orig := updateStoreFn
			updateStoreFn = func(s *store.Store, fn func(*store.State) error) error {
				return orig(s, func(st *store.State) error {
					st.Install(syncName, syncVersion, syncRepo, &store.Version{InstalledAt: store.Now(), Describe: store.DescribeStatic})
					return fn(st)
				})
			}
			t.Cleanup(func() { updateStoreFn = orig })
		}, "while sync ran"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newSyncFixture(t)
			strayVersion(t, f)
			removed := 0
			origRemove := osRemoveAll
			osRemoveAll = func(p string) error {
				if strings.HasSuffix(p, filepath.Join(syncName, syncVersion)) {
					removed++
				}
				return origRemove(p)
			}
			t.Cleanup(func() { osRemoveAll = origRemove })
			tt.inject(t, f)

			res, err := f.sync(t)
			if err != nil {
				t.Fatal(err)
			}
			got := onlyResult(t, res).Err
			if got == nil || !strings.Contains(got.Error(), tt.wantErr) {
				t.Fatalf("err = %v, want %q", got, tt.wantErr)
			}
			if tt.name == "another process recorded the version first" {
				// The version the other process recorded stays; only our
				// copy of it is taken back, and its directory is theirs.
				b, rerr := os.ReadFile(filepath.Join(versionDirOf(f.pluginDir, syncVersion), markerFile))
				if rerr != nil || string(b) != "theirs" {
					t.Errorf("the other process's directory = %q, %v", b, rerr)
				}
				return
			}
			requireStrayIntact(t, f)
			if tt.name == "recording fails" && removed == 0 {
				t.Error("the directory this sync placed was not taken back")
			}
		})
	}
}

// TestMismatchHint_NamesACommandThatExists: the hint after a checksum
// mismatch is something a user can do: no command removes one version, and a
// plugin gol requires cannot be removed at all.
func TestMismatchHint_NamesACommandThatExists(t *testing.T) {
	tests := []struct {
		name     string
		plugin   string
		want     string
		wantNot  string
		wantSync bool
	}{
		{"optional plugin", syncName, "gol plugin remove " + syncName, "remove that version", true},
		{"required plugin", "semver", "cannot be removed", "gol plugin remove", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := lockedInstall{name: tt.plugin}.mismatchHint()
			if !strings.Contains(got, tt.want) || strings.Contains(got, tt.wantNot) {
				t.Errorf("hint = %q, want %q and not %q", got, tt.want, tt.wantNot)
			}
			if !strings.Contains(got, lockUpdateHint) {
				t.Errorf("hint = %q, want %q", got, lockUpdateHint)
			}
		})
	}
}

// TestInstall_ByTheRepoTheUserHas: a plugin that was not installed is the
// user's everywhere when its repo is one they have, and the workspace's alone
// otherwise; a tombstone is cleared by the first and kept by the second.
func TestInstall_ByTheRepoTheUserHas(t *testing.T) {
	const removedOn = "2026-01-02"
	tests := []struct {
		name          string
		global        bool
		tombstone     bool
		wantEnabled   bool
		wantOnly      bool
		wantMsg       []string
		wantTombstone bool
	}{
		{"global", true, false, true, false, []string{"made it active and enabled everywhere"}, false},
		{"global clears the tombstone", true, true, true, false, []string{"everywhere", "you removed it on " + removedOn}, false},
		{"workspace only", false, false, false, true, []string{"this workspace only"}, false},
		{"workspace only keeps the tombstone", false, true, false, true, []string{"this workspace only", removedOn}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newSyncFixture(t)
			in := f.lockedInstallOf()
			in.global = tt.global
			st := testState(t, f.pluginDir)
			if tt.tombstone {
				st.Removed = map[string]string{syncName: removedOn}
			}
			msg := in.install(st, nil, &store.Version{})
			for _, want := range tt.wantMsg {
				if !strings.Contains(msg, want) {
					t.Errorf("message = %q, want %q", msg, want)
				}
			}
			p := st.Plugin(syncName)
			if p.Enabled != tt.wantEnabled || p.WorkspaceOnly != tt.wantOnly {
				t.Errorf("plugin = %+v", p)
			}
			if _, kept := st.Removed[syncName]; kept != tt.wantTombstone {
				t.Errorf("tombstone kept = %v, want %v", kept, tt.wantTombstone)
			}
		})
	}
}

// TestAdmit_ADeclaredRepoIsTheWorkspacesAlone: a repo only the declaration's
// `repos:` names is untrusted and never global, so what it installs runs in
// that workspace only; the same repo in the user's own index is theirs.
func TestAdmit_ADeclaredRepoIsTheWorkspacesAlone(t *testing.T) {
	const repo = "ws/extras"
	base, errs := index.Load(t.TempDir(), "")
	if len(errs) != 0 {
		t.Fatal(errs)
	}
	r, err := vrange.Parse("^1.0.0")
	if err != nil {
		t.Fatal(err)
	}
	d := workspace.Declared{Name: "wsonly", Range: r}
	lp := lockedEntry("wsonly", "1.0.0", repo, strings.Repeat("a", 64))
	offers := func(repo string) ([]string, bool) { return []string{"wsonly"}, repo == "ws/extras" }

	if _, err := admitLocked(base, offers, d, lp); err == nil {
		t.Error("another workspace's declaration let a repo it never named resolve a name")
	}
	adm, err := admitLocked(base.WithWorkspaceRepos([]string{repo}), offers, d, lp)
	if err != nil {
		t.Fatal(err)
	}
	if adm.global || !strings.Contains(adm.notice, "only in the workspace's declaration") {
		t.Errorf("admission = %+v, want a workspace-only plugin with a notice", adm)
	}
}

// TestLocate_ALockedPluginThatIsNotInstalledHasACommand: the plugin the lock
// names and the store does not hold is a command that fails with the sync
// hint and exit 4, not an unknown command.
func TestLocate_ALockedPluginThatIsNotInstalledHasACommand(t *testing.T) {
	f := newSyncFixture(t)
	inDir(t, f.ws.Root, nil)

	plugins, err := DiscoverCommands(f.pluginDir)
	if err != nil || len(plugins) != 1 || !plugins[0].NotInstalled || plugins[0].LockErr == nil {
		t.Fatalf("DiscoverCommands = %+v, %v; want one stand-in", plugins, err)
	}
	// What reads the installed plugins does not see it: a preflight check
	// finds the plugin missing, not present and enabled.
	installed, err := DiscoverLocated(f.pluginDir)
	if err != nil || len(installed) != 0 {
		t.Fatalf("DiscoverLocated = %+v, %v; want no stand-in", installed, err)
	}
	report := checkPlugins(installed, []PluginRequirement{{Name: syncName}}, nil)
	if len(report.Missing) != 1 || report.Missing[0].Name != syncName {
		t.Errorf("report = %+v, want %s missing", report, syncName)
	}
	root := &cobra.Command{Use: "gol", SilenceUsage: true, SilenceErrors: true}
	Register(root, plugins, func() ExecutionEnv { return ExecutionEnv{} })
	root.SetArgs([]string{syncName})
	err = root.Execute()
	var exitErr *cmdutil.ExitError
	if !errors.As(err, &exitErr) || exitErr.Code != cmdutil.ExitIntegrity {
		t.Fatalf("running it = %v, want exit %d", err, cmdutil.ExitIntegrity)
	}
	if !strings.Contains(err.Error(), "gol plugin sync") || !errors.Is(err, ErrLockMissingVersion) {
		t.Errorf("err = %q, want the sync hint", err)
	}
	if _, unloadable, _ := LocateAllIn(f.pluginDir); len(unloadable) != 1 {
		t.Errorf("unloadable = %v, want the plugin listed as not loadable", unloadable)
	}
}

// workspaceOnlyFixture syncs the fixture's workspace from a repo the user does
// not have, which leaves the plugin installed for that workspace alone.
func workspaceOnlyFixture(t *testing.T) syncFixture {
	t.Helper()
	f := newSyncFixture(t)
	if res, err := f.sync(t); err != nil || res.Failed() {
		t.Fatalf("sync = %+v, %v", res, err)
	}
	if p := testState(t, f.pluginDir).Plugin(syncName); p == nil || p.Enabled || !p.WorkspaceOnly {
		t.Fatalf("plugin = %+v, want one only the workspace has", p)
	}
	return f
}

// discoveredSyncPlugin is the plugin syncName as DiscoverLocated finds it, and
// whether Register gives it a command.
func discoveredSyncPlugin(t *testing.T, pluginDir string) (*DiscoveredPlugin, bool) {
	t.Helper()
	plugins, err := DiscoverLocated(pluginDir)
	if err != nil || len(plugins) != 1 {
		t.Fatalf("DiscoverLocated = %+v, %v; want the one plugin", plugins, err)
	}
	root := &cobra.Command{Use: "gol"}
	Register(root, plugins, func() ExecutionEnv { return ExecutionEnv{} })
	registered := false
	for _, c := range root.Commands() {
		registered = registered || c.Name() == syncName
	}
	return plugins[0], registered
}

// TestLocate_AWorkspaceOnlyPluginRunsOnlyInItsWorkspace: a plugin taken in for
// one workspace (§8.9) is enabled there, and nowhere else.
func TestLocate_AWorkspaceOnlyPluginRunsOnlyInItsWorkspace(t *testing.T) {
	copiedLock := func(t *testing.T, f syncFixture) string {
		t.Helper()
		other := workspace.Workspace{Root: t.TempDir()}
		for from, to := range map[string]string{f.ws.DeclarationPath(): other.DeclarationPath(), f.ws.LockPath(): other.LockPath()} {
			data, err := os.ReadFile(from)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(to, data, 0o644); err != nil {
				t.Fatal(err)
			}
		}
		return other.Root
	}
	tests := []struct {
		name        string
		dir         func(t *testing.T, f syncFixture) string
		env         map[string]string
		wantEnabled bool
		wantErr     string
	}{
		{"inside its workspace", func(_ *testing.T, f syncFixture) string { return f.ws.Root }, nil, true, ""},
		{"outside any workspace", func(t *testing.T, _ syncFixture) string { return t.TempDir() }, nil, false, ""},
		{"a second workspace with a copied lock", copiedLock, nil, false, "has not been synced for this workspace"},
		{"with the lock off", func(_ *testing.T, f syncFixture) string { return f.ws.Root },
			map[string]string{workspace.EnvLock: workspace.LockOff}, false, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := workspaceOnlyFixture(t)
			inDir(t, tt.dir(t, f), tt.env)
			p, registered := discoveredSyncPlugin(t, f.pluginDir)
			if p.Manifest.IsEnabled() != tt.wantEnabled || registered != tt.wantEnabled {
				t.Errorf("enabled = %v, registered = %v, want %v", p.Manifest.IsEnabled(), registered, tt.wantEnabled)
			}
			switch {
			case tt.wantErr == "" && p.LockErr != nil:
				t.Errorf("LockErr = %v, want none", p.LockErr)
			case tt.wantErr != "" && (p.LockErr == nil || !strings.Contains(p.LockErr.Error(), tt.wantErr)):
				t.Errorf("LockErr = %v, want %q", p.LockErr, tt.wantErr)
			}
		})
	}
}

func TestWorkspaceOnly(t *testing.T) {
	f := workspaceOnlyFixture(t)
	for _, tt := range []struct {
		name, dir, plugin string
		want              bool
	}{
		{"a plugin only a workspace has", f.pluginDir, syncName, true},
		{"a plugin the store does not hold", f.pluginDir, "absent", false},
		{"no plugin directory", "", syncName, false},
	} {
		if got := WorkspaceOnly(tt.dir, tt.plugin); got != tt.want {
			t.Errorf("%s: WorkspaceOnly = %v, want %v", tt.name, got, tt.want)
		}
	}
	if err := SetEnabled(f.pluginDir, syncName, true); err != nil {
		t.Fatal(err)
	}
	if WorkspaceOnly(f.pluginDir, syncName) {
		t.Error("an enabled plugin is global, not workspace-only")
	}
}

// TestLocate_DisablingAWorkspaceOnlyPluginClearsTheMark: the user's own choice
// replaces the workspace's: it stays disabled inside the workspace too.
func TestLocate_DisablingAWorkspaceOnlyPluginClearsTheMark(t *testing.T) {
	f := workspaceOnlyFixture(t)
	if err := SetEnabled(f.pluginDir, syncName, false); err != nil {
		t.Fatal(err)
	}
	if p := testState(t, f.pluginDir).Plugin(syncName); p.WorkspaceOnly || p.Enabled {
		t.Errorf("plugin = %+v, want the mark cleared and the plugin disabled", p)
	}
	inDir(t, f.ws.Root, nil)
	if p, registered := discoveredSyncPlugin(t, f.pluginDir); p.Manifest.IsEnabled() || registered {
		t.Errorf("enabled = %v, registered = %v inside the workspace, want neither", p.Manifest.IsEnabled(), registered)
	}
}

// TestLocate_ALockCannotChooseBeforeSync: a committed lock never changes what
// runs until this user has synced it (§8.9).
func TestLocate_ALockCannotChooseBeforeSync(t *testing.T) {
	t.Run("not pinned for this workspace", func(t *testing.T) {
		f := syncedBesideActive(t)
		updateTestState(t, f.pluginDir, func(st *store.State) { st.Unpin(syncName) })
		inDir(t, f.ws.Root, nil)
		if l, err := LocateIn(f.pluginDir, syncName); !errors.Is(err, ErrLockMissingVersion) {
			t.Errorf("LocateIn = %+v, %v; want ErrLockMissingVersion", l, err)
		} else if !strings.Contains(err.Error(), "gol plugin sync") {
			t.Errorf("err = %q, want the sync hint", err)
		}
	})
	t.Run("lock is stale", func(t *testing.T) {
		f := syncedBesideActive(t)
		declare(t, f.ws, "  "+syncName+":\n    version: ^1.0.0\n    repo: "+syncRepo+"\n  other:\n    version: ^1.0.0\n    repo: "+syncRepo+"\n")
		inDir(t, f.ws.Root, nil)
		if l, err := LocateIn(f.pluginDir, syncName); !errors.Is(err, ErrLockStale) {
			t.Errorf("LocateIn = %+v, %v; want ErrLockStale", l, err)
		}
	})
	t.Run("repo comes from the store, not the lock", func(t *testing.T) {
		f := syncedBesideActive(t)
		// The store records another repo than the one the lock names, so a
		// repo taken from the lock's text would be wrong.
		const storeRepo = "someone/else"
		updateTestState(t, f.pluginDir, func(st *store.State) {
			st.Plugin(syncName).Versions[syncVersion].Source = toStoreSource(&SourceInfo{
				Type: sourceTypeRelease, URL: repoURL(storeRepo), SHA256: shaOf(f.tarball)})
		})
		inDir(t, f.ws.Root, nil)
		l, err := LocateIn(f.pluginDir, syncName)
		if err != nil || l.Repo != storeRepo || l.Repo == syncRepo {
			t.Errorf("LocateIn = %+v, %v; want the store's repo %s, not the lock's %s", l, err, storeRepo, syncRepo)
		}
	})
}
