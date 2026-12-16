package eject

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestRunCIEject_GetwdError covers the working-directory failure path of
// runCIEject.
func TestRunCIEject_GetwdError(t *testing.T) {
	stubGetwdErr(t)

	cmd := newCIEjectCmd(testDeps())
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SilenceUsage = true
	cmd.SilenceErrors = true
	cmd.SetArgs([]string{"--yes"})

	err := cmd.Execute()
	if err == nil {
		t.Fatal("expected getwd error")
	}
	if !strings.Contains(err.Error(), "failed to get working directory") {
		t.Errorf("error %q missing getwd context", err.Error())
	}
	if out.Len() != 0 {
		t.Errorf("nothing should be printed on getwd failure, got %q", out.String())
	}
}

// TestRunCIEject_EjectError covers runCIEject's propagation of an EjectCI engine
// failure: the fat render succeeds, but the write engine cannot read the target
// because .github/workflows is a regular file (ENOTDIR).
func TestRunCIEject_EjectError(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, ".github"), 0o755); err != nil {
		t.Fatal(err)
	}
	// A regular file where the workflows directory should be.
	if err := os.WriteFile(filepath.Join(root, ".github", "workflows"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	prev := getwdFn
	getwdFn = func() (string, error) { return root, nil }
	t.Cleanup(func() { getwdFn = prev })

	cmd := newCIEjectCmd(testDeps())
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SilenceUsage = true
	cmd.SilenceErrors = true
	cmd.SetArgs([]string{"--yes"})

	err := cmd.Execute()
	if err == nil {
		t.Fatal("expected EjectCI stat error")
	}
	if !strings.Contains(err.Error(), "eject ci: stat") {
		t.Errorf("error %q missing 'eject ci: stat'", err.Error())
	}
	if out.Len() != 0 {
		t.Errorf("no summary should be printed on engine failure, got %q", out.String())
	}
}
