package semverplugin

import (
	"errors"
	"os/exec"
	"strings"
	"testing"
)

// TestNewClient_WiresDefaults covers NewClient, which wires the production
// seams.
func TestNewClient_WiresDefaults(t *testing.T) {
	c := NewClient()
	if c == nil || c.pluginDirFn == nil || c.runFn == nil || c.forwardFn == nil {
		t.Fatalf("NewClient() = %+v, want every seam set", c)
	}
}

// TestDefaultRun_Success covers the success return of defaultRun with a benign
// command.
func TestDefaultRun_Success(t *testing.T) {
	out, err := defaultRun(exec.Command("true"))
	if err != nil {
		t.Fatalf("defaultRun() unexpected error: %v", err)
	}
	if len(out) != 0 {
		t.Errorf("defaultRun() out = %q, want empty", out)
	}
}

// TestDefaultRun_ExitNoStderr covers wrapRunErr's exit-error branch when the
// subprocess exits non-zero but writes nothing to stderr.
func TestDefaultRun_ExitNoStderr(t *testing.T) {
	_, err := defaultRun(exec.Command("false"))
	if err == nil || !strings.Contains(err.Error(), failedMessage) {
		t.Errorf("defaultRun() error = %v, want substring %q", err, failedMessage)
	}
}

// TestWrapRunErr_Generic covers the fall-through branch of wrapRunErr.
func TestWrapRunErr_Generic(t *testing.T) {
	cause := errors.New("boom")
	err := wrapRunErr(cause)
	if !errors.Is(err, cause) || !strings.Contains(err.Error(), failedMessage) {
		t.Errorf("wrapRunErr() = %v, want %q wrapping the cause", err, failedMessage)
	}
}
