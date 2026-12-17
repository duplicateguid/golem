package plugin

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/config"
)

// A required plugin that has no directory is listed as missing.
func TestList_MissingRequired(t *testing.T) {
	const install = "gol plugin install " + semverPlugin
	tests := []struct {
		name      string
		installed []string
		broken    bool // the required plugin has a directory that does not load
		wantOut   []string
		missing   bool
	}{
		{name: "empty store", wantOut: []string{"No plugins installed.", install}, missing: true},
		{name: "beside another", installed: []string{notesPlugin, notesPlugin + "-two"},
			wantOut: []string{string(statusMissing), install}, missing: true},
		{name: "installed", installed: []string{semverPlugin}},
		{name: "unloadable is not missing", broken: true, wantOut: []string{"1 plugin is installed but not usable"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			seedMissing(t, tt.installed, tt.broken)

			stdout, _, err := runPlugin(t, "", "list")
			if err != nil {
				t.Fatalf("list: %v", err)
			}
			assertContains(t, stdout, tt.wantOut...)
			if got := strings.Contains(stdout, install); got != tt.missing {
				t.Errorf("install hint = %v, want %v:\n%s", got, tt.missing, stdout)
			}
			assertMissingEntry(t, tt.missing)
		})
	}
}

// seedMissing installs the named plugins and, when broken, a directory of the
// required plugin that does not load.
func seedMissing(t *testing.T, installed []string, broken bool) {
	t.Helper()
	e := newTestEnv(t)
	for _, name := range installed {
		e.install(t, name, manifestText(name, "1.0.0", ""))
	}
	if broken {
		writeTestFile(t, filepath.Join(config.PluginDir(), semverPlugin, "plugin.yaml"), "name: semver\n")
	}
}

// assertMissingEntry checks the `list --json` entry of the required plugin.
func assertMissingEntry(t *testing.T, missing bool) {
	t.Helper()
	stdout, _, err := runPlugin(t, "", "list", "--json")
	if err != nil {
		t.Fatalf("list --json: %v", err)
	}
	var entries []pluginEntry
	if err := json.Unmarshal([]byte(stdout), &entries); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	for _, e := range entries {
		if e.Name != semverPlugin {
			continue
		}
		if got := e.Status == string(statusMissing); got != missing {
			t.Fatalf("entry = %+v, want missing %v", e, missing)
		}
		if missing && (!e.Required || e.Health != healthBroken || e.Enabled || e.RequiredRange == "") {
			t.Errorf("entry = %+v", e)
		}
		return
	}
	t.Errorf("no entry for %s: %s", semverPlugin, stdout)
}

// Data another gol fetched is said to be so where it is shown.
func TestList_BeforeUpgradeWarning(t *testing.T) {
	e := seedContractEnv(t)
	old := cached(coreRepo, "core", offering(clusterPlugin))
	old.GolVersion, old.Status = "1.4.0", "error"
	e.cache(t, old)

	for _, args := range [][]string{{"list"}, {"info", clusterPlugin}, {"search"}, {"repo", "list"}} {
		_, stderr, err := runPlugin(t, "", args...)
		if err != nil {
			t.Fatalf("%v: %v", args, err)
		}
		if !strings.Contains(stderr, "the data is from before the upgrade") {
			t.Errorf("%v: stderr = %q", args, stderr)
		}
	}
}
