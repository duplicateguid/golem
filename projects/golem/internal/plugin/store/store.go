// Package store is the versioned plugin store (plugin spec §7): one complete
// tree per installed version under <store>/<name>/<version>/, and a state file
// that names the active version of each plugin and holds what used to be
// written into a plugin's own plugin.yaml (enabled, source), hook consent and
// workspace pins.
//
// Readers never lock: they read state.json once and use only the version
// directories it names. Writers take an advisory lock on <store>/.lock and
// replace state.json atomically, so a reader sees the old or the new state,
// never a mix.
package store

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	// StateFileName is the state file inside the store.
	StateFileName = "state.json"
	// MigrationFileName records a migration from the flat layout in progress.
	MigrationFileName = "migration.json"
	// RegistryFileName is the start-up index derived from the state (§9.5).
	RegistryFileName = "registry.json"

	lockFileName  = ".lock"
	stagingPrefix = ".staging-"
	trashPrefix   = ".trash-"
	schemaVersion = 1
	dirMode       = 0o755
	fileMode      = 0o644
	privateMode   = 0o600
	errFmtWrap    = "%w %q"

	// DescribeStatic is the describe status of a version that has not opted
	// in, or has not been asked (§4.7).
	DescribeStatic = "static"
	// DescribeOK is a version that described itself (§9.2): its describe
	// cache sits beside its directory.
	DescribeOK = "ok"
	// DescribeFailed is a version that opted in and did not answer; its
	// manifest is used instead.
	DescribeFailed = "failed"
	// DescribeSuffix follows a version in the name of its describe cache,
	// <store>/<name>/<version>.describe.json (§7.1).
	DescribeSuffix = ".describe.json"
)

var (
	// ErrInvalidName is a plugin name the store cannot hold as a directory.
	ErrInvalidName = errors.New("invalid plugin name")
	// ErrInvalidVersion is a version the store cannot hold as a directory.
	ErrInvalidVersion = errors.New("invalid plugin version")
	// ErrVersionExists is returned by a commit whose version directory exists.
	ErrVersionExists = errors.New("version is already in the store")
	// ErrNotInStore is a plugin, or version, the state does not list.
	ErrNotInStore = errors.New("not in the plugin store")
	// ErrUnavailable is a store that cannot be written now.
	ErrUnavailable = errors.New("the plugin store cannot be written")
)

// unavailable marks err as the store being unwritable.
func unavailable(err error) error { return fmt.Errorf("%w: %w", ErrUnavailable, err) }

// nameRe is the widest name the store holds: the strict command rule
// ([a-z0-9][a-z0-9-]*) is applied by every command, and this one keeps a
// plugin migrated under an older, looser name removable. Both are single path
// elements that never start with a dot, so neither can be a staging, trash or
// lock entry, nor escape the store.
var nameRe = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9._-]*[A-Za-z0-9_-])?$`)

// versionRe is what a version directory may be called: the name rule's
// characters plus '+' (§7.1).
var versionRe = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9.+_-]*[A-Za-z0-9+_-])?$`)

// reservedNames are the store's own files, which no plugin may shadow.
var reservedNames = []string{StateFileName, MigrationFileName, RegistryFileName}

// ValidateName refuses a name that is not a single, safe path element.
func ValidateName(name string) error {
	if !nameRe.MatchString(name) || !filepath.IsLocal(name) ||
		slices.ContainsFunc(reservedNames, func(r string) bool { return strings.EqualFold(r, name) }) {
		return fmt.Errorf(errFmtWrap, ErrInvalidName, name)
	}
	return nil
}

// ValidateVersion refuses a version that cannot name a directory of the store.
func ValidateVersion(version string) error {
	if !versionRe.MatchString(version) || !filepath.IsLocal(version) {
		return fmt.Errorf(errFmtWrap+": a version is letters, digits, '.', '+', '_' and '-'", ErrInvalidVersion, version)
	}
	return nil
}

// Source is where one version came from: [plugin.SourceInfo] field for field,
// so the two convert into each other.
type Source struct {
	Type       string `json:"type"`
	URL        string `json:"url"`
	Ref        string `json:"ref"`
	AssetName  string `json:"assetName"`
	LocalPath  string `json:"localPath"`
	AssetURL   string `json:"assetUrl"`
	SHA256     string `json:"sha256"`
	ReleaseTag string `json:"releaseTag"`
	Platform   string `json:"platform"`
}

