package config

import (
	"os"
	"testing"
)

// TestMain runs every test against a temp HOME and config directory, so none
// can resolve or overwrite the real configuration.
func TestMain(m *testing.M) {
	os.Exit(RunIsolated(m))
}
