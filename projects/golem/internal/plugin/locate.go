package plugin

import (
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"

	"github.com/charmbracelet/log"
	"gopkg.in/yaml.v3"

	"github.com/duplicateguid/golem/projects/golem/internal/config"
	"github.com/duplicateguid/golem/projects/golem/internal/plugin/index"
	"github.com/duplicateguid/golem/projects/golem/internal/plugin/store"
	"github.com/duplicateguid/golem/projects/golem/internal/plugin/workspace"
)

// Located is the copy of a plugin that runs here (spec §13.2). Every reader
// of an installed plugin goes through Locate, so the versioned store and a
// workspace lock change one implementation, not every caller.
type Located struct {
	Name     string
	Version  string // version that runs here
	Dir      string // absolute directory of that version
	Repo     string // "owner/name", "" for local/git/unknown
	Locked   bool   // chosen by a workspace lock
	LockFile string
}

// ErrNotInstalled is returned (wrapped) by Locate when no copy of the plugin
// is installed.
var ErrNotInstalled = errors.New("plugin is not installed")

// ErrUnloadable is returned (wrapped) by Locate when the plugin's directory
// exists but cannot be loaded; the Located still names the directory.
var ErrUnloadable = errors.New("plugin cannot be loaded")

// locatePluginDirFn is the plugin directory Locate reads; a seam for tests.
var locatePluginDirFn = config.PluginDir

// legacyDirName is the base name of the flat plugin directory, whose store is
// its sibling storeDirName (§7.1).
const (
	legacyDirName = "plugins"
	storeDirName  = "plugin-store"
	storeSuffix   = "-store"
)

// Locate returns the copy of plugin name that runs here: the active version
// in the store.
func Locate(name string) (Located, error) {
	return LocateIn(locatePluginDirFn(), name)
}

// LocateAll returns every installed plugin that loads, and the directories
// that do not, sorted by name.
func LocateAll() ([]Located, []UnloadablePlugin, error) {
	return LocateAllIn(locatePluginDirFn())
}

// StoreDirFor is the store that replaces the flat plugin directory pluginDir:
// $CONFIG/plugin-store for $CONFIG/plugins, and "<pluginDir>-store" for any
// other directory, so a test's plugin directory gets a store of its own.
func StoreDirFor(pluginDir string) string {
	clean := filepath.Clean(pluginDir)
	if filepath.Base(clean) == legacyDirName {
		return filepath.Join(filepath.Dir(clean), storeDirName)
	}
	return clean + storeSuffix
}

// OpenStore opens the store of pluginDir, first migrating the flat layout
// into it when that has not happened yet (§7.6).
func OpenStore(pluginDir string) (*store.Store, error) {
	if pluginDir == "" {
		return nil, errors.New("no plugin directory")
	}
	// A plugin directory that is not a directory names no store: it is a
	// mistake to report, as reading it always was.
	if info, err := os.Stat(pluginDir); err == nil && !info.IsDir() {
		return nil, fmt.Errorf("plugin directory %s is not a directory", pluginDir)
	}
	s, err := store.Open(StoreDirFor(pluginDir))
	if err != nil {
		return nil, err
	}
	if !readOnlyRun && s.NeedsMigration(pluginDir) {
		migrateOnce(s, pluginDir)
	}
	return s, nil
}

// ErrStoreUnavailable is a command that must write the plugin store while it
// cannot be written or a migration into it is unfinished (§7.9).
var ErrStoreUnavailable = store.ErrUnavailable

// readOnlyRun stops a run that only previews from migrating.
var readOnlyRun bool

// SetReadOnly says whether this run may migrate the flat layout; a dry run,
// which writes nothing, reads the old directory instead.
func SetReadOnly(on bool) { readOnlyRun = on }

// stopped is what stopped the migration this process tried: in general, and
// for single plugins.
type stopped struct {
	reason  string
	plugins map[string]string
}

// reasonFor is why name was not moved into the store.
func (s stopped) reasonFor(name string) string {
	if r := s.plugins[name]; r != "" {
		return r
	}
	return s.reason
}

// reasonUnfinished is said of a plugin when this run does not know more.
const reasonUnfinished = "the migration into the plugin store is unfinished"

// attempts holds, by store directory, the migration this process could not
// finish, so that it is tried and reported once.
var attempts = struct {
	sync.Mutex
	m map[string]stopped
}{m: map[string]stopped{}}

// attemptOf is what stopped this process's migration into s.
func attemptOf(s *store.Store) stopped {
	attempts.Lock()
	defer attempts.Unlock()
	if a, ok := attempts.m[s.Dir()]; ok {
		return a
	}
	return stopped{reason: reasonUnfinished}
}

// migrateOnce migrates pluginDir into s, unless this process already failed
// to, and warns when it cannot finish.
func migrateOnce(s *store.Store, pluginDir string) {
	attempts.Lock()
	defer attempts.Unlock()
	if _, tried := attempts.m[s.Dir()]; tried {
		return
	}
	results, err := s.Migrate(MigrateOptions(pluginDir, false))
	a := stopped{reason: reasonUnfinished, plugins: interrupted(results)}
	if err != nil {
		// The refusal that quotes this reason names the store as unwritable.
		a.reason = strings.TrimPrefix(err.Error(), store.ErrUnavailable.Error()+": ")
	} else if len(a.plugins) == 0 {
		return
	}
	attempts.m[s.Dir()] = a
	log.Warn("could not move the installed plugins into the plugin store; they still run from the old directory",
		"from", pluginDir, "err", describeStopped(a))
}

