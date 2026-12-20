package plugin

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/config"
	pluginpkg "github.com/duplicateguid/golem/projects/golem/internal/plugin"
	"github.com/duplicateguid/golem/projects/golem/internal/plugin/index"
)

func TestCompatibilityOf(t *testing.T) {
	tests := []struct {
		name      string
		running   string
		major     int
		golemVer  string
		want      string
		wantRange string
	}{
		{name: "same major", running: "1.5.0", major: 1, want: compatOK, wantRange: ">=1.0.0-0 <2.0.0-0"},
		{name: "other major", running: "v2.0.0", major: 1, want: compatNot, wantRange: ">=1.0.0-0 <2.0.0-0"},
		{name: "development build", running: "dev", major: 1, want: compatUnknown, wantRange: ">=1.0.0-0 <2.0.0-0"},
		{name: "no golemMajor", running: "1.5.0", want: compatUnknown},
		{name: "range holds it", running: "1.5.0", golemVer: ">=1.2.0 <2.0.0", want: compatOK, wantRange: ">=1.2.0 <2.0.0"},
		{name: "range below it", running: "1.1.0", major: 1, golemVer: "^1.2", want: compatNot, wantRange: "^1.2"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			newTestEnv(t)
			index.CLIVersion = tt.running
			got := compatibilityOf(&pluginpkg.PluginManifest{GolemMajor: tt.major, GolemVersion: tt.golemVer})
			want := compatibilityDoc{Status: tt.want, GolemVersion: tt.wantRange, Running: tt.running}
			if got != want {
				t.Errorf("compatibilityOf() = %+v, want %+v", got, want)
			}
		})
	}
}

func TestHealthOf(t *testing.T) {
	bad := compatibilityDoc{Status: compatNot, GolemVersion: ">=2.0.0-0 <3.0.0-0", Running: "1.5.0"}
	tests := []struct {
		status pluginpkg.Status
		compat compatibilityDoc
		want   string
		detail string
	}{
		{status: pluginpkg.StatusInvalid, want: healthBroken, detail: "why"},
		{status: statusMissing, want: healthBroken, detail: "why"},
		{status: pluginpkg.StatusInert, want: healthInert, detail: "why"},
		{status: pluginpkg.StatusEnabled, compat: bad, want: healthIncompatible, detail: "built for golem"},
		{status: pluginpkg.StatusDisabled, want: healthOK},
	}
	for _, tt := range tests {
		t.Run(string(tt.status)+" "+tt.want, func(t *testing.T) {
			got, detail := healthOf(pluginRow{status: tt.status, problem: "why"}, tt.compat)
			if got != tt.want || !strings.Contains(detail, tt.detail) || (tt.detail == "") != (detail == "") {
				t.Errorf("healthOf() = %q, %q", got, detail)
			}
		})
	}
}

func TestInstalledSource(t *testing.T) {
	e := newTestEnv(t)
	e.install(t, clusterPlugin, manifestText(clusterPlugin, "1.2.0", releaseSourceText(coreRepo, "v1.4.0")))
	writeTestFile(t, filepath.Join(config.PluginDir(), notesPlugin, "plugin.yaml"), "name: notes\n")

	if s := installedSource(clusterPlugin); s == nil || s.ReleaseTag != "v1.4.0" {
		t.Errorf("installedSource() = %+v", s)
	}
	for _, name := range []string{notesPlugin, lintPlugin} {
		if s := installedSource(name); s != nil {
			t.Errorf("installedSource(%q) = %+v, want none", name, s)
		}
	}
	if got := repoOf(clusterPlugin); got != coreRepo {
		t.Errorf("repoOf() = %q", got)
	}
}

// A plugin of a repo the cache knows nothing about has no available release.
func TestFacts_NoCache(t *testing.T) {
	e := newTestEnv(t)
	e.install(t, clusterPlugin, manifestText(clusterPlugin, "1.2.0", releaseSourceText(coreRepo, "v1.4.0")))
	c := loadCatalog()
	if _, _, ok := c.releaseOf(clusterPlugin, coreRepo); ok {
		t.Error("a release was found without a cache")
	}
	if _, _, ok := c.releaseOf("no-such-plugin", ""); ok {
		t.Error("an unknown plugin has a release")
	}
}
