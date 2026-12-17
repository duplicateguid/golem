package plugin

import (
	"testing"

	pluginpkg "github.com/duplicateguid/golem/projects/golem/internal/plugin"
	"github.com/spf13/cobra"
)

// stubDiscoverPlugins swaps both discovery seams so completion and `plugin
// list` see the same fixture. Stubbing only one of them would let a test assert
// against a list the other command never sees. It also leaves no plugin
// required, so `plugin list` shows the fixture alone; the rows of a missing
// required plugin have their own tests.
func stubDiscoverPlugins(t *testing.T, fn func() ([]*pluginpkg.DiscoveredPlugin, error)) {
	t.Helper()
	requireNone(t)
	orig := discoverPluginsFn
	discoverPluginsFn = fn
	t.Cleanup(func() { discoverPluginsFn = orig })

	origAll := discoverAllFn
	discoverAllFn = func() ([]*pluginpkg.DiscoveredPlugin, []pluginpkg.UnloadablePlugin, error) {
		plugins, err := fn()
		return plugins, nil, err
	}
	t.Cleanup(func() { discoverAllFn = origAll })
}

func TestCompletePluginNames_NoPlugins(t *testing.T) {
	stubDiscoverPlugins(t, func() ([]*pluginpkg.DiscoveredPlugin, error) {
		return nil, nil
	})

	names, directive := completePluginNames(&cobra.Command{}, nil, "")

	if directive != cobra.ShellCompDirectiveNoFileComp {
		t.Errorf("expected ShellCompDirectiveNoFileComp (%d), got %d", cobra.ShellCompDirectiveNoFileComp, directive)
	}
	if names != nil {
		t.Errorf("expected nil names, got %v", names)
	}
}

func TestCompletePluginNames_WithPlugins(t *testing.T) {
	stubDiscoverPlugins(t, func() ([]*pluginpkg.DiscoveredPlugin, error) {
		return []*pluginpkg.DiscoveredPlugin{
			{Manifest: &pluginpkg.PluginManifest{Name: "alpha", ShortDescription: "First plugin"}},
			{Manifest: &pluginpkg.PluginManifest{Name: "beta", ShortDescription: "Second plugin"}},
		}, nil
	})

	names, directive := completePluginNames(&cobra.Command{}, nil, "")

	if directive != cobra.ShellCompDirectiveNoFileComp {
		t.Errorf("expected ShellCompDirectiveNoFileComp (%d), got %d", cobra.ShellCompDirectiveNoFileComp, directive)
	}
	if len(names) != 2 {
		t.Fatalf("expected 2 names, got %d", len(names))
	}
	if names[0] != "alpha\tFirst plugin" {
		t.Errorf("names[0] = %q, want %q", names[0], "alpha\tFirst plugin")
	}
	if names[1] != "beta\tSecond plugin" {
		t.Errorf("names[1] = %q, want %q", names[1], "beta\tSecond plugin")
	}
}
