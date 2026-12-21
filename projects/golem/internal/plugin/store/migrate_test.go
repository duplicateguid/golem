package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"
)

const (
	pluginA      = "alpha"
	pluginB      = "beta"
	pluginBroken = "broken"
	pluginEmpty  = "empty"
	legacyDir    = "plugins"
	storeDirName = "plugin-store"
	consentFile  = "plugin-consent.json"
	version1     = "1.0.0"
	version2     = "2.0.0"
	consentRepoA = "acme/alpha"
)

// manifestAlpha carries the install state an older gol wrote into the file.
const manifestAlpha = "name: " + pluginA + "\nversion: " + version1 + "\ncommand: ./bin/run\n" +
	"enabled: false\nsource:\n  type: git\n  url: https://github.com/" + consentRepoA + ".git\n"

const manifestBeta = "name: " + pluginB + "\nversion: " + version2 + "\ncommand: ./bin/run\n"

// readLegacyForTest is MigrateOpts.Read for the fixtures: the name, version,
// enabled and source keys of plugin.yaml.
func readLegacyForTest(dir string) (LegacyPlugin, error) {
	data, err := os.ReadFile(filepath.Join(dir, manifestName))
	if err != nil {
		return LegacyPlugin{}, fmt.Errorf("manifest not found: %w", err)
	}
	var m struct {
		Name    string  `yaml:"name"`
		Version string  `yaml:"version"`
		Enabled *bool   `yaml:"enabled"`
		Source  *Source `yaml:"source"`
	}
	if err := yaml.Unmarshal(data, &m); err != nil {
		return LegacyPlugin{}, fmt.Errorf("invalid manifest: %w", err)
	}
	lp := LegacyPlugin{Name: m.Name, Version: m.Version, Enabled: m.Enabled == nil || *m.Enabled, Source: m.Source}
	if m.Source != nil {
		lp.Repo = consentRepoA
	}
	return lp, nil
}

// fixture is a config directory holding a legacy layout and its store.
type fixture struct {
	root   string
	legacy string
	store  *Store
}

func (f fixture) opts() MigrateOpts {
	return MigrateOpts{Legacy: f.legacy, Read: readLegacyForTest, ConsentFile: filepath.Join(f.root, consentFile)}
}

// newFixture lays out two good legacy plugins, one whose manifest does not
// parse, one directory with no manifest, and a consent file.
func newFixture(t *testing.T) fixture {
	t.Helper()
	root := t.TempDir()
	f := fixture{root: root, legacy: filepath.Join(root, legacyDir)}
	writeFiles(t, filepath.Join(f.legacy, pluginA), map[string]string{
		manifestName: manifestAlpha, "bin/run": "#!/bin/sh\n", "data/notes.txt": "kept\n"})
	if err := os.Symlink("bin/run", filepath.Join(f.legacy, pluginA, "link")); err != nil {
		t.Fatal(err)
	}
	writeFiles(t, filepath.Join(f.legacy, pluginB), map[string]string{manifestName: manifestBeta, "bin/run": "#!/bin/sh\n"})
	writeFiles(t, filepath.Join(f.legacy, pluginBroken), map[string]string{manifestName: "name: ["})
	if err := os.MkdirAll(filepath.Join(f.legacy, pluginEmpty), dirMode); err != nil {
		t.Fatal(err)
	}
	writeFiles(t, root, map[string]string{consentFile: `{"` + consentRepoA + `": {"hooks": "allow"}}`})
	s, err := Open(filepath.Join(root, storeDirName))
	if err != nil {
		t.Fatal(err)
	}
	f.store = s
	return f
}

func writeFiles(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for rel, body := range files {
		path := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), dirMode); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
}

// treeSnapshot records every entry under dir: mode, and contents or link
// target, so a byte-for-byte change anywhere is caught.
func treeSnapshot(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, path)
		entry := info.Mode().String()
		switch {
		case info.Mode()&fs.ModeSymlink != 0:
			target, err := os.Readlink(path)
			if err != nil {
				return err
			}
			entry += " -> " + target
		case info.Mode().IsRegular():
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			entry += " " + string(data)
		}
		out[rel] = entry
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// fixClock makes every timestamp the same, so two runs can be compared.
func fixClock(t *testing.T) {
	t.Helper()
	orig := nowFn
	nowFn = func() time.Time { return time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC) }
	t.Cleanup(func() { nowFn = orig })
}