// interrupted are the reasons of the results an I/O error stopped.
func interrupted(results []store.MigrateResult) map[string]string {
	out := map[string]string{}
	for _, r := range results {
		if r.Status == store.StatusInterrupted {
			out[r.Name] = r.Reason
		}
	}
	return out
}

// describeStopped is one line saying what stopped a migration.
func describeStopped(a stopped) string {
	if len(a.plugins) == 0 {
		return a.reason
	}
	parts := make([]string, 0, len(a.plugins))
	for _, name := range slices.Sorted(maps.Keys(a.plugins)) {
		parts = append(parts, name+": "+a.plugins[name])
	}
	return strings.Join(parts, "; ")
}

// refuseUnfinished refuses a write while the migration of pluginDir is
// unfinished.
func refuseUnfinished(pluginDir string) error {
	s, err := OpenStore(pluginDir)
	if err != nil {
		return err
	}
	return refusePending(s, pluginDir)
}

func refusePending(s *store.Store, pluginDir string) error {
	if !s.NeedsMigration(pluginDir) {
		return nil
	}
	return fmt.Errorf("%w: %s; fix that and run `gol plugin migrate`",
		ErrStoreUnavailable, describeStopped(attemptOf(s)))
}

// writableStore is [OpenStore] for a command that must write the store.
func writableStore(pluginDir string) (*store.Store, error) {
	s, err := OpenStore(pluginDir)
	if err != nil {
		return nil, err
	}
	if err := refusePending(s, pluginDir); err != nil {
		return nil, err
	}
	return s, nil
}

// legacyCopy is a plugin still read from the flat directory because the
// migration could not finish: one the store neither holds, nor records as
// failed, nor had removed. The store's state always wins (§7.9).
type legacyCopy struct {
	name, dir string
}

func legacyCopies(pluginDir string, st *store.State) []legacyCopy {
	entries, err := os.ReadDir(pluginDir)
	if err != nil {
		return nil
	}
	var out []legacyCopy
	for _, e := range entries {
		if e.IsDir() && !storeDecides(st, e.Name()) {
			out = append(out, legacyCopy{name: e.Name(), dir: filepath.Join(pluginDir, e.Name())})
		}
	}
	return out
}

// storeDecides reports whether the store's state says what name is.
func storeDecides(st *store.State, name string) bool {
	if st.Plugin(name) != nil {
		return true
	}
	if _, removed := st.Removed[name]; removed {
		return true
	}
	return st.MigratedFrom != nil && st.MigratedFrom.Failed[name] != ""
}

// MigrateOptions is how the flat layout at pluginDir is read for a
// migration. The hook consent file beside a config directory's plugins
// directory, $CONFIG/plugin-consent.json, moves into the state of that
// directory's store, $CONFIG/plugin-store.
func MigrateOptions(pluginDir string, reimport bool) store.MigrateOpts {
	opts := store.MigrateOpts{Legacy: pluginDir, Read: readLegacy, Committed: committedManifest, Reimport: reimport}
	if clean := filepath.Clean(pluginDir); filepath.Base(clean) == legacyDirName {
		opts.ConsentFile = filepath.Join(filepath.Dir(clean), ConsentFileName)
	}
	return opts
}

// readLegacy reads a flat install's manifest as the old parser did: enabled
// and the source block are the install state the store takes over. The rest
// is checked when the plugin is loaded from the store, so a plugin that was
// broken stays visible as broken, not lost.
func readLegacy(dir string) (store.LegacyPlugin, error) {
	// The reasons are discovery's, so a plugin left behind is reported in the
	// words `plugin list` used for it before the store.
	manifestPath := filepath.Join(dir, ManifestFileName)
	if _, err := os.Stat(manifestPath); err != nil {
		return store.LegacyPlugin{}, fmt.Errorf("manifest not found: %w", err)
	}
	m, err := parseManifestFile(manifestPath)
	if err != nil {
		return store.LegacyPlugin{}, invalidManifest(err, repairHint(manifestPath))
	}
	lp := store.LegacyPlugin{Name: m.Name, Version: m.Version, Enabled: m.IsEnabled(), Source: toStoreSource(m.Source)}
	lp.Repo = stateRepo(m.Source)
	return lp, nil
}

// invalidManifest is why a plugin.yaml does not parse, the same whether the
// migration or discovery reports it.
func invalidManifest(err error, hint string) error {
	return fmt.Errorf("invalid manifest: %w%s", err, hint)
}

