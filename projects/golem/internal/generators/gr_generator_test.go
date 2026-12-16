package generators

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// grSetAutoOverwrite forces AutoOverwrite to v for the duration of the test and
// restores the previous value afterwards, so the offline huh confirm path in
// ConfirmOverwrite is reached deterministically regardless of ambient state.
func grSetAutoOverwrite(t *testing.T, v bool) {
	t.Helper()
	orig := AutoOverwrite
	AutoOverwrite = v
	t.Cleanup(func() { AutoOverwrite = orig })
}

// TestGrConfirmOverwrite covers the three decision paths of ConfirmOverwrite:
// a missing file is always writable, AutoOverwrite forces a yes, and an existing
// file with AutoOverwrite off falls through to the interactive confirm — which
// fails closed (returns false) when there is no TTY.
func TestGrConfirmOverwrite(t *testing.T) {
	t.Run("missing file returns true", func(t *testing.T) {
		grSetAutoOverwrite(t, false)
		missing := filepath.Join(t.TempDir(), "does-not-exist")
		if !ConfirmOverwrite(missing) {
			t.Error("missing file should be overwritable")
		}
	})

	t.Run("auto overwrite returns true", func(t *testing.T) {
		grSetAutoOverwrite(t, true)
		path := filepath.Join(t.TempDir(), "f")
		if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
			t.Fatalf("seed file: %v", err)
		}
		if !ConfirmOverwrite(path) {
			t.Error("AutoOverwrite should force a yes")
		}
	})

	t.Run("existing file offline confirm returns false", func(t *testing.T) {
		grSetAutoOverwrite(t, false)
		path := filepath.Join(t.TempDir(), "f")
		if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
			t.Fatalf("seed file: %v", err)
		}
		if ConfirmOverwrite(path) {
			t.Error("offline confirm on an existing file should fail closed to false")
		}
	})
}

// TestGrWriteFileWithPromptSkipsExisting verifies that when ConfirmOverwrite
// declines (offline confirm on an existing file), WriteFileWithPrompt is a no-op:
// it returns nil and leaves the original bytes untouched.
func TestGrWriteFileWithPromptSkipsExisting(t *testing.T) {
	grSetAutoOverwrite(t, false)
	path := filepath.Join(t.TempDir(), "keep.txt")
	original := "original-content"
	if err := os.WriteFile(path, []byte(original), 0o644); err != nil {
		t.Fatalf("seed file: %v", err)
	}

	if err := WriteFileWithPrompt(path, "replacement"); err != nil {
		t.Fatalf("WriteFileWithPrompt should skip silently, got %v", err)
	}

	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read back: %v", err)
	}
	if string(got) != original {
		t.Errorf("file should be unchanged, got %q want %q", got, original)
	}
}

// TestGrWriteFileWithPromptCreatesMissing confirms the happy path still writes a
// brand-new file (ConfirmOverwrite short-circuits to true) including any missing
// parent directories.
func TestGrWriteFileWithPromptCreatesMissing(t *testing.T) {
	grSetAutoOverwrite(t, false)
	path := filepath.Join(t.TempDir(), "nested", "deeper", "new.txt")

	if err := WriteFileWithPrompt(path, "hello"); err != nil {
		t.Fatalf("WriteFileWithPrompt failed: %v", err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read back: %v", err)
	}
	if string(got) != "hello" {
		t.Errorf("unexpected content %q", got)
	}
}

// TestGrSonarDescription pins the SonarGenerator description text, covering the
// otherwise-unexercised Description() accessor.
func TestGrSonarDescription(t *testing.T) {
	gen := NewSonarGenerator(&WizardContext{})
	desc := gen.Description()
	if !strings.Contains(desc, "sonar-project.properties") {
		t.Errorf("description should mention the managed file, got %q", desc)
	}
	if !strings.Contains(desc, "coverage") {
		t.Errorf("description should mention coverage, got %q", desc)
	}
}
