package eject

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

// newBufCmd returns a bare cobra command with its stdout captured.
func newBufCmd() (*cobra.Command, *bytes.Buffer) {
	cmd := &cobra.Command{}
	var out bytes.Buffer
	cmd.SetOut(&out)
	return cmd, &out
}

// subCmdBuf builds the real subcommand for sub with its stdout captured, so the
// error paths below run against production command wiring rather than a bare
// cobra.Command.
func subCmdBuf(t *testing.T, sub string) (*cobra.Command, *bytes.Buffer) {
	t.Helper()
	cmd := newSubcommand(testDeps(), specBySub(t, sub))
	var out bytes.Buffer
	cmd.SetOut(&out)
	return cmd, &out
}

// stubGetwdErr forces the getwd seam to fail for the duration of the test.
func stubGetwdErr(t *testing.T) {
	t.Helper()
	prev := getwdFn
	getwdFn = func() (string, error) { return "", os.ErrPermission }
	t.Cleanup(func() { getwdFn = prev })
}

// TestEjectEngine_DefaultPreview covers the ejectEngine default arm, which
// routes an unrecognised subcommand to previewEject, and asserts the preview
// text (including the seed byte count) without touching the filesystem.
func TestEjectEngine_DefaultPreview(t *testing.T) {
	cmd, out := newBufCmd()
	spec := ejectSpec{sub: "preview-only", noun: "gadget"}
	seed := []byte("seed body") // 9 bytes

	if err := ejectEngine(cmd, spec, "widget", "path/to/file.yaml", seed); err != nil {
		t.Fatalf("ejectEngine: %v", err)
	}
	got := out.String()
	if !strings.Contains(got, `gadget "widget" resolves to path/to/file.yaml`) {
		t.Errorf("preview missing target: %q", got)
	}
	if !strings.Contains(got, "(9 bytes of seed content)") {
		t.Errorf("preview missing byte count: %q", got)
	}
}

// TestPreviewEject_Direct also drives previewEject directly for a differently
// sized seed to confirm the byte count is computed, not hardcoded.
func TestPreviewEject_Direct(t *testing.T) {
	cmd, out := newBufCmd()
	spec := ejectSpec{noun: "workflow"}

	if err := previewEject(cmd, spec, "ci.yaml", ".github/workflows/ci.yaml", []byte("abc")); err != nil {
		t.Fatalf("previewEject: %v", err)
	}
	got := out.String()
	if !strings.Contains(got, "(3 bytes of seed content)") {
		t.Errorf("preview byte count wrong: %q", got)
	}
	if !strings.Contains(got, `workflow "ci.yaml"`) {
		t.Errorf("preview missing noun/name: %q", got)
	}
}

// TestRunTaskEject_GetwdError covers the working-directory failure path of
// runTaskEject, driven through the real "task" subcommand.
func TestRunTaskEject_GetwdError(t *testing.T) {
	stubGetwdErr(t)

	cmd, out := subCmdBuf(t, "task")
	err := runTaskEject(cmd, "build", "taskfile.yml", []byte("cmds: [echo]\n"))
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

// TestRunWorkflowEject_Errors covers both failure paths of runWorkflowEject: the
// working-directory failure and the downstream EjectWorkflow validation error.
func TestRunWorkflowEject_Errors(t *testing.T) {
	t.Run("getwd error", func(t *testing.T) {
		stubGetwdErr(t)

		cmd, out := subCmdBuf(t, "workflow")
		err := runWorkflowEject(cmd, "ci.yaml", ".github/workflows/ci.yaml", []byte("name: ci\n"))
		if err == nil {
			t.Fatal("expected getwd error")
		}
		if !strings.Contains(err.Error(), "failed to get working directory") {
			t.Errorf("error %q missing getwd context", err.Error())
		}
		if out.Len() != 0 {
			t.Errorf("nothing should be printed, got %q", out.String())
		}
	})

	t.Run("eject workflow error", func(t *testing.T) {
		root := t.TempDir()
		prev := getwdFn
		getwdFn = func() (string, error) { return root, nil }
		t.Cleanup(func() { getwdFn = prev })

		cmd, out := subCmdBuf(t, "workflow")
		err := runWorkflowEject(cmd, "ci.yaml", "", []byte("name: ci\n"))
		if err == nil {
			t.Fatal("expected EjectWorkflow validation error")
		}
		if !strings.Contains(err.Error(), "workflow path is required") {
			t.Errorf("error %q missing 'workflow path is required'", err.Error())
		}
		if out.Len() != 0 {
			t.Errorf("nothing should be printed on error, got %q", out.String())
		}
	})
}
