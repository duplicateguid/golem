package store

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"

	"gopkg.in/yaml.v3"
)

// Migration from the flat layout, $CONFIG/plugins/<name>/, into the store
// (§7.6). The legacy directory is only ever read: it is the backup, and an
// older gol run against the same config keeps working from it.

// Result statuses of a migrated plugin.
const (
	StatusMigrated = "migrated"
	StatusSkipped  = "skipped"
	// StatusFailed is a legacy copy that cannot be read or does not validate.
	StatusFailed = "failed"
	// StatusInterrupted is a plugin an I/O error stopped: the journal is kept
	// and the next run tries again (§7.9).
	StatusInterrupted = "interrupted"
	// StatusWouldMigrate is what a dry run reports for a plugin the migration
	// would take in.
	StatusWouldMigrate = "would-migrate"
)

// ErrNoLegacyCopy is a re-import of a plugin the old directory does not hold.
var ErrNoLegacyCopy = errors.New("the old plugin directory holds no such plugin")

// Why a plugin was left alone, or how it came in.
const (
	reasonInStore  = "already in the store"
	reasonRemoved  = "removed; bring it back with `gol plugin migrate --reimport %s`"
	reasonInactive = "added as an inactive version; `gol plugin rollback %s --to %s` switches to it"

	// importSuffix names an imported copy of a version the store already
	// holds with other contents.
	importSuffix    = "%s+legacy.%s"
	importDigestLen = 8
)

const (
	manifestName      = "plugin.yaml"
	migrateStaging    = stagingPrefix + "migrate"
	keySource         = "source"
	keyEnabled        = "enabled"
	errFmtMigrateRead = "reading %s: %w"
)

// Steps after which a migration can be interrupted, for the tests that do it.
const (
	stepCopied  = "copied"
	stepRenamed = "renamed"
	stepDone    = "done"
	stepState   = "state"
)

// interruptFn is called after each step of a migration; a test makes it fail
// to interrupt the migration there.
var interruptFn = func(step, name string) error { return nil }

// interruption is an interruptFn failure: it stops the migration where it
// is, as a crash would, instead of being recorded against one plugin.
type interruption struct{ error }

func (i interruption) Unwrap() error { return i.error }

func interrupt(step, name string) error {
	if err := interruptFn(step, name); err != nil {
		return interruption{err}
	}
	return nil
}

// LegacyPlugin is what the old manifest of a legacy plugin says.
type LegacyPlugin struct {
	Name    string
	Version string
	Enabled bool
	Source  *Source
	Repo    string
}

// MigrateOpts says how to read the legacy layout.
type MigrateOpts struct {
	// Legacy is the flat plugin directory.
	Legacy string
	// Read reads a legacy plugin's manifest with the old parser.
	Read func(dir string) (LegacyPlugin, error)
	// Committed returns the committed plugin.yaml of a git clone at dir, and
	// false when dir is not a clone or the file is not committed.
	Committed func(dir string) ([]byte, bool)
	// ConsentFile is the hook consent file the state's consent section
	// replaces, "" for none.
	ConsentFile string
	// Reimport re-imports legacy plugins changed since they were migrated,
	// as `gol plugin migrate` does.
	Reimport bool
	// Restore is a removed plugin to bring back, "" for none.
	Restore string
}

// MigrateResult is what happened to one legacy plugin.
type MigrateResult struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	Status  string `json:"status"`
	Reason  string `json:"reason,omitempty"`
}

// journal is migration.json: the plugins already copied by a migration that
// may have been interrupted.
type journal struct {
	Schema    int      `json:"schema"`
	From      string   `json:"from"`
	StartedAt string   `json:"startedAt"`
	Done      []string `json:"done"`
	// Reimport is that the interrupted run was re-importing changes.
	Reimport bool `json:"reimport,omitempty"`
}

func (s *Store) journalPath() string { return filepath.Join(s.dir, MigrationFileName) }

