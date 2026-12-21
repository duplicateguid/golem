package plugin

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/cmdutil"
	"github.com/duplicateguid/golem/projects/golem/internal/plugin/index"
	"github.com/duplicateguid/golem/projects/golem/internal/plugin/store"
	"github.com/duplicateguid/golem/projects/golem/internal/plugin/workspace"
)

// inDir runs the run-time lock lookup from dir, with env as the environment,
// and returns what it warns.
func inDir(t *testing.T, dir string, env map[string]string) *bytes.Buffer {
	t.Helper()
	var stderr bytes.Buffer
	origWD, origEnv, origErr := lockWorkingDirFn, lockGetenvFn, lockStderr
	lockWorkingDirFn = func() (string, error) { return dir, nil }
	lockGetenvFn = func(k string) string { return env[k] }
	lockStderr = &stderr
	lockWarned.Clear()
	t.Cleanup(func() {
		lockWorkingDirFn, lockGetenvFn, lockStderr = origWD, origEnv, origErr
		lockWarned.Clear()
	})
	return &stderr
}

// syncedBesideActive is a workspace locked to syncVersion, synced into a
// store whose active version is 1.3.0.
func syncedBesideActive(t *testing.T) syncFixture {
	t.Helper()
	f := newSyncFixture(t)
	installTestPlugin(t, f.pluginDir, syncName, "1.3.0")
	setTestRepo(t, f.pluginDir, syncName, syncRepo)
	res, err := f.sync(t)
	if err != nil || res.Failed() {
		t.Fatalf("sync = %+v, %v", res, err)
	}
	return f
}

func TestLocate_RunsTheLockedVersion(t *testing.T) {
	f := syncedBesideActive(t)
	inDir(t, f.ws.Root, nil)

	l, err := LocateIn(f.pluginDir, syncName)
	if err != nil {
		t.Fatal(err)
	}
	if l.Version != syncVersion || !l.Locked || l.LockFile != f.ws.LockPath() || l.Repo != syncRepo {
		t.Errorf("Located = %+v", l)
	}
	if st := LockStateOf(f.pluginDir, syncName); st != (LockState{Status: LockSatisfied, Workspace: f.ws.Root, Version: syncVersion}) {
		t.Errorf("LockStateOf = %+v", st)
	}
	if got := LockedBy(f.pluginDir, syncName, syncVersion); !slices.Equal(got, []string{f.ws.Root}) {
		t.Errorf("LockedBy = %v", got)
	}
	plugins, err := DiscoverLocated(f.pluginDir)
	if err != nil || len(plugins) != 1 || plugins[0].Manifest.Version != syncVersion || plugins[0].LockFile != f.ws.LockPath() {
		t.Errorf("DiscoverLocated = %+v, %v", plugins, err)
	}
	if active, _ := locateActive(f.pluginDir, syncName); active.Version != "1.3.0" || active.Locked {
		t.Errorf("locateActive = %+v", active)
	}
	if other := LockStateOf(f.pluginDir, "unlocked-one"); other.Status != LockUnlocked {
		t.Errorf("a plugin the lock does not name = %+v", other)
	}
}

func TestLocate_LockOff(t *testing.T) {
	f := syncedBesideActive(t)
	inDir(t, f.ws.Root, map[string]string{workspace.EnvLock: workspace.LockOff})
	if !LockDisabled() {
		t.Error("LockDisabled() = false")
	}
	if _, ok := CurrentWorkspace(); ok {
		t.Error("no workspace applies with the lock off")
	}
	if l, err := LocateIn(f.pluginDir, syncName); err != nil || l.Version != "1.3.0" || l.Locked {
		t.Errorf("LocateIn = %+v, %v", l, err)
	}
}

func TestLocate_OutsideTheWorkspace(t *testing.T) {
	f := syncedBesideActive(t)
	inDir(t, t.TempDir(), nil)
	if l, _ := LocateIn(f.pluginDir, syncName); l.Version != "1.3.0" {
		t.Errorf("LocateIn = %+v", l)
	}
	if st := LockStateOf(f.pluginDir, syncName); st.Status != LockUnlocked {
		t.Errorf("LockStateOf = %+v", st)
	}
	// The pin lives as long as the lock names the version.
	if got := LockedBy(f.pluginDir, syncName, syncVersion); len(got) != 1 {
		t.Errorf("LockedBy = %v", got)
	}
	removeFile(t, f.ws.LockPath())
	if got := LockedBy(f.pluginDir, syncName, syncVersion); len(got) != 0 {
		t.Errorf("LockedBy after the lock went = %v", got)
	}
	if got := LockedBy(t.TempDir(), syncName, syncVersion); len(got) != 0 {
		t.Errorf("LockedBy of an empty store = %v", got)
	}
}

