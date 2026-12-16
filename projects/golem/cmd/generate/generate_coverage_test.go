package generate

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/generators"

	tea "charm.land/bubbletea/v2"
)

// withFailingWorkdir points getwdFn at an error for the duration of a test.
func withFailingWorkdir(t *testing.T, err error) {
	t.Helper()
	prev := getwdFn
	getwdFn = func() (string, error) { return "", err }
	t.Cleanup(func() { getwdFn = prev })
}

// stubTeaRun replaces teaRunProgramFn for the duration of a test.
func stubTeaRun(t *testing.T, fn func(tea.Model) (tea.Model, error)) {
	t.Helper()
	prev := teaRunProgramFn
	teaRunProgramFn = fn
	t.Cleanup(func() { teaRunProgramFn = prev })
}

// notAWizardModel is a minimal tea.Model that is deliberately NOT a
// generators.WizardModel, so the type assertion in runGenerateWizardImpl fails.
type notAWizardModel struct{}

func (notAWizardModel) Init() tea.Cmd                       { return nil }
func (notAWizardModel) Update(tea.Msg) (tea.Model, tea.Cmd) { return notAWizardModel{}, nil }
func (notAWizardModel) View() tea.View                      { return tea.NewView("") }

// TestNewAllSubcommand_RunE drives the `all` subcommand's RunE closure through
// both the flag-read failure (flag not defined) and the success path (executed
// via the parent command that defines --update).
func TestNewAllSubcommand_RunE(t *testing.T) {
	t.Run("flag read failure when update flag is undefined", func(t *testing.T) {
		withWorkdir(t, t.TempDir())
		cmd := newAllSubcommand(testDeps())
		cmd.SetArgs([]string{})
		cmd.SetOut(io.Discard)
		cmd.SetErr(io.Discard)

		err := cmd.Execute()
		if err == nil {
			t.Fatal("expected an error reading the undefined --update flag, got nil")
		}
		if !strings.Contains(err.Error(), "failed to read --update flag") {
			t.Fatalf("error = %q, want it to mention the --update flag", err)
		}
	})

	t.Run("success path via parent command", func(t *testing.T) {
		dir := t.TempDir()
		writeFile(t, dir, filepath.Join("projects", "api", "go.mod"), "module api\n\ngo 1.25.3\n")
		withWorkdir(t, dir)

		cmd := NewGenerateCmd(testDeps())
		cmd.SetArgs([]string{"all"})
		cmd.SetOut(io.Discard)
		cmd.SetErr(io.Discard)

		if err := cmd.Execute(); err != nil {
			t.Fatalf("generate all: %v", err)
		}
		if _, err := os.Stat(filepath.Join(dir, ".gitignore")); err != nil {
			t.Errorf("expected generate all to write .gitignore: %v", err)
		}
	})
}

// TestRunAll_GetwdFailure covers runAll's working-directory error branch.
func TestRunAll_GetwdFailure(t *testing.T) {
	withFailingWorkdir(t, errors.New("no cwd"))

	err := runAll(testDeps(), false)
	if err == nil {
		t.Fatal("expected an error, got nil")
	}
	if !strings.Contains(err.Error(), "failed to get working directory") {
		t.Fatalf("error = %q, want it to mention the working directory", err)
	}
}

// TestRunAll_RenderPlanFailure covers runAll's RenderPlan error branch.
//
// This test was previously named TestRunAll_WritePlanFailure and documented as
// covering the WritePlan branch. It never did. A directory at taskfile.yml makes
// RenderPlan fail, not WritePlan, because the root-level reconciled files are
// *read* during rendering to compute their merge result — so runAll returns at
// all.go:57 and never reaches WritePlan. The coverage profile agrees: the
// WritePlan branch is still count 0 with this test running.
//
// The old assertion could not tell the difference, because it only checked that
// the message named taskfile.yml, which both stages do. Asserting the stage
// prefix is what makes the test able to fail if the failure ever moves — and is
// why it is now named after the branch it actually exercises.
//
// runAll's WritePlan error branch is covered by TestRunAll_WritePlanFailure
// below. It used to be unreachable because every overwrite-guarded file was
// skip-guarded by a predicate that reported true for any non-ENOENT stat error,
// so an unwritable path was recorded as "preserved" rather than failing.
func TestRunAll_RenderPlanFailure(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, filepath.Join("projects", "api", "go.mod"), "module api\n\ngo 1.25.3\n")
	// A directory named taskfile.yml makes the reconciling read of that file fail.
	if err := os.MkdirAll(filepath.Join(root, "taskfile.yml"), 0o755); err != nil {
		t.Fatalf("seeding blocker directory: %v", err)
	}
	withWorkdir(t, root)

	err := runAll(testDeps(), false)
	if err == nil {
		t.Fatal("expected a RenderPlan error, got nil")
	}
	if !strings.Contains(err.Error(), "rendering generators:") {
		t.Fatalf("error = %q, want the RenderPlan stage wrapper; if this now fails at "+
			"WritePlan the branch coverage claims of this file are wrong", err)
	}
	if !strings.Contains(err.Error(), "taskfile.yml") {
		t.Fatalf("error = %q, want it to name the failing file", err)
	}
}

