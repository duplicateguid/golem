//go:build !windows

package updater

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// Environment variables used to drive the re-exec subprocess helper.
const (
	reexecChildEnv  = "GOLEM_TEST_REEXEC_CHILD"
	reexecScriptEnv = "GOLEM_TEST_REEXEC_SCRIPT"
	reexecMarkerEnv = "GOLEM_TEST_REEXEC_MARKER"
)

// reexecScript prints the identity of the process it is running as and then
// replaces itself with `env`, so the caller can inspect both the process
// identity and the environment that survived the exec.
//
// $$ is the PID of the process executing the script. Because execve(2)
// replaces the process image in place, that PID must equal the PID of the
// Go child process that called Reexec. A implementation that spawned a
// child instead of replacing itself would report a different PID.
const reexecScript = `#!/bin/sh
echo "REEXEC_PID=$$"
echo "REEXEC_ARGV0=$0"
echo "REEXEC_ARGS=$*"
exec env
`

// TestReexec_MissingBinaryReturnsError covers a binary that has gone missing
// between resolution and re-exec. downloadRelease no longer produces this
// state -- it stages and renames, so the install path is never empty -- but
// Reexec is handed a path it does not own and something else can still remove
// it, so it must defend against it rather than assume.
//
// Reexec must report that as an error rather than returning nil, which would
// let the caller believe the process was successfully replaced.
func TestReexec_MissingBinaryReturnsError(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "golem-does-not-exist")

	err := Reexec(missing)
	if err == nil {
		t.Fatal("Reexec on a missing binary returned nil; the caller would " +
			"assume the process image was replaced")
	}
	if !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("expected a not-exist error, got %v", err)
	}
}

// TestReexec_NonExecutableReturnsError covers a file that is present but not
// executable. downloadRelease now chmods the binary while it is still staged,
// so a chmod failure aborts the update instead of publishing an unusable file;
// this remains asserted because Reexec must not assume its caller got that
// right.
func TestReexec_NonExecutableReturnsError(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root bypasses the executable permission check")
	}

	path := filepath.Join(t.TempDir(), "gol")
	if err := os.WriteFile(path, []byte("#!/bin/sh\nexit 0\n"), 0644); err != nil {
		t.Fatal(err)
	}

	err := Reexec(path)
	if err == nil {
		t.Fatal("Reexec on a non-executable file returned nil")
	}
	if !errors.Is(err, fs.ErrPermission) {
		t.Errorf("expected a permission error, got %v", err)
	}
}

// TestReexec_ReplacesProcessImage runs Reexec for real in a subprocess and
// asserts that the process image was replaced in place, that the original
// argv survived, and that the parent environment was propagated.
func TestReexec_ReplacesProcessImage(t *testing.T) {
	if os.Getenv(reexecChildEnv) == "1" {
		runReexecChild(t)
		return
	}

	script := writeReexecScript(t)
	marker := "golem-reexec-" + strconv.Itoa(os.Getpid())

	cmd := exec.Command(os.Args[0], "-test.run=TestReexec_ReplacesProcessImage")
	cmd.Env = append(os.Environ(),
		reexecChildEnv+"=1",
		reexecScriptEnv+"="+script,
		reexecMarkerEnv+"="+marker,
	)

	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("subprocess failed: %v\noutput:\n%s", err, out)
	}

	assertReexecOutput(t, string(out), cmd.Process.Pid, marker)
}

// runReexecChild is the subprocess half of TestReexec_ReplacesProcessImage.
// It never returns normally: Reexec should replace this process.
func runReexecChild(t *testing.T) {
	t.Helper()

	script := os.Getenv(reexecScriptEnv)
	if err := Reexec(script); err != nil {
		t.Fatalf("Reexec(%q) failed: %v", script, err)
	}
	t.Fatal("Reexec returned without replacing the process image")
}

// writeReexecScript writes the helper script into a directory owned by the
// parent test, so it is still cleaned up even though the child process is
// replaced before any of its own cleanups can run.
func writeReexecScript(t *testing.T) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "fake-golem")
	if err := os.WriteFile(path, []byte(reexecScript), 0755); err != nil {
		t.Fatal(err)
	}
	return path
}

// assertReexecOutput checks the three properties that distinguish a genuine
// in-place execve from merely spawning the new binary.
func assertReexecOutput(t *testing.T, out string, childPID int, marker string) {
	t.Helper()

	// The script ran at all, so the image really was replaced rather than the
	// Go test continuing.
	wantPID := "REEXEC_PID=" + strconv.Itoa(childPID)
	if !strings.Contains(out, wantPID) {
		t.Errorf("expected the replacement image to keep PID %d (%q); "+
			"a spawn-and-wait implementation would report a different PID.\noutput:\n%s",
			childPID, wantPID, out)
	}

	// os.Args was propagated: the child's own -test.run flag must reappear in
	// the arguments the replacement image received.
	if !strings.Contains(out, "REEXEC_ARGS=-test.run=TestReexec_ReplacesProcessImage") {
		t.Errorf("expected the original os.Args to be passed through.\noutput:\n%s", out)
	}

	// os.Environ() was propagated: the marker the parent set must survive.
	// Asserts the effective value, never the absence of a variable.
	if !strings.Contains(out, reexecMarkerEnv+"="+marker) {
		t.Errorf("expected %s=%s in the replacement image's environment.\noutput:\n%s",
			reexecMarkerEnv, marker, out)
	}
}
