package plugin

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/config"
	pluginpkg "github.com/duplicateguid/golem/projects/golem/internal/plugin"
	"github.com/duplicateguid/golem/projects/golem/internal/plugin/index"
)

// The golden files of testdata/contracts are the samples of plugin spec §4.
// Each command must write the same keys, with the same types.

const (
	contractDir = "testdata/contracts"
	typeNull    = "null"
)

// shapes records the JSON types found at each key path of v.
func shapes(v any, path string, out map[string]map[string]bool) {
	add := func(kind string) {
		if out[path] == nil {
			out[path] = map[string]bool{}
		}
		out[path][kind] = true
	}
	switch value := v.(type) {
	case map[string]any:
		add("object")
		for k, child := range value {
			shapes(child, path+"."+k, out)
		}
	case []any:
		add("array")
		for _, child := range value {
			shapes(child, path+"[]", out)
		}
	case string:
		add("string")
	case float64:
		add("number")
	case bool:
		add("bool")
	default:
		add(typeNull)
	}
}

func shapeOf(t *testing.T, data []byte) map[string]map[string]bool {
	t.Helper()
	var v any
	if err := json.Unmarshal(data, &v); err != nil {
		t.Fatalf("invalid JSON: %v\n%s", err, data)
	}
	out := map[string]map[string]bool{}
	shapes(v, "", out)
	return out
}

func golden(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(contractDir, name))
	if err != nil {
		t.Fatalf("reading golden file: %v", err)
	}
	return data
}

// underAny reports whether path is, or is below, one of prefixes.
func underAny(path string, prefixes []string) bool {
	return slices.ContainsFunc(prefixes, func(p string) bool {
		return path == p || strings.HasPrefix(path, p+".") || strings.HasPrefix(path, p+"[]")
	})
}

// nullable lists the key paths that may be null although their golden file
// shows no null (§0.3: an absent value is omitted). §4.7: `available` is null
// when no cache entry knows the plugin.
var nullable = map[string]bool{"[].available": true, ".plugin.available": true}

// sameType reports whether every type produced is one the golden file has at
// path. A golden null stands for a value of any type; a produced null needs a
// golden null or an entry in nullable.
func sameType(path string, want, got map[string]bool) bool {
	for kind := range got {
		if want[kind] || want[typeNull] || kind == typeNull && nullable[path] {
			continue
		}
		return false
	}
	return true
}

// matchContract compares the document got with a golden file. later names the
// paths only a later block fills, which need not be produced; extra is a
// second set of shapes a produced key may come from.
func matchContract(t *testing.T, name string, got []byte, extra map[string]map[string]bool, later ...string) {
	t.Helper()
	want, have := shapeOf(t, golden(t, name)), shapeOf(t, got)
	for path := range want {
		if have[path] == nil && !underAny(path, later) {
			t.Errorf("%s: %q is missing from the output", name, path)
		}
	}
	for path, kinds := range have {
		known := want[path]
		if known == nil {
			known = extra[path]
		}
		switch {
		case known == nil:
			t.Errorf("%s: %q is not in the contract", name, path)
		case !sameType(path, known, kinds):
			t.Errorf("%s: %q has type %v, want %v", name, path, kinds, known)
		}
	}
}

func checkSchemaFirst(t *testing.T, stdout string) {
	t.Helper()
	if !strings.HasPrefix(stdout, "{\n  \"schema\": 1,") {
		t.Errorf("the document does not start with its schema:\n%s", stdout)
	}
}