// Version is one installed version of a plugin.
type Version struct {
	InstalledAt string  `json:"installedAt"`
	Verified    bool    `json:"verified"`
	Describe    string  `json:"describe"`
	Source      *Source `json:"source,omitempty"`
	// Imported is a copy re-imported from the old layout as an inactive
	// version, which pruning keeps for rollback (§7.9).
	Imported bool `json:"imported,omitempty"`
}

// Plugin is the state of one installed plugin.
type Plugin struct {
	Enabled  bool                `json:"enabled"`
	Active   string              `json:"active"`
	Previous string              `json:"previous"`
	Repo     string              `json:"repo"`
	Versions map[string]*Version `json:"versions"`
	// WorkspaceOnly marks a plugin `gol plugin sync` took in from a repo the
	// user never added (§8.9): it is not enabled and runs only in a workspace
	// whose pin names a version of it. Enabling it clears the mark.
	WorkspaceOnly bool `json:"workspaceOnly,omitempty"`
}

// ActiveVersion is the record of the active version, nil when there is none.
func (p *Plugin) ActiveVersion() *Version {
	if p == nil {
		return nil
	}
	return p.Versions[p.Active]
}

// InstalledVersions lists the versions in the store, oldest first.
func (p *Plugin) InstalledVersions() []string {
	if p == nil {
		return []string{}
	}
	out := make([]string, 0, len(p.Versions))
	for v := range p.Versions {
		out = append(out, v)
	}
	slices.SortFunc(out, CompareVersions)
	return out
}

// MigratedFrom records the migration from the flat layout (§7.6, §7.7).
type MigratedFrom struct {
	Dir string `json:"dir"`
	At  string `json:"at"`
	// Digests are the SHA-256 of each migrated plugin's legacy plugin.yaml.
	Digests map[string]string `json:"digests"`
	// Failed are the legacy plugins that could not be migrated, with why.
	Failed map[string]string `json:"failed,omitempty"`
}

// State is the content of state.json (§7.3).
type State struct {
	Schema       int                          `json:"schema"`
	Generation   int64                        `json:"generation"`
	MigratedFrom *MigratedFrom                `json:"migratedFrom,omitempty"`
	Plugins      map[string]*Plugin           `json:"plugins"`
	Pins         map[string]map[string]string `json:"pins,omitempty"`
	Consent      json.RawMessage              `json:"consent,omitempty"`
	// Removed are the tombstones: the plugins the user removed, and when. A
	// migration does not bring them back (§7.9).
	Removed map[string]string `json:"removed,omitempty"`
}

// Plugin returns the state of name, nil when it is not installed.
func (st *State) Plugin(name string) *Plugin {
	if st == nil {
		return nil
	}
	return st.Plugins[name]
}

// Names lists the installed plugins, sorted.
func (st *State) Names() []string {
	out := make([]string, 0, len(st.Plugins))
	for name := range st.Plugins {
		out = append(out, name)
	}
	slices.Sort(out)
	return out
}

func newState() *State {
	return &State{Schema: schemaVersion, Plugins: map[string]*Plugin{}}
}

// Store is a plugin store rooted at one directory.
type Store struct {
	dir string
}

// Open returns the store at dir. Nothing is created until something is
// written.
func Open(dir string) (*Store, error) {
	if dir == "" {
		return nil, errors.New("no plugin store directory")
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, fmt.Errorf("resolving the plugin store %s: %w", dir, err)
	}
	return &Store{dir: abs}, nil
}

// Dir is the store's root directory.
func (s *Store) Dir() string { return s.dir }

func (s *Store) statePath() string { return filepath.Join(s.dir, StateFileName) }

// HasState reports whether the store has a state file.
func (s *Store) HasState() bool {
	_, err := os.Stat(s.statePath())
	return err == nil
}

// State reads the state file without locking. A store with no state file has
// an empty state. Every name and version it lists is validated, so nothing
// read from it can name a directory outside the store.
func (s *Store) State() (*State, error) {
	data, err := os.ReadFile(s.statePath())
	if errors.Is(err, fs.ErrNotExist) {
		return newState(), nil
	}
	if err != nil {
		return nil, fmt.Errorf("reading the plugin state: %w", err)
	}
	return parseState(data, s.statePath())
}