// outcome is what a migration leaves, in a form two runs can be compared in.
type outcome struct {
	State   *State
	Trees   map[string]string
	Journal bool
	Consent bool
}

func outcomeOf(t *testing.T, f fixture) outcome {
	t.Helper()
	st, err := f.store.State()
	if err != nil {
		t.Fatal(err)
	}
	st.Generation = 0
	if st.MigratedFrom != nil {
		st.MigratedFrom.Dir = ""
		for name, reason := range st.MigratedFrom.Failed {
			st.MigratedFrom.Failed[name] = strings.ReplaceAll(reason, f.root, "<root>")
		}
	}
	trees := map[string]string{}
	for _, name := range st.Names() {
		entries, err := os.ReadDir(filepath.Join(f.store.Dir(), name))
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			d, err := TreeDigest(filepath.Join(f.store.Dir(), name, e.Name()))
			if err != nil {
				t.Fatal(err)
			}
			trees[name+"/"+e.Name()] = d
		}
	}
	_, journalErr := os.Stat(f.store.journalPath())
	_, consentErr := os.Stat(filepath.Join(f.root, consentFile))
	return outcome{State: st, Trees: trees, Journal: journalErr == nil, Consent: consentErr == nil}
}

func uninterrupted(t *testing.T) outcome {
	t.Helper()
	f := newFixture(t)
	if _, err := f.store.Migrate(f.opts()); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	return outcomeOf(t, f)
}

var errCrash = errors.New("simulated crash")

// TestMigrate_InterruptedResumes interrupts a migration after each step of
// §7.6 (2b copy, 2c rename, 2e journal, 4 state), reruns it, and checks the
// result is that of a run never interrupted, with the legacy tree unchanged.
func TestMigrate_InterruptedResumes(t *testing.T) {
	fixClock(t)
	want := uninterrupted(t)
	if want.Journal || want.Consent || len(want.State.Plugins) != 2 {
		t.Fatalf("uninterrupted run left %+v", want)
	}
	for _, step := range []string{stepCopied, stepRenamed, stepDone, stepState} {
		t.Run(step, func(t *testing.T) {
			f := newFixture(t)
			before := treeSnapshot(t, f.legacy)
			interruptAt(t, step)

			if _, err := f.store.Migrate(f.opts()); !errors.Is(err, errCrash) {
				t.Fatalf("interrupted Migrate = %v, want the crash", err)
			}
			if !f.store.NeedsMigration(f.legacy) {
				t.Error("an interrupted migration does not need finishing")
			}
			interruptFn = func(string, string) error { return nil }
			if _, err := f.store.Migrate(f.opts()); err != nil {
				t.Fatalf("resumed Migrate: %v", err)
			}

			if got := outcomeOf(t, f); !reflect.DeepEqual(got, want) {
				t.Errorf("resumed outcome differs:\n got %s\nwant %s", jsonOf(got), jsonOf(want))
			}
			if after := treeSnapshot(t, f.legacy); !reflect.DeepEqual(after, before) {
				t.Errorf("the legacy tree changed:\nbefore %v\n after %v", before, after)
			}
		})
	}
}

// interruptAt makes the migration crash the first time it finishes step for
// pluginA (or, for the state write, at all).
func interruptAt(t *testing.T, step string) {
	t.Helper()
	fired := false
	interruptFn = func(s, name string) error {
		if fired || s != step || (name != pluginA && s != stepState) {
			return nil
		}
		fired = true
		return errCrash
	}
	t.Cleanup(func() { interruptFn = func(string, string) error { return nil } })
}

func jsonOf(v any) string {
	data, _ := json.Marshal(v)
	return string(data)
}