// TestRunAll_WritePlanFailure is a regression test. A regular file sits where
// docs/layouts must be a directory, so nothing the docs generator plans under
// docs/layouts/ can be stat'ed (ENOTDIR) or ever written. generate all used to report it
// "(preserved)" and exit 0; it must now fail at the WritePlan stage, naming
// the path and the underlying error.
func TestRunAll_WritePlanFailure(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, filepath.Join("projects", "api", "go.mod"), "module api\n\ngo 1.25.3\n")
	writeFile(t, root, filepath.Join("docs", "layouts"), "x")
	withWorkdir(t, root)

	err := runAll(testDeps(), false)
	if err == nil {
		t.Fatal("expected a WritePlan error for an unstat-able path, got nil")
	}
	if strings.Contains(err.Error(), "rendering generators:") {
		t.Fatalf("error = %q, want the WritePlan stage, not RenderPlan", err)
	}
	for _, want := range []string{filepath.Join("docs", "layouts") + string(filepath.Separator), "not a directory"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error = %q, want it to contain %q", err, want)
		}
	}
}

// TestNewSubcommand_RunE_FlagFailure drives the per-generator subcommand's RunE
// flag-read failure by executing a standalone subcommand where --update is not
// defined.
func TestNewSubcommand_RunE_FlagFailure(t *testing.T) {
	withWorkdir(t, t.TempDir())
	cmd := newSubcommand(testDeps(), specBySub(t, "gitignore"))
	cmd.SetArgs([]string{})
	cmd.SetOut(io.Discard)
	cmd.SetErr(io.Discard)

	err := cmd.Execute()
	if err == nil {
		t.Fatal("expected an error reading the undefined --update flag, got nil")
	}
	if !strings.Contains(err.Error(), "failed to read --update flag") {
		t.Fatalf("error = %q, want it to mention the --update flag", err)
	}
}

// TestNewSubcommand_RunE_Success drives the per-generator subcommand's RunE
// success path via the parent command (which defines --update).
func TestNewSubcommand_RunE_Success(t *testing.T) {
	dir := t.TempDir()
	withWorkdir(t, dir)

	cmd := NewGenerateCmd(testDeps())
	cmd.SetArgs([]string{"gitignore"})
	cmd.SetOut(io.Discard)
	cmd.SetErr(io.Discard)

	if err := cmd.Execute(); err != nil {
		t.Fatalf("generate gitignore: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, ".gitignore")); err != nil {
		t.Errorf("expected .gitignore to be created: %v", err)
	}
}

// TestPrepareUpdate_SetsUpdaterMode covers the Updater type-assertion branch in
// prepareUpdate using the docs generator, which implements generators.Updater.
func TestPrepareUpdate_SetsUpdaterMode(t *testing.T) {
	ctx := generators.NewWizardContext(t.TempDir())
	spec := specBySub(t, "docs")
	gen := spec.New(ctx)
	if _, ok := gen.(generators.Updater); !ok {
		t.Fatal("docs generator must implement generators.Updater for this test")
	}

	prev := generators.AutoOverwrite
	t.Cleanup(func() { generators.AutoOverwrite = prev })

	reset := prepareUpdate(spec, gen, true)
	if reset == nil {
		t.Fatal("expected a non-nil reset func for a docs-managed spec")
	}
	if !generators.AutoOverwrite {
		t.Error("AutoOverwrite not set during update")
	}
	reset()
	if generators.AutoOverwrite != prev {
		t.Error("AutoOverwrite not restored after reset")
	}
}

// TestRunGenerateWizard_GetwdFailure covers the working-directory error branch of
// runGenerateWizard, which is reached only once the interactive-terminal guard
// passes.
func TestRunGenerateWizard_GetwdFailure(t *testing.T) {
	stubTerminal(t, true)
	withFailingWorkdir(t, errors.New("no cwd"))

	err := runGenerateWizard(testDeps())
	if err == nil {
		t.Fatal("expected an error, got nil")
	}
	if !strings.Contains(err.Error(), "failed to get working directory") {
		t.Fatalf("error = %q, want it to mention the working directory", err)
	}
}

// TestRunGenerateWizardImpl covers the wizard launcher by stubbing the bubbletea
// run seam, avoiding any real TUI/TTY dependency.
func TestRunGenerateWizardImpl(t *testing.T) {
	t.Run("program run error is wrapped", func(t *testing.T) {
		stubTeaRun(t, func(tea.Model) (tea.Model, error) {
			return nil, errors.New("boom")
		})

		err := runGenerateWizardImpl(t.TempDir(), "1.2.3")
		if err == nil {
			t.Fatal("expected an error, got nil")
		}
		if !strings.Contains(err.Error(), "wizard program error") {
			t.Fatalf("error = %q, want it to wrap the program error", err)
		}
	})

	t.Run("final model is a wizard model with no error", func(t *testing.T) {
		stubTeaRun(t, func(m tea.Model) (tea.Model, error) {
			// Return a freshly constructed WizardModel, whose Err() is nil.
			return generators.NewGenerateWizardModel(t.TempDir(), "1.2.3"), nil
		})

		if err := runGenerateWizardImpl(t.TempDir(), "1.2.3"); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("final model is not a wizard model", func(t *testing.T) {
		stubTeaRun(t, func(tea.Model) (tea.Model, error) {
			return notAWizardModel{}, nil
		})

		if err := runGenerateWizardImpl(t.TempDir(), "1.2.3"); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})
}

// TestIsTerminalFn_Default invokes the real isTerminalFn seam once so its body
// (the isatty probe on stdin) is executed. The result is environment-dependent
// and therefore not asserted.
func TestIsTerminalFn_Default(t *testing.T) {
	_ = isTerminalFn()
}
