package generate

import (
	"errors"
	"testing"

	"charm.land/huh/v2"
)

// stubTerminal points isTerminalFn at a fixed value for the test's duration.
func stubTerminal(t *testing.T, interactive bool) {
	t.Helper()
	prev := isTerminalFn
	isTerminalFn = func() bool { return interactive }
	t.Cleanup(func() { isTerminalFn = prev })
}

// stubWizard replaces the wizard launch seam, recording its arguments and
// returning err. It returns a pointer to a bool that reports whether the
// wizard was invoked.
func stubWizard(t *testing.T, err error, gotRoot, gotVersion *string) *bool {
	t.Helper()
	called := false
	prev := runGenerateWizardFn
	runGenerateWizardFn = func(root, version string) error {
		called = true
		if gotRoot != nil {
			*gotRoot = root
		}
		if gotVersion != nil {
			*gotVersion = version
		}
		return err
	}
	t.Cleanup(func() { runGenerateWizardFn = prev })
	return &called
}

// TestRunGenerateWizard_TTYGuard verifies the wizard never runs (and returns a
// helpful error) in a non-interactive context, and does run when interactive.
func TestRunGenerateWizard_TTYGuard(t *testing.T) {
	tests := []struct {
		name        string
		interactive bool
		wantErr     bool
		wantCalled  bool
	}{
		{name: "non-interactive is guarded", interactive: false, wantErr: true, wantCalled: false},
		{name: "interactive launches wizard", interactive: true, wantErr: false, wantCalled: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stubTerminal(t, tt.interactive)
			withWorkdir(t, t.TempDir())
			called := stubWizard(t, nil, nil, nil)

			err := runGenerateWizard(testDeps())

			if tt.wantErr && err == nil {
				t.Fatal("expected an error, got nil")
			}
			if !tt.wantErr && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if *called != tt.wantCalled {
				t.Fatalf("wizard called=%v, want %v", *called, tt.wantCalled)
			}
		})
	}
}

// TestRunGenerateWizard_PassesRootAndVersion checks the resolved working
// directory and injected version reach the wizard launcher.
func TestRunGenerateWizard_PassesRootAndVersion(t *testing.T) {
	stubTerminal(t, true)
	dir := t.TempDir()
	withWorkdir(t, dir)

	var gotRoot, gotVersion string
	stubWizard(t, nil, &gotRoot, &gotVersion)

	if err := runGenerateWizard(testDeps()); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if gotRoot != dir {
		t.Fatalf("wizard root = %q, want %q", gotRoot, dir)
	}
	if gotVersion != "1.2.3" {
		t.Fatalf("wizard version = %q, want 1.2.3", gotVersion)
	}
}

// TestRunGenerateWizard_ErrorMapping verifies a user abort is swallowed while a
// real wizard error is surfaced.
func TestRunGenerateWizard_ErrorMapping(t *testing.T) {
	tests := []struct {
		name    string
		wizErr  error
		wantErr bool
	}{
		{name: "user abort is not an error", wizErr: huh.ErrUserAborted, wantErr: false},
		{name: "real failure is surfaced", wizErr: errors.New("boom"), wantErr: true},
		{name: "success", wizErr: nil, wantErr: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stubTerminal(t, true)
			withWorkdir(t, t.TempDir())
			stubWizard(t, tt.wizErr, nil, nil)

			err := runGenerateWizard(testDeps())
			if tt.wantErr && err == nil {
				t.Fatal("expected error, got nil")
			}
			if !tt.wantErr && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

// TestNewGenerateCmd_BareInvokesWizard verifies the bare `generate` command
// (no subcommand, no args) routes into the wizard path — here observed via the
// TTY guard rejecting a non-interactive run rather than printing help.
func TestNewGenerateCmd_BareInvokesWizard(t *testing.T) {
	stubTerminal(t, false) // force the guard so we don't launch a real TUI
	cmd := NewGenerateCmd(testDeps())
	cmd.SetArgs([]string{})

	err := cmd.Execute()
	if err == nil {
		t.Fatal("expected the non-interactive TTY guard error, got nil")
	}
}

// TestNewGenerateCmd_RejectsPositionalArgs ensures bare generate takes no
// positional args (an unknown token is treated as an unknown subcommand).
func TestNewGenerateCmd_RejectsPositionalArgs(t *testing.T) {
	cmd := NewGenerateCmd(testDeps())
	cmd.SetArgs([]string{"bogus"})
	if err := cmd.Execute(); err == nil {
		t.Fatal("expected error for unknown subcommand/arg, got nil")
	}
}