// TestLocate_LockedVersionCannotRun: a version the store does not hold, or
// holds with other bytes, never falls back to the active one.
func TestLocate_LockedVersionCannotRun(t *testing.T) {
	tests := []struct {
		name       string
		install    func(t *testing.T, f syncFixture)
		wantKind   error
		wantStatus string
		wantMsg    string
	}{
		{
			name:       "missing",
			install:    func(t *testing.T, f syncFixture) { installTestPlugin(t, f.pluginDir, syncName, "1.3.0") },
			wantKind:   ErrLockMissingVersion,
			wantStatus: LockMissing,
			wantMsg:    "acme-tool is locked to 1.2.0 by ",
		},
		{
			name: "other bytes",
			install: func(t *testing.T, f syncFixture) {
				installTestPlugin(t, f.pluginDir, syncName, syncVersion)
				setTestSource(t, f.pluginDir, syncName, &SourceInfo{Type: "release", SHA256: strings.Repeat("1", 64)})
			},
			wantKind:   ErrLockMismatch,
			wantStatus: LockMismatch,
			wantMsg:    "sha256 is not the lock's",
		},
		{
			name:       "no checksum",
			install:    func(t *testing.T, f syncFixture) { installTestPlugin(t, f.pluginDir, syncName, syncVersion) },
			wantKind:   ErrLockMismatch,
			wantStatus: LockMismatch,
			wantMsg:    "no recorded checksum",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newSyncFixture(t)
			tt.install(t, f)
			inDir(t, f.ws.Root, nil)

			_, err := LocateIn(f.pluginDir, syncName)
			if !errors.Is(err, tt.wantKind) || !errors.Is(err, ErrUnloadable) || !strings.Contains(err.Error(), tt.wantMsg) {
				t.Errorf("LocateIn = %v", err)
			}
			if st := LockStateOf(f.pluginDir, syncName); st.Status != tt.wantStatus {
				t.Errorf("LockStateOf = %+v", st)
			}
			assertLockedFailure(t, f.pluginDir, tt.wantKind)
		})
	}
}

// assertLockedFailure checks that the plugin is still registered, that
// running it fails with exit 4 and kind, and that it is listed unloadable.
func assertLockedFailure(t *testing.T, pluginDir string, kind error) {
	t.Helper()
	plugins, err := DiscoverLocated(pluginDir)
	if err != nil || len(plugins) != 1 || plugins[0].LockErr == nil {
		t.Fatalf("DiscoverLocated = %+v, %v", plugins, err)
	}
	err = Execute(plugins[0], nil, ExecutionEnv{})
	var exit *cmdutil.ExitError
	if !errors.As(err, &exit) || exit.Code != cmdutil.ExitIntegrity || !errors.Is(err, kind) {
		t.Errorf("Execute = %v", err)
	}
	located, unloadable, err := LocateAllIn(pluginDir)
	if err != nil || len(located) != 0 || len(unloadable) != 1 {
		t.Errorf("LocateAllIn = %v, %v, %v", located, unloadable, err)
	}
}

func TestLocate_LockedButNotInstalled(t *testing.T) {
	f := newSyncFixture(t)
	inDir(t, f.ws.Root, nil)
	if _, err := LocateIn(f.pluginDir, syncName); !errors.Is(err, ErrLockMissingVersion) {
		t.Errorf("LocateIn = %v", err)
	}
	if st := LockStateOf(f.pluginDir, syncName); st.Status != LockMissing {
		t.Errorf("LockStateOf = %+v", st)
	}
}

func TestCurrentLock_Warnings(t *testing.T) {
	tests := []struct {
		name  string
		setup func(t *testing.T, f syncFixture)
		want  string
	}{
		{name: "no lock", setup: func(t *testing.T, f syncFixture) { removeFile(t, f.ws.LockPath()) }, want: noLockWarning},
		{name: "invalid lock", setup: func(t *testing.T, f syncFixture) { writeRaw(t, f.ws.LockPath(), "kind: x\n") }, want: "ignoring the workspace lock: "},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := syncedBesideActive(t)
			tt.setup(t, f)
			stderr := inDir(t, f.ws.Root, nil)
			for range 2 {
				if l, err := LocateIn(f.pluginDir, syncName); err != nil || l.Version != "1.3.0" {
					t.Errorf("LocateIn = %+v, %v; the active version runs", l, err)
				}
			}
			if strings.Count(stderr.String(), "warning: "+tt.want) != 1 {
				t.Errorf("stderr = %q, want one warning %q", stderr.String(), tt.want)
			}
		})
	}
}

