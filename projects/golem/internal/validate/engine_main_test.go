package validate

import (
	"os"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/builder"
)

// TestMain answers engine detection as Docker, so no test queries the host's
// docker and expected arguments do not depend on its engine.
func TestMain(m *testing.M) {
	builder.StubEngineQuery(func(...string) (string, error) { return "Docker version 0.0.0", nil })
	os.Exit(m.Run())
}