// repairHint says how to repair the manifest at path when its `enabled` value
// is what cannot be read, "" otherwise.
func repairHint(path string) string {
	data, err := os.ReadFile(path) //nolint:gosec // a legacy plugin.yaml
	if err != nil {
		return ""
	}
	var doc struct {
		Enabled yaml.Node `yaml:"enabled"`
	}
	if yaml.Unmarshal(data, &doc) != nil || doc.Enabled.Kind == 0 {
		return ""
	}
	var enabled *bool
	if doc.Enabled.Decode(&enabled) == nil {
		return ""
	}
	return fmt.Sprintf("; edit %s so that `enabled` is true or false, then run `gol plugin migrate`", path)
}

// committedManifest is the committed plugin.yaml of the git clone at dir.
func committedManifest(dir string) ([]byte, bool) {
	if _, err := os.Lstat(filepath.Join(dir, ".git")); err != nil {
		return nil, false
	}
	out, err := runGitFn("-C", dir, "show", "HEAD:"+ManifestFileName)
	if err != nil {
		return nil, false
	}
	return []byte(out), true
}

// stateRepo is the repo the state records for an install: the "owner/name"
// of a release, "" for any other source.
func stateRepo(src *SourceInfo) string {
	if src == nil || src.Type != sourceTypeRelease {
		return ""
	}
	return recordedRepo(src)
}

func toStoreSource(src *SourceInfo) *store.Source {
	if src == nil {
		return nil
	}
	s := store.Source(*src)
	return &s
}

func fromStoreSource(src *store.Source) *SourceInfo {
	if src == nil {
		return nil
	}
	s := SourceInfo(*src)
	return &s
}

// readStore opens the store of pluginDir and reads its state.
func readStore(pluginDir string) (*store.Store, *store.State, error) {
	s, err := OpenStore(pluginDir)
	if err != nil {
		return nil, nil, err
	}
	st, err := s.State()
	if err != nil {
		return nil, nil, err
	}
	return s, st, nil
}

// LocateIn is Locate over pluginDir, for callers and tests that hold a plugin
// directory of their own. Inside a workspace whose lock names the plugin, the
// copy is the locked version (§8.5); one that is not in the store, or holds
// other bytes than the lock's, is an error wrapping [ErrLockMissingVersion] or
// [ErrLockMismatch].
func LocateIn(pluginDir, name string) (Located, error) {
	return locateIn(pluginDir, name, currentLock)
}

// locateActive is LocateIn with no lock: the active version, which install,
// update and the index's record of an install read.
func locateActive(pluginDir, name string) (Located, error) {
	return locateIn(pluginDir, name, noLock)
}

func locateIn(pluginDir, name string, lockOf func() *activeLock) (Located, error) {
	notInstalled := fmt.Errorf("%s: %w", name, ErrNotInstalled)
	if pluginDir == "" || store.ValidateName(name) != nil {
		return Located{Name: name}, notInstalled
	}
	s, st, err := readStore(pluginDir)
	if err != nil {
		return Located{Name: name}, err
	}
	if lk := lockOf(); lk != nil {
		if c, ok := lk.choose(s, st, name); ok {
			return c.loc, c.err
		}
	}
	p := st.Plugin(name)
	if p == nil {
		if s.NeedsMigration(pluginDir) {
			return locateLegacy(pluginDir, st, name, notInstalled)
		}
		return locateFailed(st, name, notInstalled)
	}
	l := Located{Name: name, Version: p.Active, Dir: s.VersionDir(name, p.Active), Repo: p.Repo}
	if _, err := discoverVersion(l.Dir, name, p, p.Active); err != nil {
		return l, fmt.Errorf("%w: %s (%w)", ErrUnloadable, l.Dir, err)
	}
	return l, nil
}

// locateLegacy locates a plugin the unfinished migration left to be read from
// the flat directory.
func locateLegacy(pluginDir string, st *store.State, name string, notInstalled error) (Located, error) {
	for _, c := range legacyCopies(pluginDir, st) {
		if c.name != name {
			continue
		}
		p, err := discoverDir(c.dir, name, nil, "")
		if err != nil {
			return Located{Name: name, Dir: c.dir}, fmt.Errorf("%w: %s (%w)", ErrUnloadable, c.dir, err)
		}
		return located(p), nil
	}
	return locateFailed(st, name, notInstalled)
}

// locateFailed reports a legacy plugin the migration could not take in: it
// is still there, and broken.
func locateFailed(st *store.State, name string, notInstalled error) (Located, error) {
	mf := st.MigratedFrom
	if mf == nil {
		return Located{Name: name}, notInstalled
	}
	reason, failed := mf.Failed[name]
	if !failed {
		return Located{Name: name}, notInstalled
	}
	dir := filepath.Join(mf.Dir, name)
	return Located{Name: name, Dir: dir}, fmt.Errorf("%w: %s (%s)", ErrUnloadable, dir, reason)
}

// LocateAllIn is LocateAll over pluginDir. A locked plugin whose locked
// version cannot run is listed as unloadable, with the lock's reason.
func LocateAllIn(pluginDir string) ([]Located, []UnloadablePlugin, error) {
	plugins, unloadable, err := discoverHere(pluginDir)
	if err != nil {
		return nil, nil, err
	}
	out := make([]Located, 0, len(plugins))
	for _, p := range plugins {
		if p.LockErr != nil {
			unloadable = append(unloadable, lockUnloadable(p))
			continue
		}
		out = append(out, located(p))
	}
	return out, unloadable, nil
}

