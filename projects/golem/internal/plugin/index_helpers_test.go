package plugin

import (
	"os"

	"github.com/duplicateguid/golem/projects/golem/internal/plugin/index"
)

// The golem repo, and the plugins the seed lists for it, as the tests that
// predate the plugin index name them.
const firstPartyRepo = "duplicateguid/golem"

var firstPartyRepoURL = repoURL(firstPartyRepo)

// corePlugins is the seed's core-track list: the seven plugins that follow
// the gol release.
func corePlugins() []string { return BuiltInPlugins(index.TrackCore) }

// isFirstPartySource reports whether a bare-name install of source resolves
// through the index, as the routing in InstallDetailed does.
func isFirstPartySource(source string) bool {
	dir, err := os.MkdirTemp("", "golem-plugin-resolve-*")
	if err != nil {
		panic(err)
	}
	defer func() { _ = os.RemoveAll(dir) }()
	_, ok, err := resolveIndexed(source, dir)
	return ok && err == nil
}
