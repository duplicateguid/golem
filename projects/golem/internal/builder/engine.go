package builder

import (
	"context"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/duplicateguid/golem/projects/golem/internal/toolexec"
)

// usernsKeepID gives the host user the same UID inside the container. Rootless
// Podman otherwise maps it to container UID 0, so a bind mount looks
// root-owned and is not writable by the user named with -u.
const usernsKeepID = "--userns=keep-id"

// dockerVersionPrefix starts the `--version` output of Docker. Podman prints
// the name it was run as, so installed as a `docker` symlink it says
// "docker version X" and behind a wrapper script "podman version X".
const dockerVersionPrefix = "Docker version "

// engineProbeTimeout bounds each engine query, so detection cannot hang a
// build. A var so tests can shorten it.
var engineProbeTimeout = 10 * time.Second

// engineProbeWaitDelay bounds the wait for output after a query is killed: a
// `docker` wrapper script leaves a child holding the pipe open.
const engineProbeWaitDelay = time.Second

// engineOutput runs a query against the `docker` command and returns its
// standard output. A var so tests can stub it.
var engineOutput = queryEngine

// rootlessPodman reports whether `docker` is rootless Podman. It asks once per
// process. A var so tests can reset it.
var rootlessPodman = sync.OnceValue(detectRootlessPodman)

// StubEngineQuery replaces the query engine detection puts to `docker` and
// forgets any earlier answer, so a test's docker arguments do not depend on the
// host's engine. The returned func restores both. It is for tests only.
func StubEngineQuery(query func(args ...string) (string, error)) (restore func()) {
	prevQuery, prevAnswer := engineOutput, rootlessPodman
	engineOutput, rootlessPodman = query, sync.OnceValue(detectRootlessPodman)
	return func() { engineOutput, rootlessPodman = prevQuery, prevAnswer }
}

// detectRootlessPodman asks `docker` which engine it is. Anything that does not
// call itself Docker is asked whether it is rootless, so Docker sees no daemon
// query. A query that fails or times out means no.
func detectRootlessPodman() bool {
	version, err := engineOutput("--version")
	if err != nil || strings.HasPrefix(version, dockerVersionPrefix) {
		return false
	}
	rootless, err := engineOutput("info", "--format", "{{.Host.Security.Rootless}}")
	return err == nil && strings.TrimSpace(rootless) == "true"
}

func queryEngine(args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), engineProbeTimeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, toolexec.Docker, args...)
	cmd.WaitDelay = engineProbeWaitDelay
	out, err := cmd.Output()
	return string(out), err
}
