package store

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const version21 = "2.1.0"

// migrated is a fixture whose legacy layout has been migrated once.
func migrated(t *testing.T) fixture {
	t.Helper()
	f := newFixture(t)
	if _, err := f.store.Migrate(f.opts()); err != nil {
		t.Fatal(err)
	}
	return f
}

func stateOf(t *testing.T, s *Store) *State {
	t.Helper()
	st, err := s.State()
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func resultOf(t *testing.T, results []MigrateResult, name string) MigrateResult {
	t.Helper()
	for _, r := range results {
		if r.Name == name {
			return r
		}
	}
	t.Fatalf("no result for %s in %+v", name, results)
	return MigrateResult{}
}

// TestMigrate_Removed: a removed plugin stays removed, whether or not its
// legacy copy changed, until --reimport names it.
func TestMigrate_Removed(t *testing.T) {
	f := migrated(t)
	if err := f.store.RemovePlugin(pluginB); err != nil {
		t.Fatal(err)
	}
	writeFiles(t, filepath.Join(f.legacy, pluginB), map[string]string{"bin/run": "#!/bin/sh\necho changed\n"})
	legacy := treeSnapshot(t, f.legacy)

	tests := []struct {
		name string
		opts func(o *MigrateOpts)
		want string
	}{
		{"automatic", func(*MigrateOpts) {}, StatusSkipped},
		{"plain_migrate", func(o *MigrateOpts) { o.Reimport = true }, StatusSkipped},
		{"reimport_by_name", func(o *MigrateOpts) { o.Reimport, o.Restore = true, pluginB }, StatusMigrated},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			opts := f.opts()
			tt.opts(&opts)
			results, err := f.store.Migrate(opts)
			if err != nil {
				t.Fatal(err)
			}
			if got := resultOf(t, results, pluginB); got.Status != tt.want {
				t.Errorf("result = %+v, want %s", got, tt.want)
			}
			st := stateOf(t, f.store)
			if got := st.Plugin(pluginB) != nil; got != (tt.want == StatusMigrated) {
				t.Errorf("installed = %v", got)
			}
		})
	}
	if _, removed := stateOf(t, f.store).Removed[pluginB]; removed {
		t.Error("the tombstone outlived --reimport")
	}
	if !reflect.DeepEqual(treeSnapshot(t, f.legacy), legacy) {
		t.Error("the legacy tree changed")
	}
}

// TestMigrate_RemovedDoesNotBlockRemoveLegacy: the removed plugin's old copy
// is not something the store still needs.
func TestMigrate_RemovedDoesNotBlockRemoveLegacy(t *testing.T) {
	f := migrated(t)
	if err := f.store.RemovePlugin(pluginB); err != nil {
		t.Fatal(err)
	}
	writeFiles(t, filepath.Join(f.legacy, pluginB), map[string]string{"new": "x"})
	if _, _, err := f.store.RemoveLegacy(RemoveLegacyOpts{Legacy: f.legacy, IncludeFailed: true}); err != nil {
		t.Errorf("RemoveLegacy: %v", err)
	}
}

func TestMigrate_RestoreUnknownName(t *testing.T) {
	f := migrated(t)
	opts := f.opts()
	opts.Restore = "nothere"
	if _, err := f.store.Migrate(opts); !errors.Is(err, ErrNoLegacyCopy) {
		t.Errorf("err = %v, want %v", err, ErrNoLegacyCopy)
	}
}

