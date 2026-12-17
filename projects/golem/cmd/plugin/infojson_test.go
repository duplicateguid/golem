package plugin

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/config"
	pluginpkg "github.com/duplicateguid/golem/projects/golem/internal/plugin"
	"github.com/duplicateguid/golem/projects/golem/internal/plugin/index"
)

type decodedInfo[T any] struct {
	Schema    int       `json:"schema"`
	Installed bool      `json:"installed"`
	Plugin    T         `json:"plugin"`
	Error     *errorDoc `json:"error"`
}

func TestInfoJSON_Installed(t *testing.T) {
	e := newTestEnv(t)
	extra := "author: team\nplatforms:\n  - os: linux\n    arch: amd64\n  - os: darwin\n    arch: arm64\n"
	e.install(t, notesPlugin, manifestText(notesPlugin, "0.2.0", extra))

	stdout, _, err := runPlugin(t, "", "info", notesPlugin, "--json")
	if err != nil {
		t.Fatalf("info: %v", err)
	}
	doc := decode[decodedInfo[installedDetail]](t, stdout)
	p := doc.Plugin
	if !doc.Installed || p.Author != "team" || len(p.Platforms) != 2 || p.HookConsent != hookConsentAsk {
		t.Fatalf("plugin = %+v", p)
	}
	if len(p.Versions) != 1 || p.Versions[0].Source.Type != "local" || !p.Versions[0].Active ||
		p.Versions[0].InstalledAt == "" {
		t.Errorf("versions = %+v", p.Versions)
	}
}

func TestInfoJSON_Broken(t *testing.T) {
	newTestEnv(t)
	writeTestFile(t, filepath.Join(config.PluginDir(), notesPlugin, "plugin.yaml"), "name: notes\n")

	stdout, _, err := runPlugin(t, "", "info", notesPlugin, "--json")
	if err != nil {
		t.Fatalf("info: %v", err)
	}
	doc := decode[decodedInfo[installedDetail]](t, stdout)
	if !doc.Installed || doc.Plugin.Health != healthBroken || doc.Plugin.HealthDetail == "" ||
		len(doc.Plugin.Versions) != 0 {
		t.Errorf("plugin = %+v", doc.Plugin)
	}
}

func TestInfoJSON_NotInstalled(t *testing.T) {
	e := newTestEnv(t)
	e.cache(t, cached(coreRepo, index.TrackCore,
		offering(clusterPlugin, release("1.3.0", "v"+testGol, ">=1.0.0 <2.0.0"))))

	stdout, _, err := runPlugin(t, "", "info", clusterPlugin, "--json")
	if err != nil {
		t.Fatalf("info: %v", err)
	}
	doc := decode[decodedInfo[availableDetail]](t, stdout)
	p := doc.Plugin
	if doc.Installed || p.Repo != coreRepo || !p.Builtin || p.Required ||
		p.Available == nil || p.Available.Version != "1.3.0" || p.Compatibility.GolemVersion != ">=1.0.0 <2.0.0" {
		t.Errorf("plugin = %+v", p)
	}

	// The required plugin, indexed and not installed, says so.
	stdout, _, err = runPlugin(t, "", "info", semverPlugin, "--json")
	if err != nil {
		t.Fatalf("info: %v", err)
	}
	required := decode[decodedInfo[availableDetail]](t, stdout).Plugin
	if !required.Required || required.RequiredRange == "" || required.Available != nil {
		t.Errorf("plugin = %+v", required)
	}
}

func TestInfoJSON_Errors(t *testing.T) {
	tests := []struct {
		name   string
		plugin string
		want   string
		is     error
	}{
		{name: "unknown", plugin: "no-such-plugin", want: "unknown-plugin", is: index.ErrUnknownPlugin},
		{name: "ambiguous", plugin: lintPlugin, want: "ambiguous-plugin", is: index.ErrAmbiguousPlugin},
		{name: "not a name", plugin: "../up", want: codeInvalidName, is: pluginpkg.ErrInvalidName},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newTestEnv(t)
			e.addRepos(t, extrasRepo, otherRepo)
			for _, repo := range []string{extrasRepo, otherRepo} {
				e.cache(t, cached(repo, index.TrackOwn, offering(lintPlugin)))
			}

			stdout, _, err := runPlugin(t, "", "info", tt.plugin, "--json")

			if err == nil || (tt.is != nil && !errors.Is(err, tt.is)) {
				t.Fatalf("err = %v", err)
			}
			doc := decode[decodedInfo[any]](t, stdout)
			if doc.Error == nil || doc.Error.Code != tt.want {
				t.Errorf("document = %+v, want code %q", doc.Error, tt.want)
			}
		})
	}
}

func TestVersionSource(t *testing.T) {
	if got := versionSource(nil, ""); got.Type != "local" {
		t.Errorf("no record = %+v", got)
	}
	if got := modTime(filepath.Join(t.TempDir(), "absent")); got != "" {
		t.Errorf("modTime() = %q", got)
	}
}

// Remote text in a manifest cannot drive the terminal.
func TestInfo_CleansControlCharacters(t *testing.T) {
	e := newTestEnv(t)
	manifest := "apiVersion: golem.udit.ca/v2\nname: notes\nversion: 0.2.0\n" +
		"shortDescription: \"a\\e[2Jb\"\nlongDescription: \"c\\e[2Jd\"\ngolemMajor: 1\n" +
		"examples: [\"gol notes \\e[2J\"]\ncommand: ./bin/run\nauthor: \"e\\af\"\n"
	e.install(t, notesPlugin, manifest)

	for _, args := range [][]string{{"info", notesPlugin}, {"info", notesPlugin, "--json"}, {"list"}} {
		stdout, _, err := runPlugin(t, "", args...)
		if err != nil {
			t.Fatalf("%v: %v", args, err)
		}
		if strings.ContainsAny(stdout, "\x1b\a") || strings.Contains(stdout, "\\u001b") {
			t.Errorf("%v wrote control characters:\n%q", args, stdout)
		}
	}
}
