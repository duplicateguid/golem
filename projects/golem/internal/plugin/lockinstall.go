package plugin

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/duplicateguid/golem/projects/golem/internal/plugin/index"
	"github.com/duplicateguid/golem/projects/golem/internal/plugin/store"
	"github.com/duplicateguid/golem/projects/golem/internal/plugin/vrange"
	"github.com/duplicateguid/golem/projects/golem/internal/plugin/workspace"
)

// `gol plugin sync` (§8.4): install exactly the locked set into the store.
//
// The declaration and the lock are committed by whoever wrote the
// repository, so sync treats both as hostile. Before anything is fetched the
// lock must agree with the declaration it claims to come from, each plugin's
// repo must be the one the declaration names or the one the user's index
// resolves the name to, a first-party name must come from a built-in repo,
// and every value must be what gol writes. What is fetched is then checked
// against the lock's sha256 before it is unpacked, must be a prebuilt package
// of the locked plugin and version, and is placed without running a hook.

var (
	// ErrNoWorkspace: no workspace holds the directory sync was given.
	ErrNoWorkspace = workspace.ErrNoWorkspace
	// ErrLockStale: there is no lock, or it was not generated from the
	// declaration as it is now.
	ErrLockStale = errors.New("the workspace lock is stale")
	// ErrInvalidLock: the lock cannot be used, or does not agree with the
	// declaration.
	ErrInvalidLock = workspace.ErrInvalidLock
	// ErrInvalidDeclaration: the declaration cannot be used.
	ErrInvalidDeclaration = workspace.ErrInvalidDeclaration
	// ErrNotPrebuilt: a locked package is not a prebuilt one, which only an
	// install that may run hooks could take in.
	ErrNotPrebuilt = errors.New("not a prebuilt package")
)

const (
	msgAlreadyInstalled = "already installed, checksum matches"
	msgFmtInstalled     = "installed v%s into the store"
	errFmtLockedPlugin  = "%w: %s: %s"
	// lockUpdateHint is what writes a lock that fits the declaration.
	lockUpdateHint = "run `gol plugin sync --update`"
	// errFmtReservedInWorkspace is a first-party name a workspace takes from
	// a repo that is not built in.
	errFmtReservedInWorkspace = "%w: %q is a first-party plugin name and %s is not built in; " +
		"a workspace cannot take it from there"
)

// SyncOpts are the inputs of [Sync].
type SyncOpts struct {
	// Dir is where the workspace is looked for; "" is the current directory.
	Dir string
	// Update re-resolves the declaration and writes the lock first.
	Update bool
	// Names limits the re-resolution to these plugins; the others keep their
	// locked entries.
	Names []string
	// CLIVersion is the running gol version, which core-track plugins
	// resolve to.
	CLIVersion string
}

// SyncPluginResult is what sync did with one locked plugin.
type SyncPluginResult struct {
	Name    string
	Version string
	Repo    string
	Message string
	// Notes are what the user should know before trusting the result: a repo
	// that is not built in, a version older than the active one.
	Notes []string
	// Err is why the plugin is not synced, nil when it is.
	Err error
}

// SyncResult is what [Sync] did.
type SyncResult struct {
	Workspace   string
	LockFile    string
	LockUpdated bool
	Plugins     []SyncPluginResult
}

// Failed reports whether any plugin failed to sync.
func (r SyncResult) Failed() bool {
	for _, p := range r.Plugins {
		if p.Err != nil {
			return true
		}
	}
	return false
}

// syncWorkingDirFn and syncHomeDirFn are the seams of the workspace lookup.
var (
	syncWorkingDirFn = os.Getwd
	syncHomeDirFn    = os.UserHomeDir
)

// Sync installs the locked plugins of the workspace that holds opts.Dir into
// the store of pluginDir, and pins them to it. An error is returned for a
// failure of the whole run; a plugin that fails is reported in its result.
func Sync(pluginDir string, opts SyncOpts) (SyncResult, error) {
	w, err := findWorkspace(opts.Dir)
	if err != nil {
		return SyncResult{}, err
	}
	res := SyncResult{Workspace: w.Root, LockFile: w.LockPath()}
	decl, err := readDeclaration(w)
	if err != nil {
		return res, err
	}
	if opts.Update {
		if err := updateLock(w, decl, opts); err != nil {
			return res, err
		}
		res.LockUpdated = true
	}
	lock, err := readCurrentLock(w, decl)
	if err != nil {
		return res, err
	}
	if err := lockAgrees(decl, lock); err != nil {
		return res, err
	}
	ix, c := LoadIndex()
	run := syncRun{pluginDir: pluginDir, ix: ix.WithWorkspaceRepos(decl.Repos), offers: c.Offers, w: w, decl: decl}
	for _, name := range lock.Names() {
		res.Plugins = append(res.Plugins, run.plugin(name, lock.Plugins[name]))
	}
	return res, nil
}

