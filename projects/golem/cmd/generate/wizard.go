package generate

import (
	"errors"
	"fmt"
	"os"

	"github.com/duplicateguid/golem/projects/golem/internal/generators"

	tea "charm.land/bubbletea/v2"
	"charm.land/huh/v2"
	"github.com/mattn/go-isatty"
)

// isTerminalFn reports whether stdin is attached to an interactive terminal.
// Indirected for testability.
var isTerminalFn = func() bool {
	return isatty.IsTerminal(os.Stdin.Fd()) || isatty.IsCygwinTerminal(os.Stdin.Fd())
}

// teaRunProgramFn wraps bubbletea program creation and execution for testability.
var teaRunProgramFn = func(model tea.Model) (tea.Model, error) {
	p := tea.NewProgram(model)
	return p.Run()
}

// runGenerateWizardFn is a package-level seam so tests can stub the wizard
// launch without spinning up a real bubbletea program.
var runGenerateWizardFn = runGenerateWizardImpl

// runGenerateWizard drives bare `gol generate`: the interactive,
// generation-only wizard. It guards against non-interactive contexts so CI and
// piped invocations never hang on a prompt, then launches the fullscreen model.
func runGenerateWizard(d Deps) error {
	if !isTerminalFn() {
		return fmt.Errorf(
			"gol generate requires an interactive terminal; use `gol generate all` " +
				"(or a specific subcommand) for non-interactive generation")
	}

	root, err := getwdFn()
	if err != nil {
		return fmt.Errorf("failed to get working directory: %w", err)
	}

	if err := runGenerateWizardFn(root, version(d)); err != nil {
		// A deliberate user abort (Ctrl+C) is not an error.
		if errors.Is(err, huh.ErrUserAborted) {
			generators.PrintSkip("Aborted.")
			return nil
		}
		return fmt.Errorf("generate wizard failed: %w", err)
	}
	return nil
}

// runGenerateWizardImpl launches the fullscreen generation-only wizard and
// surfaces any error the model captured.
func runGenerateWizardImpl(root, golemVersion string) error {
	model := generators.NewGenerateWizardModel(root, golemVersion)

	finalModel, err := teaRunProgramFn(model)
	if err != nil {
		return fmt.Errorf("wizard program error: %w", err)
	}

	if wm, ok := finalModel.(generators.WizardModel); ok {
		if wm.Err() != nil {
			return wm.Err()
		}
	}
	return nil
}
