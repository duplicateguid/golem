package cmd

import (
	"errors"
	"fmt"
	"os"

	"github.com/duplicateguid/golem/projects/golem/internal/config"
	"github.com/spf13/cobra"
)

const (
	completionBash = "bash"
	flagPrintPath  = "print-path"
)

// completionCmd generates shell completion scripts for golem.
var completionCmd = &cobra.Command{
	Use:   "completion [bash|zsh|fish|powershell]",
	Short: "Generate shell completion scripts",
	Long: `Generate shell completion scripts for golem.

To load completions:

Bash:
  # Save a per-user completion script in <config-dir>/gol.completion
  # (default ~/.config/golem on Linux), which auto-update refreshes:
  $ mkdir -p ~/.config/golem
  $ gol completion bash > ~/.config/golem/gol.completion
  # Then add to your .bashrc:
  $ echo 'source ~/.config/golem/gol.completion' >> ~/.bashrc
  # Where the script belongs (the completion-file setting):
  $ gol completion bash --print-path

Zsh:
  $ gol completion zsh > "${fpath[1]}/_gol"

Fish:
  $ gol completion fish > ~/.config/fish/completions/gol.fish

PowerShell:
  $ gol completion powershell > gol.ps1
`,
	DisableFlagsInUseLine: true,
	ValidArgs:             []string{"bash", "zsh", "fish", "powershell"},
	Args:                  cobra.MatchAll(cobra.ExactArgs(1), cobra.OnlyValidArgs),
	RunE: func(cmd *cobra.Command, args []string) error {
		if printPath, err := cmd.Flags().GetBool(flagPrintPath); err != nil || printPath {
			return errors.Join(err, printCompletionPath(args[0]))
		}
		switch args[0] {
		case completionBash:
			_ = rootCmd.GenBashCompletionV2(os.Stdout, true)
		case "zsh":
			_ = rootCmd.GenZshCompletion(os.Stdout)
		case "fish":
			_ = rootCmd.GenFishCompletion(os.Stdout, true)
		case "powershell":
			_ = rootCmd.GenPowerShellCompletionWithDesc(os.Stdout)
		}
		return nil
	},
}

// printCompletionPath writes the file the completion script of shell belongs
// in. Only bash has a configured one: it is what an update refreshes.
func printCompletionPath(shell string) error {
	if shell != completionBash {
		return fmt.Errorf("--%s applies to %s only", flagPrintPath, completionBash)
	}
	path := config.CompletionFile()
	if path == "" {
		return errors.New("no completion file is configured")
	}
	_, err := fmt.Fprintln(os.Stdout, path)
	return err
}

func init() {
	completionCmd.Flags().Bool(flagPrintPath, false,
		"print the completion-file path (bash only) instead of the script")
	rootCmd.AddCommand(completionCmd)
}
