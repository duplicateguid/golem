package plugin

import (
	"fmt"
	"os"
)

const (
	// envGitHubActions is set by GitHub Actions in every step of a run.
	envGitHubActions = "GITHUB_ACTIONS"

	fmtRunTokenHint = "the likely cause is that the run token cannot read a private repository: " +
		"set the GOLEM_TOKEN secret to a token with read access to %s"
)

// runTokenHint is the likely cause and fix of a "not found" answer from repo
// inside a GitHub Actions run, where GitHub answers 404 for a private
// repository the token cannot read. It is "" for any other failure and outside
// such a run.
func runTokenHint(repo string, notFound bool) string {
	if !notFound || os.Getenv(envGitHubActions) == "" {
		return ""
	}
	return fmt.Sprintf(fmtRunTokenHint, repo)
}
