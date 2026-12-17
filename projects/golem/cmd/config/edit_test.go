package config

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// swapFunc replaces *target with val and registers a t.Cleanup to restore it.
func swapFunc[T any](t *testing.T, target *T, val T) {
	t.Helper()
	orig := *target
	*target = val
	t.Cleanup(func() { *target = orig })
}

// captureStderr redirects os.Stderr to a pipe and returns what fn writes.
func captureStderr(t *testing.T, fn func()) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	origStderr := os.Stderr
	os.Stderr = w

	fn()

	_ = w.Close()
	os.Stderr = origStderr

	var buf bytes.Buffer
	if _, err := buf.ReadFrom(r); err != nil {
		t.Fatal(err)
	}
	return buf.String()
}

// ---------- newEditCmd tests ----------

func TestEditCmd_Exists(t *testing.T) {
	cmd := newEditCmd()
	if cmd == nil {
		t.Fatal("newEditCmd() returned nil")
	}
}

func TestEditCmd_Use(t *testing.T) {
	cmd := newEditCmd()
	if cmd.Use != "edit" {
		t.Errorf("expected Use to be 'edit', got %q", cmd.Use)
	}
}

func TestEditCmd_HasShortDescription(t *testing.T) {
	cmd := newEditCmd()
	if cmd.Short == "" {
		t.Error("edit command should have a Short description")
	}
}

func TestEditCmd_HasLongDescription(t *testing.T) {
	cmd := newEditCmd()
	if cmd.Long == "" {
		t.Error("edit command should have a Long description")
	}
}

func TestEditCmd_IsSubcommandOfConfig(t *testing.T) {
	cmd := newTestCmd()
	found := false
	for _, sub := range cmd.Commands() {
		if sub.Use == "edit" {
			found = true
			break
		}
	}
	if !found {
		t.Error("edit should be a subcommand of config")
	}
}

// ---------- resolveEditor tests ----------

func TestResolveEditor_UsesEnvVar(t *testing.T) {
	t.Setenv("EDITOR", "nano")
	got := resolveEditor()
	if got != "nano" {
		t.Errorf("resolveEditor() = %q, want %q", got, "nano")
	}
}

func TestResolveEditor_FallbackWhenUnset(t *testing.T) {
	t.Setenv("EDITOR", "")
	got := resolveEditor()
	// On non-Windows, expect "vi"; on Windows, expect "notepad".
	if got != "vi" && got != "notepad" {
		t.Errorf("resolveEditor() = %q, want 'vi' or 'notepad'", got)
	}
}

// ---------- edit command Run tests ----------

func TestEditRun_EmptyPath(t *testing.T) {
	swapFunc(t, &configFilePathFn, func() string { return "" })

	err := runEdit(t)
	if err == nil || !strings.Contains(err.Error(), "could not determine config file path") {
		t.Errorf("err = %v, want an error about the config file path", err)
	}
}

func TestEditRun_CreatesAMissingFile(t *testing.T) {
	cfg := filepath.Join(t.TempDir(), "config.yaml")
	swapFunc(t, &configFilePathFn, func() string { return cfg })
	swapFunc(t, &ensureConfigFileFn, func() error { return os.WriteFile(cfg, nil, 0o600) })
	swapFunc(t, &lookupEditorFn, func() string { return "editor" })
	var edited string
	swapFunc(t, &runEditorFn, func(_, path string) error { edited = path; return nil })
	swapFunc(t, &reloadAndSecureFn, func() error { return nil })

	if err := runEdit(t); err != nil {
		t.Fatalf("runEdit() = %v", err)
	}
	if edited != cfg {
		t.Errorf("edited %q, want %q", edited, cfg)
	}
}

func TestEditRun_CannotCreateTheFile(t *testing.T) {
	sentinel := errors.New("no room")
	swapFunc(t, &configFilePathFn, func() string {
		return filepath.Join(t.TempDir(), "nonexistent.yaml")
	})
	swapFunc(t, &ensureConfigFileFn, func() error { return sentinel })

	if err := runEdit(t); !errors.Is(err, sentinel) {
		t.Errorf("err = %v, want the creation failure", err)
	}
}

func TestEditRun_EditorLaunchError(t *testing.T) {
	tmp := t.TempDir()
	cfgFile := filepath.Join(tmp, "config.yaml")
	if err := os.WriteFile(cfgFile, []byte("auto-update: false\n"), 0644); err != nil {
		t.Fatal(err)
	}

	swapFunc(t, &configFilePathFn, func() string { return cfgFile })
	swapFunc(t, &lookupEditorFn, func() string { return "nonexistent-editor-binary" })
	swapFunc(t, &runEditorFn, func(editor, path string) error {
		return &os.PathError{Op: "exec", Path: editor, Err: os.ErrNotExist}
	})

	err := runEdit(t)
	if err == nil || !strings.Contains(err.Error(), "failed to launch editor") {
		t.Errorf("err = %v, want an error about failing to launch the editor", err)
	}
}

