package config

import (
	"os"
	"testing"
)

// TestMain runs the tests with a temp HOME and XDG directories, so default
// config resolution cannot reach the real configuration (see IsolateForTests).
func TestMain(m *testing.M) {
	os.Exit(RunIsolated(m))
}