// lockUnloadable is the unloadable entry of a locked plugin that cannot run:
// at the directory it is in, or with none for a plugin that is not installed.
func lockUnloadable(p *DiscoveredPlugin) UnloadablePlugin {
	if p.NotInstalled {
		return UnloadablePlugin{Dir: p.Manifest.Name, Reason: p.LockErr}
	}
	return newUnloadable(p.Manifest.Name, p.Dir, p.LockErr)
}

// DiscoverListed is what `plugin list` shows: the copy of each plugin that runs
// here, as [DiscoverLocated] chooses it, and every directory that could not be
// loaded. A plugin the workspace lock names and the store does not hold is
// listed as unloadable, with the lock's reason; a locked version that cannot
// run keeps the active copy's row.
func DiscoverListed(pluginDir string) ([]*DiscoveredPlugin, []UnloadablePlugin, error) {
	plugins, unloadable, err := discoverHere(pluginDir)
	if err != nil {
		return nil, nil, err
	}
	kept := plugins[:0:0]
	for _, p := range plugins {
		if p.NotInstalled {
			unloadable = append(unloadable, lockUnloadable(p))
			continue
		}
		kept = append(kept, p)
	}
	return kept, unloadable, nil
}

// DiscoverLocated loads the copy of each plugin that runs here, as
// [LocateAllIn] chooses it, so the versioned store and a workspace lock decide
// what is registered and checked in one place (spec §13.2). A locked plugin
// whose locked version cannot run is still returned, with the active
// version's manifest for help and [DiscoveredPlugin.LockErr] set, so running
// it fails with the lock's reason instead of an unknown command.
//
// It holds only plugins the store has: the stand-in of a plugin the lock names
// and the store does not hold is for [DiscoverCommands], as the checks and
// reports that read what is installed would otherwise find it there.
func DiscoverLocated(pluginDir string) ([]*DiscoveredPlugin, error) {
	plugins, _, err := discoverHere(pluginDir)
	kept := plugins[:0:0]
	for _, p := range plugins {
		if !p.NotInstalled {
			kept = append(kept, p)
		}
	}
	return kept, err
}

// DiscoverCommands is [DiscoverLocated] with the stand-ins of the plugins the
// workspace lock names and the store does not hold (§8.9): a command under
// their name that fails with the lock's reason, exit 4, rather than being
// unknown. It is what the plugin commands are registered from.
func DiscoverCommands(pluginDir string) ([]*DiscoveredPlugin, error) {
	plugins, _, err := discoverHere(pluginDir)
	return plugins, err
}

// discoverHere is DiscoverAll with the workspace lock applied.
func discoverHere(pluginDir string) ([]*DiscoveredPlugin, []UnloadablePlugin, error) {
	plugins, unloadable, err := DiscoverAll(pluginDir)
	if err != nil || pluginDir == "" {
		return plugins, unloadable, err
	}
	lk := currentLock()
	if lk == nil {
		return plugins, unloadable, nil
	}
	s, st, err := readStore(pluginDir)
	if err != nil {
		return nil, nil, fmt.Errorf("reading plugin directory: %w", err)
	}
	for i, p := range plugins {
		plugins[i] = lk.apply(s, st, p)
	}
	plugins = append(plugins, lk.standIns(st, plugins)...)
	sort.Slice(plugins, func(i, j int) bool { return plugins[i].Manifest.Name < plugins[j].Manifest.Name })
	return plugins, unloadable, nil
}

// standIns are the stand-ins of the plugins the lock names that the store
// does not hold at all, so a command under their name fails with the lock's
// reason, exit 4, instead of being an unknown command (§8.9).
func (a *activeLock) standIns(st *store.State, have []*DiscoveredPlugin) []*DiscoveredPlugin {
	var out []*DiscoveredPlugin
	for _, name := range a.lock.Names() {
		if st.Plugin(name) != nil || slices.ContainsFunc(have, func(p *DiscoveredPlugin) bool { return p.Manifest.Name == name }) {
			continue
		}
		lp := a.lock.Plugins[name]
		enabled := true
		out = append(out, &DiscoveredPlugin{
			Manifest: &PluginManifest{
				Name: name, Enabled: &enabled,
				ShortDescription: fmt.Sprintf("locked to %s by the workspace and not installed; "+lockSyncHint, lp.Version),
			},
			LockFile: a.file, NotInstalled: true,
			LockErr: a.failure(ErrLockMissingVersion, name, lp.Version, "", lockSyncHint),
		})
	}
	return out
}

// located describes a discovered plugin.
func located(p *DiscoveredPlugin) Located {
	return Located{
		Name: p.Manifest.Name, Version: p.Manifest.Version, Dir: p.Dir, Repo: stateRepo(p.Manifest.Source),
		Locked: p.LockFile != "", LockFile: p.LockFile,
	}
}

