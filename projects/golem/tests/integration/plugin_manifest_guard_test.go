//go:build integration && linux

package integration

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/duplicateguid/golem/projects/golem/internal/plugin"
	"github.com/duplicateguid/golem/projects/golem/internal/plugin/index"
)

const versionFileName = "version.yaml"

type versionFile struct {
	Major int `yaml:"major"`
	Minor int `yaml:"minor"`
	Patch int `yaml:"patch"`
}

func (v versionFile) String() string { return fmt.Sprintf("%d.%d.%d", v.Major, v.Minor, v.Patch) }

func readVersionFile(t *testing.T, path string) versionFile {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var v versionFile
	if err := yaml.Unmarshal(raw, &v); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	return v
}

// releasePluginNames is every plugin the golem release publishes: the
// core-track names the seed and the plugin manager's shipped index list.
func releasePluginNames(t *testing.T) []string {
	t.Helper()
	path := filepath.Join(repoRootForPlugins(t), "projects", "golem-plugin-manager", index.ManagerFileName)
	shipped, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	names, err := index.ListedBy(shipped, index.TrackCore)
	if err != nil {
		t.Fatal(err)
	}
	return names
}

// TestFirstPartyPluginManifestsMatchCore holds the shipped manifests to the
// contract core enforces: the supported apiVersion, a golemMajor equal to the
// repository's major version (core warns on any other), a version matching the
// plugin's version.yaml (the binary reports the latter, plugin updates compare
// the former), and one manifest for every plugin the release publishes.
func TestFirstPartyPluginManifestsMatchCore(t *testing.T) {
	root := repoRootForPlugins(t)
	version := readVersionFile(t, filepath.Join(root, versionFileName))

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
		own := readVersionFile(t, filepath.Join(filepath.Dir(path), versionFileName))
		if m.Version != own.String() {
			t.Errorf("%s version = %q, want its version.yaml's %q", path, m.Version, own)
		}
	}

	want := releasePluginNames(t)
	slices.Sort(names)
	if !slices.Equal(names, want) {
		t.Errorf("plugin manifests = %v, want the first-party list %v", names, want)
	}
}
