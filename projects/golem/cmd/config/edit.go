package config

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"

	iconfig "github.com/duplicateguid/golem/projects/golem/internal/config"
	"github.com/spf13/cobra"
)

// Package-level function variables for testability.
var (
	configFilePathFn   = iconfig.ConfigFilePath
	lookupEditorFn     = resolveEditor
	runEditorFn        = runEditor
	reloadAndSecureFn  = iconfig.ReloadAndSecureConfigFile
	ensureConfigFileFn = iconfig.EnsureConfigFile
)

// newEditCmd creates the "config edit" sub-command.
func newEditCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "edit",
		Short: "Open the Golem config file in an editor",
		Long: `Open the Golem config.yaml file in your preferred editor.

The editor is determined by the $EDITOR environment variable. If $EDITOR
is not set, the command falls back to vi (or notepad on Windows). A missing
file is created with the default settings first.

Examples:
  # Edit using $EDITOR (or vi/notepad as fallback)
  gol config edit

  # Override the editor for a single invocation
  EDITOR=nano gol config edit`,
		// A failure to harden the file after the editor saved a secret must be
		// visible to automation as a non-zero exit, not just a line on stderr.
		// Usage is silenced because every error below is a runtime failure:
		// printing the help text would bury the actual message.
		SilenceUsage: true,
		RunE: func(_ *cobra.Command, _ []string) error {
			cfgPath, err := editableConfigPath()
			if err != nil {
				return err
			}

			editor := lookupEditorFn()
			var editorErr error
			if err := runEditorFn(editor, cfgPath); err != nil {
				editorErr = fmt.Errorf("failed to launch editor %q: %w", editor, err)
			}

			// The edit may have introduced a secret — a cluster password or an
			// S3 secret-key — into a file that is still 0644. Permissions are
			// otherwise only enforced during InitConfig, which already ran, so
			// re-read and re-apply the mode now instead of leaving the secret
			// world-readable until the next Golem invocation.
			//
			// This runs even when the editor reported failure: a non-zero exit
			// does not mean the file was left alone. An editor can save and
			// then fail on quit, and a wrapper can exit non-zero for reasons of
			// its own, so returning early here would leave a freshly written
			// secret world-readable.
			var secureErr error
			if err := reloadAndSecureFn(); err != nil {
				// This covers two distinct failures — the file could not be
				// re-read (most likely invalid YAML from the edit) and its
				// permissions could not be restricted — so the message must
				// not claim only the second, or a malformed config would be
				// reported as a permissions problem.
				secureErr = fmt.Errorf("could not reload and secure the config file after editing: %w", err)
			}

			// Joined rather than short-circuited: when the editor failed *and*
			// hardening failed, reporting only the editor would hide a config
			// file that may still be holding a world-readable secret.
			return errors.Join(editorErr, secureErr)
		},
	}
}

// editableConfigPath returns the config file to open, writing the default one
// when there is none yet.
func editableConfigPath() (string, error) {
	path := configFilePathFn()
	if path == "" {
		return "", errors.New("could not determine config file path")
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		return path, nil
	}
	if err := ensureConfigFileFn(); err != nil {
		return "", fmt.Errorf("could not create the config file %s: %w", path, err)
	}
	// Writing can move to the fallback directory, so ask again.
	return configFilePathFn(), nil
}

// resolveEditor returns the user's preferred editor from the $EDITOR
// environment variable. If unset, it returns "vi" on Unix or "notepad"
// on Windows.
func resolveEditor() string {
	if editor := os.Getenv("EDITOR"); editor != "" {
		return editor
	}
	if runtime.GOOS == "windows" {
		return "notepad"
	}
	return "vi"
}

// runEditor launches the given editor with the specified file path,
// connecting stdin/stdout/stderr so the editor is interactive.
func runEditor(editor, filePath string) error {
	cmd := exec.Command(editor, filePath)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}
