// Package generators — sidebar.go defines the wizard step enum and renders
// horizontal progress dots for the init wizard.
package generators

import (
	"strings"

	"charm.land/lipgloss/v2"
)

// WizardStep identifies a stage in the init wizard.
type WizardStep int

const (
	StepWelcome WizardStep = iota
	StepPreset
	StepCustomPick
	StepWorkflowKeep
	StepArtifactMapping
	StepGenerate
	StepComplete
)

// progressEntry pairs a step with its display label for the progress dots.
type progressEntry struct {
	step  WizardStep
	label string
}

// progressSteps defines the visible steps shown in the wizard flow.
// Sub-steps (CustomPick, ArtifactMapping) are grouped under their parent
// progress dot.
var progressSteps = []progressEntry{
	{StepWelcome, "Welcome"},
	{StepPreset, "Configure"},
	{StepGenerate, "Generate"},
	{StepComplete, "Complete"},
}

// progressVisibleStep maps a wizard step to the progress entry it belongs to.
func progressVisibleStep(step WizardStep, steps []progressEntry) WizardStep {
	for _, e := range steps {
		if e.step == step {
			return step
		}
	}
	switch step {
	case StepCustomPick, StepWorkflowKeep:
		return StepPreset
	case StepArtifactMapping:
		return StepGenerate
	default:
		return step
	}
}

// RenderProgressDots renders a horizontal progress indicator with dots and
// the current step label. Completed dots are green (●), the active dot is
// blue (●), and pending dots are muted (○).
//
// Example output:  ● ── ● ── ● ── ○    Configure
func RenderProgressDots(current WizardStep, completed map[WizardStep]bool, width int, steps []progressEntry) string {
	if steps == nil {
		steps = progressSteps
	}
	mapped := progressVisibleStep(current, steps)

	var dotParts []string
	var currentLabel string

	for _, entry := range steps {
		var dot string
		if entry.step == mapped {
			dot = StyleProgressActive.Render("●")
			currentLabel = entry.label
		} else if completed[entry.step] || entry.step < mapped {
			dot = StyleProgressDone.Render("●")
		} else {
			dot = StyleProgressPending.Render("○")
		}
		dotParts = append(dotParts, dot)
	}

	connector := StyleProgressPending.Render(" ── ")
	dotsLine := strings.Join(dotParts, connector)

	// Append the current step label.
	if currentLabel != "" {
		dotsLine += "    " + StyleProgressActive.Render(currentLabel)
	}

	// Center the dots within available width.
	dotsWidth := lipgloss.Width(dotsLine)
	pad := (width - dotsWidth) / 2
	if pad < 0 {
		pad = 0
	}

	return strings.Repeat(" ", pad) + dotsLine
}

// RenderFooter renders a sticky bottom bar with key hints, centered.
func RenderFooter(hints string, width int) string {
	if hints == "" {
		return ""
	}
	rendered := StyleFooter.Render(hints)
	renderedWidth := lipgloss.Width(rendered)
	pad := (width - renderedWidth) / 2
	if pad < 0 {
		pad = 0
	}

	divider := StyleDivider.Render(strings.Repeat("─", width))
	return divider + "\n" + strings.Repeat(" ", pad) + rendered
}
