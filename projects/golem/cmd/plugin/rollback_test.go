package plugin

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/cmdutil"
	"github.com/duplicateguid/golem/projects/golem/internal/config"
	pluginpkg "github.com/duplicateguid/golem/projects/golem/internal/plugin"
	"github.com/duplicateguid/golem/projects/golem/internal/plugin/store"
)

const (
	rollbackPlugin = "cluster"
	verOld         = "1.2.0"
	verNew         = "1.3.0"
	flagRemove     = "--remove-legacy"
)

// installVersions installs each version of name into the store, in order;
// the last is active and the one before it previous.
func installVersions(t *testing.T, name string, versions ...string) {
	t.Helper()
	for _, v := range versions {
		err := store.InstallForTest(pluginpkg.StoreDirFor(config.PluginDir()), manifestText(name, v, ""),
			map[string]string{"bin/run": "#!/bin/sh\ntrue\n"})
		if err != nil {
			t.Fatal(err)
		}
	}
}

// TestRollbackJSON_MatchesContract checks the real output against the golden
// document.
func TestRollbackJSON_MatchesContract(t *testing.T) {
	newTestEnv(t)
	installVersions(t, rollbackPlugin, verOld, verNew)

	stdout, _, err := runPlugin(t, "", "rollback", rollbackPlugin, flagJSON)
	if err != nil {
		t.Fatalf("rollback: %v", err)
	}
	got := onlyResult(t, stdout, actionRollback)
	want := actionResult{Name: rollbackPlugin, Status: resultRolledBack, From: verNew, To: verOld,
		Message: "cluster is now v1.2.0; v1.3.0 is kept"}
	if got != want {
		t.Errorf("result = %+v, want %+v", got, want)
	}
	matchContract(t, "rollback.json", []byte(stdout), nil)
	if v := installedVersionOf(t, rollbackPlugin); v != verOld {
		t.Errorf("active = %s, want %s", v, verOld)
	}
}

func TestRollbackText(t *testing.T) {
	newTestEnv(t)
	installVersions(t, rollbackPlugin, verOld, verNew)

	stdout, _, err := runPlugin(t, "", "rollback", rollbackPlugin, "--to", verOld)
	if err != nil || !strings.Contains(stdout, "✓ cluster is now v1.2.0; v1.3.0 is kept") {
		t.Errorf("rollback = %q, %v", stdout, err)
	}
}

func TestRollback_Refused(t *testing.T) {
	tests := []struct {
		name     string
		versions []string
		args     []string
		wantCode string
		wantExit int
	}{
		{"no_previous", []string{verOld}, []string{rollbackPlugin}, codeNoPreviousVersion, cmdutil.ExitFailure},
		{"not_installed", nil, []string{rollbackPlugin}, codeNotInstalled, cmdutil.ExitFailure},
		{"version_not_installed", []string{verOld, verNew}, []string{rollbackPlugin, "--to", "9.0.0"},
			codeNotInstalled, cmdutil.ExitFailure},
		{"invalid_name", nil, []string{"Bad_Name"}, codeInvalidName, cmdutil.ExitInvalidName},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			newTestEnv(t)
			if len(tt.versions) > 0 {
				installVersions(t, rollbackPlugin, tt.versions...)
			}
			stdout, _, err := runPlugin(t, "", append(append([]string{"rollback"}, tt.args...), flagJSON)...)
			assertExit(t, err, tt.wantExit)
			got := onlyResult(t, stdout, actionRollback)
			if got.Error == nil || got.Error.Code != tt.wantCode {
				t.Errorf("result = %+v, want code %q", got, tt.wantCode)
			}
		})
	}
}

// TestUpdate_AnotherPluginExitsOne: an update whose package names another
// plugin, or no valid one, fails with exit 1 and leaves the version in place
// (§4.9 ruling 7).
func TestUpdate_AnotherPluginExitsOne(t *testing.T) {
	for _, tc := range []struct{ pkgName, code string }{
		{"other", pluginpkg.CodeNameMismatch},
		{"Bad_Name", pluginpkg.CodeInvalidName},
	} {
		t.Run(tc.code, func(t *testing.T) {
			newTestEnv(t)
			source := localPlugin(t, notesPlugin, "0.3.0", "")
			if _, _, err := runPlugin(t, "", "install", source); err != nil {
				t.Fatalf("install: %v", err)
			}
			writePlugin(t, source, manifestText(tc.pkgName, "0.4.0", ""))

			stdout, _, err := runPlugin(t, "", "update", notesPlugin, flagJSON)

			assertExit(t, err, cmdutil.ExitFailure)
			got := onlyResult(t, stdout, actionUpdate)
			if got.Error == nil || got.Error.Code != tc.code || !strings.Contains(got.Error.Message, notesPlugin) {
				t.Errorf("result = %+v, want %s", got, tc.code)
			}
			if v := installedVersionOf(t, notesPlugin); v != "0.3.0" {
				t.Errorf("active = %s, want 0.3.0", v)
			}
		})
	}
}

