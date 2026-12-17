package plugin

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/charmbracelet/log"
	"gopkg.in/yaml.v3"

	"github.com/duplicateguid/golem/projects/golem/internal/config"
	"github.com/duplicateguid/golem/projects/golem/internal/plugin/store"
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
		a.reason = err.Error()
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
// directory of their own.
func LocateIn(pluginDir, name string) (Located, error) {
	notInstalled := fmt.Errorf("%s: %w", name, ErrNotInstalled)
	if pluginDir == "" || store.ValidateName(name) != nil {
		return Located{Name: name}, notInstalled
	}
	s, st, err := readStore(pluginDir)
	if err != nil {
		return Located{Name: name}, err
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

// LocateAllIn is LocateAll over pluginDir.
func LocateAllIn(pluginDir string) ([]Located, []UnloadablePlugin, error) {
	plugins, unloadable, err := DiscoverAll(pluginDir)
	if err != nil {
		return nil, nil, err
	}
	out := make([]Located, 0, len(plugins))
	for _, p := range plugins {
		out = append(out, located(p))
	}
	return out, unloadable, nil
}

// DiscoverLocated loads the copy of each plugin that runs here, as
// [LocateAllIn] chooses it, so the versioned store and a workspace lock decide
// what is registered and checked in one place (spec §13.2).
func DiscoverLocated(pluginDir string) ([]*DiscoveredPlugin, error) {
	all, _, err := LocateAllIn(pluginDir)
	if err != nil {
		return nil, err
	}
	out := make([]*DiscoveredPlugin, 0, len(all))
	for _, l := range all {
		p, err := DiscoverOne(l.Dir)
		if err != nil {
			continue // it changed since it was located: as if never found
		}
		out = append(out, p)
	}
	return out, nil
}

// located describes a discovered plugin.
func located(p *DiscoveredPlugin) Located {
	return Located{
		Name: p.Manifest.Name, Version: p.Manifest.Version, Dir: p.Dir, Repo: stateRepo(p.Manifest.Source),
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

// requireInRange refuses to make version the active version of a plugin gol
// requires when its Range does not allow it (§6.2).
func requireInRange(name, version string) error {
	major, ok := requiredMajor(name)
	if !ok || inRange(major, true)(version) {
		return nil
	}
	return fmt.Errorf("rolling back %s: v%s is outside %s, the versions gol accepts for it; nothing was changed",
		name, version, rangeLabel(major, true))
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
		})
	}
	return out, p.Previous
}