// NeedsMigration reports whether legacy holds plugins the store has not taken
// in, or a migration of it was interrupted.
func (s *Store) NeedsMigration(legacy string) bool {
	if _, err := os.Stat(s.journalPath()); err == nil {
		return true
	}
	abs, err := filepath.Abs(legacy)
	if err != nil {
		return false
	}
	st, err := s.State()
	if err != nil || (st.MigratedFrom != nil && st.MigratedFrom.Dir == abs) {
		return false
	}
	// It starts only where at least one subdirectory holds a plugin.yaml
	// (§7.6); it then takes in every subdirectory.
	return slices.ContainsFunc(legacyPlugins(abs), func(name string) bool {
		info, err := os.Stat(filepath.Join(abs, name, manifestName))
		return err == nil && info.Mode().IsRegular()
	})
}

// legacyPlugins lists the subdirectories of legacy, in name order (§7.6 step
// 2 takes each of them).
func legacyPlugins(legacy string) []string {
	entries, err := os.ReadDir(legacy)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		// Every directory, as discovery read the flat layout: one that holds
		// no plugin is reported as failed rather than silently left out.
		if e.IsDir() {
			out = append(out, e.Name())
		}
	}
	slices.Sort(out)
	return out
}

// Migrate copies every legacy plugin into the store, under the lock, resuming
// an interrupted run from its journal.
func (s *Store) Migrate(opts MigrateOpts) ([]MigrateResult, error) {
	unlock, err := s.Lock()
	if err != nil {
		return nil, err
	}
	defer unlock()
	m, err := s.newMigration(opts)
	if err != nil {
		return nil, err
	}
	if opts.Restore != "" && !slices.Contains(m.names, opts.Restore) {
		return nil, fmt.Errorf("%w: %q is not in %s", ErrNoLegacyCopy, opts.Restore, m.from)
	}
	results := make([]MigrateResult, 0, len(m.names))
	for _, name := range m.names {
		r, err := m.one(name)
		if err != nil {
			return results, err
		}
		results = append(results, r)
	}
	return results, m.finish()
}

// PlanMigration is a read-only walk of the legacy directory: it reports what
// Migrate would do with each plugin, writes nothing and takes no lock, so it
// does not create the store. A plugin Migrate would take in is
// [StatusWouldMigrate].
func (s *Store) PlanMigration(opts MigrateOpts) ([]MigrateResult, error) {
	from, err := filepath.Abs(opts.Legacy)
	if err != nil {
		return nil, fmt.Errorf("resolving %s: %w", opts.Legacy, err)
	}
	st, err := s.State()
	if err != nil {
		return nil, err
	}
	m := &migration{s: s, opts: opts, from: from, st: st, prev: map[string]string{},
		mf:    &MigratedFrom{Digests: map[string]string{}, Failed: map[string]string{}},
		names: legacyPlugins(from)}
	if st.MigratedFrom != nil && st.MigratedFrom.Dir == from {
		m.prev = st.MigratedFrom.Digests
	}
	results := make([]MigrateResult, 0, len(m.names))
	for _, name := range m.names {
		results = append(results, m.plan(name))
	}
	return results, nil
}

// plan is what one would do with the legacy plugin in directory name, without
// doing it.
func (m *migration) plan(name string) MigrateResult {
	r := MigrateResult{Name: name, Status: StatusSkipped}
	if m.removed(name) {
		r.Reason = fmt.Sprintf(reasonRemoved, name)
		return r
	}
	lp, digest, err := m.read(name, filepath.Join(m.from, name))
	if err != nil {
		r.Status, r.Reason = StatusFailed, err.Error()
		return r
	}
	r.Version = lp.Version
	if m.keeps(name, digest) {
		r.Reason = reasonInStore
		return r
	}
	r.Status = StatusWouldMigrate
	return r
}

// migration is one run of Migrate.
type migration struct {
	s     *Store
	opts  MigrateOpts
	from  string
	j     *journal
	st    *State
	prev  map[string]string
	mf    *MigratedFrom
	names []string
	// unfinished keeps the journal, for the next run to finish.
	unfinished bool
}