// TestMigrate_ReimportChangedCopy: a changed legacy copy becomes an inactive
// version that rollback reaches and prune keeps; nothing else changes (§7.9).
func TestMigrate_ReimportChangedCopy(t *testing.T) {
	tests := []struct {
		name     string
		manifest string
		isNew    func(v string) bool
	}{
		{"new_version", strings.Replace(manifestBeta, version2, version21, 1),
			func(v string) bool { return v == version21 }},
		{"same_version_other_contents", manifestBeta + "shortDescription: patched\n",
			func(v string) bool { return strings.HasPrefix(v, version2+"+legacy.") }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := migrated(t)
			if err := f.store.Update(func(st *State) error {
				st.Plugin(pluginB).Enabled = false
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			before := stateOf(t, f.store).Plugin(pluginB)
			writeFiles(t, filepath.Join(f.legacy, pluginB), map[string]string{manifestName: tt.manifest})

			opts := f.opts()
			opts.Reimport = true
			results, err := f.store.Migrate(opts)
			if err != nil {
				t.Fatal(err)
			}
			got := resultOf(t, results, pluginB)
			if got.Status != StatusMigrated || !tt.isNew(got.Version) {
				t.Fatalf("result = %+v", got)
			}
			p := stateOf(t, f.store).Plugin(pluginB)
			added := p.Versions[got.Version]
			if added == nil || !added.Imported || added.Verified || added.Source != nil {
				t.Errorf("added version = %+v", added)
			}
			if p.Active != before.Active || p.Enabled || p.Repo != before.Repo {
				t.Errorf("plugin = %+v, was %+v", p, before)
			}
			assertImportedKept(t, f.store, got.Version)
		})
	}
}

func assertImportedKept(t *testing.T, s *Store, version string) {
	t.Helper()
	if err := s.Prune(pluginB); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(s.VersionDir(pluginB, version)); err != nil {
		t.Errorf("prune removed the imported version: %v", err)
	}
	if err := s.Update(func(st *State) error {
		_, err := st.Rollback(pluginB, version)
		return err
	}); err != nil {
		t.Errorf("rollback to the imported version: %v", err)
	}
}

// TestMigrate_Interrupted: an I/O error keeps the journal and records nothing
// for that plugin, and a later run finishes it (§7.9).
func TestMigrate_Interrupted(t *testing.T) {
	f := newFixture(t)
	legacy := treeSnapshot(t, f.legacy)
	blocker := filepath.Join(f.store.Dir(), pluginB)
	writeFiles(t, f.store.Dir(), map[string]string{pluginB: "a file, where a directory goes"})

	for range 2 {
		results, err := f.store.Migrate(f.opts())
		if err != nil {
			t.Fatal(err)
		}
		if got := resultOf(t, results, pluginB); got.Status != StatusInterrupted || got.Reason == "" {
			t.Errorf("result = %+v", got)
		}
		st := stateOf(t, f.store)
		if _, ok := st.MigratedFrom.Digests[pluginB]; ok || st.MigratedFrom.Failed[pluginB] != "" {
			t.Errorf("migratedFrom records %s: %+v", pluginB, st.MigratedFrom)
		}
		if !f.store.NeedsMigration(f.legacy) {
			t.Error("the journal is gone")
		}
	}

	if err := os.Remove(blocker); err != nil {
		t.Fatal(err)
	}
	results, err := f.store.Migrate(f.opts())
	if err != nil {
		t.Fatal(err)
	}
	if got := resultOf(t, results, pluginB); got.Status != StatusMigrated {
		t.Errorf("resumed result = %+v", got)
	}
	if f.store.NeedsMigration(f.legacy) {
		t.Error("the migration did not finish")
	}
	if !reflect.DeepEqual(treeSnapshot(t, f.legacy), legacy) {
		t.Error("the legacy tree changed")
	}
}

// TestMigrate_SymlinkedManifest: the file a plugin.yaml link points at, which
// is outside the store, is never written (§7.6).
func TestMigrate_SymlinkedManifest(t *testing.T) {
	f := newFixture(t)
	outside := filepath.Join(f.root, "outside")
	writeFiles(t, outside, map[string]string{manifestName: manifestAlpha})
	link := filepath.Join(f.legacy, pluginA, manifestName)
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, manifestName), link); err != nil {
		t.Fatal(err)
	}
	legacy, target := treeSnapshot(t, f.legacy), treeSnapshot(t, outside)

	if _, err := f.store.Migrate(f.opts()); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(treeSnapshot(t, outside), target) || !reflect.DeepEqual(treeSnapshot(t, f.legacy), legacy) {
		t.Error("something outside the store was written")
	}
	copied := filepath.Join(f.store.VersionDir(pluginA, version1), manifestName)
	info, err := os.Lstat(copied)
	if err != nil || !info.Mode().IsRegular() {
		t.Fatalf("the copy is not a regular file: %v, %v", info, err)
	}
	assertStrippedManifest(t, f.store.VersionDir(pluginA, version1))
}

