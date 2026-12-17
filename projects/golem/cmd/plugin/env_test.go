package plugin

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/duplicateguid/golem/projects/golem/internal/config"
	"github.com/duplicateguid/golem/projects/golem/internal/plugin/index"
	"github.com/spf13/cobra"
)

// The repos, versions and names the command tests work with.
const (
	testGol       = "1.5.0"
	coreRepo      = "duplicateguid/golem"
	pluginsRepo   = "duplicateguid/golem-plugins"
	extrasRepo    = "acme/golem-extras"
	otherRepo     = "acme/golem-other"
	clusterPlugin = "cluster"
	notesPlugin   = "notes"
	lintPlugin    = "lint"
	semverPlugin  = "semver"
)

var testPlatform = runtime.GOOS + "/" + runtime.GOARCH

// testEnv is a config directory of its own, with no plugin and no cache.
type testEnv struct{ dir string }

func newTestEnv(t *testing.T) testEnv {
	t.Helper()
	e := testEnv{dir: t.TempDir()}
	t.Cleanup(config.OverrideConfigDir(e.dir))
	orig := index.CLIVersion
	index.CLIVersion = testGol
	t.Cleanup(func() { index.CLIVersion = orig })
	return e
}

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("creating %s: %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
		t.Fatalf("writing %s: %v", path, err)
	}
}

// manifestText is a loadable manifest; extra adds top-level keys.
func manifestText(name, version, extra string) string {
	return "apiVersion: golem.udit.ca/v2\nname: " + name + "\nversion: " + version +
		"\nshortDescription: " + name + " plugin\ngolemMajor: 1\nexamples: [\"gol " + name +
		"\"]\ncommand: ./bin/run\n" + extra
}

// releaseSourceText records a release install of repo at tag.
func releaseSourceText(repo, tag string) string {
	asset := "golem-plugin-x.tar.gz"
	return "source:\n  type: release\n  url: https://github.com/" + repo + ".git\n  asset-name: " + asset +
		"\n  asset-url: https://github.com/" + repo + "/releases/download/" + tag + "/" + asset +
		"\n  sha256: " + strings.Repeat("a", 64) + "\n  release-tag: " + tag +
		"\n  platform: " + testPlatform + "\n"
}

// writePlugin puts a plugin directory with manifest into dir.
func writePlugin(t *testing.T, dir, manifest string) {
	t.Helper()
	writeTestFile(t, filepath.Join(dir, "plugin.yaml"), manifest)
	writeTestFile(t, filepath.Join(dir, "bin", "run"), "#!/bin/sh\ntrue\n")
}

// install puts an installed plugin called name into the environment.
func (e testEnv) install(t *testing.T, name, manifest string) {
	t.Helper()
	writePlugin(t, filepath.Join(config.PluginDir(), name), manifest)
}

// shippedIndexFile is the index the plugin manager ships, as it is in this
// repo.
var shippedIndexFile, _ = filepath.Abs("../../../golem-plugin-manager/" + index.ManagerFileName)

// installPluginManager installs a plugin manager released by the golem repo,
// with the index this repo ships.
func (e testEnv) installPluginManager(t *testing.T) {
	t.Helper()
	data, err := os.ReadFile(shippedIndexFile)
	if err != nil {
		t.Fatal(err)
	}
	const name = "plugin-manager"
	e.install(t, name, manifestText(name, "1.0.0", releaseSourceText(coreRepo, "v1.4.0")))
	writeTestFile(t, filepath.Join(config.PluginDir(), name, index.ManagerFileName), string(data))
}

// stubManagerRefresh replaces the fetch of the plugin manager's index,
// counting the calls.
func stubManagerRefresh(t *testing.T, result index.ManagerResult) *int {
	t.Helper()
	var calls int
	orig := refreshManagerFn
	refreshManagerFn = func(context.Context, *index.Index, *index.Cache, bool) index.ManagerResult {
		calls++
		return result
	}
	t.Cleanup(func() { refreshManagerFn = orig })
	return &calls
}

// release is a cached release with a package for this platform.
func release(version, tag, golemVersion string) index.CachedRelease {
	return index.CachedRelease{
		Version: version, Tag: tag, GolemVersion: golemVersion, PublishedAt: "2026-12-01T00:00:00Z",
		Assets: map[string]index.CachedAsset{testPlatform: {Name: "a.tar.gz"}},
	}
}

// cached is a cache entry fetched now by the running gol.
func cached(repo string, track index.Track, plugins ...index.CachedPlugin) index.CachedRepo {
	stamp := time.Now().UTC().Format(time.RFC3339)
	return index.CachedRepo{
		Schema: index.CacheSchema, Repo: repo, Track: track, FetchedAt: stamp, LastAttemptAt: stamp,
		Status: index.StatusOK, Described: true, GolVersion: testGol, Plugins: plugins,
	}
}

func offering(name string, releases ...index.CachedRelease) index.CachedPlugin {
	return index.CachedPlugin{Name: name, ShortDescription: name + " plugin", Releases: releases}
}

func (e testEnv) cache(t *testing.T, cr index.CachedRepo) {
	t.Helper()
	data, err := json.Marshal(cr)
	if err != nil {
		t.Fatalf("marshaling cache entry: %v", err)
	}
	file := strings.ReplaceAll(strings.ToLower(cr.Repo), "/", "__") + ".json"
	writeTestFile(t, filepath.Join(index.OpenCache(e.dir).Dir(), file), string(data))
}

// addRepos lists repos in the user layer.
func (e testEnv) addRepos(t *testing.T, repos ...string) {
	t.Helper()
	for _, repo := range repos {
		if _, err := index.AddUserRepo(e.dir, repo); err != nil {
			t.Fatalf("adding %s: %v", repo, err)
		}
	}
}

// stubRefresh replaces the refresh of the repo commands, recording the repos
// each call named.
func stubRefresh(t *testing.T, results ...index.RefreshResult) *[][]string {
	t.Helper()
	var calls [][]string
	orig := refreshFn
	refreshFn = func(_ context.Context, _ *index.Index, _ *index.Cache, repos []string, _ bool) []index.RefreshResult {
		calls = append(calls, slices.Clone(repos))
		return results
	}
	t.Cleanup(func() { refreshFn = orig })
	return &calls
}

// runPlugin runs `gol plugin args...` and returns its outcome.
func runPlugin(t *testing.T, stdin string, args ...string) (stdout, stderr string, err error) {
	t.Helper()
	root := &cobra.Command{Use: "gol", SilenceUsage: true, SilenceErrors: true}
	root.AddCommand(&cobra.Command{Use: "build", Run: func(*cobra.Command, []string) {}})
	root.AddCommand(NewPluginCmd(Deps{Version: func() string { return testGol }}))
	root.SetArgs(append([]string{"plugin"}, args...))
	var out, errOut bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&errOut)
	root.SetIn(strings.NewReader(stdin))
	err = root.Execute()
	return out.String(), errOut.String(), err
}

// assertContains asserts got holds every one of wants.
func assertContains(t *testing.T, got string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(got, want) {
			t.Errorf("output lacks %q:\n%s", want, got)
		}
	}
}

// decode reads the one JSON document of a command's stdout.
func decode[T any](t *testing.T, stdout string) T {
	t.Helper()
	var doc T
	dec := json.NewDecoder(strings.NewReader(stdout))
	if err := dec.Decode(&doc); err != nil {
		t.Fatalf("stdout is not JSON: %v\n%s", err, stdout)
	}
	if dec.More() {
		t.Fatalf("stdout holds more than one document:\n%s", stdout)
	}
	return doc
}