func TestContractGoldensAreValid(t *testing.T) {
	files, err := filepath.Glob(filepath.Join(contractDir, "*.json"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no golden files: %v", err)
	}
	for _, f := range files {
		shapeOf(t, golden(t, filepath.Base(f)))
	}
}

// seedContractEnv is the state the read commands' goldens describe: a release
// install of a core plugin, the required plugin, a broken one, an added repo
// and a repo whose last refresh failed.
func seedContractEnv(t *testing.T) testEnv {
	t.Helper()
	e := newTestEnv(t)
	e.addRepos(t, extrasRepo, otherRepo)
	hooks := "author: golem-team\nhomepage: https://github.com/duplicateguid/golem\n" +
		"longDescription: Manage local clusters.\nhooks:\n  install: task build\n  update: task build\n" +
		"subcommands:\n  - name: up\n    description: Create the local cluster\nprebuilt: true\n"
	e.install(t, clusterPlugin,
		manifestText(clusterPlugin, "1.2.0", hooks+releaseSourceText(coreRepo, "v1.4.0")))
	e.install(t, semverPlugin,
		manifestText(semverPlugin, "1.0.3", releaseSourceText(pluginsRepo, "projects/golem-semver/v1.0.3")))
	writeTestFile(t, filepath.Join(config.PluginDir(), notesPlugin, "plugin.yaml"), "name: notes\n")

	e.cache(t, cached(coreRepo, index.TrackCore,
		offering(clusterPlugin, release("1.3.0", "v1.5.0", ">=1.0.0 <2.0.0"))))
	failed := cached(pluginsRepo, index.TrackOwn,
		offering(semverPlugin, release("1.0.3", "projects/golem-semver/v1.0.3", ">=1.0.0 <2.0.0")))
	failed.Status, failed.Error = index.StatusError, "gh: HTTP 403: API rate limit exceeded"
	e.cache(t, failed)
	e.cache(t, cached(extrasRepo, index.TrackOwn,
		offering(lintPlugin, release("", "lint-v0.4.0", "")), offering(notesPlugin)))
	return e
}

func TestContract_List(t *testing.T) {
	seedContractEnv(t)
	stdout, _, err := runPlugin(t, "", "list", "--json")
	if err != nil {
		t.Fatalf("list --json: %v", err)
	}
	matchContract(t, "list.json", []byte(stdout), nil)

	// Every loadable plugin carries every key of the first golden entry.
	var samples, entries []map[string]any
	if err := json.Unmarshal(golden(t, "list.json"), &samples); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(stdout), &entries); err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry["status"] == "invalid" {
			continue
		}
		for key := range samples[0] {
			if _, ok := entry[key]; !ok {
				t.Errorf("%v lacks %q", entry["name"], key)
			}
		}
	}
}

func TestContract_Info(t *testing.T) {
	seedContractEnv(t)
	stdout, _, err := runPlugin(t, "", "info", clusterPlugin, "--json")
	if err != nil {
		t.Fatalf("info --json: %v", err)
	}
	checkSchemaFirst(t, stdout)
	// The plugin is its list entry plus the rest.
	entry := map[string]map[string]bool{}
	for path, kinds := range shapeOf(t, golden(t, "list.json")) {
		entry[".plugin"+strings.TrimPrefix(path, "[]")] = kinds
	}
	matchContract(t, "info.json", []byte(stdout), entry, ".plugin.versions[].lockedBy[]")
}

func TestContract_Search(t *testing.T) {
	seedContractEnv(t)
	stdout, _, err := runPlugin(t, "", "search", "--json")
	if err != nil {
		t.Fatalf("search --json: %v", err)
	}
	checkSchemaFirst(t, stdout)
	matchContract(t, "search.json", []byte(stdout), nil)
}

func TestContractNulls(t *testing.T) {
	null, text := map[string]bool{typeNull: true}, map[string]bool{"string": true}
	if sameType(".x", text, null) {
		t.Error("a null passes where the golden file has a string")
	}
	if !sameType(".x", null, text) || !sameType(".x", null, null) {
		t.Error("a golden null does not stand for any type")
	}
}

// With no failed repo the list is empty, not null or absent (§0.3).
func TestSearchJSON_NoFailedRepos(t *testing.T) {
	newTestEnv(t)
	stdout, _, err := runPlugin(t, "", "search", "--json")
	if err != nil {
		t.Fatalf("search --json: %v", err)
	}
	assertContains(t, stdout, `"failedRepos": []`)
}