func (s *Store) newMigration(opts MigrateOpts) (*migration, error) {
	from, err := filepath.Abs(opts.Legacy)
	if err != nil {
		return nil, fmt.Errorf("resolving %s: %w", opts.Legacy, err)
	}
	j, err := s.openJournal(from)
	if err != nil {
		return nil, err
	}
	st, err := s.State()
	if err != nil {
		return nil, err
	}
	if opts.Reimport && !j.Reimport {
		j.Reimport = true
		if err := s.saveJournal(j); err != nil {
			return nil, err
		}
	}
	opts.Reimport = j.Reimport
	m := &migration{s: s, opts: opts, from: from, j: j, st: st, prev: map[string]string{},
		mf:    &MigratedFrom{Dir: from, At: j.StartedAt, Digests: map[string]string{}, Failed: map[string]string{}},
		names: legacyPlugins(from)}
	if st.MigratedFrom != nil && st.MigratedFrom.Dir == from {
		m.prev = st.MigratedFrom.Digests
	}
	return m, nil
}

// openJournal reads migration.json, or starts one (step 1).
func (s *Store) openJournal(from string) (*journal, error) {
	data, err := os.ReadFile(s.journalPath())
	if err == nil {
		j := &journal{}
		if jsonErr := json.Unmarshal(data, j); jsonErr == nil && j.From == from {
			return j, nil
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf(errFmtMigrateRead, s.journalPath(), err)
	}
	j := &journal{Schema: schemaVersion, From: from, StartedAt: Now(), Done: []string{}}
	return j, s.saveJournal(j)
}

func (s *Store) saveJournal(j *journal) error {
	data, err := json.MarshalIndent(j, "", "  ")
	if err != nil {
		return fmt.Errorf("encoding the migration journal: %w", err)
	}
	return writeFileAtomic(s.journalPath(), append(data, '\n'))
}

// one migrates the legacy plugin in directory name (step 2).
func (m *migration) one(name string) (MigrateResult, error) {
	r := MigrateResult{Name: name, Status: StatusSkipped}
	if m.removed(name) {
		m.keepDigest(name)
		r.Reason = fmt.Sprintf(reasonRemoved, name)
		return r, nil
	}
	dir := filepath.Join(m.from, name)
	lp, digest, err := m.read(name, dir)
	if err != nil {
		// A plugin already taken in stays known as such, so that a later
		// run does not import it as new.
		m.keepDigest(name)
		r.Status, r.Reason = StatusFailed, err.Error()
		m.mf.Failed[name] = r.Reason
		return r, nil
	}
	r.Version = lp.Version
	if m.keeps(name, digest) {
		// A change not taken in stays a change, for the next
		// `gol plugin migrate` and for --remove-legacy (§7.7).
		m.mf.Digests[name] = digest
		m.keepDigest(name)
		r.Reason = reasonInStore
		return r, nil
	}
	version, err := m.copyIn(dir, lp)
	if errors.As(err, new(interruption)) {
		return r, err
	}
	if err != nil {
		m.keepDigest(name)
		m.unfinished = true
		r.Status, r.Reason = StatusInterrupted, err.Error()
		return r, nil
	}
	m.mf.Digests[name] = digest
	r.Version = version
	r.Status, r.Reason = m.record(lp, version)
	return r, m.markDone(name)
}

// removed reports whether the user removed name from the store and has not
// asked for it back.
func (m *migration) removed(name string) bool {
	_, removed := m.st.Removed[name]
	return removed && m.opts.Restore != name
}

// keepDigest keeps what the last run recorded of name, if anything.
func (m *migration) keepDigest(name string) {
	if was, migrated := m.prev[name]; migrated {
		m.mf.Digests[name] = was
	}
}

// read reads and checks the legacy plugin in dir (step 2a): every file of it
// can be read and its manifest validates. It returns the plugin.yaml digest.
func (m *migration) read(name, dir string) (LegacyPlugin, string, error) {
	var none LegacyPlugin
	if err := ValidateName(name); err != nil {
		return none, "", fmt.Errorf("its directory name cannot be kept in the store: %w", err)
	}
	lp, err := m.opts.Read(dir)
	if err != nil {
		return none, "", err
	}
	if lp.Name != name {
		return none, "", fmt.Errorf("manifest name %q does not match directory name %q", lp.Name, name)
	}
	if err := ValidateVersion(lp.Version); err != nil {
		return none, "", err
	}
	data, err := os.ReadFile(filepath.Join(dir, manifestName)) //nolint:gosec // a legacy plugin.yaml
	if err != nil {
		return none, "", err
	}
	if _, _, err := stripState(data); err != nil {
		return none, "", err
	}
	if _, err := TreeDigest(dir); err != nil {
		return none, "", err
	}
	return lp, digestOf(data), nil
}

// keeps reports whether the store's own copy of name stands alone: it is in
// the store and this run has no changed legacy copy to add to it.
func (m *migration) keeps(name, digest string) bool {
	if m.st.Plugin(name) == nil {
		return false
	}
	was, migrated := m.prev[name]
	return !m.opts.Reimport || !migrated || was == digest
}

// copyIn copies dir into the store (steps 2b and 2c) and returns the version
// directory it is in. A staging directory left by an interrupted run is
// deleted and redone.
func (m *migration) copyIn(dir string, lp LegacyPlugin) (string, error) {
	pdir, err := m.s.PluginDir(lp.Name)
	if err != nil {
		return "", err
	}
	staging := filepath.Join(pdir, migrateStaging)
	if err := os.RemoveAll(staging); err != nil {
		return "", fmt.Errorf("clearing %s: %w", staging, err)
	}
	// After a successful place nothing is left to remove.
	version, err := m.stage(dir, staging, lp)
	if err != nil {
		if !errors.As(err, new(interruption)) {
			_ = os.RemoveAll(staging)
		}
		return "", err
	}
	return version, interrupt(stepRenamed, lp.Name)
}

// stage fills staging from dir and moves it into place.
func (m *migration) stage(dir, staging string, lp LegacyPlugin) (string, error) {
	if err := copyTree(dir, staging); err != nil {
		return "", fmt.Errorf("copying %s: %w", dir, err)
	}
	if err := rewriteManifest(dir, staging, m.opts.Committed); err != nil {
		return "", err
	}
	if err := interrupt(stepCopied, lp.Name); err != nil {
		return "", err
	}
	return m.place(staging, lp)
}

// place renames staging to lp's version directory (step 2c). A directory with
// the same tree is reused; one the state lists with other contents is left,
// and the copy takes a name of its own beside it.
func (m *migration) place(staging string, lp LegacyPlugin) (string, error) {
	version := lp.Version
	taken, same, err := m.compare(staging, lp.Name, version)
	if err != nil {
		return "", err
	}
	if taken && !same && m.listed(lp.Name, version) {
		digest, err := TreeDigest(staging)
		if err != nil {
			return "", err
		}
		version = fmt.Sprintf(importSuffix, version, digest[:importDigestLen])
		if taken, same, err = m.compare(staging, lp.Name, version); err != nil {
			return "", err
		}
	}
	if same {
		return version, os.RemoveAll(staging)
	}
	target, err := m.s.VersionPath(lp.Name, version)
	if err != nil {
		return "", err
	}
	if taken {
		if err := os.RemoveAll(target); err != nil {
			return "", fmt.Errorf("clearing %s: %w", target, err)
		}
	}
	if err := os.Rename(staging, target); err != nil {
		return "", fmt.Errorf("moving %s into the store: %w", lp.Name, err)
	}
	return version, nil
}

// compare reports whether the directory of version of name is there, and
// holds the same tree as staging.
func (m *migration) compare(staging, name, version string) (taken, same bool, err error) {
	target, err := m.s.VersionPath(name, version)
	if err != nil {
		return false, false, err
	}
	if _, err := os.Lstat(target); errors.Is(err, fs.ErrNotExist) {
		return false, false, nil
	} else if err != nil {
		return false, false, err
	}
	same, err = sameTree(staging, target)
	return true, same, err
}

// listed reports whether the state lists version of name.
func (m *migration) listed(name, version string) bool {
	p := m.st.Plugin(name)
	return p != nil && p.Versions[version] != nil
}

// record adds version of lp to the state being built (step 2d). A plugin the
// store already has gains an inactive version and nothing else: its active
// version, whether it is enabled and where it came from are the store's
// (§7.9).
func (m *migration) record(lp LegacyPlugin, version string) (status, reason string) {
	p := m.st.Plugin(lp.Name)
	switch {
	case p == nil:
		rec := &Version{InstalledAt: m.j.StartedAt, Verified: true, Describe: DescribeStatic, Source: lp.Source}
		m.st.Install(lp.Name, version, lp.Repo, rec).Enabled = lp.Enabled
		return StatusMigrated, ""
	case p.Versions[version] != nil:
		return StatusSkipped, reasonInStore
	default:
		p.Versions[version] = &Version{InstalledAt: m.j.StartedAt, Describe: DescribeStatic, Imported: true}
		return StatusMigrated, fmt.Sprintf(reasonInactive, lp.Name, version)
	}
}

// markDone appends name to the journal (step 2e).
func (m *migration) markDone(name string) error {
	if !slices.Contains(m.j.Done, name) {
		m.j.Done = append(m.j.Done, name)
		if err := m.s.saveJournal(m.j); err != nil {
			return err
		}
	}
	return interrupt(stepDone, name)
}

// finish moves the consent file in (step 3), writes the state and deletes the
// journal (step 4).
func (m *migration) finish() error {
	consent, err := m.takeConsent()
	if err != nil {
		return err
	}
	m.st.MigratedFrom = m.mf
	if err := m.s.write(m.st); err != nil {
		return err
	}
	if err := interrupt(stepState, ""); err != nil {
		return err
	}
	if consent {
		_ = os.Remove(m.opts.ConsentFile)
	}
	if m.unfinished {
		return nil
	}
	return os.Remove(m.s.journalPath())
}

// takeConsent merges the consent file into the state; decisions already in
// the state win. It reports whether there was a file to delete.
func (m *migration) takeConsent() (bool, error) {
	if m.opts.ConsentFile == "" {
		return false, nil
	}
	data, err := os.ReadFile(m.opts.ConsentFile)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf(errFmtMigrateRead, m.opts.ConsentFile, err)
	}
	merged, err := MergeConsent(data, m.st.Consent)
	if err != nil {
		return false, fmt.Errorf(errFmtMigrateRead, m.opts.ConsentFile, err)
	}
	m.st.Consent = merged
	return true, nil
}

