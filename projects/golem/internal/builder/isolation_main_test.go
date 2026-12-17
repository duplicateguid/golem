package builder

import (
	"errors"
	"os"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/config"
)

// realLocalImageExists keeps the docker-backed probe for its own test.
var realLocalImageExists = localImageExists

// realEngineOutput keeps the docker-backed engine query for its own test.
var realEngineOutput = engineOutput

// TestMain runs the tests with a temp HOME and XDG directories, so default
// config resolution cannot reach the real configuration (see IsolateForTests).
// It also makes the local image store look empty and unsets CI (the local-image
// escape is off in CI), so default-image tests do not depend on the machine
// running them. Tests of the escape stub localImageExists and set CI
// themselves. The engine query fails, so docker arguments do not depend on the
// host's engine; engine tests stub engineOutput themselves.
func TestMain(m *testing.M) {
	localImageExists = func(string) bool { return false }
	engineOutput = func(...string) (string, error) { return "", errors.New("no engine in tests") }
	if err := os.Unsetenv("CI"); err != nil {
		panic(err)
	}
	os.Exit(config.RunIsolated(m))
}
