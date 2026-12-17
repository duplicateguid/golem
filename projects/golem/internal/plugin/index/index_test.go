package index

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const (
	header   = "apiVersion: golem.udit.ca/v1\nkind: PluginIndex\n"
	coreRepo = "duplicateguid/golem"
	acmeA    = "acme/alpha"
	acmeB    = "acme/beta"
)

func write(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestSeedParsesAndListsCoreRepo(t *testing.T) {
	f, err := Parse(seedYAML, LayerSeed)
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Repos) != 2 || f.Repos[0].Repo != coreRepo || f.Repos[0].Track != TrackCore {
		t.Fatalf("seed = %+v", f.Repos)
	}
	// The seed holds what is needed before any other index exists (§1.3); the
	// plugin manager's shipped index lists the rest.
	if got := f.Repos[0].Provides; !slices.Equal(got, []string{"plugin-manager"}) {
		t.Fatalf("seed provides %v, want the plugin manager alone", got)
	}
	plugins := f.Repos[1]
	if plugins.Repo != pluginsRepo || plugins.Track != TrackOwn || !slices.Equal(plugins.Provides, []string{"semver"}) ||
		plugins.TagPattern != "projects/golem-{name}/v{version}" || !slices.Equal(plugins.Formerly, []string{semverOld}) {
		t.Fatalf("plugins repo = %+v", plugins)
	}
	// Built-in layers must not offer one name twice (§1.5).
	seen := map[string]bool{}
	for _, e := range f.Repos {
		for _, p := range e.Provides {
			if seen[p] {
				t.Fatalf("name %q offered twice in seed", p)
			}
			seen[p] = true
		}
	}
}

func TestParse(t *testing.T) {
	tests := []struct {
		name, body, wantErr string
		layer               Layer
	}{
		{"defaults", header + "repos:\n  - repo: acme/alpha\n", "", LayerUser},
		{"empty", "", "empty", LayerUser},
		{"unknown key", header + "bogus: 1\n", "bogus", LayerUser},
		{"bad api", "apiVersion: x\nkind: PluginIndex\n", "apiVersion", LayerUser},
		{"bad kind", "apiVersion: golem.udit.ca/v1\nkind: X\n", "kind", LayerUser},
		{"serial in user", header + "serial: 2\n", "only allowed", LayerUser},
		{"source in seed", header + "source: {repo: a/b}\n", "only allowed", LayerSeed},
		{"serial in manager", header + "serial: 2\nsource: {repo: a/b, path: p, ref: main}\n", "", LayerManager},
		{"bad repo", header + "repos:\n  - repo: nope\n", "owner/name", LayerUser},
		{"bad track", header + "repos:\n  - repo: a/b\n    track: x\n", "track", LayerUser},
		{"duplicate", header + "repos:\n  - repo: a/b\n  - repo: a/b\n", "more than once", LayerUser},
		{"syntax", header + "repos: [\n", "yaml", LayerUser},
		{"nested unknown key", header + "repos:\n  - repo: a/b\n    trak: core\n", "trak", LayerUser},
		{"second document", header + "---\nkind: x\n", "one YAML document", LayerUser},
		{"broken second document", header + "---\n[\n", "one YAML document", LayerUser},
		{"case duplicate", header + "repos:\n  - repo: a/b\n  - repo: A/B\n", "more than once", LayerUser},
		{"dot repo", header + "repos:\n  - repo: a/.\n", "owner/name", LayerUser},
		{"dotdot repo", header + "repos:\n  - repo: a/..\n", "owner/name", LayerUser},
		{"dash owner", header + "repos:\n  - repo: -a/b\n", "owner/name", LayerUser},
		{"double dash owner", header + "repos:\n  - repo: a--c/b\n", "owner/name", LayerUser},
		{"serial zero", header + "serial: 0\n", "at least 1", LayerManager},
		{"serial negative", header + "serial: -1\n", "at least 1", LayerManager},
		{"source without serial", header + "source: {repo: a/b, path: d/p, ref: main}\n", "", LayerManager},
		{"source repo", header + "source: {repo: a/.., path: p, ref: main}\n", "owner/name", LayerManager},
		{"source no path", header + "source: {repo: a/b, ref: main}\n", "path", LayerManager},
		{"source dot path", header + "source: {repo: a/b, path: ., ref: main}\n", "path", LayerManager},
		{"source parent path", header + "source: {repo: a/b, path: ../p, ref: main}\n", "path", LayerManager},
		{"source inner parent", header + "source: {repo: a/b, path: d/../p, ref: main}\n", "path", LayerManager},
		{"source absolute", header + "source: {repo: a/b, path: /p, ref: main}\n", "path", LayerManager},
		{"source no ref", header + "source: {repo: a/b, path: p}\n", "ref", LayerManager},
		{"tag no version", header + "repos:\n  - repo: a/b\n    tagPattern: \"{name}\"\n", "tagPattern", LayerUser},
		{"tag two versions", header + "repos:\n  - repo: a/b\n    tagPattern: \"{version}{version}\"\n", "tagPattern", LayerUser},
		{"tag unknown placeholder", header + "repos:\n  - repo: a/b\n    tagPattern: \"{os}/{version}\"\n", "tagPattern", LayerUser},
		{"tag stray brace", header + "repos:\n  - repo: a/b\n    tagPattern: \"}{version}\"\n", "tagPattern", LayerUser},
		{"bad name", header + "repos:\n  - repo: a/b\n    provides: [../x]\n", "plugin name", LayerUser},
		{"trailing dot name", header + "repos:\n  - repo: a/b\n    provides: [tools.]\n", "plugin name", LayerUser},
		{"repeated name", header + "repos:\n  - repo: a/b\n    provides: [x, x]\n", "more than once", LayerUser},
		{"formerly in user", header + "repos:\n  - repo: a/b\n    formerly: [a/c]\n", "formerly", LayerUser},
		{"formerly in manager", header + "repos:\n  - repo: a/b\n    formerly: [a/c]\n", "", LayerManager},
		{"formerly in seed", header + "repos:\n  - repo: a/b\n    formerly: [a/c]\n", "", LayerSeed},
		{"empty formerly in user", header + "repos:\n  - repo: a/b\n    formerly: []\n", "formerly", LayerUser},
		{"null formerly in user", header + "repos:\n  - repo: a/b\n    formerly:\n", "formerly", LayerUser},
		{"null serial in user", header + "serial:\n", "serial", LayerUser},
		{"null source in user", header + "source:\n", "source", LayerUser},
		{"empty source in seed", header + "source: null\n", "source", LayerSeed},
		{"formerly itself", header + "repos:\n  - repo: a/b\n    formerly: [A/B]\n", "current repo", LayerManager},
		{"formerly listed", header + "repos:\n  - repo: a/b\n  - repo: a/c\n    formerly: [a/b]\n", "current repo", LayerSeed},
		{"tag space", header + "repos:\n  - repo: a/b\n    tagPattern: \"v {version}\"\n", "tagPattern", LayerUser},
		{"tag glob", header + "repos:\n  - repo: a/b\n    tagPattern: \"*{version}\"\n", "tagPattern", LayerUser},
		{"tag dotdot", header + "repos:\n  - repo: a/b\n    tagPattern: \"a..{version}\"\n", "tagPattern", LayerUser},
		{"formerly invalid", header + "repos:\n  - repo: a/b\n    formerly: [nope]\n", "formerly", LayerSeed},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f, err := Parse([]byte(tc.body), tc.layer)
			checkParsed(t, f, err, tc.wantErr)
		})
	}
}

