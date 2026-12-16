// Package generators — environment.go provides lipgloss renderers for tool
// environment status panels. It renders the status of a caller-supplied list
// of tools (e.g. Taskfile, Docker) into styled panels.
//
// This package renders only. Tool policy — deciding which tools are required,
// and checking whether they are installed in range — lives in
// internal/preflight; installing them is the opt-in tools plugin's job. Callers construct the ToolRequirement
// slice (setting Installed) and pass it to these renderers.
package generators

import (
	"fmt"
	"strings"

	"charm.land/lipgloss/v2"
)

// ToolRequirement describes a CLI tool for rendering purposes.
type ToolRequirement struct {
	// Name is the human-readable display label (e.g. "Taskfile").
	Name string
	// Binary is the executable name (e.g. "task").
	Binary string
	// Installed indicates whether the tool was found on PATH.
	Installed bool
}

// missingToolNames returns a comma-separated string of the names of tools
// that are not installed. It is a local rendering helper, not tool policy.
func missingToolNames(tools []ToolRequirement) string {
	var names []string
	for _, t := range tools {
		if !t.Installed {
			names = append(names, t.Name)
		}
	}
	return strings.Join(names, ", ")
}

// anyMissing reports whether any tool in the list is not installed.
func anyMissing(tools []ToolRequirement) bool {
	for _, t := range tools {
		if !t.Installed {
			return true
		}
	}
	return false
}

// RenderEnvironmentCheck renders a styled panel showing tool check results.
func RenderEnvironmentCheck(tools []ToolRequirement, width int) string {
	var lines []string

	lines = append(lines, StylePanelTitle.Render("Environment Check"))
	lines = append(lines, "")
	lines = append(lines, StyleSubText.Render("  Verifying required tools are available…"))
	lines = append(lines, "")

	for _, t := range tools {
		lines = append(lines, renderToolStatus(t, true))
	}

	lines = appendEnvironmentSummary(lines, tools)
	return strings.Join(lines, "\n")
}

// RenderInstallComplete renders a summary after tool installation attempts.
func RenderInstallComplete(tools []ToolRequirement, width int) string {
	var lines []string

	lines = append(lines, StylePanelTitle.Render("Installation Results"))
	lines = append(lines, "")

	for _, t := range tools {
		var style lipgloss.Style
		var icon, status string
		if t.Installed {
			icon = "  ✓ "
			status = fmt.Sprintf("%s installed successfully", t.Name)
			style = StyleSuccess
		} else {
			icon = "  ✗ "
			status = fmt.Sprintf("%s could not be installed", t.Name)
			style = StyleError
		}
		lines = append(lines, style.Render(icon+status))
	}

	return strings.Join(lines, "\n")
}

// RenderEnvironmentInline renders a compact environment check suitable for
// embedding inside the Welcome panel. It shows each tool's status on one line.
func RenderEnvironmentInline(tools []ToolRequirement) string {
	var lines []string

	lines = append(lines, "")
	lines = append(lines, StylePanelTitle.Render("Environment"))
	lines = append(lines, "")

	for _, t := range tools {
		lines = append(lines, renderToolStatus(t, false))
	}

	lines = append(lines, "")
	if anyMissing(tools) {
		lines = append(lines, StyleWarn.Render("  Some tools are missing."))
	} else {
		lines = append(lines, StyleSuccess.Render("  All tools are available."))
	}

	return strings.Join(lines, "\n")
}

// RenderPreflightWarning renders a one-line stderr warning for the silent
// environment preflight that runs on most commands.
func RenderPreflightWarning(missing []ToolRequirement) string {
	names := missingToolNames(missing)
	return StyleWarn.Render(fmt.Sprintf("⚠  Missing tools: %s. Run `gol preflight` to install.", names))
}

func renderToolStatus(t ToolRequirement, includeBinary bool) string {
	name := t.Name
	if includeBinary {
		name = fmt.Sprintf("%s (%s)", t.Name, t.Binary)
	}
	if t.Installed {
		return StyleSuccess.Render("  ✓ " + name)
	}
	return StyleError.Render("  ✗ " + name + " — not found")
}

func appendEnvironmentSummary(lines []string, tools []ToolRequirement) []string {
	lines = append(lines, "")
	if !anyMissing(tools) {
		return append(lines, StyleSuccess.Render("  All tools are available."))
	}
	return append(lines, StyleWarn.Render(fmt.Sprintf(
		"  Missing tool(s): %s", missingToolNames(tools))))
}