// storeRecord finds the state of the store version directory dir: the
// plugin and version it is, and its record. ok is false for a directory that
// is not a version the store lists.
func storeRecord(dir string) (name, version string, p *store.Plugin, ok bool) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", "", nil, false
	}
	pdir := filepath.Dir(abs)
	name, version = filepath.Base(pdir), filepath.Base(abs)
	if store.ValidateName(name) != nil || store.ValidateVersion(version) != nil {
		return "", "", nil, false
	}
	s, err := store.Open(filepath.Dir(pdir))
	if err != nil || !s.HasState() {
		return "", "", nil, false
	}
	st, err := s.State()
	if err != nil {
		return "", "", nil, false
	}
	p = st.Plugin(name)
	if p == nil || p.Versions[version] == nil {
		return "", "", nil, false
	}
	return name, version, p, true
}

// applyState sets on m what the state records of version of p: whether the
// plugin is enabled and where the version came from. Whatever the package's
// own plugin.yaml says of either is ignored: it is upstream's text.
func applyState(m *PluginManifest, p *store.Plugin, version string) {
	enabled := p.Enabled
	m.Enabled = &enabled
	m.Source = nil
	if rec := p.Versions[version]; rec != nil {
		m.Source = fromStoreSource(rec.Source)
	}
}

// ErrInvalidVersion is a text that cannot be a version of the store.
var ErrInvalidVersion = store.ErrInvalidVersion

// ErrNoPreviousVersion is a rollback with nothing to go back to (§4.10).
var ErrNoPreviousVersion = store.ErrNoPreviousVersion

// RollbackResult is what a rollback changed.
type RollbackResult struct {
	From, To string
	Repo     string
}

// Rollback makes to, or the previous version when to is "", the active
// version of name (§7.5). Nothing is downloaded and no hook runs: the version
// ran its hooks when it was installed. Pruning then applies.
func Rollback(pluginDir, name, to string) (RollbackResult, error) {
	if to != "" {
		if err := store.ValidateVersion(to); err != nil {
			return RollbackResult{}, fmt.Errorf("rolling back %s: %w", name, err)
		}
	}
	s, err := writableStore(pluginDir)
	if err != nil {
		return RollbackResult{}, err
	}
	var res RollbackResult
	err = s.Update(func(st *store.State) error {
		if st.Plugin(name) == nil {
			return fmt.Errorf("rolling back %s: %w", name, notInstalledError(name))
		}
		if err := requireSameRepo(name, st.Plugin(name), to); err != nil {
			return err
		}
		from, err := st.Rollback(name, to)
		if err != nil {
			return mapStoreErr(name, err)
		}
		p := st.Plugin(name)
		if err := requireInRange(name, p.Active); err != nil {
			return err
		}
		if err := requireVersionDir(name, p.Active, s.VersionDir(name, p.Active)); err != nil {
			return err
		}
		res = RollbackResult{From: from, To: p.Active, Repo: p.Repo}
		return nil
	})
	if err != nil {
		return RollbackResult{}, err
	}
	if err := s.Prune(name); err != nil {
		log.Warn("could not prune old plugin versions", "plugin", name, "err", err)
	}
	return res, nil
}

// requireSameRepo refuses to make a version the active one when the release
// it was installed from is in another repo than the plugin's: the state keeps
// one repo per plugin, so the bytes would run under a repo that did not
// publish them. to "" is the previous version.
func requireSameRepo(name string, p *store.Plugin, to string) error {
	if to == "" {
		to = p.Previous
	}
	rec := p.Versions[to]
	if rec == nil {
		return nil
	}
	from := recordedRepo(fromStoreSource(rec.Source))
	if from == "" || p.Repo == "" || strings.EqualFold(from, p.Repo) {
		return nil
	}
	return fmt.Errorf("rolling back %s: %w: v%s came from %s and %s is now installed from %s; nothing was changed",
		name, ErrRepoMismatch, to, from, name, p.Repo)
}

// requireInRange refuses to make version the active version of a plugin gol
// requires when its Range does not allow it (§6.2).
func requireInRange(name, version string) error {
	r, ok := requiredRange(name)
	if !ok || inRange(r, true)(version) {
		return nil
	}
	return fmt.Errorf("rolling back %s: v%s is outside %s, the versions gol accepts for it; nothing was changed",
		name, version, rangeLabel(r, true))
}

// requireVersionDir refuses to switch to a version whose files are gone.
func requireVersionDir(name, version, dir string) error {
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return fmt.Errorf("rolling back %s: the files of v%s are missing from %s: %w; nothing was changed",
			name, version, dir, ErrNotInstalled)
	}
	return nil
}

// mapStoreErr names a version the store does not hold as not installed.
func mapStoreErr(name string, err error) error {
	if errors.Is(err, store.ErrNotInStore) {
		return fmt.Errorf("rolling back %s: %w (%w)", name, err, ErrNotInstalled)
	}
	return err
}