func TestMigrate_Results(t *testing.T) {
	f := newFixture(t)
	results, err := f.store.Migrate(f.opts())
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, r := range results {
		got[r.Name] = r.Status
	}
	want := map[string]string{pluginA: StatusMigrated, pluginB: StatusMigrated,
		pluginBroken: StatusFailed, pluginEmpty: StatusFailed}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("statuses = %v, want %v", got, want)
	}
	st, _ := f.store.State()
	a := st.Plugin(pluginA)
	if a == nil || a.Enabled || a.Active != version1 || a.Repo != consentRepoA ||
		a.ActiveVersion().Source == nil || !a.ActiveVersion().Verified {
		t.Fatalf("alpha = %+v", a)
	}
	if !strings.Contains(st.MigratedFrom.Failed[pluginEmpty], "manifest not found") ||
		!strings.Contains(st.MigratedFrom.Failed[pluginBroken], "invalid manifest") {
		t.Errorf("failed = %v", st.MigratedFrom.Failed)
	}
	if !strings.Contains(string(st.Consent), consentRepoA) {
		t.Errorf("consent = %s, want the file's decisions", st.Consent)
	}
	assertStrippedManifest(t, f.store.VersionDir(pluginA, version1))
	assertPrivate(t, f.store.statePath())

	// A second run takes nothing in again.
	again, err := f.store.Migrate(f.opts())
	if err != nil || again[0].Status != StatusSkipped {
		t.Errorf("second run = %+v, %v", again, err)
	}
}

// TestPlanMigration: a plan names what a migration would do and writes
// nothing; once migrated, the same plan says the plugins are already in.
func TestPlanMigration(t *testing.T) {
	f := newFixture(t)
	plan, err := f.store.PlanMigration(f.opts())
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, r := range plan {
		got[r.Name] = r.Status
	}
	want := map[string]string{pluginA: StatusWouldMigrate, pluginB: StatusWouldMigrate,
		pluginBroken: StatusFailed, pluginEmpty: StatusFailed}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("plan = %v, want %v", got, want)
	}
	if _, err := os.Stat(f.store.Dir()); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the plan created the store: %v", err)
	}
	if _, err := f.store.Migrate(f.opts()); err != nil {
		t.Fatal(err)
	}
	plan, err = f.store.PlanMigration(f.opts())
	if err != nil || plan[0].Status != StatusSkipped || plan[0].Reason != reasonInStore {
		t.Errorf("plan after migrating = %+v, %v", plan, err)
	}
}

func assertStrippedManifest(t *testing.T, dir string) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, manifestName))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), keyEnabled) || strings.Contains(string(data), keySource) ||
		!strings.Contains(string(data), "command: ./bin/run") {
		t.Errorf("migrated manifest = %q, want it without the install state", data)
	}
}

func assertPrivate(t *testing.T, path string) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != privateMode {
		t.Errorf("%s mode = %v, want %v", path, info.Mode().Perm(), fs.FileMode(privateMode))
	}
}

