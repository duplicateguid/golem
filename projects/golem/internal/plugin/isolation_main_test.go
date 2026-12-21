package plugin

import (
	"os"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/config"
	"github.com/duplicateguid/golem/projects/golem/internal/plugin/index"
)

// TestMain runs the tests with a temp HOME and XDG directories, so default
// config resolution cannot reach the real configuration (see IsolateForTests).
// It also keeps a name no index layer offers, and a resolved repo with a stale
// cache, from refreshing over the network.
func TestMain(m *testing.M) {
	refreshIndexFn = func(*index.Index, *index.Cache) {}
	refreshRepoFn = func(*index.Index, *index.Cache, string) []index.RefreshResult { return nil }
	// No test reads the owner's gh credentials; one that needs a login says so.
	ghLoggedInFn = func() bool { return false }
	os.Exit(RunWithoutGH(func() int { return config.RunIsolated(m) }))
}