// MergeConsent merges the repo decisions of base and over, over winning for a
// repo both hold.
func MergeConsent(base, over json.RawMessage) (json.RawMessage, error) {
	all := map[string]json.RawMessage{}
	for _, raw := range []json.RawMessage{base, over} {
		if len(raw) == 0 || string(raw) == "null" {
			continue
		}
		part := map[string]json.RawMessage{}
		if err := json.Unmarshal(raw, &part); err != nil {
			return nil, err
		}
		for k, v := range part {
			all[k] = v
		}
	}
	return json.Marshal(all)
}

// rewriteManifest removes the install state (enabled, source) from the copied
// plugin.yaml, the only rewrite a migration makes. A git clone whose file
// differs from its committed one by that state alone gets the committed file
// back instead (§5.9 ruling 4), so a later pull is not blocked by it.
//
// The text is read from src, so that a linked plugin.yaml says what it says
// there. In dir a link is replaced by a regular file, never written through:
// it may point outside the store.
func rewriteManifest(src, dir string, committed func(string) ([]byte, bool)) error {
	source := filepath.Join(src, manifestName)
	data, err := os.ReadFile(source) //nolint:gosec // a legacy plugin.yaml
	if err != nil {
		return fmt.Errorf(errFmtMigrateRead, source, err)
	}
	info, err := os.Stat(source)
	if err != nil {
		return fmt.Errorf(errFmtMigrateRead, source, err)
	}
	path := filepath.Join(dir, manifestName)
	copied, err := os.Lstat(path)
	if err != nil {
		return fmt.Errorf(errFmtMigrateRead, path, err)
	}
	out, changed, err := manifestFor(dir, data, committed)
	if err != nil || (!changed && copied.Mode().IsRegular()) {
		return err
	}
	return replaceFile(path, out, info.Mode().Perm())
}

