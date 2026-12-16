//go:build integration && linux

package integration

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/duplicateguid/golem/projects/golem/internal/plugin"
)

// TestFirstPartyPluginManifestsMatchCore holds the shipped manifests to the
// contract core enforces: the supported apiVersion, a golemMajor equal to the
// repository's major version (core warns on any other), and one manifest for
// every plugin the release publishes.
func TestFirstPartyPluginManifestsMatchCore(t *testing.T) {
	root := repoRootForPlugins(t)
	raw, err := os.ReadFile(filepath.Join(root, "version.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var version struct {
		Major int `yaml:"major"`
	}
	if err := yaml.Unmarshal(raw, &version); err != nil {
		t.Fatal(err)
	}

	paths, err := filepath.Glob(filepath.Join(root, "projects", "golem-*", plugin.ManifestFileName))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, path := range paths {
		m, err := plugin.ParseManifest(path)
		if err != nil {
			t.Errorf("%s: %v", path, err)
			continue
		}
		names = append(names, m.Name)
		binary := "golem-" + m.Name
		if dir := filepath.Base(filepath.Dir(path)); dir != binary {
			t.Errorf("%s is named %q, so its directory must be %q", path, m.Name, binary)
		}
		if m.Command != "./bin/"+binary {
			t.Errorf("%s command = %q, want ./bin/%s", path, m.Command, binary)
		}
		if m.GolemMajor != version.Major {
			t.Errorf("%s golemMajor = %d, want version.yaml's major %d", path, m.GolemMajor, version.Major)
		}
	}

	want := plugin.FirstPartyPlugins()
	slices.Sort(want)
	slices.Sort(names)
	if !slices.Equal(names, want) {
		t.Errorf("plugin manifests = %v, want the first-party list %v", names, want)
	}
}
