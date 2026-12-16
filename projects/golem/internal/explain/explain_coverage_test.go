package explain

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// stubExplainSeam swaps a package-level seam for the duration of a test.
func stubExplainSeam[T any](t *testing.T, target *T, replacement T) {
	t.Helper()
	orig := *target
	*target = replacement
	t.Cleanup(func() { *target = orig })
}

// TestAnalyzeFile_CopilotFailureIsReported asserts that a failing copilot
// invocation is reported.
//
// A missing copilot binary is deliberately non-fatal (graceful degradation),
// so the failure of a copilot that *is* present must not be swallowed the
// same way - otherwise the two cases are indistinguishable and a broken
// copilot silently looks like a successful analysis.
func TestAnalyzeFile_CopilotFailureIsReported(t *testing.T) {
	stubExplainSeam(t, &execLookPath, func(string) (string, error) {
		return "/usr/bin/copilot", nil
	})
	stubExplainSeam(t, &newCommand, func(string, ...string) *exec.Cmd {
		return exec.Command("false")
	})

	err := AnalyzeFile(filepath.Join(t.TempDir(), "build.log"), "gpt-5")
	if err == nil {
		t.Fatal("expected a failing copilot run to be reported")
	}
	if !strings.Contains(err.Error(), "copilot") {
		t.Errorf("unexpected error text: %v", err)
	}
}

// TestAnalyzeFileWithSpinner_StartFailureIsReported asserts a copilot that
// cannot be started is reported rather than swallowed, so the caller does not
// mistake a failed launch for a completed analysis.
//
// Note the scope of this assertion: the Start guard and the later cmd.Wait()
// failure both wrap with the same errCopilotFailed format, so removing the
// guard and letting the pipeline report the failure is NOT observable through
// the public API. This test discriminates against the failure being dropped,
// not against which of the two branches reports it.
func TestAnalyzeFileWithSpinner_StartFailureIsReported(t *testing.T) {
	stubExplainSeam(t, &execLookPath, func(string) (string, error) {
		return "/usr/bin/copilot", nil
	})
	stubExplainSeam(t, &newCommand, func(string, ...string) *exec.Cmd {
		return exec.Command(filepath.Join(t.TempDir(), "no-such-copilot"))
	})

	err := AnalyzeFileWithSpinner(filepath.Join(t.TempDir(), "build.log"), "gpt-5")
	if err == nil {
		t.Fatal("expected a failed start to be reported")
	}
	if !strings.Contains(err.Error(), "copilot") {
		t.Errorf("unexpected error text: %v", err)
	}
}