// MigrateLegacy runs, or resumes, the migration of the flat layout at
// pluginDir into its store (§7.6), re-importing plugins an older gol changed
// since. restore names a removed plugin to bring back, "" for none. It is what
// `gol plugin migrate` does. A migration it cannot finish is
// [ErrStoreUnavailable].
func MigrateLegacy(pluginDir, restore string) ([]store.MigrateResult, error) {
	s, err := store.Open(StoreDirFor(pluginDir))
	if err != nil {
		return nil, err
	}
	if _, err := os.Stat(pluginDir); errors.Is(err, os.ErrNotExist) && restore == "" {
		return []store.MigrateResult{}, nil
	}
	opts := MigrateOptions(pluginDir, true)
	opts.Restore = restore
	results, err := s.Migrate(opts)
	if errors.Is(err, store.ErrNoLegacyCopy) {
		return results, fmt.Errorf("%w (%w)", err, ErrNotInstalled)
	}
	if err != nil {
		return results, err
	}
	if failed := interrupted(results); len(failed) > 0 {
		return results, fmt.Errorf("%w: the migration is unfinished: %s",
			ErrStoreUnavailable, describeStopped(stopped{plugins: failed}))
	}
	return results, nil
}

// PlanLegacyMigration is what MigrateLegacy would do, found by reading only:
// it writes nothing, and with no flat plugin directory it finds nothing.
func PlanLegacyMigration(pluginDir string) ([]store.MigrateResult, error) {
	s, err := store.Open(StoreDirFor(pluginDir))
	if err != nil {
		return nil, err
	}
	if _, err := os.Stat(pluginDir); errors.Is(err, os.ErrNotExist) {
		return []store.MigrateResult{}, nil
	}
	return s.PlanMigration(MigrateOptions(pluginDir, true))
}

// RemoveLegacy deletes the flat plugin directory pluginDir when §7.7 allows
// it, and returns the plugins it held.
func RemoveLegacy(pluginDir string, includeFailed, dryRun bool) (string, []string, error) {
	s, err := store.Open(StoreDirFor(pluginDir))
	if err != nil {
		return "", nil, err
	}
	return s.RemoveLegacy(store.RemoveLegacyOpts{Legacy: pluginDir, IncludeFailed: includeFailed, DryRun: dryRun})
}

// ErrLegacyInUse is a refusal to remove the flat plugin directory (§7.7).
var ErrLegacyInUse = store.ErrLegacyInUse

// LegacyNote is the line `gol plugin list` prints on stderr while the flat
// plugin directory is still there after a migration (§7.6), "" otherwise.
func LegacyNote(pluginDir string) string {
	s, err := store.Open(StoreDirFor(pluginDir))
	if err != nil || !s.HasState() {
		return ""
	}
	st, err := s.State()
	if err != nil || st.MigratedFrom == nil {
		return ""
	}
	// An unfinished migration is warned about as such.
	if _, err := os.Stat(st.MigratedFrom.Dir); err != nil || s.NeedsMigration(st.MigratedFrom.Dir) {
		return ""
	}
	if failed := leftBehind(st); len(failed) > 0 {
		return fmt.Sprintf("plugins now live in %s, except %s, which could not be moved and are only in "+
			"the old directory %s; see `gol plugin list`, fix them and run `gol plugin migrate`",
			s.Dir(), strings.Join(failed, ", "), st.MigratedFrom.Dir)
	}
	return fmt.Sprintf("plugins now live in %s; the old directory %s is no longer used — "+
		"remove it with `gol plugin migrate --remove-legacy`", s.Dir(), st.MigratedFrom.Dir)
}

// leftBehind are the plugins only the old directory holds.
func leftBehind(st *store.State) []string {
	var out []string
	for _, name := range slices.Sorted(maps.Keys(st.MigratedFrom.Failed)) {
		if st.Plugin(name) == nil {
			out = append(out, name)
		}
	}
	return out
}

// VersionInfo is one installed version of a plugin, as the state records it.
type VersionInfo struct {
	Version     string
	InstalledAt string
	Verified    bool
	Active      bool
	Previous    bool
	Source      *SourceInfo
	// Describe is the version's describe status: static, ok or failed (§9.2).
	Describe string
}

// InstalledVersions lists the installed versions of name, sorted from the
// oldest, and the previous version ("" for none).
func InstalledVersions(pluginDir, name string) ([]VersionInfo, string) {
	_, st, err := readStore(pluginDir)
	if err != nil {
		return nil, ""
	}
	p := st.Plugin(name)
	if p == nil {
		return nil, ""
	}
	out := make([]VersionInfo, 0, len(p.Versions))
	for _, v := range p.InstalledVersions() {
		rec := p.Versions[v]
		out = append(out, VersionInfo{
			Version: v, InstalledAt: rec.InstalledAt, Verified: rec.Verified,
			Active: v == p.Active, Previous: v == p.Previous, Source: fromStoreSource(rec.Source),
			Describe: rec.Describe,
		})
	}
	return out, p.Previous
}

// WorkspaceOnly reports whether name is a plugin `gol plugin sync` took in for
// one workspace only (§8.9): it is not enabled anywhere else, and only that
// workspace's lock changes what version of it is installed.
func WorkspaceOnly(pluginDir, name string) bool {
	_, st, err := readStore(pluginDir)
	if err != nil {
		return false
	}
	p := st.Plugin(name)
	return p != nil && p.WorkspaceOnly
}

