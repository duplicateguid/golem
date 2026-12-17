package plugin_test

import (
	"os"
	"path/filepath"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/duplicateguid/golem/projects/golem/internal/plugin"
	"github.com/duplicateguid/golem/projects/golem/internal/plugin/descriptor"
	"github.com/duplicateguid/golem/projects/golem/internal/plugin/index"
)

// repoRoot is this repository's root, seen from this package.
const repoRoot = "../../../.."

// The committed golem-plugins.yaml is how a plugin of the golem release is
// found, so it must list each one as its plugin.yaml describes it.
func TestRepoDescriptorListsEveryFirstPartyPlugin(t *testing.T) {
	data, err := os.ReadFile(filepath.Join(repoRoot, descriptor.FileName))
	if err != nil {
		t.Fatal(err)
	}
	repo, err := descriptor.Parse(data)
	if err != nil {
		t.Fatal(err)
	}

	// The names the golem release is asked for: the seed's and the plugin
	// manager's.
	shipped, err := os.ReadFile(filepath.Join(repoRoot, "projects/golem-plugin-manager", index.ManagerFileName))
	if err != nil {
		t.Fatal(err)
	}
	names, err := index.ListedBy(shipped, index.TrackCore)
	if err != nil {
		t.Fatal(err)
	}

	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			entry, ok := repo.Find(name)
			if !ok {
				t.Fatalf("%s does not list %q", descriptor.FileName, name)
			}
			wantPath := "projects/golem-" + name
			if entry.Path != wantPath {
				t.Errorf("path = %q, want %q", entry.Path, wantPath)
			}
			raw, err := os.ReadFile(filepath.Join(repoRoot, filepath.FromSlash(wantPath), plugin.ManifestFileName))
			if err != nil {
				t.Fatal(err)
			}
			var manifest struct {
				Name             string `yaml:"name"`
				ShortDescription string `yaml:"shortDescription"`
			}
			if err := yaml.Unmarshal(raw, &manifest); err != nil {
				t.Fatal(err)
			}
			if manifest.Name != name {
				t.Errorf("plugin.yaml name = %q, want %q", manifest.Name, name)
			}
			if entry.ShortDescription != manifest.ShortDescription {
				t.Errorf("shortDescription = %q, plugin.yaml says %q",
					entry.ShortDescription, manifest.ShortDescription)
			}
		})
	}
}