// checkParsed wants an error containing wantErr, or, when that is empty, a
// file with the defaults applied.
func checkParsed(t *testing.T, f *File, err error, wantErr string) {
	t.Helper()
	if wantErr != "" {
		if err == nil || !strings.Contains(err.Error(), wantErr) {
			t.Fatalf("err = %v, want %q", err, wantErr)
		}
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range f.Repos {
		if e.Track != TrackOwn || e.TagPattern != DefaultTagPattern {
			t.Fatalf("defaults not applied: %+v", e)
		}
	}
}

func TestLoadMergeAndPrecedence(t *testing.T) {
	cfg := t.TempDir()
	mgr := installedManager(t, header+"serial: 1\nrepos:\n"+
		"  - repo: duplicateguid/golem\n    track: own\n    provides: [extra]\n"+
		"  - repo: acme/alpha\n    track: core\n    provides: [a1]\n")
	write(t, filepath.Join(cfg, UserFileName), header+"repos:\n"+
		"  - repo: acme/alpha\n    tagPattern: \"x/{version}\"\n    provides: [a2]\n    description: d\n"+
		"  - repo: acme/beta\n    tagPattern: \"r{version}\"\n")
	ix, errs := Load(cfg, mgr)
	if len(errs) != 0 {
		t.Fatal(errs)
	}
	repos := ix.Repos()
	if len(repos) != 4 {
		t.Fatalf("repos = %+v", repos)
	}
	core, _ := ix.Repo(coreRepo)
	if core.Track != TrackCore || core.Layer != LayerSeed || !core.Trusted || len(core.Provides) != 2 {
		t.Fatalf("core = %+v", core)
	}
	a, _ := ix.Repo(acmeA)
	if a.Track != TrackCore || a.TagPattern != DefaultTagPattern || a.Layer != LayerManager ||
		!a.Trusted || a.Description != "d" || len(a.Provides) != 2 {
		t.Fatalf("alpha = %+v", a)
	}
	if ix.Trusted(acmeB) || ix.Trusted("no/such") {
		t.Fatal("user repo must not be trusted")
	}
	b, _ := ix.Repo(acmeB)
	if b.TagPattern != "r{version}" || b.Layer != LayerUser {
		t.Fatalf("beta = %+v", b)
	}
	if ix.ManagerSerial == nil || *ix.ManagerSerial != 1 {
		t.Fatal("manager serial not recorded")
	}
	repos[0].Provides[0] = "mutated"
	if again, _ := ix.Repo(coreRepo); again.Provides[0] == "mutated" {
		t.Fatal("Repos leaks internal slice")
	}
}

func TestLoadBrokenLayers(t *testing.T) {
	cfg := t.TempDir()
	mgr := filepath.Join(t.TempDir(), "m.yaml")
	write(t, mgr, "kind: nope\n")
	write(t, filepath.Join(cfg, UserFileName), header+"serial: 1\n")
	ix, errs := Load(cfg, mgr)
	if len(errs) != 2 || errs[0].Layer != LayerManager || errs[1].Layer != LayerUser {
		t.Fatalf("errs = %v", errs)
	}
	if !strings.Contains(errs[0].Error(), mgr) || errors.Unwrap(errs[0]) == nil {
		t.Fatalf("error must name the file: %v", errs[0])
	}
	if len(ix.Repos()) != 2 {
		t.Fatal("seed must survive broken layers")
	}
}

func TestLoadAbsentLayers(t *testing.T) {
	ix, errs := Load(t.TempDir(), "")
	if len(errs) != 0 || len(ix.Repos()) != 2 || ix.ManagerSerial != nil {
		t.Fatal("absent layers must be empty without error")
	}
	if _, errs = Load(t.TempDir(), filepath.Join(t.TempDir(), "missing.yaml")); len(errs) != 0 {
		t.Fatal(errs)
	}
}

func TestLoadUnreadableUser(t *testing.T) {
	cfg := t.TempDir()
	if err := os.Mkdir(filepath.Join(cfg, UserFileName), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, errs := Load(cfg, ""); len(errs) != 1 {
		t.Fatalf("errs = %v", errs)
	}
}

func TestManagerFetchedCopy(t *testing.T) {
	shipped := header + "serial: 2\nrepos:\n  - repo: acme/alpha\n"
	tests := []struct {
		name, fetched string
		wantSerial    int
		wantBeta      bool
		wantErrs      int
	}{
		{"none", "", 2, false, 0},
		{"older", header + "serial: 1\nrepos:\n  - repo: acme/beta\n", 2, false, 0},
		{"equal", header + "serial: 2\nrepos:\n  - repo: acme/beta\n", 2, false, 0},
		{"newer", header + "serial: 3\nrepos:\n  - repo: acme/alpha\n  - repo: acme/beta\n", 3, true, 0},
		{"broken", header + "serial: nine\n", 2, false, 1},
		{"unknown keys", header + "serial: 3\nbogus: 1\nrepos:\n  - repo: acme/beta\n    later: true\n", 3, true, 0},
		{"unknown apiVersion", "apiVersion: golem.udit.ca/v9\nkind: PluginIndex\nserial: 3\n", 2, false, 1},
		{"wrong kind", "apiVersion: golem.udit.ca/v1\nkind: Other\nserial: 3\n", 2, false, 1},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cfg := t.TempDir()
			mgr := installedManager(t, shipped)
			if tc.fetched != "" {
				write(t, filepath.Join(cfg, FetchedManagerSubdir, FetchedManagerName), tc.fetched)
			}
			ix, errs := Load(cfg, mgr)
			if len(errs) != tc.wantErrs || *ix.ManagerSerial != tc.wantSerial {
				t.Fatalf("errs=%v serial=%d", errs, *ix.ManagerSerial)
			}
			checkFetchedTrust(t, ix, tc.wantBeta)
		})
	}
}

func checkFetchedTrust(t *testing.T, ix *Index, wantBeta bool) {
	t.Helper()
	if _, hasBeta := ix.Repo(acmeB); hasBeta != wantBeta {
		t.Fatalf("beta present = %v", hasBeta)
	}
	if !ix.Trusted(acmeA) {
		t.Fatal("shipped repo must be trusted")
	}
	if ix.Trusted(acmeB) {
		t.Fatal("a fetched-only repo must not be trusted")
	}
}
