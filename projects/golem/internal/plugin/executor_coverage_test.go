package plugin

import (
	"os"
	"path/filepath"
	"testing"
)

// TestExecCommand_Direct exercises the default execCommand implementation
// (the real os/exec path behind execCommandFn) which is otherwise only
// reached through the package-level function variable that tests stub out.
func TestExecCommand_Direct(t *testing.T) {
	t.Run("success", func(t *testing.T) {
		dir := t.TempDir()
		script := filepath.Join(dir, "ok.sh")
		if err := os.WriteFile(script, []byte("#!/bin/sh\nexit 0\n"), 0755); err != nil {
			t.Fatalf("writing script: %v", err)
		}
		if err := execCommand(script, nil, os.Environ()); err != nil {
			t.Fatalf("execCommand returned error: %v", err)
		}
	})

	t.Run("nonzero_exit", func(t *testing.T) {
		dir := t.TempDir()
		script := filepath.Join(dir, "fail.sh")
		if err := os.WriteFile(script, []byte("#!/bin/sh\nexit 3\n"), 0755); err != nil {
			t.Fatalf("writing script: %v", err)
		}
		err := execCommand(script, []string{"arg"}, os.Environ())
		if err == nil {
			t.Fatal("expected error from non-zero exit, got nil")
		}
	})
}