// syncRun is one run of sync over a workspace.
type syncRun struct {
	pluginDir string
	ix        *index.Index
	offers    index.OffersFunc
	w         workspace.Workspace
	decl      *workspace.Declaration
}

// canon is the form two spellings of one repo share: its name today, in lower
// case.
func (r syncRun) canon(repo string) string {
	current, _ := r.ix.CurrentRepo(repo)
	return strings.ToLower(current)
}

// findWorkspace is the workspace that holds dir, or the current directory.
func findWorkspace(dir string) (workspace.Workspace, error) {
	// A directory the user named (--dir) is theirs to use whoever owns its
	// files; the one they stand in is only found if they own it.
	explicit := dir != ""
	if dir == "" {
		cwd, err := syncWorkingDirFn()
		if err != nil {
			return workspace.Workspace{}, err
		}
		dir = cwd
	}
	home, _ := syncHomeDirFn()
	w, found, err := workspace.FindWith(dir, home, workspace.FindOpts{Explicit: explicit, Warn: warnIgnored})
	if err != nil {
		return workspace.Workspace{}, err
	}
	if !found {
		return workspace.Workspace{}, fmt.Errorf("%w (from %s)", ErrNoWorkspace, dir)
	}
	return w, nil
}

// readDeclaration reads the declaration of w; a workspace with a lock and no
// declaration has nothing the lock can be checked against.
func readDeclaration(w workspace.Workspace) (*workspace.Declaration, error) {
	d, err := workspace.ReadDeclaration(w)
	if errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("%w: %s has no %s to check the lock against; write one, then %s",
			ErrLockStale, w.Root, w.DeclarationPath(), lockUpdateHint)
	}
	return d, err
}

// readCurrentLock reads the lock of w, which must be generated from decl.
func readCurrentLock(w workspace.Workspace, decl *workspace.Declaration) (*workspace.Lock, error) {
	l, err := workspace.ReadLock(w)
	if errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("%w: %s has no lock; %s", ErrLockStale, w.Root, lockUpdateHint)
	}
	if err != nil {
		return nil, err
	}
	if l.Stale(decl) {
		return nil, fmt.Errorf("%w: %s was not generated from %s as it is now; %s",
			ErrLockStale, w.LockPath(), w.DeclarationPath(), lockUpdateHint)
	}
	return l, nil
}

// lockAgrees refuses a lock that does not lock exactly the declared plugins:
// its declarationSha256 matches, so it was edited by hand.
func lockAgrees(decl *workspace.Declaration, lock *workspace.Lock) error {
	declared, locked := decl.Names(), lock.Names()
	if strings.Join(declared, ",") != strings.Join(locked, ",") {
		return fmt.Errorf("%w: the lock holds %s but the declaration declares %s; %s",
			ErrInvalidLock, listOrNone(locked), listOrNone(declared), lockUpdateHint)
	}
	return nil
}

func listOrNone(names []string) string {
	if len(names) == 0 {
		return "no plugins"
	}
	return strings.Join(names, ", ")
}

// plugin syncs one locked plugin.
func (r syncRun) plugin(name string, lp workspace.LockedPlugin) SyncPluginResult {
	out := SyncPluginResult{Name: name, Version: lp.Version, Repo: lp.Repo}
	adm, err := admitLocked(r.ix, r.offers, r.decl.Plugins[name], lp)
	if err != nil {
		out.Err = err
		return out
	}
	if adm.notice != "" {
		out.Notes = append(out.Notes, adm.notice)
	}
	in := lockedInstall{pluginDir: r.pluginDir, w: r.w, name: name, lp: lp, global: adm.global, canon: r.canon}
	out.Message, out.Err = in.run()
	if out.Err == nil {
		if older := olderThanActive(r.pluginDir, name, lp.Version); older != "" {
			out.Notes = append(out.Notes, older)
		}
		if adm.global {
			// The store's lock is released: the plugin runs unlocked (§9.9).
			describeSynced(r.pluginDir, name, lp.Version)
		}
	}
	return out
}