// TestPlace_Failures: a copy that cannot be put in place leaves what was
// there.
func TestPlace_Failures(t *testing.T) {
	f := migrated(t)
	m := &migration{s: f.store, st: stateOf(t, f.store)}
	target := f.store.VersionDir(pluginA, version1)
	before := treeSnapshot(t, target)
	lp := LegacyPlugin{Name: pluginA, Version: version1}

	if _, err := m.place(filepath.Join(f.root, "no-such-staging"), lp); err == nil {
		t.Error("placing a missing staging directory passed")
	}
	if !reflect.DeepEqual(treeSnapshot(t, target), before) {
		t.Error("the listed version changed")
	}
}

func TestCopyIn_FailureLeavesNoStaging(t *testing.T) {
	f := newFixture(t)
	m := &migration{s: f.store, st: stateOf(t, f.store)}
	// A tree with no plugin.yaml copies, then fails at the manifest.
	lp := LegacyPlugin{Name: pluginEmpty, Version: version1}
	if _, err := m.copyIn(filepath.Join(f.legacy, pluginEmpty), lp); err == nil {
		t.Fatal("copying a tree with no manifest passed")
	}
	entries, err := os.ReadDir(filepath.Join(f.store.Dir(), pluginEmpty))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Errorf("left behind: %v", entries)
	}
}

// TestDeletesOnlyAfterStateWritten: when the state cannot be written, no
// directory is deleted.
func TestDeletesOnlyAfterStateWritten(t *testing.T) {
	tests := []struct {
		name string
		run  func(s *Store) error
	}{
		{"remove", func(s *Store) error { return s.RemovePlugin(pluginA) }},
		{"prune", func(s *Store) error { return s.Prune(pluginA) }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := threeVersions(t)
			before := treeSnapshot(t, s.Dir())
			write := writeStateFn
			writeStateFn = func(string, []byte) error { return errors.New("simulated write failure") }
			t.Cleanup(func() { writeStateFn = write })

			if err := tt.run(s); !errors.Is(err, ErrUnavailable) {
				t.Errorf("err = %v, want %v", err, ErrUnavailable)
			}
			if !reflect.DeepEqual(treeSnapshot(t, s.Dir()), before) {
				t.Error("the store changed")
			}
		})
	}
}

func TestLock_Unavailable(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	writeFiles(t, filepath.Dir(file), map[string]string{"file": ""})
	s, err := Open(filepath.Join(file, storeDirName))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Lock(); !errors.Is(err, ErrUnavailable) {
		t.Errorf("Lock = %v, want %v", err, ErrUnavailable)
	}
}

func TestCompareVersions_Prerelease(t *testing.T) {
	tests := []struct {
		a, b string
		want int
	}{
		{"1.0.0-rc.1", "1.0.0", -1},
		{"1.0.0", "1.0.0-rc.1", 1},
		{"1.0.0-rc.1", "0.9.0", 1},
		{"v1.0.0-alpha", "v1.0.0", -1},
	}
	for _, tt := range tests {
		t.Run(tt.a+"_"+tt.b, func(t *testing.T) {
			if got := CompareVersions(tt.a, tt.b); got != tt.want {
				t.Errorf("CompareVersions = %d, want %d", got, tt.want)
			}
		})
	}
}