func TestContract_RepoList(t *testing.T) {
	seedContractEnv(t).installPluginManager(t)
	stdout, _, err := runPlugin(t, "", "repo", "list", "--json")
	if err != nil {
		t.Fatalf("repo list --json: %v", err)
	}
	checkSchemaFirst(t, stdout)
	matchContract(t, "repo-list.json", []byte(stdout), nil)
}

func TestContract_RepoAdd(t *testing.T) {
	e := newTestEnv(t)
	e.cache(t, cached(extrasRepo, index.TrackOwn, offering(lintPlugin), offering(notesPlugin)))
	stubRefresh(t, index.RefreshResult{Repo: extrasRepo})
	stdout, _, err := runPlugin(t, "", "repo", "add", extrasRepo, "--json")
	if err != nil {
		t.Fatalf("repo add --json: %v", err)
	}
	checkSchemaFirst(t, stdout)
	matchContract(t, "repo-add.json", []byte(stdout), nil)
}

func TestContract_RepoRemove(t *testing.T) {
	e := newTestEnv(t)
	e.addRepos(t, extrasRepo)
	e.install(t, notesPlugin, manifestText(notesPlugin, "0.2.0", releaseSourceText(extrasRepo, "v0.2.0")))
	stdout, _, err := runPlugin(t, "", "repo", "remove", extrasRepo, "--json")
	if err != nil {
		t.Fatalf("repo remove --json: %v", err)
	}
	checkSchemaFirst(t, stdout)
	matchContract(t, "repo-remove.json", []byte(stdout), nil)
}

func TestContract_RepoRefresh(t *testing.T) {
	seedContractEnv(t).installPluginManager(t)
	serial := 2
	stubManagerRefresh(t, index.ManagerResult{Serial: &serial, Updated: true})
	stubRefresh(t,
		index.RefreshResult{Repo: coreRepo},
		index.RefreshResult{Repo: pluginsRepo, Err: errors.New("gh: HTTP 403: API rate limit exceeded")},
		index.RefreshResult{Repo: extrasRepo, Skipped: true})
	stdout, _, err := runPlugin(t, "", "repo", "refresh", "--json")
	if err == nil {
		t.Fatal("a partial refresh succeeded")
	}
	checkSchemaFirst(t, stdout)
	// A partial failure adds the top-level error of §0.3.
	matchContract(t, "repo-refresh.json", []byte(stdout), shapeOf(t, []byte(`{"error":{"code":"","message":""}}`)))
}

func TestContract_ActionResult(t *testing.T) {
	e := newTestEnv(t)
	source := filepath.Join(t.TempDir(), notesPlugin)
	writePlugin(t, source, manifestText(notesPlugin, "0.3.0", ""))
	e.install(t, notesPlugin, manifestText(notesPlugin, "0.2.0",
		"source:\n  type: local\n  local-path: "+source+"\n"))
	// A git install whose directory is no repository fails to update.
	e.install(t, lintPlugin, manifestText(lintPlugin, "1.0.0",
		"source:\n  type: git\n  url: https://example.invalid/lint.git\n"))
	// A git install from an allowed repo whose update hook changed waits for
	// consent.
	// The consent file is written first: the migration moves it into the
	// store's state.
	writeTestFile(t, filepath.Join(e.dir, pluginpkg.ConsentFileName), `{"`+extrasRepo+`": {"hooks": "allow",
		"how": "prompt", "approved": {"`+hookedPlugin+`": {"update": {"text": "touch old", "at": "2026-12-17T09:40:00Z"}}}}}`)
	gitInstalledPlugin(t)
	t.Setenv("GIT_CEILING_DIRECTORIES", e.dir)

	stdout, _, err := runPlugin(t, "", "update", "--json")
	if err == nil {
		t.Fatal("an update with a failing plugin succeeded")
	}
	checkSchemaFirst(t, stdout)
	assertContains(t, stdout, `"reason": "hook-changed"`, `"update": "touch old"`)
	// A failed run adds the top-level error.
	matchContract(t, "action-result.json", []byte(stdout),
		shapeOf(t, []byte(`{"error":{"code":"","message":""}}`)))
}
