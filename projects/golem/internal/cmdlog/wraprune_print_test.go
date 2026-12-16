package cmdlog

import (
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

// TestWrapRunE_DoesNotPrintTheErrorItself is one half of the duplicate-error
// rendering.
//
// WrapRunE used to write "Error: <err>" to stderr and then return the same
// error, which the CLI's error handler rendered again — two copies for every
// failing command that uses this wrapper, which is most of them. The wrapper
// must return the error and print nothing, leaving exactly one renderer.
//
// The comment justifying the removed print claimed WrapRunE "silences cobra's
// automatic error output". It did not: fang silences cobra on the root command,
// and this line was itself the second copy.
func TestWrapRunE_DoesNotPrintTheErrorItself(t *testing.T) {
	tests := []struct {
		name string
		err  error
	}{
		{name: "single-line error", err: errors.New("build-marker failed")},
		{name: "multi-line error with a remediation", err: errors.New("build-marker failed\n\n  Run gol generate all.")},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Chdir(t.TempDir())

			wrapped := WrapRunE("build", nil, func(*cobra.Command, []string) error {
				return tt.err
			})

			cmd := &cobra.Command{Use: "build"}
			var returned error
			stderr := captureCmdlogStderr(t, func() {
				returned = wrapped(cmd, nil)
			})

			if !errors.Is(returned, tt.err) {
				t.Fatalf("WrapRunE returned %v, want the original error — it must still reach the renderer", returned)
			}
			if strings.Contains(stderr, "build-marker") {
				t.Errorf("WrapRunE printed the error itself, producing a duplicate copy:\n%s", stderr)
			}
		})
	}
}

// TestWrapRunE_StillRecordsTheErrorInTheLogFile guards against over-correction.
//
// Removing the stderr print must not remove the error from the session log,
// which is the artefact a user attaches to a bug report. Losing it would be a
// worse regression than the duplication being fixed.
func TestWrapRunE_StillRecordsTheErrorInTheLogFile(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)

	wrapped := WrapRunE("build", nil, func(*cobra.Command, []string) error {
		return errors.New("log-marker failed")
	})

	cmd := &cobra.Command{Use: "build"}
	_ = captureCmdlogStderr(t, func() { _ = wrapped(cmd, nil) })

	contents := readLogFile(t, "logs/build-failure.log")
	if !strings.Contains(contents, "log-marker failed") {
		t.Errorf("the session log no longer records the error:\n%s", contents)
	}
}

// TestWrapRunE_SuccessWritesNoError confirms the success path is untouched.
func TestWrapRunE_SuccessWritesNoError(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)

	wrapped := WrapRunE("build", nil, func(*cobra.Command, []string) error { return nil })

	cmd := &cobra.Command{Use: "build"}
	stderr := captureCmdlogStderr(t, func() {
		if err := wrapped(cmd, nil); err != nil {
			t.Fatalf("wrapped() = %v, want nil", err)
		}
	})

	if strings.Contains(stderr, "Error") {
		t.Errorf("a successful command wrote an error to stderr:\n%s", stderr)
	}
	if contents := readLogFile(t, "logs/build-success.log"); !strings.Contains(contents, "SUCCESS") {
		t.Errorf("the success log is missing its status header:\n%s", contents)
	}
}

// readLogFile reads a session log written into the current working directory.
func readLogFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading %s: %v", path, err)
	}
	return string(data)
}