// migrateEnv is a config directory with a flat layout: a good plugin and one
// whose manifest does not parse.
func migrateEnv(t *testing.T) testEnv {
	t.Helper()
	e := newTestEnv(t)
	e.install(t, notesPlugin, manifestText(notesPlugin, "0.3.0", ""))
	writeTestFile(t, filepath.Join(config.PluginDir(), "broken", "plugin.yaml"), "name: [")
	return e
}

type migrateResultDoc struct {
	Schema  int                   `json:"schema"`
	Action  string                `json:"action"`
	Results []store.MigrateResult `json:"results"`
	Legacy  *legacyDoc            `json:"legacy"`
	Error   *errorDoc             `json:"error"`
}

func TestMigrateJSON(t *testing.T) {
	migrateEnv(t)
	stdout, _, err := runPlugin(t, "", "migrate", flagJSON)
	if err != nil {
		t.Fatalf("migrate: %v", err)
	}
	checkSchemaFirst(t, stdout)
	doc := decode[migrateResultDoc](t, stdout)
	statuses := map[string]string{}
	for _, r := range doc.Results {
		statuses[r.Name] = r.Status
	}
	if doc.Action != actionMigrate || statuses[notesPlugin] != store.StatusMigrated ||
		statuses["broken"] != store.StatusFailed || doc.Legacy != nil {
		t.Errorf("document = %+v", doc)
	}
}

// TestMigrate_RemoveLegacy: failed plugins keep the old directory until
// --include-failed; --dry-run removes nothing.
func TestMigrate_RemoveLegacy(t *testing.T) {
	migrateEnv(t)
	legacy := config.PluginDir()

	stdout, _, err := runPlugin(t, "", "migrate", flagRemove, flagJSON)
	assertExit(t, err, cmdutil.ExitFailure)
	if doc := decode[migrateResultDoc](t, stdout); doc.Error == nil || doc.Error.Code != codeLegacyInUse {
		t.Errorf("document = %+v, want %s", doc, codeLegacyInUse)
	}

	stdout, _, err = runPlugin(t, "", "migrate", flagRemove, "--include-failed", "--dry-run", flagJSON)
	doc := decode[migrateResultDoc](t, stdout)
	if err != nil || doc.Legacy == nil || doc.Legacy.Status != resultLegacyRemovable || len(doc.Legacy.Plugins) != 2 {
		t.Fatalf("dry run = %+v, %v", doc, err)
	}
	if _, err := os.Stat(legacy); err != nil {
		t.Fatalf("the dry run removed %s: %v", legacy, err)
	}

	stdout, _, err = runPlugin(t, "", "migrate", flagRemove, "--include-failed")
	if err != nil || !strings.Contains(stdout, "Removed "+legacy+" (2 plugins)") {
		t.Errorf("migrate --remove-legacy = %q, %v", stdout, err)
	}
	if _, err := os.Stat(legacy); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("%s is still there: %v", legacy, err)
	}
	if v := installedVersionOf(t, notesPlugin); v != "0.3.0" {
		t.Errorf("the migrated plugin went with the old directory: %s", v)
	}
}

func TestMigrateText(t *testing.T) {
	newTestEnv(t)
	stdout, _, err := runPlugin(t, "", "migrate")
	if err != nil || !strings.Contains(stdout, "No plugins to migrate.") {
		t.Errorf("migrate with nothing to do = %q, %v", stdout, err)
	}

	migrateEnv(t)
	stdout, _, err = runPlugin(t, "", "migrate")
	if err != nil || !strings.Contains(stdout, "notes v0.3.0: migrated") ||
		!strings.Contains(stdout, "broken v: failed (invalid manifest") {
		t.Errorf("migrate = %q, %v", stdout, err)
	}
	stdout, _, err = runPlugin(t, "", "migrate", flagRemove, "--include-failed", "--dry-run")
	if err != nil || !strings.Contains(stdout, "Would remove") || strings.Contains(stdout, "No plugins") {
		t.Errorf("dry run = %q, %v", stdout, err)
	}
}