// The workspace lock (§8.5): inside a workspace whose lock names a plugin,
// the locked version runs. The lock is committed by whoever wrote the
// repository, so it only ever chooses among versions already in the store,
// and only one whose recorded bytes are the lock's: it cannot name a path,
// install anything or make a version run that the store took in with other
// bytes.

// ErrLockMissingVersion is a locked version that is not in the store.
var ErrLockMissingVersion = errors.New("the locked version is not installed")

// ErrLockMismatch is a locked version the store holds with other bytes than
// the lock's, or a lock with no package for this platform.
var ErrLockMismatch = errors.New("the installed version does not match the lock")

// lockSyncHint is what fixes a lock the store does not satisfy.
const lockSyncHint = "run `gol plugin sync`"

// noLockWarning is printed, once a run, in a workspace with a declaration and
// no lock.
const noLockWarning = "this workspace declares plugins but has no lock; " + lockUpdateHint

// Seams of the workspace lookup, for tests.
var (
	lockWorkingDirFn           = os.Getwd
	lockHomeDirFn              = os.UserHomeDir
	lockGetenvFn               = os.Getenv
	lockStderr       io.Writer = os.Stderr
)

// lockWarned holds the warnings this run has printed.
var lockWarned sync.Map

func init() { store.PinLive = workspace.PinLive }

// lockError is a locked plugin that cannot run. It reads as the sentence the
// user acts on, and is both its kind and [ErrUnloadable].
type lockError struct {
	kind error
	msg  string
}

func (e *lockError) Error() string { return e.msg }

func (e *lockError) Unwrap() []error { return []error{e.kind, ErrUnloadable} }

// activeLock is the lock that applies here.
type activeLock struct {
	root string
	file string
	lock *workspace.Lock
	// stale is why the lock does not match its declaration, "" when it does.
	stale string
}

// Lock statuses of a plugin here (§4.7).
const (
	LockUnlocked  = "unlocked"
	LockSatisfied = "satisfied"
	LockMissing   = "missing"
	LockMismatch  = "mismatch"
)

// LockState is what the workspace lock here says of a plugin.
type LockState struct {
	Status    string
	Workspace string
	Version   string
}

// LockStateOf is what the workspace lock here says of name: unlocked when
// there is no lock or it does not name the plugin, else whether the store
// holds the locked version with the lock's bytes.
func LockStateOf(pluginDir, name string) LockState {
	lk := currentLock()
	if lk == nil {
		return LockState{Status: LockUnlocked}
	}
	lp, ok := lk.lock.Plugins[name]
	if !ok {
		return LockState{Status: LockUnlocked}
	}
	out := LockState{Status: LockMissing, Workspace: lk.root, Version: lp.Version}
	s, st, err := readStore(pluginDir)
	if err != nil {
		return out
	}
	c, _ := lk.choose(s, st, name)
	switch {
	case c.err == nil:
		out.Status = LockSatisfied
	case !errors.Is(c.err, ErrLockMissingVersion) && !errors.Is(c.err, ErrLockStale):
		out.Status = LockMismatch
	}
	return out
}

// LockedBy lists, sorted, the workspaces whose lock pins version of name and
// still names it.
func LockedBy(pluginDir, name, version string) []string {
	out := []string{}
	_, st, err := readStore(pluginDir)
	if err != nil {
		return out
	}
	for _, ws := range st.PinnedBy(name, version) {
		if workspace.PinLive(ws, name, version) {
			out = append(out, ws)
		}
	}
	slices.Sort(out)
	return out
}

func noLock() *activeLock { return nil }

// CurrentWorkspace is the workspace the current directory is in, false when
// it is in none or GOLEM_PLUGIN_LOCK=off.
func CurrentWorkspace() (workspace.Workspace, bool) {
	if workspace.Disabled(lockGetenvFn) {
		return workspace.Workspace{}, false
	}
	cwd, err := lockWorkingDirFn()
	if err != nil {
		return workspace.Workspace{}, false
	}
	home, _ := lockHomeDirFn()
	w, found, err := workspace.FindWith(cwd, home, workspace.FindOpts{Warn: warnIgnored})
	if err != nil || !found {
		return workspace.Workspace{}, false
	}
	return w, true
}

// LockDisabled reports whether GOLEM_PLUGIN_LOCK=off turns the lock off.
func LockDisabled() bool { return workspace.Disabled(lockGetenvFn) }

// currentLock is the lock of the workspace the current directory is in, nil
// for none. A workspace with a declaration and no lock, or a lock gol cannot
// read, runs the active versions, with a warning.
func currentLock() *activeLock {
	w, ok := CurrentWorkspace()
	if !ok {
		return nil
	}
	l, err := workspace.ReadLock(w)
	if errors.Is(err, os.ErrNotExist) {
		warnOnce(noLockWarning)
		return nil
	}
	if err != nil {
		warnOnce(fmt.Sprintf("ignoring the workspace lock: %s", index.CleanLine(err.Error())))
		return nil
	}
	return &activeLock{root: w.Root, file: w.LockPath(), lock: l, stale: staleReason(w, l)}
}