// parseState decodes and checks a state file.
func parseState(data []byte, path string) (*State, error) {
	st := newState()
	if err := json.Unmarshal(data, st); err != nil {
		return nil, fmt.Errorf("reading the plugin state %s: %w", path, err)
	}
	if st.Plugins == nil {
		st.Plugins = map[string]*Plugin{}
	}
	if err := st.check(); err != nil {
		return nil, fmt.Errorf("the plugin state %s is not valid: %w", path, err)
	}
	return st, nil
}

// check refuses a state whose names or versions could not be directories of
// the store.
func (st *State) check() error {
	for name, p := range st.Plugins {
		if err := ValidateName(name); err != nil {
			return err
		}
		if p == nil {
			delete(st.Plugins, name)
			continue
		}
		if err := p.check(); err != nil {
			return fmt.Errorf("plugin %q: %w", name, err)
		}
	}
	return nil
}

func (p *Plugin) check() error {
	if p.Versions == nil {
		p.Versions = map[string]*Version{}
	}
	for v, rec := range p.Versions {
		if err := ValidateVersion(v); err != nil {
			return err
		}
		if rec == nil {
			p.Versions[v] = &Version{}
		}
	}
	for _, v := range []string{p.Active, p.Previous} {
		if v == "" {
			continue
		}
		if _, ok := p.Versions[v]; !ok {
			return fmt.Errorf("version %q is not installed", v)
		}
	}
	if p.Active == "" {
		return errors.New("no active version")
	}
	return nil
}

// Update reads the state under the store's lock, applies fn and writes the
// result, with its generation incremented. An error from fn writes nothing.
func (s *Store) Update(fn func(*State) error) error {
	return s.update(lockWait, fn)
}

// update is Update waiting up to wait for the lock.
func (s *Store) update(wait time.Duration, fn func(*State) error) error {
	unlock, err := s.lock(wait)
	if err != nil {
		return err
	}
	defer unlock()
	st, err := s.State()
	if err != nil {
		return err
	}
	if err := fn(st); err != nil {
		return err
	}
	return s.write(st)
}

// write replaces state.json: a temporary file in the store, synced, renamed
// over the old one, and the directory synced.
func (s *Store) write(st *State) error {
	st.Schema = schemaVersion
	st.Generation++
	if err := st.check(); err != nil {
		return fmt.Errorf("refusing to write the plugin state: %w", err)
	}
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return fmt.Errorf("encoding the plugin state: %w", err)
	}
	if err := writeStateFn(s.statePath(), append(data, '\n')); err != nil {
		return unavailable(err)
	}
	return nil
}

// writeStateFn writes state.json; a seam for tests.
var writeStateFn = writeFileAtomic

// writeFileAtomic replaces path with data through a temporary file beside it.
// The state holds hook consent decisions, kept private as the consent file
// was.
func writeFileAtomic(path string, data []byte) error {
	return replaceFile(path, data, privateMode)
}

// replaceFile is writeFileAtomic with the mode of the new file. A link at
// path is replaced, not followed.
func replaceFile(path string, data []byte, mode fs.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, dirMode); err != nil {
		return fmt.Errorf("creating %s: %w", dir, err)
	}
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return fmt.Errorf("writing %s: %w", path, err)
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	_, err = tmp.Write(data)
	if err == nil {
		err = tmp.Sync()
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Chmod(tmp.Name(), mode)
	}
	if err == nil {
		err = os.Rename(tmp.Name(), path)
	}
	if err != nil {
		return fmt.Errorf("writing %s: %w", path, err)
	}
	syncDir(dir)
	return nil
}

// syncDir flushes a directory's entries; where that is not possible the
// rename is still atomic, only not yet durable.
func syncDir(dir string) {
	d, err := os.Open(dir) //nolint:gosec // the store's own directory
	if err != nil {
		return
	}
	_ = d.Sync()
	_ = d.Close()
}

// PluginDir is the directory holding every version of name.
func (s *Store) PluginDir(name string) (string, error) {
	if err := ValidateName(name); err != nil {
		return "", err
	}
	return filepath.Join(s.dir, name), nil
}

