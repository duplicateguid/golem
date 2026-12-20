package plugin

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/plugin/index"
	"github.com/duplicateguid/golem/projects/golem/internal/plugin/vrange"
	"github.com/duplicateguid/golem/projects/golem/internal/plugin/workspace"
)

const (
	syncName    = "acme-tool"
	syncRepo    = "acme/tools"
	syncVersion = "1.2.0"
	syncCLI     = "1.5.0"
)

// syncFixture is a workspace that declares and locks syncName, and the
// package the lock names.
type syncFixture struct {
	pluginDir string
	ws        workspace.Workspace
	tarball   []byte
	downloads *[]releaseAsset
}

// declare writes a declaration of the given plugins (YAML of the plugins
// mapping) and returns it.
func declare(t *testing.T, w workspace.Workspace, plugins string) *workspace.Declaration {
	t.Helper()
	body := "apiVersion: golem.udit.ca/v1\nkind: WorkspacePlugins\nplugins:\n" + plugins
	if err := os.MkdirAll(filepath.Dir(w.DeclarationPath()), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(w.DeclarationPath(), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	d, err := workspace.ReadDeclaration(w)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func shaOf(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// lockedEntry locks name at version from repo, for this platform, to sha.
func lockedEntry(name, version, repo, sha string) workspace.LockedPlugin {
	platform := currentPlatform()
	return workspace.LockedPlugin{
		Version: version, Repo: repo, ReleaseTag: "plugins/" + name + "/" + version,
		Assets: map[string]workspace.LockedAsset{platform: {Name: workspace.AssetName(name, platform), SHA256: sha}},
	}
}

// writeTestLock writes a lock of decl holding entries.
func writeTestLock(t *testing.T, w workspace.Workspace, decl *workspace.Declaration, entries map[string]workspace.LockedPlugin) {
	t.Helper()
	l := workspace.NewLock(decl.SHA256, syncCLI)
	for name, lp := range entries {
		l.Plugins[name] = lp
	}
	if err := workspace.WriteLock(w, l); err != nil {
		t.Fatal(err)
	}
}

// stubSyncDownload serves payload for every asset and records what was asked.
func stubSyncDownload(t *testing.T, payload []byte) *[]releaseAsset {
	t.Helper()
	var asked []releaseAsset
	orig := downloadAsset
	downloadAsset = func(a releaseAsset, dest string) error {
		asked = append(asked, a)
		return os.WriteFile(dest, payload, 0o600)
	}
	t.Cleanup(func() { downloadAsset = orig })
	return &asked
}

// stubSyncHome keeps the workspace lookup of sync and of the run-time lock
// away from the test's own directories.
func stubSyncHome(t *testing.T) {
	t.Helper()
	home := t.TempDir()
	origSync, origLock := syncHomeDirFn, lockHomeDirFn
	syncHomeDirFn = func() (string, error) { return home, nil }
	lockHomeDirFn = syncHomeDirFn
	t.Cleanup(func() { syncHomeDirFn, lockHomeDirFn = origSync, origLock })
}

// newSyncFixture declares syncName from syncRepo in range ^1.0.0 and locks
// it to syncVersion with the sha of a prebuilt package.
func newSyncFixture(t *testing.T) syncFixture {
	t.Helper()
	stubSyncHome(t)
	f := syncFixture{pluginDir: t.TempDir(), ws: workspace.Workspace{Root: t.TempDir()}}
	f.tarball = fpTarball(t, syncName, syncVersion, true, true)
	f.downloads = stubSyncDownload(t, f.tarball)
	decl := declare(t, f.ws, fmt.Sprintf("  %s:\n    version: ^1.0.0\n    repo: %s\n", syncName, syncRepo))
	writeTestLock(t, f.ws, decl, map[string]workspace.LockedPlugin{
		syncName: lockedEntry(syncName, syncVersion, syncRepo, shaOf(f.tarball)),
	})
	return f
}

// entry locks the fixture's package as it is.
func (f syncFixture) entry() workspace.LockedPlugin {
	return lockedEntry(syncName, syncVersion, syncRepo, shaOf(f.tarball))
}

// relock rewrites the lock of the declaration as it is, holding lp.
func (f syncFixture) relock(t *testing.T, lp workspace.LockedPlugin) {
	t.Helper()
	decl, err := workspace.ReadDeclaration(f.ws)
	if err != nil {
		t.Fatal(err)
	}
	writeTestLock(t, f.ws, decl, map[string]workspace.LockedPlugin{syncName: lp})
}

func (f syncFixture) sync(t *testing.T) (SyncResult, error) {
	t.Helper()
	return Sync(f.pluginDir, SyncOpts{Dir: f.ws.Root, CLIVersion: syncCLI})
}

func onlyResult(t *testing.T, res SyncResult) SyncPluginResult {
	t.Helper()
	if len(res.Plugins) != 1 {
		t.Fatalf("results = %+v, want one", res.Plugins)
	}
	return res.Plugins[0]
}

func TestSync_InstallsTheLockedPackage(t *testing.T) {
	f := newSyncFixture(t)
	ran := fpHooks(t)
	res, err := f.sync(t)
	if err != nil {
		t.Fatal(err)
	}
	if res.Workspace != f.ws.Root || res.LockFile != f.ws.LockPath() || res.LockUpdated || res.Failed() {
		t.Errorf("result = %+v", res)
	}
	r := onlyResult(t, res)
	if r.Err != nil || r.Message != fmt.Sprintf(msgFmtInstalledHere, syncVersion, syncRepo) {
		t.Fatalf("result = %+v", r)
	}
	if len(r.Notes) != 1 || !strings.Contains(r.Notes[0], "not built in and not in your plugin index") {
		t.Errorf("an untrusted repo must be announced: %v", r.Notes)
	}
	if len(*ran) != 0 {
		t.Errorf("sync ran hooks: %v", *ran)
	}
	f.assertInstalled(t)

	// A second run finds it there and downloads nothing.
	res, err = f.sync(t)
	if err != nil || onlyResult(t, res).Message != msgAlreadyInstalled || len(*f.downloads) != 1 {
		t.Errorf("second run = %+v, %v, downloads %d", res, err, len(*f.downloads))
	}
}

// assertInstalled checks that the locked package was downloaded from where
// the lock says, installed active and pinned to the workspace.
func (f syncFixture) assertInstalled(t *testing.T) {
	t.Helper()
	got := (*f.downloads)[0]
	wantName := workspace.AssetName(syncName, currentPlatform())
	if got.Repo != syncRepo || got.Tag != "plugins/"+syncName+"/"+syncVersion || got.Name != wantName {
		t.Errorf("downloaded %+v", got)
	}
	st := testState(t, f.pluginDir)
	p := st.Plugin(syncName)
	// A repo the user never added gives the workspace the plugin, and nobody
	// else (§8.9): it is neither enabled nor global.
	if p == nil || p.Active != syncVersion || p.Enabled || !p.WorkspaceOnly {
		t.Fatalf("a plugin from a repo the user does not have is the workspace's alone: %+v", p)
	}
	if ws := st.PinnedBy(syncName, syncVersion); len(ws) != 1 || ws[0] != f.ws.Root {
		t.Errorf("pins = %v", st.Pins)
	}
}

func TestSync_KeepsTheActiveVersion(t *testing.T) {
	f := newSyncFixture(t)
	installTestPlugin(t, f.pluginDir, syncName, "1.3.0")
	setTestRepo(t, f.pluginDir, syncName, syncRepo)
	res, err := f.sync(t)
	if err != nil {
		t.Fatal(err)
	}
	r := onlyResult(t, res)
	if r.Err != nil {
		t.Fatal(r.Err)
	}
	if !strings.Contains(strings.Join(r.Notes, "\n"), "older than the active 1.3.0") {
		t.Errorf("a downgrade must be announced: %v", r.Notes)
	}
	if got := activeVersionOf(t, f.pluginDir, syncName); got != "1.3.0" {
		t.Errorf("active = %s, sync must not change it", got)
	}
	if testState(t, f.pluginDir).Plugin(syncName).Versions[syncVersion] == nil {
		t.Error("the locked version was not added")
	}
}

// TestSync_RefusesAHostileLock covers what a committed lock or declaration
// must not make sync do. Nothing is installed in any case.
func TestSync_RefusesAHostileLock(t *testing.T) {
	tests := []struct {
		name    string
		entry   func(f syncFixture) workspace.LockedPlugin
		payload func(t *testing.T) []byte
		wantErr error
		wantMsg string
	}{
		{
			name: "changed checksum",
			entry: func(f syncFixture) workspace.LockedPlugin {
				return lockedEntry(syncName, syncVersion, syncRepo, strings.Repeat("0", 64))
			},
			wantErr: ErrChecksumMismatch,
		},
		{
			name:    "not prebuilt",
			payload: func(t *testing.T) []byte { return fpTarball(t, syncName, syncVersion, false, true) },
			wantErr: ErrNotPrebuilt,
		},
		{
			name:    "prebuilt without its command",
			payload: func(t *testing.T) []byte { return fpTarball(t, syncName, syncVersion, true, false) },
			wantMsg: "command is not usable",
		},
		{
			name:    "another version in the package",
			payload: func(t *testing.T) []byte { return fpTarball(t, syncName, "1.3.0", true, true) },
			wantErr: ErrInvalidLock,
		},
		{
			name:    "another plugin in the package",
			payload: func(t *testing.T) []byte { return fpTarball(t, "other", syncVersion, true, true) },
			wantMsg: "holds plugin",
		},
		{
			name: "out of range",
			entry: func(f syncFixture) workspace.LockedPlugin {
				return lockedEntry(syncName, "2.0.0", syncRepo, shaOf(f.tarball))
			},
			wantErr: ErrInvalidLock,
		},
		{
			name: "another repo",
			entry: func(f syncFixture) workspace.LockedPlugin {
				return lockedEntry(syncName, syncVersion, "evil/tools", shaOf(f.tarball))
			},
			wantErr: ErrInvalidLock,
		},
		{
			name: "no package for this platform",
			entry: func(f syncFixture) workspace.LockedPlugin {
				lp := lockedEntry(syncName, syncVersion, syncRepo, shaOf(f.tarball))
				lp.Assets = map[string]workspace.LockedAsset{"plan9/mips": {Name: workspace.AssetName(syncName, "plan9/mips"), SHA256: shaOf(f.tarball)}}
				return lp
			},
			wantErr: ErrIncompatiblePlatform,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := hostileFixture(t, tt.payload, tt.entry)
			res, err := f.sync(t)
			if err != nil {
				t.Fatal(err)
			}
			assertSyncErr(t, onlyResult(t, res).Err, tt.wantErr, tt.wantMsg)
			if !res.Failed() {
				t.Error("Failed() = false")
			}
			if testState(t, f.pluginDir).Plugin(syncName) != nil {
				t.Error("a refused lock installed the plugin")
			}
		})
	}
}

// hostileFixture is a sync fixture serving payload (when given) and locked
// to entry (when given, else to the package as it is).
func hostileFixture(t *testing.T, payload func(*testing.T) []byte, entry func(syncFixture) workspace.LockedPlugin) syncFixture {
	t.Helper()
	f := newSyncFixture(t)
	if payload != nil {
		f.tarball = payload(t)
		f.downloads = stubSyncDownload(t, f.tarball)
	}
	if entry == nil {
		entry = syncFixture.entry
	}
	f.relock(t, entry(f))
	return f
}

func assertSyncErr(t *testing.T, err, want error, msg string) {
	t.Helper()
	if err == nil {
		t.Fatal("expected an error")
	}
	if want != nil && !errors.Is(err, want) {
		t.Errorf("err = %v, want %v", err, want)
	}
	if msg != "" && !strings.Contains(err.Error(), msg) {
		t.Errorf("err = %v, want it to say %q", err, msg)
	}
}

func TestSync_RefusesOtherBytesInTheStore(t *testing.T) {
	f := newSyncFixture(t)
	installTestPlugin(t, f.pluginDir, syncName, syncVersion)
	setTestRepo(t, f.pluginDir, syncName, syncRepo)
	res, err := f.sync(t)
	if err != nil {
		t.Fatal(err)
	}
	assertSyncErr(t, onlyResult(t, res).Err, ErrChecksumMismatch, "no checksum is recorded")
	setTestSource(t, f.pluginDir, syncName, &SourceInfo{Type: "release", SHA256: strings.Repeat("1", 64)})
	setTestRepo(t, f.pluginDir, syncName, syncRepo)
	res, _ = f.sync(t)
	assertSyncErr(t, onlyResult(t, res).Err, ErrChecksumMismatch, "sha256 "+strings.Repeat("1", 64))
	if len(*f.downloads) != 0 {
		t.Error("nothing is downloaded over an installed version")
	}
}

// TestSync_FirstPartyNames: a first-party name is taken only from the repo
// the index gives it.
func TestSync_FirstPartyNames(t *testing.T) {
	tests := []struct {
		name    string
		decl    string
		repo    string
		wantErr error
		wantMsg string
	}{
		{name: "from an untrusted repo", decl: "  semver:\n    version: ^1.0.0\n    repo: acme/tools\n", repo: "acme/tools", wantErr: index.ErrReservedName},
		{name: "undeclared repo", decl: "  semver: ^1.0.0\n", repo: "acme/tools", wantErr: ErrInvalidLock, wantMsg: "not duplicateguid/golem-plugins"},
		{name: "unknown name without a repo", decl: "  acme-unknown: ^1.0.0\n", repo: "acme/tools", wantMsg: "declare the repo"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newSyncFixture(t)
			decl := declare(t, f.ws, tt.decl)
			name := decl.Names()[0]
			writeTestLock(t, f.ws, decl, map[string]workspace.LockedPlugin{name: lockedEntry(name, "1.0.0", tt.repo, shaOf(f.tarball))})
			res, err := f.sync(t)
			if err != nil {
				t.Fatal(err)
			}
			assertSyncErr(t, onlyResult(t, res).Err, tt.wantErr, tt.wantMsg)
			if len(*f.downloads) != 0 {
				t.Error("a refused entry was downloaded")
			}
		})
	}
}

func TestSync_RefusesTheWholeRun(t *testing.T) {
	tests := []struct {
		name    string
		setup   func(t *testing.T, f syncFixture)
		dir     func(f syncFixture) string
		wantErr error
		wantMsg string
	}{
		{
			name:    "no workspace",
			dir:     func(syncFixture) string { return t.TempDir() },
			wantErr: ErrNoWorkspace,
		},
		{
			name:    "no declaration",
			setup:   func(t *testing.T, f syncFixture) { removeFile(t, f.ws.DeclarationPath()) },
			wantErr: ErrLockStale,
			wantMsg: "has no",
		},
		{
			name:    "no lock",
			setup:   func(t *testing.T, f syncFixture) { removeFile(t, f.ws.LockPath()) },
			wantErr: ErrLockStale,
			wantMsg: "has no lock",
		},
		{
			name:    "declaration changed",
			setup:   func(t *testing.T, f syncFixture) { declare(t, f.ws, "  acme-tool: ^1.1.0\n") },
			wantErr: ErrLockStale,
			wantMsg: "was not generated from",
		},
		{
			name: "a plugin that is not declared",
			setup: func(t *testing.T, f syncFixture) {
				decl, _ := workspace.ReadDeclaration(f.ws)
				writeTestLock(t, f.ws, decl, map[string]workspace.LockedPlugin{
					syncName: lockedEntry(syncName, syncVersion, syncRepo, shaOf(f.tarball)),
					"extra":  lockedEntry("extra", syncVersion, syncRepo, shaOf(f.tarball)),
				})
			},
			wantErr: ErrInvalidLock,
			wantMsg: "the lock holds acme-tool, extra",
		},
		{
			name:    "a lock gol did not write",
			setup:   func(t *testing.T, f syncFixture) { writeRaw(t, f.ws.LockPath(), "apiVersion: x\n") },
			wantErr: ErrInvalidLock,
		},
		{
			name:    "a declaration gol cannot read",
			setup:   func(t *testing.T, f syncFixture) { writeRaw(t, f.ws.DeclarationPath(), "kind: x\n") },
			wantErr: ErrInvalidDeclaration,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newSyncFixture(t)
			if tt.setup != nil {
				tt.setup(t, f)
			}
			dir := f.ws.Root
			if tt.dir != nil {
				dir = tt.dir(f)
			}
			_, err := Sync(f.pluginDir, SyncOpts{Dir: dir})
			assertSyncErr(t, err, tt.wantErr, tt.wantMsg)
			if len(*f.downloads) != 0 {
				t.Error("a refused run downloaded")
			}
		})
	}
}

func TestSync_FromTheWorkingDirectory(t *testing.T) {
	f := newSyncFixture(t)
	orig := syncWorkingDirFn
	t.Cleanup(func() { syncWorkingDirFn = orig })
	syncWorkingDirFn = func() (string, error) { return f.ws.Root, nil }
	if res, err := Sync(f.pluginDir, SyncOpts{}); err != nil || res.Workspace != f.ws.Root {
		t.Errorf("Sync() = %+v, %v", res, err)
	}
	syncWorkingDirFn = func() (string, error) { return "", errors.New("gone") }
	if _, err := Sync(f.pluginDir, SyncOpts{}); err == nil {
		t.Error("a working directory that cannot be read must fail")
	}
}

func TestSync_EmptyLock(t *testing.T) {
	f := newSyncFixture(t)
	decl := declare(t, f.ws, "")
	writeTestLock(t, f.ws, decl, nil)
	res, err := f.sync(t)
	if err != nil || len(res.Plugins) != 0 {
		t.Errorf("an empty lock = %+v, %v", res, err)
	}
	if got := listOrNone(nil); got != "no plugins" {
		t.Errorf("listOrNone = %s", got)
	}
}

func TestSync_PlacementFails(t *testing.T) {
	f := newSyncFixture(t)
	failFill(t)
	res, err := f.sync(t)
	if err != nil {
		t.Fatal(err)
	}
	assertSyncErr(t, onlyResult(t, res).Err, nil, "simulated fill failure")
	if testState(t, f.pluginDir).Plugin(syncName) != nil {
		t.Error("a failed placement recorded the plugin")
	}
}

func TestAddLocked_RefusesARace(t *testing.T) {
	f := newSyncFixture(t)
	installTestPlugin(t, f.pluginDir, syncName, syncVersion)
	st := testState(t, f.pluginDir)
	in := lockedInstall{pluginDir: f.pluginDir, w: f.ws, name: syncName, lp: f.entry(), canon: strings.ToLower}
	setTestRepo(t, f.pluginDir, syncName, syncRepo)
	st = testState(t, f.pluginDir)
	if _, err := in.add(st, nil, nil); err == nil || !strings.Contains(err.Error(), "while sync ran") {
		t.Errorf("add = %v", err)
	}
	p := st.Plugin(syncName)
	p.Versions = nil
	in.lp.Version = "1.0.0"
	if _, err := in.add(st, nil, nil); err != nil {
		t.Fatal(err)
	}
	if _, ok := p.Versions["1.0.0"]; !ok {
		t.Error("the version was not recorded")
	}
	if st.Pins[f.ws.Root][syncName] != "1.0.0" {
		t.Errorf("pins = %v", st.Pins)
	}
}

func TestDeclaredRange_Required(t *testing.T) {
	r, _ := vrange.Parse("^9.0.0")
	if _, err := declaredRange(workspace.Declared{Name: "semver", Range: r}); !errors.Is(err, ErrInvalidLock) {
		t.Errorf("a range outside the required one = %v", err)
	}
}

func removeFile(t *testing.T, path string) {
	t.Helper()
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
}

func writeRaw(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}
