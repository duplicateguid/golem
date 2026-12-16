package plugin

import (
	"github.com/duplicateguid/golem/projects/golem/internal/config"
	pluginpkg "github.com/duplicateguid/golem/projects/golem/internal/plugin"
	"github.com/spf13/cobra"
)

// discoverPluginsFn is the function used for plugin discovery in completions.
// Replaced in tests for deterministic results.
var discoverPluginsFn = func() ([]*pluginpkg.DiscoveredPlugin, error) {
	return pluginpkg.Discover(config.PluginDir())
}

// completePluginNames provides dynamic shell completion for installed plugin names.
func completePluginNames(_ *cobra.Command, _ []string, _ string) ([]string, cobra.ShellCompDirective) {
	plugins, err := discoverPluginsFn()
	if err != nil || len(plugins) == 0 {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}

	names := make([]string, 0, len(plugins))
	for _, p := range plugins {
		names = append(names, p.Manifest.Name+"\t"+p.Manifest.ShortDescription)
	}
	return names, cobra.ShellCompDirectiveNoFileComp
}
