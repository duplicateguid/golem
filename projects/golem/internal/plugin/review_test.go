package plugin

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/config"
	"github.com/duplicateguid/golem/projects/golem/internal/plugin/store"
)

const (
	looseName = "My_Tool"
	toolName  = "tool"
	version1  = "1.0.0"
	version2  = "2.0.0"
)

// blockedLayout is a legacy layout whose migration an I/O error stops: a file
// is where the plugin's store directory goes.
func blockedLayout(t *testing.T) string {
	t.Helper()
	pluginDir := legacyLayout(t)
	storeDir := StoreDirFor(pluginDir)
	if err := os.MkdirAll(storeDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(storeDir, flatPlugin), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	return pluginDir
}

// unwritableLayout is a legacy layout whose store cannot be written, as in a
// read-only config directory: a directory is where the lock file goes, which
// fails for every user.
func unwritableLayout(t *testing.T) string {
	t.Helper()
	pluginDir := legacyLayout(t)
	if err := os.MkdirAll(filepath.Join(StoreDirFor(pluginDir), ".lock"), 0o700); err != nil {
		t.Fatal(err)
	}
	return pluginDir
}

// TestUnfinishedMigration_ReadsLegacyAndRefusesWrites covers §7.9 point 2.
func TestUnfinishedMigration_ReadsLegacyAndRefusesWrites(t *testing.T) {
	layouts := map[string]func(t *testing.T) string{
		"unwritable_store": unwritableLayout,
		"interrupted_copy": blockedLayout,
	}
	for name, layout := range layouts {
		t.Run(name, func(t *testing.T) {
			pluginDir := layout(t)
			warnings := captureLog(t)
			before := dirSnapshot(t, pluginDir)

			for range 2 {
				l, err := LocateIn(pluginDir, flatPlugin)
				if err != nil || l.Dir != filepath.Join(pluginDir, flatPlugin) {
					t.Fatalf("LocateIn = %+v, %v", l, err)
				}
			}
			assertUnmigrated(t, pluginDir)
			if got := strings.Count(warnings(), "could not move"); got != 1 {
				t.Errorf("warned %d times: %s", got, warnings())
			}
			assertWritesRefused(t, pluginDir)
			if !reflect.DeepEqual(dirSnapshot(t, pluginDir), before) {
				t.Error("the legacy tree changed")
			}
			if note := LegacyNote(pluginDir); note != "" {
				t.Errorf("LegacyNote = %q", note)
			}
		})
	}
}

func assertUnmigrated(t *testing.T, pluginDir string) {
	t.Helper()
	plugins, _, err := DiscoverAll(pluginDir)
	if err != nil || len(plugins) != 1 || plugins[0].Unmigrated == "" {
		t.Fatalf("DiscoverAll = %+v, %v", plugins, err)
	}
}

func assertWritesRefused(t *testing.T, pluginDir string) {
	t.Helper()
	writers := map[string]func() error{
		"remove":  func() error { return Remove(flatPlugin, pluginDir) },
		"enable":  func() error { return SetEnabled(pluginDir, flatPlugin, true) },
		"migrate": func() error { _, err := MigrateLegacy(pluginDir, ""); return err },
		"update": func() error {
			_, err := UpdateWithOpts(flatPlugin, pluginDir, UpdateOpts{})
			return err
		},
		"rollback": func() error { _, err := Rollback(pluginDir, flatPlugin, ""); return err },
		"install": func() error {
			_, err := beginPlacement(pluginDir, toolName, false)
			return err
		},
	}
	for name, write := range writers {
		if err := write(); !errors.Is(err, ErrStoreUnavailable) {
			t.Errorf("%s: err = %v, want %v", name, err, ErrStoreUnavailable)
		}
	}
}

func TestSetReadOnly_MigratesNothing(t *testing.T) {
	pluginDir := legacyLayout(t)
	SetReadOnly(true)
	t.Cleanup(func() { SetReadOnly(false) })

	if _, err := LocateIn(pluginDir, flatPlugin); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(StoreDirFor(pluginDir)); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a store was written: %v", err)
	}
}