// manifestFor is the plugin.yaml the copy in dir should hold, and whether it
// differs from data.
func manifestFor(dir string, data []byte, committed func(string) ([]byte, bool)) ([]byte, bool, error) {
	if committed != nil {
		if orig, ok := committed(dir); ok && sameApartFromState(data, orig) {
			return orig, true, nil
		}
	}
	out, changed, err := stripState(data)
	if err != nil {
		return nil, false, err
	}
	return out, changed, nil
}

// stripState returns data without its top-level enabled and source keys.
func stripState(data []byte) ([]byte, bool, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, false, fmt.Errorf("parsing plugin.yaml: %w", err)
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return data, false, nil
	}
	mapping := doc.Content[0]
	kept := make([]*yaml.Node, 0, len(mapping.Content))
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		if k := mapping.Content[i].Value; k == keySource || k == keyEnabled {
			continue
		}
		kept = append(kept, mapping.Content[i], mapping.Content[i+1])
	}
	if len(kept) == len(mapping.Content) {
		return data, false, nil
	}
	mapping.Content = kept
	out, err := yaml.Marshal(&doc)
	return out, err == nil, err
}

// sameApartFromState reports whether two manifests say the same once enabled
// and source are left out of both.
func sameApartFromState(a, b []byte) bool {
	var ma, mb map[string]any
	if yaml.Unmarshal(a, &ma) != nil || yaml.Unmarshal(b, &mb) != nil || ma == nil || mb == nil {
		return false
	}
	for _, k := range []string{keySource, keyEnabled} {
		delete(ma, k)
		delete(mb, k)
	}
	return reflect.DeepEqual(ma, mb)
}