func TestEditRun_Success(t *testing.T) {
	tmp := t.TempDir()
	cfgFile := filepath.Join(tmp, "config.yaml")
	if err := os.WriteFile(cfgFile, []byte("auto-update: false\n"), 0644); err != nil {
		t.Fatal(err)
	}

	var calledEditor, calledPath string
	swapFunc(t, &configFilePathFn, func() string { return cfgFile })
	swapFunc(t, &lookupEditorFn, func() string { return "fake-editor" })
	swapFunc(t, &runEditorFn, func(editor, path string) error {
		calledEditor = editor
		calledPath = path
		return nil
	})
	swapFunc(t, &reloadAndSecureFn, func() error { return nil })

	if err := runEdit(t); err != nil {
		t.Errorf("runEdit() = %v, want nil on success", err)
	}

	if calledEditor != "fake-editor" {
		t.Errorf("expected editor 'fake-editor', got %q", calledEditor)
	}
	if calledPath != cfgFile {
		t.Errorf("expected path %q, got %q", cfgFile, calledPath)
	}
}

func TestEditRun_EditorFromEnv(t *testing.T) {
	tmp := t.TempDir()
	cfgFile := filepath.Join(tmp, "config.yaml")
	if err := os.WriteFile(cfgFile, []byte("auto-update: false\n"), 0644); err != nil {
		t.Fatal(err)
	}

	t.Setenv("EDITOR", "my-custom-editor")
	swapFunc(t, &configFilePathFn, func() string { return cfgFile })
	swapFunc(t, &lookupEditorFn, resolveEditor)

	var calledEditor string
	swapFunc(t, &runEditorFn, func(editor, path string) error {
		calledEditor = editor
		return nil
	})

	_ = runEdit(t)

	if calledEditor != "my-custom-editor" {
		t.Errorf("expected editor 'my-custom-editor', got %q", calledEditor)
	}
}

// TestEditCmd_SecuresConfigAfterEditing verifies that `gol config edit`
// re-applies the config file permissions once the editor exits. Hardening
// otherwise only happens in InitConfig, which has already run, so a secret
// added by the editor would stay world-readable until the next invocation.
func TestEditCmd_SecuresConfigAfterEditing(t *testing.T) {
	cfg := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(cfg, []byte("auto-update: false\n"), 0644); err != nil {
		t.Fatal(err)
	}
	swapFunc(t, &configFilePathFn, func() string { return cfg })
	swapFunc(t, &lookupEditorFn, func() string { return "fake-editor" })

	t.Run("secures after a successful edit", func(t *testing.T) {
		secured := 0
		swapFunc(t, &reloadAndSecureFn, func() error { secured++; return nil })
		swapFunc(t, &runEditorFn, func(_, _ string) error { return nil })

		if err := runEdit(t); err != nil {
			t.Errorf("runEdit() = %v, want nil", err)
		}

		if secured != 1 {
			t.Errorf("reloadAndSecure called %d times, want 1", secured)
		}
	})

	// ReloadAndSecureConfigFile joins a re-read error with a hardening error,
	// so the warning must describe both failure modes. Attributing everything
	// to permissions would report invalid YAML as a chmod problem.
	t.Run("reports a reload or hardening failure on stderr", func(t *testing.T) {
		cases := []struct {
			name string
			err  error
		}{
			{"hardening failure", errors.New("chmod denied")},
			{"reload failure", errors.New("re-reading config: yaml: line 3: did not find expected key")},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				swapFunc(t, &reloadAndSecureFn, func() error { return tc.err })
				swapFunc(t, &runEditorFn, func(_, _ string) error { return nil })

				err := runEdit(t)
				if err == nil {
					t.Fatal("runEdit() = nil, want the hardening failure to reach the exit status")
				}
				if !strings.Contains(err.Error(), tc.err.Error()) {
					t.Errorf("err = %v, want it to mention %q", err, tc.err)
				}
				if !strings.Contains(err.Error(), "reload and secure") {
					t.Errorf("err = %v, want it to cover both reloading and securing", err)
				}
			})
		}
	})

	// A non-zero editor exit does not mean the file was left alone: an editor
	// can save and then fail on quit, and a wrapper can exit non-zero for
	// reasons of its own. Skipping the hardening would leave a secret the edit
	// introduced world-readable until the next Golem invocation.
	t.Run("secures even when the editor fails, and still reports the editor error", func(t *testing.T) {
		secured := 0
		swapFunc(t, &reloadAndSecureFn, func() error { secured++; return nil })
		swapFunc(t, &runEditorFn, func(_, _ string) error { return errors.New("editor exploded") })

		err := runEdit(t)

		if secured != 1 {
			t.Errorf("reloadAndSecure called %d times after an editor failure, want 1", secured)
		}
		if err == nil || !strings.Contains(err.Error(), "editor exploded") {
			t.Errorf("err = %v, want it to still report the editor failure", err)
		}
	})

	// Both halves failing must surface both: reporting only the editor would
	// hide a config file that may still be holding a world-readable secret.
	t.Run("joins an editor failure with a hardening failure", func(t *testing.T) {
		swapFunc(t, &reloadAndSecureFn, func() error { return errors.New("chmod denied") })
		swapFunc(t, &runEditorFn, func(_, _ string) error { return errors.New("editor exploded") })

		err := runEdit(t)
		if err == nil {
			t.Fatal("runEdit() = nil, want both failures reported")
		}
		for _, want := range []string{"editor exploded", "chmod denied"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("err = %v, want it to mention %q", err, want)
			}
		}
	})
}

// runEdit executes the edit command's RunE and returns its error. The command
// must report failures through the exit status: a warning on stderr leaves
// automation believing a secret was hardened when it was not.
func runEdit(t *testing.T) error {
	t.Helper()
	cmd := newEditCmd()
	if cmd.RunE == nil {
		t.Fatal("edit command has no RunE; failures cannot reach the exit status")
	}
	return cmd.RunE(cmd, nil)
}
