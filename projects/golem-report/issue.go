package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

// DefaultRepo is the target GitHub repository for filing issues.
const DefaultRepo = "duplicateguid/golem"

// DefaultProject is the GitHub project to add filed issues to.
const DefaultProject = "Golem Project"

// gh CLI flag constants to avoid literal duplication.
const (
	ghFlagRepo       = "--repo"
	ghFlagAddProject = "--add-project"
)

// ghCommandFn is a function variable wrapping the gh CLI for testability.
var ghCommandFn = ghCommand

// execLookPathFn wraps exec.LookPath for testability.
var execLookPathFn = exec.LookPath

// BuildIssueTitle returns a formatted issue title with a conventional-commit style prefix.
func BuildIssueTitle(reportType, title string) string {
	switch reportType {
	case ReportTypeBug:
		return "bug: " + title
	case ReportTypeFeature:
		return "feat: " + title
	case ReportTypeQuestion:
		return "question: " + title
	default:
		return title
	}
}

// IssueLabels returns the GitHub labels appropriate for the given report type.
func IssueLabels(reportType string) []string {
	switch reportType {
	case ReportTypeBug:
		return []string{"bug"}
	case ReportTypeFeature:
		return []string{"enhancement"}
	case ReportTypeQuestion:
		return []string{"question"}
	default:
		return nil
	}
}

// BuildIssueBody renders a markdown issue body with description and environment diagnostics.
func BuildIssueBody(description string, diag Diagnostics) string {
	var buf bytes.Buffer

	_, _ = fmt.Fprintf(&buf, "## Description\n\n%s\n\n", description)
	_, _ = fmt.Fprintf(&buf, "## Environment\n\n")
	_, _ = fmt.Fprintf(&buf, "| Field | Value |\n")
	_, _ = fmt.Fprintf(&buf, "|-------|-------|\n")
	_, _ = fmt.Fprintf(&buf, "| Golem Version | %s |\n", sanitizeTableValue(diag.GolemVersion))
	_, _ = fmt.Fprintf(&buf, "| OS / Arch | %s/%s |\n", sanitizeTableValue(diag.OS), sanitizeTableValue(diag.Arch))
	_, _ = fmt.Fprintf(&buf, "| Go | %s |\n", sanitizeTableValue(diag.GoVersion))
	_, _ = fmt.Fprintf(&buf, "| Docker | %s |\n", sanitizeTableValue(diag.DockerVersion))
	_, _ = fmt.Fprintf(&buf, "| Helm | %s |\n", sanitizeTableValue(diag.HelmVersion))
	_, _ = fmt.Fprintf(&buf, "| Task | %s |\n", sanitizeTableValue(diag.TaskVersion))
	_, _ = fmt.Fprintf(&buf, "| gh CLI | %s |\n", sanitizeTableValue(diag.GhVersion))
	_, _ = fmt.Fprintf(&buf, "| Active Cluster | %s |\n", sanitizeTableValue(diag.ActiveCluster))
	_, _ = fmt.Fprintf(&buf, "| Git | %s |\n", sanitizeTableValue(formatGitField(diag)))
	_, _ = fmt.Fprintf(&buf, "| Plugins | %s |\n", sanitizeTableValue(diag.Plugins))

	return buf.String()
}

// sanitizeTableValue escapes pipe characters and removes newlines from markdown table values.
func sanitizeTableValue(s string) string {
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.ReplaceAll(s, "\r", "")
	s = strings.ReplaceAll(s, "|", "\\|")
	return s
}

// ghCommand executes a gh CLI command and returns its combined output.
func ghCommand(args ...string) (string, error) {
	out, err := exec.Command("gh", args...).CombinedOutput()
	return string(out), err
}

// CheckDuplicate searches for an existing open issue with a matching title.
func CheckDuplicate(repo, title string) (exists bool, issueURL string, err error) {
	out, err := ghCommandFn(
		"issue", "list",
		ghFlagRepo, repo,
		"--search", title,
		"--state", "open",
		"--json", "url",
		"--limit", "1",
	)
	if err != nil {
		return false, "", fmt.Errorf("gh issue list: %w: %s", err, strings.TrimSpace(out))
	}

	var results []struct {
		URL string `json:"url"`
	}
	if err := json.Unmarshal([]byte(out), &results); err != nil {
		return false, "", fmt.Errorf("parsing gh output: %w", err)
	}

	if len(results) > 0 {
		return true, results[0].URL, nil
	}

	return false, "", nil
}

// FileIssue creates a new GitHub issue and returns its URL.
// The issue is created first, then added to the default project as a best-effort
// step — a project-add failure does not prevent the issue from being filed.
func FileIssue(repo, title, body string, labels []string) (issueURL string, err error) {
	if _, err := execLookPathFn("gh"); err != nil {
		return "", fmt.Errorf("gh CLI not found on PATH: %w", err)
	}

	args := []string{
		"issue", "create",
		ghFlagRepo, repo,
		"--title", title,
		"--body", body,
	}
	for _, l := range labels {
		args = append(args, "--label", l)
	}

	out, err := ghCommandFn(args...)
	if err != nil {
		return "", fmt.Errorf("gh issue create: %w: %s", err, strings.TrimSpace(out))
	}

	issueURL = strings.TrimSpace(out)

	addToProject(repo, issueURL)

	return issueURL, nil
}

// addToProject attempts to add a filed issue to the DefaultProject.
// Failures are logged to stderr but never propagated — the issue is already created.
func addToProject(repo, issueURL string) {
	out, err := ghCommandFn(
		"issue", "edit", issueURL,
		ghFlagRepo, repo,
		ghFlagAddProject, DefaultProject,
	)
	if err != nil {
		_, _ = fmt.Fprintf(os.Stderr, "Warning: could not add issue to project %q: %v: %s\n",
			DefaultProject, err, strings.TrimSpace(out))
	}
}