// TestMigrate_ConsentAlreadyInState: a decision already in the state wins over
// the file's for the same repo, and the file's others are kept.
func TestMigrate_ConsentAlreadyInState(t *testing.T) {
	f := newFixture(t)
	writeFiles(t, f.root, map[string]string{consentFile: `{"` + consentRepoA + `": {"hooks": "deny"}, "acme/other": {"hooks": "ask"}}`})
	err := f.store.Update(func(st *State) error {
		st.Consent = json.RawMessage(`{"` + consentRepoA + `": {"hooks": "allow"}}`)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.Migrate(f.opts()); err != nil {
		t.Fatal(err)
	}
	st, _ := f.store.State()
	var got map[string]map[string]string
	if err := json.Unmarshal(st.Consent, &got); err != nil {
		t.Fatal(err)
	}
	if got[consentRepoA]["hooks"] != "allow" || got["acme/other"]["hooks"] != "ask" {
		t.Errorf("consent = %v", got)
	}
}

func TestMigrate_BadConsentFileStopsIt(t *testing.T) {
	f := newFixture(t)
	writeFiles(t, f.root, map[string]string{consentFile: "not json"})
	if _, err := f.store.Migrate(f.opts()); err == nil {
		t.Fatal("Migrate accepted a consent file that does not parse")
	}
	if !f.store.NeedsMigration(f.legacy) {
		t.Error("the unfinished migration is not resumed")
	}
}

// TestMigrate_GitClone: a clone whose plugin.yaml differs from the committed
// one by the install state alone gets the committed file back (§5.9 r4);
// any other change is kept, with only the install state stripped.
func TestMigrate_GitClone(t *testing.T) {
	committed := "name: " + pluginA + "\nversion: " + version1 + "\ncommand: ./bin/run\n"
	tests := []struct {
		name      string
		committed string
		want      func(data string) bool
	}{
		{"only_state_differs_restores_committed", committed,
			func(data string) bool { return data == committed }},
		{"other_change_is_kept", committed + "homepage: https://example.invalid\n",
			func(data string) bool {
				return !strings.Contains(data, "homepage") && !strings.Contains(data, keySource)
			}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			opts := f.opts()
			opts.Committed = func(dir string) ([]byte, bool) {
				return []byte(tt.committed), filepath.Base(filepath.Dir(dir)) == pluginA
			}
			if _, err := f.store.Migrate(opts); err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(filepath.Join(f.store.VersionDir(pluginA, version1), manifestName))
			if err != nil || !tt.want(string(data)) {
				t.Errorf("migrated manifest = %q, %v", data, err)
			}
		})
	}
}

// TestMigrate_Reimport: `gol plugin migrate` takes in a legacy plugin changed
// since it was migrated as an inactive version; the automatic run does not.
func TestMigrate_Reimport(t *testing.T) {
	f := newFixture(t)
	if _, err := f.store.Migrate(f.opts()); err != nil {
		t.Fatal(err)
	}
	changed := strings.Replace(manifestBeta, version2, "2.1.0", 1)
	writeFiles(t, filepath.Join(f.legacy, pluginB), map[string]string{manifestName: changed})
	for _, reimport := range []bool{false, true} {
		opts := f.opts()
		opts.Reimport = reimport
		if _, err := f.store.Migrate(opts); err != nil {
			t.Fatal(err)
		}
		st, _ := f.store.State()
		p := st.Plugin(pluginB)
		if p.Active != version2 {
			t.Errorf("reimport=%v: active %s, want %s", reimport, p.Active, version2)
		}
		if got := p.Versions["2.1.0"] != nil; got != reimport {
			t.Errorf("reimport=%v: 2.1.0 listed = %v", reimport, got)
		}
	}
}

func TestMigrate_NameAndVersionChecks(t *testing.T) {
	tests := []struct {
		name     string
		dir      string
		manifest string
		want     string
	}{
		{"name_mismatch", "gamma", "name: other\nversion: 1.0.0\n", "does not match"},
		{"version_escapes", "gamma", "name: gamma\nversion: ../x\n", "invalid plugin version"},
		{"dir_name_not_storable", ".hidden", "name: .hidden\nversion: 1.0.0\n", "cannot be kept"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			writeFiles(t, filepath.Join(f.legacy, tt.dir), map[string]string{manifestName: tt.manifest})
			if _, err := f.store.Migrate(f.opts()); err != nil {
				t.Fatal(err)
			}
			st, _ := f.store.State()
			if reason := st.MigratedFrom.Failed[tt.dir]; !strings.Contains(reason, tt.want) || st.Plugin(tt.dir) != nil {
				t.Errorf("failed[%s] = %q, want %q", tt.dir, reason, tt.want)
			}
		})
	}
}

func TestNeedsMigration(t *testing.T) {
	f := newFixture(t)
	if !f.store.NeedsMigration(f.legacy) {
		t.Error("a legacy layout needs no migration")
	}
	if _, err := f.store.Migrate(f.opts()); err != nil {
		t.Fatal(err)
	}
	if f.store.NeedsMigration(f.legacy) {
		t.Error("a migrated layout needs migrating again")
	}
	empty := t.TempDir()
	if err := os.Mkdir(filepath.Join(empty, "nomanifest"), dirMode); err != nil {
		t.Fatal(err)
	}
	if f.store.NeedsMigration(empty) || f.store.NeedsMigration(filepath.Join(empty, "missing")) {
		t.Error("a directory with no plugin.yaml anywhere needs a migration")
	}
}

