package deploy

import (
	"os"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/config"
)

// TestMain keeps every test in this package away from the real helm build
// container. 'deploy chart' builds charts when the local archive is missing,
// and most tests install from a temp dir that has neither an archive nor a
// helm-charts/ source; tests of that behaviour restore ensureChartArchive and stub
// scBuildChartsFn themselves.
//
// It also keeps the context guard off the developer's real kubeconfig: without
// it, every test that reaches PersistentPreRunE would shell out to kubectl and
// its outcome would depend on the machine it runs on.
func TestMain(m *testing.M) {
	scEnsureChartArchiveFn = func(string, string, string, string, bool) error { return nil }
	scBuildChartsFn = func(string, string, string, string) error { return nil }
	checkAlignmentFn = func(name string) (config.Alignment, error) {
		return config.Alignment{Cluster: name, State: config.AlignmentNotApplicable}, nil
	}
	os.Exit(m.Run())
}
