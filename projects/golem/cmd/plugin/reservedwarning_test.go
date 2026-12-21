package plugin

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/config"
	pluginpkg "github.com/duplicateguid/golem/projects/golem/internal/plugin"
)

const (
	foreignRepo         = "acme/extras"
	reservedToolsPlugin = "tools"
	reservedPhrase      = "takes a reserved name from " + foreignRepo +
		"; reinstall from the built-in repo or keep with `--repo`"
)

// installReserved installs the reserved name tools as a release of repo, with
// extra added to its manifest.
func installReserved(t *testing.T, repo, extra string) {
	t.Helper()
	e := newTestEnv(t)
	e.install(t, reservedToolsPlugin, manifestText(reservedToolsPlugin, "1.0.0",
		releaseSourceText(repo, "v1.0.0")+extra))
}

type healthDoc struct {
	Name         string `json:"name"`
	Status       string `json:"status"`
	Health       string `json:"health"`
	HealthDetail string `json:"healthDetail"`
}

func listedHealth(t *testing.T) healthDoc {
	t.Helper()
	stdout, _, err := runPlugin(t, "", "list", flagJSON)
	if err != nil {
		t.Fatal(err)
	}
	var docs []healthDoc
	if err := json.Unmarshal([]byte(stdout), &docs); err != nil {
		t.Fatal(err)
	}
	for _, d := range docs {
		if d.Name == reservedToolsPlugin {
			return d
		}
	}
	t.Fatalf("tools not listed: %s", stdout)
	return healthDoc{}
}

func infoHealth(t *testing.T) healthDoc {
	t.Helper()
	stdout, _, err := runPlugin(t, "", "info", reservedToolsPlugin, flagJSON)
	if err != nil {
		t.Fatal(err)
	}
	return decode[struct {
		Plugin healthDoc `json:"plugin"`
	}](t, stdout).Plugin
}

// TestReservedNameWarning: a reserved name held from a repo that is not built
// in is reported on every surface and left enabled and resolvable; from a
// built-in repo it is not reported.
func TestReservedNameWarning(t *testing.T) {
	tests := []struct {
		name string
		repo string
		warn bool
	}{
		{"foreign repo", foreignRepo, true},
		{"built-in repo", coreRepo, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			installReserved(t, tt.repo, "")
			for surface, args := range map[string][]string{"list": {"list"}, "info": {"info", reservedToolsPlugin}} {
				stdout, _, err := runPlugin(t, "", args...)
				if err != nil || strings.Contains(stdout, reservedPhrase) != tt.warn {
					t.Errorf("%s = %q, %v; warning wanted %v", surface, stdout, err, tt.warn)
				}
			}
			for surface, doc := range map[string]healthDoc{"list": listedHealth(t), "info": infoHealth(t)} {
				want := healthDoc{Name: reservedToolsPlugin, Status: "enabled", Health: healthOK}
				if tt.warn {
					want.Health, want.HealthDetail = healthReserved, reservedPhrase
				}
				if doc != want {
					t.Errorf("%s --json = %+v, want %+v", surface, doc, want)
				}
			}
			if l, err := pluginpkg.LocateIn(config.PluginDir(), reservedToolsPlugin); err != nil || l.Version != "1.0.0" {
				t.Errorf("LocateIn = %+v, %v; the plugin still runs", l, err)
			}
		})
	}
}

// TestReservedNameWarning_KeepsOtherProblems: a plugin with another health
// problem keeps it and gets the warning after it.
func TestReservedNameWarning_KeepsOtherProblems(t *testing.T) {
	installReserved(t, foreignRepo, "golemVersion: \">=99.0.0\"\n")
	doc := listedHealth(t)
	if doc.Health != healthIncompatible || !strings.HasSuffix(doc.HealthDetail, healthDetailJoin+reservedPhrase) {
		t.Errorf("doc = %+v", doc)
	}
}