// describeSynced asks a version that `gol plugin sync` took in from a repo the
// user has (built in, or in their index) to describe itself, once: a version
// already described, or that failed to be, is left as it is. A plugin the
// workspace alone has is never run for it (§9.9 point 1).
func describeSynced(pluginDir, name, version string) {
	s, err := store.Open(StoreDirFor(pluginDir))
	if err != nil {
		return
	}
	st, err := s.State()
	if err != nil {
		return
	}
	p := st.Plugin(name)
	if p == nil || p.Versions[version] == nil || p.Versions[version].Describe != store.DescribeStatic {
		return
	}
	describePlaced(pluginDir, name, version)
}

// admitLocked checks a locked entry against its declaration and the index:
// the version is in range, the repo is the declared one or the one the index
// resolves the name to, and a first-party name comes from a built-in repo.
// notice names a repo that is not built in; global says the repo is one the
// user has: built in or in their own index, so a plugin from it may become
// active and enabled everywhere (§8.9). Any other repo is the workspace's
// alone.
func admitLocked(ix *index.Index, offers index.OffersFunc, d workspace.Declared, lp workspace.LockedPlugin) (admission, error) {
	if err := lockedInRange(d, lp.Version); err != nil {
		return admission{}, err
	}
	if err := lockedRepo(ix, offers, d, lp.Repo); err != nil {
		return admission{}, err
	}
	current, _ := ix.CurrentRepo(lp.Repo)
	if ix.Trusted(current) {
		return admission{global: true}, nil
	}
	if ix.Reserved(d.Name) {
		return admission{}, fmt.Errorf(errFmtReservedInWorkspace, index.ErrReservedName, d.Name, lp.Repo)
	}
	entry, indexed := ix.Repo(current)
	where := "not built in"
	switch {
	case !indexed:
		where = "not built in and not in your plugin index"
	case entry.Layer == index.LayerWorkspace:
		where = "not built in and only in the workspace's declaration, not in your plugin index"
	}
	return admission{
		global: indexed && entry.Layer == index.LayerUser,
		notice: fmt.Sprintf("%s %s comes from %s, which is %s: the workspace's declaration names it",
			d.Name, lp.Version, lp.Repo, where),
	}, nil
}

// admission is what admitLocked lets a locked plugin do.
type admission struct {
	notice string
	global bool
}

// lockedInRange refuses a locked version outside the declared range, or
// outside a required plugin's range.
func lockedInRange(d workspace.Declared, version string) error {
	r, err := declaredRange(d)
	if err != nil {
		return err
	}
	ok, err := r.Contains(version)
	if err != nil || !ok {
		return fmt.Errorf(errFmtLockedPlugin, ErrInvalidLock, d.Name,
			fmt.Sprintf("the lock's %s is not in the declared range %s", version, r))
	}
	return nil
}

// declaredRange is the declared range, intersected with the core's for a
// required plugin (§8.1).
func declaredRange(d workspace.Declared) (vrange.Range, error) {
	req, ok := FindRequirement(d.Name)
	if !ok || req.Range == "" {
		return d.Range, nil
	}
	core, err := vrange.Parse(req.Range)
	if err != nil {
		return d.Range, nil //nolint:nilerr // the core's own range is not the workspace's to fix
	}
	r, ok := vrange.Intersect(d.Range, core)
	if !ok {
		return vrange.Range{}, fmt.Errorf(errFmtLockedPlugin, ErrInvalidLock, d.Name,
			fmt.Sprintf("the declared range %s leaves nothing of the required %s", d.Range, req.Range))
	}
	return r, nil
}

// lockedRepo refuses a locked repo other than the declared one, or, for a
// plugin declared without one, other than the repo the index resolves the
// name to.
func lockedRepo(ix *index.Index, offers index.OffersFunc, d workspace.Declared, repo string) error {
	want := d.Repo
	if want == "" {
		e, err := ix.Resolve(d.Name, index.ResolveOpts{Offers: offers})
		if err != nil {
			return fmt.Errorf("%w; declare the repo it comes from as `repo:` in the declaration", err)
		}
		want = e.Repo
	}
	a, _ := ix.CurrentRepo(want)
	b, _ := ix.CurrentRepo(repo)
	if !strings.EqualFold(a, b) {
		return fmt.Errorf(errFmtLockedPlugin, ErrInvalidLock, d.Name,
			fmt.Sprintf("the lock takes it from %s, not %s", repo, want))
	}
	return nil
}