// TestMigrate_DryRunWritesNothing: a dry run over a never migrated directory
// reports what it would migrate, exits 0 and does not touch the store.
func TestMigrate_DryRunWritesNothing(t *testing.T) {
	migrateEnv(t)
	stdout, _, err := runPlugin(t, "", "migrate", "--dry-run", flagJSON)
	if err != nil {
		t.Fatalf("a dry run over a never migrated directory failed: %v", err)
	}
	doc := decode[migrateResultDoc](t, stdout)
	statuses := map[string]string{}
	for _, r := range doc.Results {
		statuses[r.Name] = r.Status
	}
	if doc.Error != nil || doc.Legacy != nil || statuses[notesPlugin] != store.StatusWouldMigrate ||
		statuses["broken"] != store.StatusFailed {
		t.Errorf("document = %+v", doc)
	}
	stdout, _, err = runPlugin(t, "", "migrate", "--dry-run")
	if err != nil || !strings.Contains(stdout, "notes v0.3.0: would-migrate") || strings.Contains(stdout, "No plugins") {
		t.Errorf("dry run text = %q, %v", stdout, err)
	}
	if _, err := os.Stat(pluginpkg.StoreDirFor(config.PluginDir())); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the dry run wrote a store: %v", err)
	}
}

// TestMigrate_RemoveLegacyDryRunUnmigrated: the in-use refusal stays, and the
// nothing-to-migrate line is never printed before an error.
func TestMigrate_RemoveLegacyDryRunUnmigrated(t *testing.T) {
	migrateEnv(t)
	stdout, _, err := runPlugin(t, "", "migrate", flagRemove, "--dry-run")
	assertExit(t, err, cmdutil.ExitFailure)
	if strings.Contains(stdout, "No plugins to migrate.") {
		t.Errorf("stdout = %q", stdout)
	}
}

// TestMigrate_NoLegacyDirectoryRemoveRefused: with no old plugin directory
// --remove-legacy is refused with legacy-in-use, and a dry run says the same.
func TestMigrate_NoLegacyDirectoryRemoveRefused(t *testing.T) {
	tests := []struct {
		name string
		args []string
	}{
		{"remove_legacy", []string{"migrate", flagRemove}},
		{"remove_legacy_dry_run", []string{"migrate", flagRemove, "--dry-run"}},
		{"remove_legacy_include_failed_dry_run", []string{"migrate", flagRemove, "--include-failed", "--dry-run"}},
	}
	for _, tt := range tests {
		t.Run(tt.name+"/text", func(t *testing.T) {
			newTestEnv(t)
			stdout, _, err := runPlugin(t, "", tt.args...)
			assertExit(t, err, cmdutil.ExitFailure)
			if strings.Contains(stdout, "No plugins to migrate.") {
				t.Errorf("%v = %q, want no nothing-to-migrate line before the refusal", tt.args, stdout)
			}
		})
		t.Run(tt.name+"/json", func(t *testing.T) {
			newTestEnv(t)
			stdout, _, err := runPlugin(t, "", append(tt.args, flagJSON)...)
			assertExit(t, err, cmdutil.ExitFailure)
			if doc := decode[migrateResultDoc](t, stdout); doc.Error == nil || doc.Error.Code != codeLegacyInUse {
				t.Errorf("%v --json = %q, want %s", tt.args, stdout, codeLegacyInUse)
			}
		})
	}
}

// TestMigrate_NoLegacyDirectory: with no old plugin directory a plain migrate,
// with or without --dry-run, has nothing to report and exits 0.
func TestMigrate_NoLegacyDirectory(t *testing.T) {
	tests := []struct {
		name string
		args []string
	}{
		{"plain", []string{"migrate"}},
		{"dry_run", []string{"migrate", "--dry-run"}},
	}
	for _, tt := range tests {
		t.Run(tt.name+"/text", func(t *testing.T) {
			newTestEnv(t)
			stdout, _, err := runPlugin(t, "", tt.args...)
			if err != nil || !strings.Contains(stdout, "No plugins to migrate.") {
				t.Errorf("%v = %q, %v; want the nothing-to-migrate line and exit 0", tt.args, stdout, err)
			}
		})
		t.Run(tt.name+"/json", func(t *testing.T) {
			newTestEnv(t)
			stdout, _, err := runPlugin(t, "", append(tt.args, flagJSON)...)
			doc := decode[migrateResultDoc](t, stdout)
			if err != nil || doc.Error != nil || doc.Legacy != nil || doc.Results == nil || len(doc.Results) != 0 {
				t.Errorf("%v --json = %q, %v; want an empty result and exit 0", tt.args, stdout, err)
			}
		})
	}
}

