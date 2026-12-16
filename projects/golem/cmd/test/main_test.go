package test

import (
	"os"
	"testing"
)

// TestMain keeps every test away from the real helm and kubectl: unless a
// test stubs tscCommandOutputFn itself, test-hook discovery sees a release
// with no hooks, so no log collection is attempted.
func TestMain(m *testing.M) {
	tscCommandOutputFn = func(string, ...string) ([]byte, error) { return nil, nil }
	os.Exit(m.Run())
}