// VersionPath returns the directory of version of name, refusing a name or version
// that is not a single safe path element.
func (s *Store) VersionPath(name, version string) (string, error) {
	pdir, err := s.PluginDir(name)
	if err != nil {
		return "", err
	}
	if err := ValidateVersion(version); err != nil {
		return "", err
	}
	return filepath.Join(pdir, version), nil
}

// VersionDir is the directory of version of name, "" when either cannot name
// a directory of the store.
func (s *Store) VersionDir(name, version string) string {
	dir, err := s.VersionPath(name, version)
	if err != nil {
		return ""
	}
	return dir
}

// DescribePath is the describe cache of version of name, beside the
// version's directory (§7.1, §9.2).
func (s *Store) DescribePath(name, version string) (string, error) {
	dir, err := s.VersionPath(name, version)
	if err != nil {
		return "", err
	}
	return dir + DescribeSuffix, nil
}

// SetDescribe records status as the describe status of version of name, in
// one locked update that also writes data as the version's describe cache, or
// removes the cache when data is nil.
func (s *Store) SetDescribe(name, version, status string, data []byte) error {
	path, err := s.DescribePath(name, version)
	if err != nil {
		return err
	}
	return s.Update(func(st *State) error {
		rec := st.Plugin(name).versionRecord(version)
		if rec == nil {
			return fmt.Errorf("%w: %s %s", ErrNotInStore, name, version)
		}
		if data == nil {
			if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
		} else if err := replaceFile(path, data, fileMode); err != nil {
			return err
		}
		rec.Describe = status
		return nil
	})
}

// versionRecord is the record of version, nil when p or it is missing.
func (p *Plugin) versionRecord(version string) *Version {
	if p == nil {
		return nil
	}
	return p.Versions[version]
}

// Stage creates an empty staging directory for a new version of name, beside
// its versions so that commit is a rename. commit moves it to the version's
// directory and fails with ErrVersionExists when that exists; abort removes
// it. The caller holds the lock from Stage to commit.
func (s *Store) Stage(name string) (staging string, commit func(version string) error, abort func(), err error) {
	pdir, err := s.PluginDir(name)
	if err != nil {
		return "", nil, nil, err
	}
	if err := os.MkdirAll(pdir, dirMode); err != nil {
		return "", nil, nil, fmt.Errorf("creating %s: %w", pdir, err)
	}
	staging, err = os.MkdirTemp(pdir, stagingPrefix+"*")
	if err != nil {
		return "", nil, nil, fmt.Errorf("creating a staging directory for %s: %w", name, err)
	}
	commit, abort = s.stagingHandles(name, pdir, staging)
	return staging, commit, abort, nil
}

// ReserveStaging names a staging directory a later StageAt will create for
// name, without creating anything or taking the lock: so that a question can
// name the directory a hook will run in before the store is locked.
func (s *Store) ReserveStaging(name string) (string, error) {
	pdir, err := s.PluginDir(name)
	if err != nil {
		return "", err
	}
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("naming a staging directory for %s: %w", name, err)
	}
	return filepath.Join(pdir, stagingPrefix+hex.EncodeToString(b[:])), nil
}

// StageAt is Stage for the directory ReserveStaging named. It fails when that
// directory is not a staging directory of name or already exists.
func (s *Store) StageAt(name, staging string) (commit func(version string) error, abort func(), err error) {
	pdir, err := s.PluginDir(name)
	if err != nil {
		return nil, nil, err
	}
	if filepath.Dir(staging) != pdir || !strings.HasPrefix(filepath.Base(staging), stagingPrefix) {
		return nil, nil, fmt.Errorf("%s is not a staging directory of %s", staging, name)
	}
	if err := os.MkdirAll(pdir, dirMode); err != nil {
		return nil, nil, fmt.Errorf("creating %s: %w", pdir, err)
	}
	if err := os.Mkdir(staging, dirMode); err != nil {
		return nil, nil, fmt.Errorf("creating the staging directory for %s: %w", name, err)
	}
	commit, abort = s.stagingHandles(name, pdir, staging)
	return commit, abort, nil
}

