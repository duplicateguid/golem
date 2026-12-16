package publish

import (
	"os"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/config"
)

// TestMain runs every test against a temp HOME and config directory, so none
// can resolve or overwrite the real configuration.
func TestMain(m *testing.M) {
	os.Exit(config.RunIsolated(m))
}
