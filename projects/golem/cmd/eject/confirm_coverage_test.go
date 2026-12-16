package eject

import (
	"io"
	"os"
	"strings"
	"testing"
)

// stubTerminal forces isTerminal to report the given value for the duration of
// the test, restoring the original seam afterwards.
func stubTerminal(t *testing.T, interactive bool) {
	t.Helper()
	prev := isTerminal
	isTerminal = func() bool { return interactive }
	t.Cleanup(func() { isTerminal = prev })
}

// stubStdin replaces os.Stdin with a pipe preloaded with input for the duration
// of the test, restoring the original descriptor afterwards.
func stubStdin(t *testing.T, input string) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("pipe: %v", err)
	}
	if _, werr := w.WriteString(input); werr != nil {
		t.Fatalf("write stdin: %v", werr)
	}
	if cerr := w.Close(); cerr != nil {
		t.Fatalf("close stdin writer: %v", cerr)
	}
	prev := os.Stdin
	os.Stdin = r
	t.Cleanup(func() {
		os.Stdin = prev
		_ = r.Close()
	})
}

// captureStderr redirects os.Stderr to a pipe and returns a func that restores
// it and yields everything written.
func captureStderr(t *testing.T) func() string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("pipe: %v", err)
	}
	prev := os.Stderr
	os.Stderr = w
	return func() string {
		os.Stderr = prev
		_ = w.Close()
		data, _ := io.ReadAll(r)
		_ = r.Close()
		return string(data)
	}
}

// TestConfirmOverwrite covers the confirmOverwrite closure end to end: the
// fail-closed non-terminal path, and the interactive y/yes/n/garbage branches
// with the prompt text asserted on stderr.
func TestConfirmOverwrite(t *testing.T) {
	t.Run("fails closed with no terminal", func(t *testing.T) {
		stubTerminal(t, false)
		done := captureStderr(t)
		got := confirmOverwrite([]string{"build"})
		out := done()
		if got {
			t.Error("confirmOverwrite should return false when stdin is not a terminal")
		}
		if out != "" {
			t.Errorf("no prompt should be written when non-interactive, got %q", out)
		}
	})

	cases := []struct {
		name  string
		input string
		want  bool
	}{
		{"y", "y\n", true},
		{"yes", "yes\n", true},
		{"upper Y", "Y\n", true},
		{"n", "n\n", false},
		{"garbage", "maybe\n", false},
		{"empty", "\n", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stubTerminal(t, true)
			stubStdin(t, tc.input)
			done := captureStderr(t)

			got := confirmOverwrite([]string{"build", "test"})
			out := done()

			if got != tc.want {
				t.Errorf("confirmOverwrite(%q) = %v, want %v", tc.input, got, tc.want)
			}
			if !strings.Contains(out, "will be overwritten and their current content lost") {
				t.Errorf("prompt missing warning header: %q", out)
			}
			if !strings.Contains(out, "  - build\n") || !strings.Contains(out, "  - test\n") {
				t.Errorf("prompt missing task list: %q", out)
			}
			if !strings.Contains(out, "Proceed? [y/N]: ") {
				t.Errorf("prompt missing question: %q", out)
			}
		})
	}
}

// TestConfirmCIOverwrite covers the confirmCIOverwrite closure: fail-closed with
// no terminal, and the interactive y/n branches with prompt text asserted.
func TestConfirmCIOverwrite(t *testing.T) {
	t.Run("fails closed with no terminal", func(t *testing.T) {
		stubTerminal(t, false)
		done := captureStderr(t)
		got, err := confirmCIOverwrite()
		out := done()
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got {
			t.Error("confirmCIOverwrite should return false with no terminal")
		}
		if out != "" {
			t.Errorf("no prompt expected non-interactive, got %q", out)
		}
	})

	cases := []struct {
		name  string
		input string
		want  bool
	}{
		{"yes", "yes\n", true},
		{"y", "y\n", true},
		{"no", "n\n", false},
		{"garbage", "huh\n", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stubTerminal(t, true)
			stubStdin(t, tc.input)
			done := captureStderr(t)

			got, err := confirmCIOverwrite()
			out := done()

			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tc.want {
				t.Errorf("confirmCIOverwrite(%q) = %v, want %v", tc.input, got, tc.want)
			}
			if !strings.Contains(out, "ci.yaml will be overwritten") {
				t.Errorf("prompt missing overwrite warning: %q", out)
			}
			if !strings.Contains(out, "Proceed? [y/N]: ") {
				t.Errorf("prompt missing question: %q", out)
			}
		})
	}
}

// TestIsTerminal_RealCall exercises the real isTerminal body. stdin is replaced
// with a pipe so the answer is false by construction, rather than relying on how
// the test runner happens to wire the process's own stdin.
func TestIsTerminal_RealCall(t *testing.T) {
	stubStdin(t, "")
	if isTerminal() {
		t.Error("isTerminal() should be false when stdin is a pipe")
	}
}