// TestMigrate_UnreadableLegacyDirectoryStillFails: an old directory that is
// there but cannot be read is not the same as none.
func TestMigrate_UnreadableLegacyDirectoryStillFails(t *testing.T) {
	newTestEnv(t)
	// A configuration directory below a regular file: the old directory's path
	// cannot be looked up (not a directory), which is not the same as absent.
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(config.OverrideConfigDir(filepath.Join(file, "config")))

	stdout, _, err := runPlugin(t, "", "migrate", flagRemove, "--dry-run", flagJSON)
	assertExit(t, err, cmdutil.ExitFailure)
	if doc := decode[migrateResultDoc](t, stdout); doc.Error == nil || doc.Error.Code != codeLegacyInUse {
		t.Errorf("document = %q, want %s", stdout, codeLegacyInUse)
	}
}

// TestMigrate_Removed: only --reimport brings a removed plugin back.
func TestMigrate_Removed(t *testing.T) {
	migrateEnv(t)
	for _, args := range [][]string{{"migrate"}, {"remove", notesPlugin, "--yes"}} {
		if _, _, err := runPlugin(t, "", args...); err != nil {
			t.Fatalf("%v: %v", args, err)
		}
	}
	tests := []struct {
		name string
		args []string
		want bool
	}{
		{"plain", []string{"migrate"}, false},
		{"remove_legacy_dry_run", []string{"migrate", flagRemove, "--include-failed", "--dry-run"}, false},
		{"reimport", []string{"migrate", "--reimport", notesPlugin}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, _, err := runPlugin(t, "", tt.args...); err != nil {
				t.Fatal(err)
			}
			_, err := pluginpkg.LocateIn(config.PluginDir(), notesPlugin)
			if got := err == nil; got != tt.want {
				t.Errorf("installed = %v (%v), want %v", got, err, tt.want)
			}
		})
	}
}

// TestMigrate_Codes: what `migrate` and `rollback` refuse carries a code.
func TestMigrate_Codes(t *testing.T) {
	migrateEnv(t)
	if _, _, err := runPlugin(t, "", "migrate"); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name string
		args []string
		code string
		exit int
	}{
		{"reimport_path", []string{"migrate", "--reimport", "../x"}, codeInvalidName, cmdutil.ExitInvalidName},
		{"reimport_unknown", []string{"migrate", "--reimport", "nothere"}, "not-installed", cmdutil.ExitFailure},
		{"rollback_to_path", []string{"rollback", notesPlugin, "--to", "../x"}, codeInvalidVersion, cmdutil.ExitInvalidName},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stdout, _, err := runPlugin(t, "", append(tt.args, flagJSON)...)
			assertExit(t, err, tt.exit)
			doc := decode[migrateResultDoc](t, stdout)
			if doc.Error == nil || doc.Error.Code != tt.code {
				t.Errorf("document = %q, want code %s", stdout, tt.code)
			}
		})
	}
}

// TestList_Unmigrated: a plugin the migration could not finish is still listed
// and says so, and a command that writes reports store-unavailable.
func TestList_Unmigrated(t *testing.T) {
	migrateEnv(t)
	// A file where the plugin's store directory goes stops the copy.
	storeDir := pluginpkg.StoreDirFor(config.PluginDir())
	if err := os.MkdirAll(storeDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(storeDir, notesPlugin), nil, 0o600); err != nil {
		t.Fatal(err)
	}

	stdout, _, err := runPlugin(t, "", "list", flagJSON)
	if err != nil || !strings.Contains(stdout, `"`+healthUnmigrated+`"`) {
		t.Errorf("list = %s, %v", stdout, err)
	}
	stdout, _, err = runPlugin(t, "", "migrate", flagJSON)
	doc := decode[migrateResultDoc](t, stdout)
	if err == nil || doc.Error == nil || doc.Error.Code != codeStoreUnavailable {
		t.Errorf("migrate = %s, %v", stdout, err)
	}
}
