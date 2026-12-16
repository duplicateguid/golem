// Package cmd — version_banner.go prints the CLI and runner version
// at the start of every non-utility command.
package cmd

import (
	"fmt"
	"os"

	"github.com/duplicateguid/golem/projects/golem/internal/taskrunner"
	"github.com/spf13/cobra"
)

// RunnerVersionEnv is the environment variable name that the golem-runner
// container sets to expose its exact version.
const RunnerVersionEnv = "GOLEM_RUNNER_VERSION"

// Package-level function variables for testability.
var (
	isTTYFn  = taskrunner.IsTTY
	getenvFn = os.Getenv
)

// shouldSkipBanner returns true if cmd or any of its ancestors is a
// utility command that should not display the version banner. It reuses
// skipUpdateCommands from root.go to keep the skip list centralized.
func shouldSkipBanner(cmd *cobra.Command) bool {
	for c := cmd; c != nil; c = c.Parent() {
		if skipUpdateCommands[c.Name()] {
			return true
		}
	}
	return false
}

// logVersionBanner prints the golem CLI version and, when available,
// the golem-runner container version. The banner is always shown in
// CI (non-TTY) and only shown locally when --verbose is set.
func logVersionBanner(cmd *cobra.Command) {
	if shouldSkipBanner(cmd) {
		return
	}
	if !verbose && isTTYFn() {
		return
	}

	_, _ = fmt.Fprintf(os.Stderr, "Using golem version %s\n", Version)

	if runnerVersion := getenvFn(RunnerVersionEnv); runnerVersion != "" {
		_, _ = fmt.Fprintf(os.Stderr, "Using golem-runner %s\n", runnerVersion)
	}
}
