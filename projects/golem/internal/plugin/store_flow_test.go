package plugin

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/plugin/store"
)

const (
	flatPlugin  = "flat"
	flatRepo    = "acme/flat"
	flatSource  = "source:\n  type: release\n  url: https://github.com/" + flatRepo + ".git\n"
	flatConsent = `{"` + flatRepo + `": {"hooks": "allow", "how": "prompt"}}`
)

func TestStoreDirFor(t *testing.T) {
	tests := []struct{ in, want string }{
		{filepath.Join("cfg", "plugins"), filepath.Join("cfg", "plugin-store")},
		{filepath.Join("cfg", "plugins") + string(filepath.Separator), filepath.Join("cfg", "plugin-store")},
		{filepath.Join("tmp", "001"), filepath.Join("tmp", "001-store")},
	}
	for _, tt := range tests {
		if got := StoreDirFor(tt.in); got != tt.want {
			t.Errorf("StoreDirFor(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestOpenStore_Refuses(t *testing.T) {
	file := filepath.Join(t.TempDir(), "plugins")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{"", file} {
		if _, err := OpenStore(dir); err == nil {
			t.Errorf("OpenStore(%q) succeeded", dir)
		}
	}
}

// legacyLayout writes a config directory holding a flat install of
// flatPlugin, as an older gol left it, and its consent file. It returns the
// plugin directory.
func legacyLayout(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	pluginDir := filepath.Join(root, legacyDirName)
	dir := filepath.Join(pluginDir, flatPlugin)
	writePluginFiles(t, dir, flatPlugin, "1.0.0", flatPlugin)
	data, err := os.ReadFile(filepath.Join(dir, ManifestFileName))
	if err != nil {
		t.Fatal(err)
	}
	data = append(data, []byte("enabled: false\n"+flatSource)...)
	if err := os.WriteFile(filepath.Join(dir, ManifestFileName), data, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ConsentFileName), []byte(flatConsent), 0o600); err != nil {
		t.Fatal(err)
	}
	return pluginDir
}

// dirSnapshot is every path under dir with its mode and contents.
func dirSnapshot(t *testing.T, dir string) map[string]string {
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
		entry := info.Mode().String()
		if info.Mode().IsRegular() {
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			entry += string(data)
		}
		out[path] = entry
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// TestMigration_TakesTheInstallStateAndConsent: the first read of the store
// migrates the flat layout: the install state and the consent decisions move
// into state.json, the consent file is deleted, and the legacy tree is left
// byte for byte as it was.
func TestMigration_TakesTheInstallStateAndConsent(t *testing.T) {
	pluginDir := legacyLayout(t)
	before := dirSnapshot(t, pluginDir)

	loc, err := LocateIn(pluginDir, flatPlugin)
	if err != nil {
		t.Fatalf("LocateIn: %v", err)
	}

	if want := filepath.Join(StoreDirFor(pluginDir), flatPlugin, "1.0.0"); loc.Dir != want || loc.Repo != flatRepo {
		t.Errorf("located %+v, want %s from %s", loc, want, flatRepo)
	}
	m, err := installedManifestOf(pluginDir, flatPlugin)
	if err != nil || m.IsEnabled() || m.Source == nil || m.Source.Type != sourceTypeRelease {
		t.Fatalf("installed manifest = %+v, %v", m, err)
	}
	raw, err := os.ReadFile(filepath.Join(loc.Dir, ManifestFileName))
	if err != nil || strings.Contains(string(raw), "enabled") || strings.Contains(string(raw), "source") {
		t.Errorf("the store copy keeps the install state: %q, %v", raw, err)
	}
	st := testState(t, pluginDir)
	var consent map[string]json.RawMessage
	if err := json.Unmarshal(st.Consent, &consent); err != nil || consent[flatRepo] == nil {
		t.Errorf("consent in the state = %s, %v", st.Consent, err)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(pluginDir), ConsentFileName)); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the consent file was not deleted: %v", err)
	}
	if after := dirSnapshot(t, pluginDir); !reflect.DeepEqual(after, before) {
		t.Error("the migration changed the legacy tree")
	}
}

// TestMigrateLegacy_AndRemoveLegacy walks `gol plugin migrate` and
// `--remove-legacy` over a migrated layout.
func TestMigrateLegacy_AndRemoveLegacy(t *testing.T) {
	pluginDir := legacyLayout(t)
	results, err := MigrateLegacy(pluginDir, "")
	if err != nil || len(results) != 1 || results[0].Status != store.StatusMigrated {
		t.Fatalf("MigrateLegacy = %+v, %v", results, err)
	}
	if again, err := MigrateLegacy(pluginDir, ""); err != nil || again[0].Status != store.StatusSkipped {
		t.Errorf("second MigrateLegacy = %+v, %v", again, err)
	}
	if note := LegacyNote(pluginDir); !strings.Contains(note, pluginDir) || !strings.Contains(note, "--remove-legacy") {
		t.Errorf("LegacyNote = %q", note)
	}

	dir, names, err := RemoveLegacy(pluginDir, false, true)
	if err != nil || dir != pluginDir || !slices.Equal(names, []string{flatPlugin}) {
		t.Fatalf("dry run = %s %v %v", dir, names, err)
	}
	if _, err := os.Stat(pluginDir); err != nil {
		t.Fatalf("the dry run removed the directory: %v", err)
	}
	if _, _, err := RemoveLegacy(pluginDir, false, false); err != nil {
		t.Fatalf("RemoveLegacy: %v", err)
	}
	if _, err := os.Stat(pluginDir); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the legacy directory is still there: %v", err)
	}
	if note := LegacyNote(pluginDir); note != "" {
		t.Errorf("LegacyNote after removal = %q", note)
	}
	if _, err := LocateIn(pluginDir, flatPlugin); err != nil {
		t.Errorf("the plugin is gone with the legacy directory: %v", err)
	}
	if res, err := MigrateLegacy(pluginDir, ""); err != nil || len(res) != 0 {
		t.Errorf("MigrateLegacy with no legacy directory = %+v, %v", res, err)
	}
}