func TestLegacyNote_Failed(t *testing.T) {
	pluginDir := legacyLayout(t)
	writePluginFiles(t, filepath.Join(pluginDir, toolName), "other", version1, toolName)
	if _, err := OpenStore(pluginDir); err != nil {
		t.Fatal(err)
	}
	note := LegacyNote(pluginDir)
	if !strings.Contains(note, toolName) || strings.Contains(note, "--remove-legacy") {
		t.Errorf("LegacyNote = %q", note)
	}
	err := Remove(toolName, pluginDir)
	if err == nil || strings.Contains(err.Error(), "--remove-legacy") ||
		!strings.Contains(err.Error(), filepath.Join(pluginDir, toolName)) {
		t.Errorf("Remove = %v", err)
	}
}

func TestMigrateLegacy_NoCopyToReimport(t *testing.T) {
	pluginDir := legacyLayout(t)
	if _, err := MigrateLegacy(pluginDir, toolName); !errors.Is(err, ErrNotInstalled) {
		t.Errorf("err = %v, want %v", err, ErrNotInstalled)
	}
}

func TestRepairHint(t *testing.T) {
	tests := []struct {
		name     string
		manifest string
		want     bool
	}{
		{"not_a_bool", "name: x\nenabled: maybe\n", true},
		{"a_bool", "name: x\nenabled: true\n", false},
		{"absent", "name: x\n", false},
		{"unparseable", "name: [", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			hint := repairHint(writeTemp(t, tt.manifest))
			if got := strings.Contains(hint, "gol plugin migrate"); got != tt.want {
				t.Errorf("repairHint = %q, want a hint %v", hint, tt.want)
			}
		})
	}
	if hint := repairHint(filepath.Join(t.TempDir(), "missing")); hint != "" {
		t.Errorf("repairHint of a missing file = %q", hint)
	}
}

// TestValidateInstalledName_StateOnly: a loose name is accepted when only the
// store's state still knows it.
func TestValidateInstalledName_StateOnly(t *testing.T) {
	pluginDir := filepath.Join(t.TempDir(), legacyDirName)
	installTestPlugin(t, pluginDir, looseName, version1)
	if err := ValidateInstalledName(pluginDir, looseName); err != nil {
		t.Errorf("ValidateInstalledName: %v", err)
	}
	if err := ValidateInstalledName(pluginDir, "Other_Tool"); !errors.Is(err, ErrInvalidName) {
		t.Errorf("err = %v, want %v", err, ErrInvalidName)
	}
	if err := Remove(looseName, pluginDir); err != nil {
		t.Errorf("Remove: %v", err)
	}
}

func TestRollback_MissingDirectory(t *testing.T) {
	pluginDir := filepath.Join(t.TempDir(), legacyDirName)
	first := installTestPlugin(t, pluginDir, toolName, version1)
	installTestPlugin(t, pluginDir, toolName, version2)
	if err := os.RemoveAll(first); err != nil {
		t.Fatal(err)
	}
	if _, err := Rollback(pluginDir, toolName, ""); !errors.Is(err, ErrNotInstalled) {
		t.Errorf("err = %v, want %v", err, ErrNotInstalled)
	}
	if got := activeVersionOf(t, pluginDir, toolName); got != version2 {
		t.Errorf("active = %s", got)
	}
	if _, err := Rollback(pluginDir, toolName, "../x"); !errors.Is(err, ErrInvalidVersion) {
		t.Errorf("err = %v, want %v", err, ErrInvalidVersion)
	}
}

// TestPlacementInstall_Restores: when the new version cannot be committed or
// recorded, the copy it replaced is put back.
func TestPlacementInstall_Restores(t *testing.T) {
	tests := []struct {
		name    string
		version string
		break_  func(t *testing.T, pl *placement)
	}{
		{"commit_fails", version1, func(_ *testing.T, pl *placement) {
			pl.commit = func(string) error { return errors.New("simulated commit failure") }
		}},
		{"state_fails", version1, breakState},
		{"state_fails_new_version", version2, breakState},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pluginDir := filepath.Join(t.TempDir(), legacyDirName)
			dir := installTestPlugin(t, pluginDir, toolName, version1)
			before := dirSnapshot(t, dir)
			pl, err := beginPlacement(pluginDir, toolName, true)
			if err != nil {
				t.Fatal(err)
			}
			defer pl.close()
			if err := os.WriteFile(filepath.Join(pl.staging, "new"), nil, 0o600); err != nil {
				t.Fatal(err)
			}
			tt.break_(t, pl)

			if err := pl.install(tt.version, nil); err == nil {
				t.Fatal("install passed")
			}
			if !reflect.DeepEqual(dirSnapshot(t, dir), before) {
				t.Error("the replaced copy was not restored")
			}
			if tt.version != version1 {
				if _, err := os.Stat(pl.versionDir(tt.version)); !errors.Is(err, fs.ErrNotExist) {
					t.Errorf("the new version was left: %v", err)
				}
			}
		})
	}
}

