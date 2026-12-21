package plugin

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/config"
	pluginpkg "github.com/duplicateguid/golem/projects/golem/internal/plugin"
	"github.com/duplicateguid/golem/projects/golem/internal/plugin/index"
	"github.com/spf13/cobra"
)

// A plugin golem no longer offers (§1.9 point 11).
const droppedPlugin = "repo-health"

// droppedDetail is what is said of a copy of it.
var droppedDetail = fmt.Sprintf(fmtUnoffered, coreRepo)

// seedDropped installs droppedPlugin as released by the golem repo, next to a
// plugin manager with the index this repo ships, after a fetch of the golem
// repo that no longer lists it.
func seedDropped(t *testing.T) testEnv {
	t.Helper()
	e := newTestEnv(t)
	requireNone(t)
	e.installPluginManager(t)
	e.install(t, droppedPlugin,
		manifestText(droppedPlugin, "1.0.0", releaseSourceText(coreRepo, "v1.4.0")))
	e.cache(t, droppedCache())
	return e
}

// droppedCache is a fetched list of the golem repo without droppedPlugin.
func droppedCache() index.CachedRepo {
	return cached(coreRepo, index.TrackCore, offering("report", release("1.0.0", "v1.4.0", "")))
}

func listedHealthOf(t *testing.T, name string) (health, detail string) {
	t.Helper()
	stdout, _, err := runPlugin(t, "", "list", flagJSON)
	if err != nil {
		t.Fatalf("list --json: %v", err)
	}
	for _, p := range decode[[]struct{ Name, Health, HealthDetail string }](t, stdout) {
		if p.Name == name {
			return p.Health, p.HealthDetail
		}
	}
	t.Fatalf("%s not listed: %s", name, stdout)
	return "", ""
}

// Only a successful fetch says a repo dropped a name: a failed refresh after
// it keeps the answer, and a repo never fetched says nothing.
func TestUnoffered_CacheStates(t *testing.T) {
	failedAfter, neverFetched := droppedCache(), droppedCache()
	failedAfter.Status, failedAfter.Error = index.StatusError, "offline"
	neverFetched.Status, neverFetched.Error = index.StatusError, "offline"
	neverFetched.FetchedAt, neverFetched.Plugins = "", nil
	tests := []struct {
		name  string
		cache *index.CachedRepo
		want  string
	}{
		{name: "no cache", want: healthOK},
		{name: "never fetched, refresh failed", cache: &neverFetched, want: healthOK},
		{name: "fetched, later refresh failed", cache: &failedAfter, want: healthUnoffered},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newTestEnv(t)
			requireNone(t)
			e.installPluginManager(t)
			e.install(t, droppedPlugin,
				manifestText(droppedPlugin, "1.0.0", releaseSourceText(coreRepo, "v1.4.0")))
			if tt.cache != nil {
				e.cache(t, *tt.cache)
			}

			if got, _ := listedHealthOf(t, droppedPlugin); got != tt.want {
				t.Errorf("health = %q, want %q", got, tt.want)
			}
		})
	}
}

// Where the reserved-name warning applies it is the only one shown, and a name
// golem gave up gets no such warning.
func TestUnoffered_ReservedName(t *testing.T) {
	unoffered := fmt.Sprintf(fmtUnoffered, foreignRepo)
	tests := []struct {
		name, plugin, want, has, lacks string
	}{
		{name: "reserved name the repo dropped", plugin: reservedToolsPlugin, want: healthReserved,
			has: reservedPhrase, lacks: unoffered},
		{name: "a freed name", plugin: droppedPlugin, want: healthUnoffered,
			has: unoffered, lacks: "reserved name"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newTestEnv(t)
			requireNone(t)
			e.addRepos(t, foreignRepo)
			e.install(t, tt.plugin, manifestText(tt.plugin, "1.0.0", releaseSourceText(foreignRepo, "v1.0.0")))
			e.cache(t, cached(foreignRepo, "", offering("lint")))

			health, detail := listedHealthOf(t, tt.plugin)
			if health != tt.want || detail != tt.has {
				t.Errorf("health = %q %q, want %q %q", health, detail, tt.want, tt.has)
			}
			assertHumanOutput(t, tt.plugin, tt.has, tt.lacks)
		})
	}
}

// assertHumanOutput asserts `list` and `info` of plugin say has and not lacks.
func assertHumanOutput(t *testing.T, plugin, has, lacks string) {
	t.Helper()
	for _, args := range [][]string{{"list"}, {"info", plugin}} {
		stdout, _, err := runPlugin(t, "", args...)
		if err != nil {
			t.Fatalf("%v: %v", args, err)
		}
		assertContains(t, stdout, has)
		if strings.Contains(stdout, lacks) {
			t.Errorf("%v shows %q:\n%s", args, lacks, stdout)
		}
	}
}

func TestUnoffered_ListAndInfo(t *testing.T) {
	seedDropped(t)

	stdout, _, err := runPlugin(t, "", "list", flagJSON)
	if err != nil {
		t.Fatalf("list --json: %v", err)
	}
	doc := decode[[]struct{ Name, Health, HealthDetail string }](t, stdout)
	health := map[string]string{}
	for _, p := range doc {
		health[p.Name] = p.Health + "|" + p.HealthDetail
	}
	if health[droppedPlugin] != healthUnoffered+"|"+droppedDetail || health["plugin-manager"] != healthOK+"|" {
		t.Errorf("health = %v", health)
	}

	for _, args := range [][]string{{"list"}, {"info", droppedPlugin}, {"info", droppedPlugin, flagJSON}} {
		stdout, _, err := runPlugin(t, "", args...)
		if err != nil {
			t.Fatalf("%v: %v", args, err)
		}
		assertContains(t, stdout, droppedPlugin, droppedDetail)
	}
}

