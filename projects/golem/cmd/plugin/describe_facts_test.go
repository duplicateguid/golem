package plugin

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/config"
	pluginpkg "github.com/duplicateguid/golem/projects/golem/internal/plugin"
)

func TestDescribeStatusOf(t *testing.T) {
	for in, want := range map[string]string{"ok": "ok", "failed": "failed", "static": "static", "": "static", "odd": "static"} {
		if got := describeStatusOf(in); got != want {
			t.Errorf("describeStatusOf(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestDescribed_NameThePluginsThatWorkFromTheirManifest: a plugin that opted in
// to describe and did not describe itself shows `described: false` in list and
// info --json and says so in the human info (§9.9).
func TestDescribed_NameThePluginsThatWorkFromTheirManifest(t *testing.T) {
	tests := []struct {
		name          string
		extra         string
		status        string
		wantDescribe  string
		wantDescribed bool
		wantLine      string
	}{
		{"described", "describe: true\n", pluginpkg.DescribeStatusOK, "ok", true, "Described:         yes"},
		{"opted in and failed", "describe: true\n", pluginpkg.DescribeStatusFailed, "failed", false, "no (it works from its manifest alone)"},
		{"opted in and not asked", "describe: true\n", "static", "static", false, "no (it works from its manifest alone)"},
		{"never opted in", "", "static", "static", false, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newTestEnv(t)
			e.install(t, clusterPlugin, manifestText(clusterPlugin, "1.2.0", tt.extra))
			s, err := pluginpkg.OpenStore(config.PluginDir())
			if err != nil {
				t.Fatal(err)
			}
			if err := s.SetDescribe(clusterPlugin, "1.2.0", tt.status, nil); err != nil {
				t.Fatal(err)
			}

			list, _, err := runPlugin(t, "", "list", "--json")
			if err != nil {
				t.Fatal(err)
			}
			var entries []struct {
				Name      string `json:"name"`
				Describe  string `json:"describe"`
				Described *bool  `json:"described"`
			}
			if err := json.Unmarshal([]byte(list), &entries); err != nil {
				t.Fatalf("list --json = %s, %v", list, err)
			}
			i := slices.IndexFunc(entries, func(e struct {
				Name      string `json:"name"`
				Describe  string `json:"describe"`
				Described *bool  `json:"described"`
			}) bool {
				return e.Name == clusterPlugin
			})
			if i < 0 {
				t.Fatalf("list --json has no %s: %s", clusterPlugin, list)
			}
			if got := entries[i]; got.Described == nil || *got.Described != tt.wantDescribed || got.Describe != tt.wantDescribe {
				t.Errorf("list entry = %+v, want describe %q described %v", got, tt.wantDescribe, tt.wantDescribed)
			}

			info, _, err := runPlugin(t, "", "info", clusterPlugin, "--json")
			if err != nil {
				t.Fatal(err)
			}
			var doc struct {
				Plugin struct {
					Described *bool `json:"described"`
				} `json:"plugin"`
			}
			if err := json.Unmarshal([]byte(info), &doc); err != nil {
				t.Fatal(err)
			}
			if doc.Plugin.Described == nil || *doc.Plugin.Described != tt.wantDescribed {
				t.Errorf("info --json described = %v, want %v", doc.Plugin.Described, tt.wantDescribed)
			}

			human, _, err := runPlugin(t, "", "info", clusterPlugin)
			if err != nil {
				t.Fatal(err)
			}
			if tt.wantLine == "" {
				if strings.Contains(human, "Described:") {
					t.Errorf("a plugin that never opted in has a Described line:\n%s", human)
				}
			} else if !strings.Contains(human, tt.wantLine) {
				t.Errorf("info lacks %q:\n%s", tt.wantLine, human)
			}
		})
	}
}

func TestDescribedCommandDocs(t *testing.T) {
	docs := describedCommandDocs([]pluginpkg.DescribedCommand{
		{Name: "up", Description: "Create\nit", Default: true, Flags: []pluginpkg.DescribedFlag{
			{Name: "wait", Shorthand: "w", Type: "bool", Description: "Wait", Default: "false"},
		}},
		{Name: "down", Commands: []pluginpkg.DescribedCommand{{Name: "all"}}},
	})
	data, err := json.Marshal(docs)
	if err != nil {
		t.Fatal(err)
	}
	want := `[{"name":"up","description":"Create it","default":true,"flags":[{"name":"wait","shorthand":"w",` +
		`"type":"bool","description":"Wait","default":"false"}]},` +
		`{"name":"down","description":"","default":false,"flags":[],"commands":[` +
		`{"name":"all","description":"","default":false,"flags":[]}]}]`
	if string(data) != want {
		t.Errorf("commands =\n%s\nwant\n%s", data, want)
	}
}
