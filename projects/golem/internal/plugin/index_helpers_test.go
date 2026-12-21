package plugin

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/plugin/index"
)

// The golem repo, and the plugins the built-in layers list for it, as the
// tests that predate the plugin index name them.
const firstPartyRepo = "duplicateguid/golem"

var firstPartyRepoURL = repoURL(firstPartyRepo)

// shippedIndexFile is the index the plugin manager ships, as it is in this
// repo: absolute, since tests change directory.
var shippedIndexFile, _ = filepath.Abs("../../../golem-plugin-manager/" + index.ManagerFileName)

// corePlugins is the core-track list with the plugin manager installed: the
// plugins that follow the gol release.
func corePlugins(t *testing.T) []string {
	t.Helper()
	data, err := os.ReadFile(shippedIndexFile)
	if err != nil {
		t.Fatal(err)
	}
	names, err := index.ListedBy(data, index.TrackCore)
	if err != nil {
		t.Fatal(err)
	}
	return names
}

// usePluginDir points the reader of installed plugins at a new directory.
func usePluginDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	orig := locatePluginDirFn
	locatePluginDirFn = func() string { return dir }
	t.Cleanup(func() { locatePluginDirFn = orig })
	return dir
}

// useShippedIndex installs a plugin manager released by the golem repo, with
// the index this repo ships, so the index lists what it does on a set-up
// machine.
func useShippedIndex(t *testing.T) {
	t.Helper()
	data, err := os.ReadFile(shippedIndexFile)
	if err != nil {
		t.Fatal(err)
	}
	useManagerIndex(t, string(data))
}

// coreTrackIndex lists several plugins on the golem release, which the shipped
// index no longer does, for the tests of the core track.
const coreTrackIndex = `apiVersion: golem.udit.ca/v1
kind: PluginIndex
serial: 1
repos:
  - repo: duplicateguid/golem
    track: core
    provides: [cluster, plugin-manager, report, tools]
`

// useManagerIndex installs a plugin manager released by the golem repo that
// ships data as its index.
func useManagerIndex(t *testing.T, data string) {
	t.Helper()
	dir := filepath.Join(usePluginDir(t), pluginManagerName)
	writePluginFiles(t, dir, pluginManagerName, "1.0.0", pluginManagerName)
	manifest := validManifestYAML(pluginManagerName, "1.0.0", pluginManagerName) +
		"source:\n  type: " + sourceTypeRelease + "\n  url: " + firstPartyRepoURL + "\n"
	writeConfigFile(t, filepath.Join(dir, ManifestFileName), manifest)
	writeConfigFile(t, filepath.Join(dir, index.ManagerFileName), data)
}

// isFirstPartySource reports whether a bare-name install of source resolves
// through the index, as the routing in InstallDetailed does.
func isFirstPartySource(source string) bool {
	dir, err := os.MkdirTemp("", "golem-plugin-resolve-*")
	if err != nil {
		panic(err)
	}
	defer func() { _ = os.RemoveAll(dir) }()
	_, ok, err := resolveIndexed(source, dir)
	return ok && err == nil
}