// copyTree copies src to dst, symlinks as symlinks, excluding nothing.
func copyTree(src, dst string) error {
	return filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		info, err := d.Info()
		if err != nil {
			return err
		}
		switch {
		case d.IsDir():
			return os.MkdirAll(target, info.Mode().Perm()|0o700)
		case info.Mode()&fs.ModeSymlink != 0:
			link, err := os.Readlink(path)
			if err != nil {
				return err
			}
			return os.Symlink(link, target)
		case info.Mode().IsRegular():
			return copyFile(path, target, info.Mode().Perm())
		default:
			return nil
		}
	})
}

func copyFile(src, dst string, mode fs.FileMode) error {
	in, err := os.Open(src) //nolint:gosec // a file of the legacy plugin being copied
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode) //nolint:gosec // inside the store
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if closeErr := out.Close(); err == nil {
		err = closeErr
	}
	return err
}

// sameTree reports whether two trees hold the same paths, kinds and bytes.
func sameTree(a, b string) (bool, error) {
	da, err := TreeDigest(a)
	if err != nil {
		return false, err
	}
	db, err := TreeDigest(b)
	if err != nil {
		return false, err
	}
	return da == db, nil
}

// TreeDigest is a SHA-256 over every path under dir, its kind, and its bytes
// or link target.
func TreeDigest(dir string) (string, error) {
	h := sha256.New()
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, path)
		info, err := d.Info()
		if err != nil {
			return err
		}
		_, _ = fmt.Fprintf(h, "%s\x00%s\x00", filepath.ToSlash(rel), strconv.FormatUint(uint64(info.Mode().Type()), 16))
		return digestEntry(h, path, info)
	})
	if err != nil {
		return "", fmt.Errorf("hashing %s: %w", dir, err)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func digestEntry(w io.Writer, path string, info fs.FileInfo) error {
	switch {
	case info.Mode()&fs.ModeSymlink != 0:
		link, err := os.Readlink(path)
		_, _ = io.WriteString(w, link)
		return err
	case info.Mode().IsRegular():
		f, err := os.Open(path) //nolint:gosec // a file of the tree being hashed
		if err != nil {
			return err
		}
		defer func() { _ = f.Close() }()
		_, err = io.Copy(w, f)
		return err
	default:
		return nil
	}
}

// fileDigest is the SHA-256 of the file at path.
func fileDigest(path string) (string, error) {
	data, err := os.ReadFile(path) //nolint:gosec // a legacy plugin.yaml
	if err != nil {
		return "", err
	}
	return digestOf(data), nil
}

func digestOf(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