func TestUnoffered_StillRuns(t *testing.T) {
	seedDropped(t)
	marker := filepath.Join(t.TempDir(), "ran")
	writeTestFile(t, filepath.Join(config.PluginDir(), droppedPlugin, "bin", "run"),
		"#!/bin/sh\n: > '"+marker+"'\n")

	plugins, err := pluginpkg.Discover(config.PluginDir())
	if err != nil {
		t.Fatalf("discover: %v", err)
	}
	root := &cobra.Command{Use: "gol"}
	pluginpkg.Register(root, plugins, func() pluginpkg.ExecutionEnv { return pluginpkg.ExecutionEnv{} })
	root.SetArgs([]string{droppedPlugin})
	if err := root.Execute(); err != nil {
		t.Fatalf("running %s: %v", droppedPlugin, err)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Errorf("the plugin did not run: %v", err)
	}
}

// An update finds no package of it in the repo's release and leaves the copy
// as it is; the user can still remove it.
func TestUnoffered_UpdateKeepsAndRemoveRemoves(t *testing.T) {
	seedDropped(t)
	newReleaseServer(t).publish(t, provTag, platformAsset("prov"), "1.0.0", "")
	installed := func() bool {
		plugins, err := pluginpkg.Discover(config.PluginDir())
		if err != nil {
			t.Fatalf("discover: %v", err)
		}
		return slices.ContainsFunc(plugins, func(p *pluginpkg.DiscoveredPlugin) bool {
			return p.Manifest.Name == droppedPlugin
		})
	}

	stdout, _, err := runPlugin(t, "", "update", droppedPlugin, flagJSON)
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	results := decode[actionDoc](t, stdout).Results
	if len(results) != 1 || results[0].Status != resultSkipped || results[0].Error == nil ||
		results[0].Error.Code != codeNoAsset ||
		!strings.Contains(results[0].Error.Message, pluginpkg.ErrNotOffered.Error()) {
		t.Errorf("update results = %+v, want one skipped as not offered", results)
	}
	if len(results) == 1 && strings.Count(results[0].Message, pluginpkg.ErrNotOffered.Error()) != 1 {
		t.Errorf("message = %q, want the reason said once", results[0].Message)
	}
	text, _, err := runPlugin(t, "", "update", droppedPlugin)
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	assertContains(t, text, "skipped ("+pluginpkg.ErrNotOffered.Error()+"; ")
	if !installed() {
		t.Error("update removed the plugin")
	}

	stdout, _, err = runPlugin(t, "", "remove", droppedPlugin, "--yes", flagJSON)
	if err != nil {
		t.Fatalf("remove: %v\n%s", err, stdout)
	}
	if got := onlyResult(t, stdout, actionRemove); got.Status != resultRemoved || installed() {
		t.Errorf("remove result = %+v, still installed: %v", got, installed())
	}
}

func TestUnoffered_FreshInstallIsUnknown(t *testing.T) {
	e := newTestEnv(t)
	requireNone(t)
	e.installPluginManager(t)
	// Both seed repos are freshly fetched, so the unknown name refreshes none.
	e.cache(t, droppedCache())
	e.cache(t, cached(pluginsRepo, index.TrackOwn))

	stdout, _, err := runPlugin(t, "", "install", droppedPlugin, flagJSON)

	got := onlyResult(t, stdout, actionInstall)
	if err == nil || got.Error == nil || got.Error.Code != index.CodeUnknownPlugin {
		t.Errorf("err = %v, result = %+v, want %s", err, got, index.CodeUnknownPlugin)
	}
}

// Installing over the kept copy says no repo offers it, not how to build a
// plugin that is gone from source.
func TestUnoffered_InstallOverCopy(t *testing.T) {
	tests := []struct {
		name string
		args []string
	}{
		{name: "install", args: []string{"install", droppedPlugin}},
		{name: "force", args: []string{"install", droppedPlugin, "--force"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			seedDropped(t)
			newReleaseServer(t).publish(t, provTag, platformAsset("prov"), "1.0.0", "")

			stdout, stderr, err := runPlugin(t, "", append(tt.args, flagJSON)...)

			got := onlyResult(t, stdout, actionInstall)
			if err == nil || got.Error == nil || got.Error.Code != codeNoAsset {
				t.Fatalf("err = %v, error = %+v, want %s", err, got.Error, codeNoAsset)
			}
			assertContains(t, got.Error.Message, pluginpkg.ErrNotOffered.Error())
			if all := stdout + stderr + err.Error(); strings.Contains(all, "--from-source") {
				t.Errorf("offers a build from source:\n%s", all)
			}
			if health, _ := listedHealthOf(t, droppedPlugin); health != healthUnoffered {
				t.Errorf("health after = %q, want the copy kept", health)
			}
		})
	}
}

func TestAddHealthFinding(t *testing.T) {
	const found, detail = "broken thing", "gone"
	tests := []struct {
		name, health, had, add, wantHealth, wantDetail string
	}{
		{name: "nothing to add", health: healthOK, wantHealth: healthOK},
		{name: "healthy takes it", health: healthOK, add: detail, wantHealth: healthUnoffered, wantDetail: detail},
		{name: "unhealthy appends it", health: healthBroken, had: found, add: detail,
			wantHealth: healthBroken, wantDetail: found + healthDetailJoin + detail},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := pluginFacts{Health: tt.health, HealthDetail: tt.had}
			addHealthFinding(&f, healthUnoffered, tt.add)
			if f.Health != tt.wantHealth || f.HealthDetail != tt.wantDetail {
				t.Errorf("health = %q %q, want %q %q", f.Health, f.HealthDetail, tt.wantHealth, tt.wantDetail)
			}
		})
	}
}
