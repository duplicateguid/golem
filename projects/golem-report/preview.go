package main

import (
	"fmt"
	"strings"

	"charm.land/lipgloss/v2"
)

// fmtLabelValue is the format string for label-value pairs in preview panels.
const fmtLabelValue = "%s %s\n"

// Tokyo Night color palette for preview panels.
var (
	colorPrimary = lipgloss.Color("#7aa2f7")
	colorAccent  = lipgloss.Color("#7dcfff")
	colorSuccess = lipgloss.Color("#9ece6a")
	colorMuted   = lipgloss.Color("#565f89")
	colorText    = lipgloss.Color("#c0caf5")
	colorSubText = lipgloss.Color("#a9b1d6")
	colorBorder  = lipgloss.Color("#bb9af7")
)

var (
	panelStyle = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(colorBorder).
			Padding(1, 2)

	panelTitleStyle = lipgloss.NewStyle().
			Bold(true).
			Foreground(colorAccent)

	labelStyle = lipgloss.NewStyle().
			Foreground(colorMuted).
			Width(18)

	valueStyle = lipgloss.NewStyle().
			Foreground(colorText)

	headerStyle = lipgloss.NewStyle().
			Bold(true).
			Foreground(colorPrimary)

	previewLabelStyle = lipgloss.NewStyle().
				Foreground(colorSubText)

	previewValueStyle = lipgloss.NewStyle().
				Foreground(colorSuccess)
)

// RenderDiagnosticsPanel renders a bordered panel with collected diagnostics.
func RenderDiagnosticsPanel(diag Diagnostics) string {
	var b strings.Builder

	_, _ = fmt.Fprintf(&b, "%s\n\n", panelTitleStyle.Render("Environment (auto-collected)"))

	fields := []struct {
		label string
		value string
	}{
		{"Golem", diag.GolemVersion},
		{"OS/Arch", diag.OS + "/" + diag.Arch},
		{"Go", diag.GoVersion},
		{"Docker", diag.DockerVersion},
		{"Helm", diag.HelmVersion},
		{"Task", diag.TaskVersion},
		{"gh CLI", diag.GhVersion},
		{"Cluster", diag.ActiveCluster},
		{"Git", formatGitField(diag)},
		{"Plugins", diag.Plugins},
	}

	for _, f := range fields {
		_, _ = fmt.Fprintf(&b, fmtLabelValue,
			labelStyle.Render(f.label+":"),
			valueStyle.Render(f.value))
	}

	return panelStyle.Render(b.String())
}

// formatGitField formats the git info as "branch (commit, state)".
func formatGitField(diag Diagnostics) string {
	if diag.GitBranch == "unknown" {
		return "unknown"
	}
	return fmt.Sprintf("%s (%s, %s)", diag.GitBranch, diag.GitCommit, diag.GitDirty)
}

// RenderIssuePreview renders a bordered preview of the issue that will be filed.
func RenderIssuePreview(reportType, title, description, repo string) string {
	var b strings.Builder

	_, _ = fmt.Fprintf(&b, "%s\n\n", panelTitleStyle.Render("Issue Preview"))

	issueTitle := BuildIssueTitle(reportType, title)
	labels := IssueLabels(reportType)

	_, _ = fmt.Fprintf(&b, fmtLabelValue,
		previewLabelStyle.Render("Title:"),
		headerStyle.Render(issueTitle))

	_, _ = fmt.Fprintf(&b, fmtLabelValue,
		previewLabelStyle.Render("Labels:"),
		previewValueStyle.Render(strings.Join(labels, ", ")))

	_, _ = fmt.Fprintf(&b, fmtLabelValue,
		previewLabelStyle.Render("Repo:"),
		previewValueStyle.Render(repo))

	if description != "" {
		_, _ = fmt.Fprintf(&b, "\n%s\n%s\n",
			previewLabelStyle.Render("Description:"),
			valueStyle.Render(truncatePreview(description, 200)))
	}

	return panelStyle.Render(b.String())
}

// truncatePreview shortens text to maxLen runes, appending "..." if truncated.
func truncatePreview(s string, maxLen int) string {
	runes := []rune(s)
	if len(runes) <= maxLen {
		return s
	}
	return string(runes[:maxLen]) + "..."
}