// TestLocate_UnfinishedMigration covers what is read from the old directory
// besides a plugin that loads: one that does not, one that is not there, one
// the store's state already decides, and the writers of consent.
func TestLocate_UnfinishedMigration(t *testing.T) {
	pluginDir := blockedLayout(t)
	broken := filepath.Join(pluginDir, "broken")
	writePluginFiles(t, broken, "other", version1, "broken")
	installTestPlugin(t, pluginDir, toolName, version1)
	removed := filepath.Join(pluginDir, "gone")
	writePluginFiles(t, removed, "gone", version1, "gone")
	updateTestState(t, pluginDir, func(st *store.State) {
		st.Removed = map[string]string{"gone": store.Now()}
	})
	SetReadOnly(true)
	t.Cleanup(func() { SetReadOnly(false) })

	if _, err := LocateIn(pluginDir, "broken"); !errors.Is(err, ErrUnloadable) {
		t.Errorf("broken: %v", err)
	}
	for _, name := range []string{"nothere", "gone"} {
		if _, err := LocateIn(pluginDir, name); !errors.Is(err, ErrNotInstalled) {
			t.Errorf("%s: %v", name, err)
		}
	}
	_, unloadable, err := DiscoverAll(pluginDir)
	if err != nil || len(unloadable) != 1 || unloadable[0].Dir != "broken" {
		t.Errorf("unloadable = %+v, %v", unloadable, err)
	}
}

// TestUnavailableMessageNamedOnce: a store that cannot be created is refused
// with one "cannot be written" prefix, not two.
func TestUnavailableMessageNamedOnce(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HOME", root)
	t.Setenv("XDG_CONFIG_HOME", root)
	pluginDir := config.PluginDir()
	writePluginFiles(t, filepath.Join(pluginDir, flatPlugin), flatPlugin, version1, flatPlugin)
	storeDir := StoreDirFor(pluginDir)
	if err := os.MkdirAll(storeDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(storeDir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(storeDir, 0o700) })
	if f, err := os.OpenFile(filepath.Join(storeDir, "probe"), os.O_CREATE|os.O_WRONLY, 0o600); err == nil {
		_ = f.Close()
		t.Skip("the store directory is writable despite its mode (running as root?)")
	}
	err := Remove(flatPlugin, pluginDir)
	if !errors.Is(err, ErrStoreUnavailable) {
		t.Fatalf("err = %v, want %v", err, ErrStoreUnavailable)
	}
	if n := strings.Count(err.Error(), ErrStoreUnavailable.Error()); n != 1 {
		t.Errorf("%q names the store as unwritable %d times", err, n)
	}
}

func TestUpdateConsent_RefusedWhileUnfinished(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HOME", root)
	t.Setenv("XDG_CONFIG_HOME", root)
	pluginDir := config.PluginDir()
	writePluginFiles(t, filepath.Join(pluginDir, flatPlugin), flatPlugin, version1, flatPlugin)
	storeDir := StoreDirFor(pluginDir)
	if err := os.MkdirAll(storeDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(storeDir, flatPlugin), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	err := updateConsent(func(consentFile) { t.Error("consent was changed") })
	if !errors.Is(err, ErrStoreUnavailable) {
		t.Errorf("err = %v, want %v", err, ErrStoreUnavailable)
	}
}

// breakState makes the store's state unreadable.
func breakState(t *testing.T, pl *placement) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(pl.s.Dir(), store.StateFileName), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
}