// olderThanActive says when the locked version is older than the active one:
// the workspace then runs an older copy than everywhere else.
func olderThanActive(pluginDir, name, version string) string {
	l, err := locateActive(pluginDir, name)
	if err != nil || l.Version == "" || store.CompareVersions(version, l.Version) >= 0 {
		return ""
	}
	return fmt.Sprintf("%s is locked to %s, older than the active %s: this workspace runs %s",
		name, version, l.Version, version)
}

// ErrRepoMismatch is a workspace that locks an installed plugin to a repo
// other than the one the plugin is installed from.
var ErrRepoMismatch = errors.New("the plugin is installed from another repo")

const (
	msgFmtInstalledGlobal = "installed v%s and made it active and enabled everywhere"
	msgFmtInstalledHere   = "installed v%s for this workspace only: the plugin is not enabled and runs only here, " +
		"because %s is not a repo you added"
	msgFmtRemovedOn = "; you removed it on %s"
	// msgFmtStaysRemoved is added when the plugin was removed and the repo is
	// not the user's: the removal still stands everywhere else.
	msgFmtStaysRemoved = "; you removed it on %s, and that stands everywhere else"
)

// lockedInstall is the install of one locked plugin into the store.
type lockedInstall struct {
	pluginDir string
	w         workspace.Workspace
	name      string
	lp        workspace.LockedPlugin
	// global is set when the repo is one the user has, so a plugin that is
	// not installed becomes active and enabled; otherwise it is the
	// workspace's alone.
	global bool
	// canon names a repo as the index does, so two spellings of one repo are
	// one.
	canon func(repo string) string
}

// Seams of the locked install, for failure injection in tests.
var (
	// afterHoldsFn runs between the store's answer that it holds a version and
	// the pin that relies on it.
	afterHoldsFn = func() {}
	// beginPlacementFn starts the placement of a locked package.
	beginPlacementFn = beginPlacement
	// updateStoreFn records a locked install in the store's state.
	updateStoreFn = func(s *store.Store, fn func(*store.State) error) error { return s.Update(fn) }
)

// run installs the locked package of the plugin for this platform, unless the
// store already holds it, and pins it to the workspace.
func (in lockedInstall) run() (string, error) {
	platform := currentPlatform()
	asset, ok := in.lp.Asset(platform)
	if !ok {
		return "", fmt.Errorf("%w: the lock has no package of %s for %s; locked: %s",
			ErrIncompatiblePlatform, in.name, platform, strings.Join(in.lp.Platforms(), ", "))
	}
	held, err := in.storeHolds(asset.SHA256)
	if err != nil {
		return "", err
	}
	if held {
		afterHoldsFn()
		pinned, err := in.pin(asset.SHA256)
		if err != nil {
			return "", err
		}
		if pinned {
			return msgAlreadyInstalled, nil
		}
		// The version went away between the answer and the pin: fetch it.
	}
	return in.fetch(asset)
}

// repoMismatch refuses a plugin installed from another repo than the lock's:
// the store records one repo per plugin, so a version from elsewhere would
// run under the first repo's name.
func (in lockedInstall) repoMismatch(p *store.Plugin) error {
	if p == nil || in.canon(p.Repo) == in.canon(in.lp.Repo) {
		return nil
	}
	from := p.Repo
	if from == "" {
		from = "no repo (a local copy)"
	}
	return fmt.Errorf("%w: %s is installed from %s, and the workspace locks it to %s from %s; "+
		"remove the plugin (`gol plugin remove %s`) or change the declaration to the repo it is installed from",
		ErrRepoMismatch, in.name, from, in.lp.Version, in.lp.Repo, in.name)
}

// storeHolds reports whether the store holds the locked version with the
// locked bytes; holding it with other bytes is a checksum mismatch.
func (in lockedInstall) storeHolds(sha string) (bool, error) {
	_, st, err := readStore(in.pluginDir)
	if err != nil {
		return false, err
	}
	p := st.Plugin(in.name)
	if err := in.repoMismatch(p); err != nil {
		return false, err
	}
	if p == nil || p.Versions[in.lp.Version] == nil {
		return false, nil
	}
	return true, in.sameBytes(p.Versions[in.lp.Version], sha)
}