func TestRemoveLegacy_Refused(t *testing.T) {
	pluginDir := legacyLayout(t)
	if _, _, err := RemoveLegacy(pluginDir, false, false); !errors.Is(err, ErrLegacyInUse) {
		t.Errorf("RemoveLegacy before any migration = %v", err)
	}
	if note := LegacyNote(pluginDir); note != "" {
		t.Errorf("LegacyNote before any migration = %q", note)
	}
}

// TestMigration_GitCloneStaysClean: a clone whose tracked plugin.yaml an
// older gol wrote a source block into gets the committed file back, so the
// store copy is a clean checkout a pull can update (§5.9 r4).
func TestMigration_GitCloneStaysClean(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skipf("git not available: %v", err)
	}
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	root := t.TempDir()
	pluginDir := filepath.Join(root, legacyDirName)
	clone := filepath.Join(pluginDir, flatPlugin)
	writePluginFiles(t, clone, flatPlugin, "1.0.0", flatPlugin)
	gitT(t, clone, "init", "-q")
	gitT(t, clone, "add", "-A")
	gitT(t, clone, "commit", "-q", "-m", "1.0.0")
	f, err := os.OpenFile(filepath.Join(clone, ManifestFileName), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.WriteString("source:\n  type: git\n  url: https://github.com/" + flatRepo + ".git\n")
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		t.Fatal(err)
	}

	loc, err := LocateIn(pluginDir, flatPlugin)
	if err != nil {
		t.Fatalf("LocateIn: %v", err)
	}

	if out := gitT(t, loc.Dir, "status", "--porcelain"); out != "" {
		t.Errorf("the store copy is not clean:\n%s", out)
	}
	if m, err := installedManifestOf(pluginDir, flatPlugin); err != nil || m.Source == nil || m.Source.Type != gitSource {
		t.Errorf("the source record was lost: %+v, %v", m, err)
	}
	if out := gitT(t, clone, "status", "--porcelain"); !strings.Contains(out, ManifestFileName) {
		t.Errorf("the legacy clone was changed: status %q", out)
	}
}

