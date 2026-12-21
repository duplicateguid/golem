package plugin

import (
	"os"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/config"
	pluginpkg "github.com/duplicateguid/golem/projects/golem/internal/plugin"
)

// TestMain runs the tests with a temp HOME and XDG directories, so the index
// and cache the commands read are never the user's (see IsolateForTests).
func TestMain(m *testing.M) {
	// No test reads the owner's gh credentials.
	pluginpkg.SetGHLoggedInForTests(func() bool { return false })
	os.Exit(pluginpkg.RunWithoutGH(func() int { return config.RunIsolated(m) }))
}

// requireNone leaves no plugin required for the rest of the test.
func requireNone(t *testing.T) {
	t.Helper()
	orig := mandatoryFn
	mandatoryFn = func() []pluginpkg.PluginRequirement { return nil }
	t.Cleanup(func() { mandatoryFn = orig })
}
