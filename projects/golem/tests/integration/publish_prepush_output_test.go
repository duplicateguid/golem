//go:build integration && linux

package integration

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// This file covers the pre-push tag cleanup performed by `gol publish
// images` (builder.PushOptions.PrePushRemove).
//
// The cleanup shells out to `docker rmi -f`, which on a missing tag writes
// "Error response from daemon: No such image: ..." to stderr and exits **0**.
// That is the healthy first-push outcome, but the stderr was streamed to the
// user verbatim, so a completely successful publish printed six lines
// containing the word "Error" and exited 0.
//
// The exit code is the discriminator and the whole basis of the fix: a benign
// no-op exits 0, a genuine daemon fault exits non-zero. Verified against real
// docker rather than assumed:
//
//	$ docker rmi -f localhost:5000/definitely-not-a-real-image-xyz:1.2.3
//	Error response from daemon: No such image: ...
//	$ echo $?
//	0
//	$ DOCKER_HOST=tcp://127.0.0.1:1 docker rmi -f whatever:1
//	Cannot connect to the Docker daemon at tcp://127.0.0.1:1. ...
//	$ echo $?
//	1
//
// Note what is NOT the bug. removeImage already guards with
// `if err != nil { log.Warnf("...may not exist...") }`, and that branch is
// **unreachable** on the benign path, because docker returns success. Filing
// this as an error-handling defect would have targeted a branch that never
// executes. The defect is that a harmless no-op and a real fault produced
// identical output.

// dockerRmiStub builds a docker stub that logs every invocation and gives
// `rmi` a specific stdout/stderr/exit behaviour. Every other subcommand
// (tag, push, ...) succeeds silently so a publish can run to completion.
//
// The invocation log is what stops this test passing vacuously: cases that
// assert on the absence of output would also pass if `rmi` were never called
// at all, which is precisely the state a regression would produce.
func dockerRmiStub(t *testing.T, rmiStdout, rmiStderr string, rmiExit int) (stubDir, logFile string) {
	t.Helper()

	logDir := t.TempDir()
	logFile = filepath.Join(logDir, "docker.log")

	script := fmt.Sprintf(`echo "$@" >> %q
if [ "$1" = "rmi" ]; then
  [ -n %q ] && printf '%%s\n' %q
  [ -n %q ] && printf '%%s\n' %q >&2
  exit %d
fi
exit 0`,
		logFile,
		rmiStdout, rmiStdout,
		rmiStderr, rmiStderr,
		rmiExit,
	)
	return stubToolScript(t, "docker", script), logFile
}

// publishFixture is a minimal repository with a single container image, enough
// for `gol publish images` to reach the pre-push cleanup.
func publishFixture(t *testing.T) string {
	t.Helper()
	fix := repoFixture{
		versionYAML: "major: 1\nminor: 2\npatch: 3\n",
		dirs:        []string{"containers/svc-a"},
		files: map[string]string{
			"containers/svc-a/Dockerfile": "FROM scratch\n",
		},
	}
	return fix.scaffold(t)
}

// TestPublishPrePushRemoveOutput pins the signal produced by the best-effort
// pre-push tag removal.
//
// The genuine-failure case is the control. A fix that simply silenced the six
// lines would also silence a real daemon fault, turning a cosmetic complaint
// into a hidden outage — so that case asserts the diagnostic is still present,
// and it must remain the case that this file fails if it disappears.
func TestPublishPrePushRemoveOutput(t *testing.T) {
	t.Parallel()

	const daemonFault = "Cannot connect to the Docker daemon at unix:///var/run/docker.sock"

	tests := []struct {
		name        string
		rmiStdout   string
		rmiStderr   string
		rmiExit     int
		wantAbsent  []string
		wantPresent []string
	}{
		{
			// The reported bug: a first push, nothing to remove.
			name:       "tag absent locally is silent",
			rmiStderr:  "Error response from daemon: No such image: example.com/svc-a:1.2.3",
			rmiExit:    0,
			wantAbsent: []string{"Error response from daemon", "No such image"},
		},
		{
			// A re-push, where the tag does exist and is removed.
			name:       "tag present locally is silent",
			rmiStdout:  "Untagged: example.com/svc-a:1.2.3",
			rmiExit:    0,
			wantAbsent: []string{"Error response from daemon", "Untagged:"},
		},
		{
			// The control: a real fault must survive the fix.
			name:        "genuine daemon failure is still reported",
			rmiStderr:   daemonFault,
			rmiExit:     1,
			wantPresent: []string{daemonFault},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			dir := publishFixture(t)
			stubDir, logFile := dockerRmiStub(t, tt.rmiStdout, tt.rmiStderr, tt.rmiExit)
			out, code := runGolemWithStubs(t, dir, []string{stubDir},
				"publish", "images", "--registry=example.com")

			assertExitCode(t, code, 0)
			assertRmiWasAttempted(t, logFile, out)

			for _, absent := range tt.wantAbsent {
				if strings.Contains(out, absent) {
					t.Errorf("a successful publish printed %q; a best-effort cleanup whose "+
						"outcome is anticipated must not surface as user-visible output\n%s",
						absent, out)
				}
			}
			for _, present := range tt.wantPresent {
				if !strings.Contains(out, present) {
					t.Errorf("publish swallowed a genuine daemon failure; want %q in output\n%s",
						present, out)
				}
			}
		})
	}
}

// assertRmiWasAttempted fails unless the stub actually received `rmi -f`.
//
// Without this, every "wantAbsent" assertion above would be satisfied by a
// build of golem that never performs the cleanup at all — an absence proving
// an absence. The cleanup being reached is the precondition that makes the rest
// of the case meaningful.
func assertRmiWasAttempted(t *testing.T, logFile, out string) {
	t.Helper()

	data, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatalf("reading docker stub invocation log: %v\npublish output:\n%s", err, out)
	}
	if !strings.Contains(string(data), "rmi -f") {
		t.Fatalf("docker stub was never called with `rmi -f`, so the pre-push cleanup did not run "+
			"and this case proves nothing; stub log:\n%s\npublish output:\n%s", data, out)
	}
}