func TestRollback_Plugin(t *testing.T) {
	tests := []struct {
		name     string
		plugin   string
		to       string
		wantTo   string
		wantErr  error
		wantText string
	}{
		{name: "previous", plugin: testPlugin, wantTo: "2.0.0"},
		{name: "named", plugin: testPlugin, to: "1.0.0", wantTo: "1.0.0"},
		{name: "not_installed_plugin", plugin: "missing", wantErr: ErrNotInstalled},
		{name: "not_installed_version", plugin: testPlugin, to: "9.0.0", wantErr: ErrNotInstalled},
		{name: "invalid_version", plugin: testPlugin, to: "../x", wantText: "invalid plugin version"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pluginDir := t.TempDir()
			for _, v := range []string{"1.0.0", "2.0.0", "3.0.0"} {
				installTestPlugin(t, pluginDir, testPlugin, v)
			}
			res, err := Rollback(pluginDir, tt.plugin, tt.to)
			if tt.wantErr != nil || tt.wantText != "" {
				if (tt.wantErr != nil && !errors.Is(err, tt.wantErr)) || !strings.Contains(errText(err), tt.wantText) {
					t.Fatalf("Rollback = %v, want %v %q", err, tt.wantErr, tt.wantText)
				}
				if v := activeVersionOf(t, pluginDir, testPlugin); v != "3.0.0" {
					t.Errorf("a refused rollback made %s active", v)
				}
				return
			}
			if err != nil || res.From != "3.0.0" || res.To != tt.wantTo {
				t.Fatalf("Rollback = %+v, %v", res, err)
			}
			if v := activeVersionOf(t, pluginDir, testPlugin); v != tt.wantTo {
				t.Errorf("active = %s, want %s", v, tt.wantTo)
			}
		})
	}
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func TestRollback_NoPrevious(t *testing.T) {
	pluginDir := t.TempDir()
	installTestPlugin(t, pluginDir, testPlugin, "1.0.0")
	if _, err := Rollback(pluginDir, testPlugin, ""); !errors.Is(err, ErrNoPreviousVersion) {
		t.Errorf("Rollback = %v, want %v", err, ErrNoPreviousVersion)
	}
}

func TestInstalledVersions(t *testing.T) {
	pluginDir := t.TempDir()
	for _, v := range []string{"1.0.0", "1.10.0", "1.9.0"} {
		installTestPlugin(t, pluginDir, testPlugin, v)
	}
	got, previous := InstalledVersions(pluginDir, testPlugin)
	var versions []string
	for _, v := range got {
		versions = append(versions, v.Version)
	}
	if !slices.Equal(versions, []string{"1.0.0", "1.9.0", "1.10.0"}) || previous != "1.10.0" ||
		!got[1].Active || !got[2].Previous || !got[0].Verified {
		t.Errorf("InstalledVersions = %+v, previous %q", got, previous)
	}
	if got, prev := InstalledVersions(pluginDir, "missing"); got != nil || prev != "" {
		t.Errorf("InstalledVersions of a missing plugin = %+v, %q", got, prev)
	}
}

// TestExecute_MarksTheVersionVerified: a version that ran and exited 0 is
// recorded as verified; a directory outside the store is left alone.
func TestExecute_MarksTheVersionVerified(t *testing.T) {
	pluginDir := t.TempDir()
	dir := installTestPlugin(t, pluginDir, testPlugin, "1.0.0")
	updateTestState(t, pluginDir, func(st *store.State) {
		st.Plugin(testPlugin).ActiveVersion().Verified = false
	})
	stubExecCommand(t, func(string, []string, []string) error { return nil })
	m, err := installedManifestOf(pluginDir, testPlugin)
	if err != nil {
		t.Fatal(err)
	}

	for _, d := range []string{t.TempDir(), dir} {
		if err := Execute(&DiscoveredPlugin{Manifest: m, Dir: d, BinaryPath: filepath.Join(d, testPlugin)}, nil, ExecutionEnv{}); err != nil {
			t.Fatalf("Execute: %v", err)
		}
	}

	if !testState(t, pluginDir).Plugin(testPlugin).ActiveVersion().Verified {
		t.Error("the version that ran is not verified")
	}
}

// TestRunShell_NamesThePluginDir: a hook is told where it runs.
func TestRunShell_NamesThePluginDir(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("sh is not available")
	}
	dir := t.TempDir()
	if err := runShell(dir, `printf %s "$`+EnvPluginDir+`" > out`); err != nil {
		t.Fatalf("runShell: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(dir, "out"))
	if err != nil || string(got) != dir {
		t.Errorf("%s = %q, %v; want %q", EnvPluginDir, got, err, dir)
	}
}