// staleReason says why l was not generated from the declaration as it is
// now, "" when it was. A lock that is not current only ever chooses the
// version that is active anyway (§8.9).
func staleReason(w workspace.Workspace, l *workspace.Lock) string {
	d, err := workspace.ReadDeclaration(w)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return "the workspace has no declaration the lock could come from"
	case err != nil:
		return "the declaration cannot be read"
	case l.Stale(d):
		return "the lock is older than the declaration"
	}
	return ""
}

// warnIgnored reports a workspace that is not this user's, once per run.
func warnIgnored(root, reason string) {
	warnOnce(fmt.Sprintf("ignoring the workspace at %s: %s", index.CleanLine(root), index.CleanLine(reason)))
}

// warnOnce prints msg the first time this run asks.
func warnOnce(msg string) {
	if _, seen := lockWarned.LoadOrStore(msg, true); seen {
		return
	}
	_, _ = fmt.Fprintf(lockStderr, "warning: %s\n", msg)
}

// lockChoice is the copy of a locked plugin that runs, or why none can.
type lockChoice struct {
	loc   Located
	found *DiscoveredPlugin
	err   error
}

// choose applies the lock to name; ok is false when the lock does not name
// it.
func (a *activeLock) choose(s *store.Store, st *store.State, name string) (c lockChoice, ok bool) {
	lp, ok := a.lock.Plugins[name]
	if !ok {
		return lockChoice{}, false
	}
	c.loc = Located{Name: name, Version: lp.Version, Locked: true, LockFile: a.file}
	p := st.Plugin(name)
	if p == nil || p.Versions[lp.Version] == nil {
		c.err = a.failure(ErrLockMissingVersion, name, lp.Version, "", lockSyncHint)
		return c, true
	}
	// The repo is the store's record of that version, never the lock's text.
	c.loc.Repo = recordedRepo(fromStoreSource(p.Versions[lp.Version].Source))
	if c.loc.Repo == "" {
		c.loc.Repo = p.Repo
	}
	c.loc.Dir = s.VersionDir(name, lp.Version)
	if err := a.unsynced(st, p, name, lp.Version); err != nil {
		c.err = err
		return c, true
	}
	if why := lockedBytes(p.Versions[lp.Version], lp); why != "" {
		c.err = a.failure(ErrLockMismatch, name, lp.Version, why, lockSyncHint)
		return c, true
	}
	found, err := discoverVersion(c.loc.Dir, name, p, lp.Version)
	if err != nil {
		c.err = fmt.Errorf("%w: %s (%w)", ErrUnloadable, c.loc.Dir, err)
		return c, true
	}
	if p.WorkspaceOnly && !p.Enabled {
		// Taken in by a sync for this workspace only: it runs here, though
		// it is not enabled anywhere else.
		enabled := true
		found.Manifest.Enabled = &enabled
	}
	found.LockFile = a.file
	c.found = found
	return c, true
}

// unsynced refuses a locked version that this user has not synced (§8.9): a
// committed file chooses nothing but the active version until `gol plugin
// sync` has been run on it, which records the pin. A lock that is older than
// its declaration is not synced either. A plugin only a workspace has is
// always held to this, as its only version is also its active one.
func (a *activeLock) unsynced(st *store.State, p *store.Plugin, name, version string) error {
	if version == p.Active && !p.WorkspaceOnly {
		return nil
	}
	if a.stale != "" {
		return a.failure(ErrLockStale, name, version, a.stale, lockUpdateHint)
	}
	if st.Pins[a.root][name] != version {
		return a.failure(ErrLockMissingVersion, name, version, "it has not been synced for this workspace", lockSyncHint)
	}
	return nil
}

// failure is the error of a locked version that cannot run.
func (a *activeLock) failure(kind error, name, version, why, hint string) error {
	msg := fmt.Sprintf("%s is locked to %s by %s; %s", name, version, a.file, hint)
	if why != "" {
		msg = fmt.Sprintf("%s is locked to %s by %s, but %s; %s", name, version, a.file, why, hint)
	}
	return &lockError{kind: kind, msg: msg}
}

// lockedBytes says how the stored version differs from the lock's package for
// this platform, "" when it is that package.
func lockedBytes(rec *store.Version, lp workspace.LockedPlugin) string {
	platform := currentPlatform()
	asset, ok := lp.Asset(platform)
	if !ok {
		return "the lock has no package for " + platform
	}
	if rec.Source == nil || rec.Source.SHA256 == "" {
		return "the installed copy has no recorded checksum"
	}
	got, err := normalizeSHA256(rec.Source.SHA256)
	if err != nil || got != asset.SHA256 {
		return "the installed copy's sha256 is not the lock's"
	}
	return ""
}

// apply replaces the active copy of a plugin by the one the lock chooses. A
// locked version that cannot run keeps the active manifest, for help, with
// the reason running it fails.
func (a *activeLock) apply(s *store.Store, st *store.State, active *DiscoveredPlugin) *DiscoveredPlugin {
	c, ok := a.choose(s, st, active.Manifest.Name)
	switch {
	case !ok:
		return active
	case c.err == nil:
		return c.found
	}
	failed := *active
	failed.LockFile, failed.LockErr = a.file, c.err
	return &failed
}
