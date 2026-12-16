package cmd

import (
	"encoding/json"
	"fmt"
	"runtime"

	"github.com/spf13/cobra"
)

// These variables are set at build time via -ldflags.
var (
	// Version is the semantic version of the CLI binary.
	Version = "dev"
	// GitCommit is the git commit hash injected by the Go builder.
	GitCommit = "unknown"
	// Commit supports legacy -X cmd.Commit builds.
	// Deprecated: use GitCommit. It takes precedence when set.
	Commit = "unknown"
	// BuildDate is the date the binary was built.
	BuildDate = "unknown"
)

var cliVersionJSON bool

// versionCmd displays the Golem CLI tool version information.
var versionCmd = &cobra.Command{
	Use:   "version",
	Short: "Display the Golem CLI version",
	Long:  `Display version information for the Golem CLI tool itself, including the build version, commit, and build date.`,
	RunE:  runCLIVersion,
}

func buildCommit() string {
	if GitCommit != "" && GitCommit != "unknown" {
		return GitCommit
	}
	return Commit
}

func runCLIVersion(cmd *cobra.Command, _ []string) error {
	if !cliVersionJSON {
		if _, err := fmt.Fprintln(cmd.OutOrStdout(), Version); err != nil {
			return fmt.Errorf("writing CLI version: %w", err)
		}
		return nil
	}

	output := map[string]string{
		"version":    Version,
		"commit":     buildCommit(),
		"build_date": BuildDate,
		"go_version": runtime.Version(),
		"os":         runtime.GOOS,
		"arch":       runtime.GOARCH,
	}
	encoder := json.NewEncoder(cmd.OutOrStdout())
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(output); err != nil {
		return fmt.Errorf("writing CLI version JSON: %w", err)
	}
	return nil
}

func init() {
	rootCmd.AddCommand(versionCmd)
	versionCmd.Flags().BoolVar(&cliVersionJSON, "json", false, "Output version information as JSON")
}
