package validate

import (
	"os"
	"testing"

	"udit.ca/golem/internal/builder"
	"udit.ca/golem/internal/config"
)

// TestMain answers engine detection as Docker, so no test queries the host's
// docker and expected arguments do not depend on its engine. The user config is isolated,
// so the exclusions of the user running the tests do not apply.
func TestMain(m *testing.M) {
	builder.StubEngineQuery(func(...string) (string, error) { return "Docker version 0.0.0", nil })
	os.Exit(config.RunIsolated(m))
}
