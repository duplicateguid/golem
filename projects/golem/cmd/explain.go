package cmd

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/duplicateguid/golem/projects/golem/internal/config"
	"github.com/duplicateguid/golem/projects/golem/internal/explain"
	"github.com/spf13/cobra"
)

// analyzeLogFn is a seam for tests, which must not start the Copilot CLI.
var analyzeLogFn = explain.AnalyzeFileWithSpinner

var explainCmd = &cobra.Command{
	Use:   "explain [log-file]",
	Short: "Explain a failed command with AI",
	Long: `Explain why a command failed, using the GitHub Copilot CLI.

Without a file, the log of the last command that failed in this repository is
used (the newest logs/*-failure.log). The model is the ai-model setting.`,
	Example: `  gol explain
  gol explain logs/build-failure.log`,
	Args: cobra.MaximumNArgs(1),
	RunE: func(_ *cobra.Command, args []string) error {
		file := ""
		if len(args) > 0 {
			file = args[0]
		} else {
			latest, err := latestFailureLog("logs")
			if err != nil {
				return err
			}
			file = latest
		}
		if _, err := os.Stat(file); err != nil {
			return fmt.Errorf("cannot read the log: %w", err)
		}
		return analyzeLogFn(file, config.AIModel())
	},
}

// latestFailureLog returns the newest failure log in dir.
func latestFailureLog(dir string) (string, error) {
	files, err := filepath.Glob(filepath.Join(dir, "*-failure.log"))
	if err != nil {
		return "", fmt.Errorf("listing logs: %w", err)
	}
	latest := ""
	var newest int64
	for _, f := range files {
		info, err := os.Stat(f)
		if err != nil {
			continue
		}
		if at := info.ModTime().UnixNano(); latest == "" || at > newest {
			latest, newest = f, at
		}
	}
	if latest == "" {
		return "", fmt.Errorf("no failed command to explain: there is no %s", filepath.Join(dir, "*-failure.log"))
	}
	return latest, nil
}

func init() {
	rootCmd.AddCommand(explainCmd)
}
