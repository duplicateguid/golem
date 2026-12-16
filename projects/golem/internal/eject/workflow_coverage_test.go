package eject

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestEnsureWorkflowFile_Errors covers the two failure branches of
// ensureWorkflowFile: a stat error that is not "not exist" (path nested under a
// regular file → ENOTDIR), and a MkdirAll failure (parent is a dangling
// symlink, so the target stats as not-exist but the directory cannot be made).
func TestEnsureWorkflowFile_Errors(t *testing.T) {
	t.Run("stat error", func(t *testing.T) {
		dir := t.TempDir()
		writeFile(t, dir, "blocker", "x")
		abs := filepath.Join(dir, "blocker", "wf.yaml")

		wrote, err := ensureWorkflowFile(abs, []byte("name: ci\n"))
		if err == nil {
			t.Fatalf("expected stat error, got wrote=%v", wrote)
		}
		if wrote {
			t.Error("wrote should be false on stat error")
		}
		if !strings.Contains(err.Error(), "stat ") {
			t.Errorf("error %q missing 'stat '", err.Error())
		}
	})

	t.Run("mkdir error", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.Symlink(filepath.Join(dir, "nonexistent"), filepath.Join(dir, "workflows")); err != nil {
			t.Fatalf("symlink: %v", err)
		}
		abs := filepath.Join(dir, "workflows", "wf.yaml")

		wrote, err := ensureWorkflowFile(abs, []byte("name: ci\n"))
		if err == nil {
			t.Fatalf("expected mkdir error, got wrote=%v", wrote)
		}
		if wrote {
			t.Error("wrote should be false on mkdir error")
		}
		if !strings.Contains(err.Error(), "creating workflow directory") {
			t.Errorf("error %q missing 'creating workflow directory'", err.Error())
		}
	})
}

// TestEjectWorkflow_Errors covers EjectWorkflow's validation failure (missing
// path) and its ensureWorkflowFile failure propagation (write directory cannot
// be created).
func TestEjectWorkflow_Errors(t *testing.T) {
	t.Run("missing path", func(t *testing.T) {
		res, err := EjectWorkflow(WorkflowOptions{RepoRoot: t.TempDir()})
		if err == nil {
			t.Fatalf("expected validation error, got %+v", res)
		}
		if res != nil {
			t.Errorf("expected nil result, got %+v", res)
		}
		if !strings.Contains(err.Error(), "workflow path is required") {
			t.Errorf("error %q missing 'workflow path is required'", err.Error())
		}
	})

	t.Run("write failure", func(t *testing.T) {
		dir := t.TempDir()
		writeFile(t, dir, "blocker", "x")

		res, err := EjectWorkflow(WorkflowOptions{
			RepoRoot: dir,
			Name:     "ci.yaml",
			Path:     "blocker/ci.yaml",
			Content:  []byte("name: ci\n"),
		})
		if err == nil {
			t.Fatalf("expected write error, got %+v", res)
		}
		if res != nil {
			t.Errorf("expected nil result, got %+v", res)
		}
		if !strings.Contains(err.Error(), "stat ") {
			t.Errorf("error %q missing stat failure context", err.Error())
		}
	})
}