// stagingHandles registers staging as in flight and returns the functions
// that move it into the store and remove it.
func (s *Store) stagingHandles(name, pdir, staging string) (commit func(version string) error, abort func()) {
	inFlight.add(staging)
	abort = func() {
		inFlight.remove(staging)
		_ = os.RemoveAll(staging)
		// A plugin's directory this staging created and nothing else uses
		// goes with it; one with versions in it stays (Remove fails).
		_ = os.Remove(pdir)
	}
	commit = func(version string) error {
		dst, err := s.VersionPath(name, version)
		if err != nil {
			return err
		}
		if _, err := os.Lstat(dst); err == nil {
			return fmt.Errorf("%s %s: %w", name, version, ErrVersionExists)
		}
		if err := os.Rename(staging, dst); err != nil {
			return fmt.Errorf("moving %s %s into the store: %w", name, version, err)
		}
		inFlight.remove(staging)
		syncDir(pdir)
		return nil
	}
	return commit, abort
}

// Displace moves the directory of version of name aside, so a replacement can
// take its place. restore puts it back; discard deletes it.
func (s *Store) Displace(name, version string) (restore func() error, discard func(), err error) {
	dir, err := s.VersionPath(name, version)
	if err != nil {
		return nil, nil, err
	}
	trash := filepath.Join(filepath.Dir(dir), trashPrefix+randomSuffix())
	if err := os.Rename(dir, trash); err != nil {
		return nil, nil, fmt.Errorf("setting aside %s %s: %w", name, version, err)
	}
	restore = func() error {
		_ = os.RemoveAll(dir)
		return os.Rename(trash, dir)
	}
	discard = func() { _ = os.RemoveAll(trash) }
	return restore, discard, nil
}

// RemovePlugin drops name's state entry, leaving a tombstone, and then
// deletes every version of it: nothing is deleted unless the state says it is
// gone.
func (s *Store) RemovePlugin(name string) error {
	pdir, err := s.PluginDir(name)
	if err != nil {
		return err
	}
	unlock, err := s.Lock()
	if err != nil {
		return err
	}
	defer unlock()
	if err := s.Update(func(st *State) error { return st.remove(name) }); err != nil {
		return err
	}
	trash := filepath.Join(s.dir, trashPrefix+name+"-"+randomSuffix())
	if err := os.Rename(pdir, trash); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("deleting the files of plugin %q in %s: %w", name, pdir, err)
	}
	_ = os.RemoveAll(trash)
	return nil
}

// remove drops name from the state and records that the user removed it.
func (st *State) remove(name string) error {
	if st.Plugin(name) == nil {
		return fmt.Errorf("plugin %q: %w", name, ErrNotInStore)
	}
	delete(st.Plugins, name)
	st.Unpin(name)
	if st.MigratedFrom != nil {
		delete(st.MigratedFrom.Failed, name)
	}
	if st.Removed == nil {
		st.Removed = map[string]string{}
	}
	st.Removed[name] = Now()
	return nil
}

// randomSuffix names a scratch directory.
func randomSuffix() string {
	b := make([]byte, 6)
	if _, err := rand.Read(b); err != nil {
		return strconv.FormatInt(time.Now().UnixNano(), 36)
	}
	return hex.EncodeToString(b)
}

// CompareVersions orders two versions by their dotted numeric parts, then a
// prerelease below its release, then as text, so "1.10.0" is newer than
// "1.9.0" and "1.0.0-rc1" older than "1.0.0".
func CompareVersions(a, b string) int {
	as, bs := versionParts(a), versionParts(b)
	for i := 0; i < len(as) && i < len(bs); i++ {
		if c := compareParts(as[i], bs[i]); c != 0 {
			return c
		}
	}
	switch {
	case len(as) != len(bs):
		return len(as) - len(bs)
	case isPrerelease(a) != isPrerelease(b):
		if isPrerelease(a) {
			return -1
		}
		return 1
	default:
		return strings.Compare(a, b)
	}
}

func isPrerelease(v string) bool {
	v, _, _ = strings.Cut(v, "+")
	return strings.Contains(v, "-")
}

func versionParts(v string) []string {
	v = strings.TrimPrefix(v, "v")
	v, _, _ = strings.Cut(v, "+")
	core, _, _ := strings.Cut(v, "-")
	return strings.Split(core, ".")
}

func compareParts(a, b string) int {
	an, aErr := strconv.Atoi(a)
	bn, bErr := strconv.Atoi(b)
	if aErr == nil && bErr == nil {
		return an - bn
	}
	return strings.Compare(a, b)
}