// sameBytes refuses a recorded version whose bytes are not the locked ones.
func (in lockedInstall) sameBytes(rec *store.Version, sha string) error {
	why := storedSHA(rec, sha)
	if why == "" {
		return nil
	}
	return fmt.Errorf("%w: %s %s is installed with other bytes than the lock's (%s); %s",
		ErrChecksumMismatch, in.name, in.lp.Version, why, in.mismatchHint())
}

// mismatchHint is how to get rid of an installed version with other bytes.
// No command removes one version; removing the plugin takes all of them, and
// a plugin gol requires cannot be removed.
func (in lockedInstall) mismatchHint() string {
	if req, ok := FindRequirement(in.name); ok && req.Mandatory {
		return in.name + " is required by gol and cannot be removed; " + lockUpdateHint + " to lock the release you have"
	}
	return fmt.Sprintf("remove the plugin with `gol plugin remove %s` and run `gol plugin sync` again, or %s",
		in.name, lockUpdateHint)
}

// storedSHA says how the recorded bytes differ from sha, "" when they are
// them.
func storedSHA(rec *store.Version, sha string) string {
	if rec == nil || rec.Source == nil || rec.Source.SHA256 == "" {
		return "no checksum is recorded"
	}
	got, err := normalizeSHA256(rec.Source.SHA256)
	if err != nil || got != sha {
		return "sha256 " + rec.Source.SHA256
	}
	return ""
}

// pin records that the workspace is locked to the version, which the store is
// asked again, under its lock, whether it still holds with the locked bytes:
// another run may have pruned or replaced it since it was read. pinned is
// false for a version that is gone.
func (in lockedInstall) pin(sha string) (pinned bool, err error) {
	s, err := writableStore(in.pluginDir)
	if err != nil {
		return false, err
	}
	unlock, err := s.Lock()
	if err != nil {
		return false, err
	}
	defer unlock()
	err = s.Update(func(st *store.State) error {
		p := st.Plugin(in.name)
		if p == nil || p.Versions[in.lp.Version] == nil {
			return nil
		}
		if err := in.repoMismatch(p); err != nil {
			return err
		}
		if err := in.sameBytes(p.Versions[in.lp.Version], sha); err != nil {
			return err
		}
		st.Pin(in.w.Root, in.name, in.lp.Version)
		pinned = true
		return nil
	})
	return pinned, err
}

// fetch downloads, checks and places the locked package.
func (in lockedInstall) fetch(asset workspace.LockedAsset) (string, error) {
	tmpDir, err := os.MkdirTemp("", "golem-plugin-sync-*")
	if err != nil {
		return "", fmt.Errorf(errFmtCreatingTempDir, err)
	}
	defer func() { _ = osRemoveAll(tmpDir) }()
	ra := releaseAsset{Name: asset.Name, Tag: in.lp.ReleaseTag, Repo: in.lp.Repo}
	// The lock's sha256 is the pin, as --checksum is: it is checked before
	// anything is unpacked.
	manifest, extractDir, sha, err := unpackReleaseAsset(ra, tmpDir, asset.SHA256, in.name)
	if err != nil {
		return "", err
	}
	if err := lockedPackage(manifest, extractDir, in.lp.Version); err != nil {
		return "", err
	}
	src := releaseSource(repoURL(in.lp.Repo), in.lp.ReleaseTag, ra, sha)
	return in.place(extractDir, src, asset.SHA256)
}

// lockedPackage refuses a package that is not the locked version, or not
// prebuilt: only an install that may run hooks takes in anything else.
func lockedPackage(m *PluginManifest, dir, version string) error {
	if m.Version != version {
		return fmt.Errorf(errFmtLockedPlugin, ErrInvalidLock, m.Name,
			fmt.Sprintf("the locked package holds version %s, not %s", m.Version, version))
	}
	if !m.Prebuilt {
		return fmt.Errorf("%w: %s %s is not packaged prebuilt; sync installs only prebuilt packages, "+
			"which run no hook", ErrNotPrebuilt, m.Name, version)
	}
	return requirePrebuiltCommand(m, dir)
}