// TestRemoveLegacy covers every condition of §7.7.
func TestRemoveLegacy(t *testing.T) {
	tests := []struct {
		name          string
		migrate       bool
		change        func(t *testing.T, f fixture)
		includeFailed bool
		dryRun        bool
		wantErr       string
		wantGone      bool
	}{
		{name: "never_migrated", wantErr: "never migrated"},
		{name: "failed_plugins_block_it", migrate: true, wantErr: "--include-failed"},
		{name: "include_failed_removes", migrate: true, includeFailed: true, wantGone: true},
		{name: "dry_run_keeps", migrate: true, includeFailed: true, dryRun: true},
		{name: "changed_since", migrate: true, includeFailed: true, wantErr: "changed since",
			change: func(t *testing.T, f fixture) {
				writeFiles(t, filepath.Join(f.legacy, pluginB), map[string]string{manifestName: manifestBeta + "# edit\n"})
			}},
		{name: "added_since", migrate: true, includeFailed: true, wantErr: "added after",
			change: func(t *testing.T, f fixture) {
				writeFiles(t, filepath.Join(f.legacy, "late"), map[string]string{manifestName: "name: late\n"})
			}},
		{name: "unfinished_migration", migrate: true, includeFailed: true, wantErr: "unfinished",
			change: func(t *testing.T, f fixture) {
				writeFiles(t, f.store.Dir(), map[string]string{MigrationFileName: "{}"})
			}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			if tt.migrate {
				if _, err := f.store.Migrate(f.opts()); err != nil {
					t.Fatal(err)
				}
			}
			if tt.change != nil {
				tt.change(t, f)
			}
			_, names, err := f.store.RemoveLegacy(RemoveLegacyOpts{Legacy: f.legacy, IncludeFailed: tt.includeFailed, DryRun: tt.dryRun})
			assertRemoveLegacy(t, f, err, tt.wantErr, tt.wantGone)
			if tt.wantErr == "" && len(names) != 4 {
				t.Errorf("names = %v", names)
			}
		})
	}
}

func assertRemoveLegacy(t *testing.T, f fixture, err error, wantErr string, wantGone bool) {
	t.Helper()
	if wantErr != "" {
		if !errors.Is(err, ErrLegacyInUse) || !strings.Contains(err.Error(), wantErr) {
			t.Errorf("err = %v, want %q", err, wantErr)
		}
	} else if err != nil {
		t.Errorf("err = %v", err)
	}
	_, statErr := os.Stat(f.legacy)
	if gone := errors.Is(statErr, fs.ErrNotExist); gone != wantGone {
		t.Errorf("legacy removed = %v, want %v", gone, wantGone)
	}
}

func TestMergeConsent(t *testing.T) {
	tests := []struct {
		name, base, over, want string
		wantErr                bool
	}{
		{name: "over_wins", base: `{"r":1,"s":2}`, over: `{"r":3}`, want: `{"r":3,"s":2}`},
		{name: "null_and_empty", base: `null`, over: ``, want: `{}`},
		{name: "bad_json", base: `[`, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := MergeConsent(json.RawMessage(tt.base), json.RawMessage(tt.over))
			if (err != nil) != tt.wantErr || (!tt.wantErr && string(got) != tt.want) {
				t.Errorf("MergeConsent = %s, %v; want %s", got, err, tt.want)
			}
		})
	}
}

func TestStripState(t *testing.T) {
	tests := []struct {
		name, in    string
		wantChanged bool
		wantErr     bool
	}{
		{name: "strips", in: manifestAlpha, wantChanged: true},
		{name: "nothing_to_strip", in: manifestBeta},
		{name: "not_a_mapping", in: "- a\n"},
		{name: "does_not_parse", in: "name: [", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out, changed, err := stripState([]byte(tt.in))
			if (err != nil) != tt.wantErr || changed != tt.wantChanged {
				t.Fatalf("stripState = %q, %v, %v", out, changed, err)
			}
			if changed && (strings.Contains(string(out), keySource) || strings.Contains(string(out), keyEnabled)) {
				t.Errorf("out = %q", out)
			}
		})
	}
}