// TestCurrentLock_UnusableLockIsNotMissing: a lock that is a link or too large
// is ignored with the warning that says so, not reported as absent.
func TestCurrentLock_UnusableLockIsNotMissing(t *testing.T) {
	tests := []struct {
		name  string
		setup func(t *testing.T, f syncFixture)
	}{
		{"symlink", func(t *testing.T, f syncFixture) {
			target := filepath.Join(t.TempDir(), "lock")
			writeRaw(t, target, "kind: x\n")
			removeFile(t, f.ws.LockPath())
			if err := os.Symlink(target, f.ws.LockPath()); err != nil {
				t.Fatal(err)
			}
		}},
		{"oversize", func(t *testing.T, f syncFixture) {
			writeRaw(t, f.ws.LockPath(), strings.Repeat("a", 1<<20+1))
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := syncedBesideActive(t)
			tt.setup(t, f)
			stderr := inDir(t, f.ws.Root, nil)
			if _, err := LocateIn(f.pluginDir, syncName); err != nil {
				t.Fatal(err)
			}
			got := stderr.String()
			if !strings.Contains(got, "warning: ignoring the workspace lock: ") || strings.Contains(got, "has no lock") {
				t.Errorf("stderr = %q, want the ignoring warning and not the no-lock one", got)
			}
		})
	}
}

func TestCurrentWorkspace_WorkingDirectoryGone(t *testing.T) {
	inDir(t, "", nil)
	lockWorkingDirFn = func() (string, error) { return "", errors.New("gone") }
	if _, ok := CurrentWorkspace(); ok {
		t.Error("no workspace without a working directory")
	}
}

// TestLockedManagerIndexFailsClosed: a workspace that locks the plugin
// manager to a version that is not active runs that version, but its shipped
// index is not built in: only the active version's own record vouches for an
// index (§1.9 point 5).
func TestLockedManagerIndexFailsClosed(t *testing.T) {
	const listed = "acme/pm-listed"
	stubSyncHome(t)
	useIndexConfigDir(t)
	pluginDir := usePluginDir(t)
	src := &SourceInfo{Type: sourceTypeRelease, URL: firstPartyRepoURL, SHA256: strings.Repeat("c", 64)}
	old := installTestPlugin(t, pluginDir, pluginManagerName, "1.0.0")
	setTestSource(t, pluginDir, pluginManagerName, src)
	writeConfigFile(t, filepath.Join(old, index.ManagerFileName),
		"apiVersion: golem.udit.ca/v1\nkind: PluginIndex\nrepos:\n  - repo: "+listed+"\n    provides: [acme-thing]\n")
	installTestPlugin(t, pluginDir, pluginManagerName, "1.1.0")
	setTestSource(t, pluginDir, pluginManagerName, src)

	ws := workspace.Workspace{Root: t.TempDir()}
	decl := declare(t, ws, "  plugin-manager: ^1.0.0\n")
	writeTestLock(t, ws, decl, map[string]workspace.LockedPlugin{
		pluginManagerName: lockedEntry(pluginManagerName, "1.0.0", firstPartyRepo, src.SHA256),
	})
	// The user has synced this workspace: only then does its lock choose.
	updateTestState(t, pluginDir, func(st *store.State) { st.Pin(ws.Root, pluginManagerName, "1.0.0") })
	inDir(t, ws.Root, nil)

	if got := ManagerIndexPath(); got != filepath.Join(old, index.ManagerFileName) {
		t.Fatalf("ManagerIndexPath = %q, want the locked version's", got)
	}
	ix, _, errs := LoadIndexWithErrors()
	if ix.Trusted(listed) {
		t.Errorf("the locked, inactive manager's index made %s built in", listed)
	}
	if len(errs) != 1 || !strings.Contains(errs[0].Err.Error(), "not the active version") {
		t.Errorf("errs = %v, want the index refused as not active", errs)
	}
}
