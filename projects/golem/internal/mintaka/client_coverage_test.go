package mintaka

import (
	"errors"
	"os/exec"
	"strings"
	"testing"
)

// TestNewClient_WiresDefaults covers NewClient, which wires the production
// subprocess seams.
func TestNewClient_WiresDefaults(t *testing.T) {
	c := NewClient()
	if c == nil {
		t.Fatal("NewClient() returned nil")
	}
	if c.runFn == nil {
		t.Error("NewClient() left runFn nil")
	}
	if c.forwardFn == nil {
		t.Error("NewClient() left forwardFn nil")
	}
}

// TestDefaultRun_Success covers the success return of defaultRun with a benign
// command.
func TestDefaultRun_Success(t *testing.T) {
	if _, err := exec.LookPath("true"); err != nil {
		t.Skip("true binary not available; skipping real-subprocess test")
	}
	out, err := defaultRun(exec.Command("true"))
	if err != nil {
		t.Fatalf("defaultRun() unexpected error: %v", err)
	}
	if len(out) != 0 {
		t.Errorf("defaultRun() out = %q, want empty", out)
	}
}

// TestDefaultRun_ExitNoStderr covers wrapRunErr's exit-error branch when the
// subprocess exits non-zero but writes nothing to stderr ("false" does exactly
// that).
func TestDefaultRun_ExitNoStderr(t *testing.T) {
	if _, err := exec.LookPath("false"); err != nil {
		t.Skip("false binary not available; skipping real-subprocess test")
	}
	_, err := defaultRun(exec.Command("false"))
	if err == nil {
		t.Fatal("defaultRun() expected an error for a non-zero exit")
	}
	if !strings.Contains(err.Error(), "mintaka repo-version failed") {
		t.Errorf("error = %q, want substring %q", err.Error(), "mintaka repo-version failed")
	}
}

// TestWrapRunErr_Generic covers the fall-through branch of wrapRunErr for an
// error that is neither a missing binary nor an *exec.ExitError.
func TestWrapRunErr_Generic(t *testing.T) {
	err := wrapRunErr(errors.New("boom"))
	if err == nil {
		t.Fatal("wrapRunErr() returned nil")
	}
	if !strings.Contains(err.Error(), "mintaka repo-version failed") {
		t.Errorf("error = %q, want substring %q", err.Error(), "mintaka repo-version failed")
	}
	if !strings.Contains(err.Error(), "boom") {
		t.Errorf("error = %q, want wrapped cause %q", err.Error(), "boom")
	}
}

// TestWrapForwardErr_Generic covers the fall-through branch of wrapForwardErr for
// a spawn failure that is not a missing binary.
func TestWrapForwardErr_Generic(t *testing.T) {
	err := wrapForwardErr(errors.New("boom"))
	if err == nil {
		t.Fatal("wrapForwardErr() returned nil")
	}
	if !strings.Contains(err.Error(), "running mintaka repo-version") {
		t.Errorf("error = %q, want substring %q", err.Error(), "running mintaka repo-version")
	}
	if !strings.Contains(err.Error(), "boom") {
		t.Errorf("error = %q, want wrapped cause %q", err.Error(), "boom")
	}
}