// place moves the extracted package into the store as the locked version,
// without changing which version is active unless none is installed, and pins
// it. No hook runs. The store's lock is held from the first look at its state
// to the write, so nothing it was told earlier is trusted: a version another
// run recorded meanwhile is pinned, or refused when its bytes differ, and a
// directory that run put there is set aside and put back if this one fails.
func (in lockedInstall) place(extractDir string, src *SourceInfo, sha string) (string, error) {
	pl, err := beginPlacementFn(in.pluginDir, in.name, true)
	if err != nil {
		return "", err
	}
	defer pl.close()
	if msg, done, err := in.alreadyThere(pl.s, sha); done || err != nil {
		return msg, err
	}
	if err := pl.fill(extractDir, false); err != nil {
		return "", err
	}
	version := in.lp.Version
	restore, discard, err := pl.displace(version)
	if err != nil {
		return "", err
	}
	if err := pl.commit(version); err != nil {
		_ = restore()
		return "", err
	}
	rec := &store.Version{InstalledAt: store.Now(), Describe: store.DescribeStatic, Source: toStoreSource(src)}
	var msg string
	err = updateStoreFn(pl.s, func(st *store.State) error {
		var addErr error
		msg, addErr = in.add(st, src, rec)
		return addErr
	})
	if err != nil {
		_ = osRemoveAll(pl.versionDir(version))
		_ = restore()
		return "", err
	}
	discard()
	if err := pl.s.Prune(in.name); err != nil {
		_, _ = fmt.Fprintf(indexStderr, "warning: could not prune old versions of %s: %v\n", in.name, err)
	}
	return msg, nil
}

// alreadyThere handles a version that the store, read under its lock, holds
// after all: it is pinned when its bytes are the lock's.
func (in lockedInstall) alreadyThere(s *store.Store, sha string) (msg string, done bool, err error) {
	st, err := s.State()
	if err != nil {
		return "", false, err
	}
	p := st.Plugin(in.name)
	if err := in.repoMismatch(p); err != nil {
		return "", false, err
	}
	if p == nil || p.Versions[in.lp.Version] == nil {
		return "", false, nil
	}
	if err := in.sameBytes(p.Versions[in.lp.Version], sha); err != nil {
		return "", false, err
	}
	err = updateStoreFn(s, func(st *store.State) error {
		st.Pin(in.w.Root, in.name, in.lp.Version)
		return nil
	})
	return msgAlreadyInstalled, err == nil, err
}

// add records the locked version and the workspace's pin, and says what it
// did. A plugin that is not installed becomes active and enabled when the repo
// is the user's, and is the workspace's alone otherwise; an installed one
// gets the version beside its active one, and only when it comes from the same
// repo, because the state keeps one repo per plugin.
func (in lockedInstall) add(st *store.State, src *SourceInfo, rec *store.Version) (string, error) {
	name, version := in.name, in.lp.Version
	p := st.Plugin(name)
	if err := in.repoMismatch(p); err != nil {
		return "", err
	}
	var msg string
	switch {
	case p == nil:
		msg = in.install(st, src, rec)
	case p.Versions[version] != nil:
		return "", fmt.Errorf("%s %s was installed while sync ran; run `gol plugin sync` again", name, version)
	case p.Versions == nil:
		p.Versions = map[string]*store.Version{version: rec}
		msg = fmt.Sprintf(msgFmtInstalled, version)
	default:
		p.Versions[version] = rec
		msg = fmt.Sprintf(msgFmtInstalled, version)
	}
	st.Pin(in.w.Root, name, version)
	return msg, nil
}

// install records a plugin that was not installed. Installing clears the
// tombstone of a plugin the user removed; only a repo the user has may do
// that.
func (in lockedInstall) install(st *store.State, src *SourceInfo, rec *store.Version) string {
	name, version := in.name, in.lp.Version
	removedOn := st.Removed[name]
	p := st.Install(name, version, stateRepo(src), rec)
	if in.global {
		msg := fmt.Sprintf(msgFmtInstalledGlobal, version)
		if removedOn != "" {
			msg += fmt.Sprintf(msgFmtRemovedOn, removedOn)
		}
		return msg
	}
	p.Enabled, p.WorkspaceOnly = false, true
	msg := fmt.Sprintf(msgFmtInstalledHere, version, in.lp.Repo)
	if removedOn != "" {
		st.Removed[name] = removedOn
		msg += fmt.Sprintf(msgFmtStaysRemoved, removedOn)
	}
	return msg
}
