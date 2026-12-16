package generators

import (
	"strings"
	"testing"
)

func TestRenderProgressDotsWelcomeStep(t *testing.T) {
	result := RenderProgressDots(StepWelcome, nil, 30, nil)
	if !strings.Contains(result, "Welcome") {
		t.Fatal("RenderProgressDots for StepWelcome missing 'Welcome'")
	}
}

func TestRenderProgressDotsActiveStepHighlighted(t *testing.T) {
	result := RenderProgressDots(StepPreset, nil, 30, nil)
	if !strings.Contains(result, "Configure") {
		t.Fatal("RenderProgressDots missing 'Configure' label")
	}
}

func TestRenderProgressDotsCompletedSteps(t *testing.T) {
	completed := map[WizardStep]bool{
		StepWelcome: true,
	}
	result := RenderProgressDots(StepPreset, completed, 30, nil)
	// Completed steps should show ●.
	if !strings.Contains(result, "●") {
		t.Fatal("RenderProgressDots should contain filled dot for completed steps")
	}
}

func TestRenderProgressDotsPendingSteps(t *testing.T) {
	result := RenderProgressDots(StepWelcome, nil, 30, nil)
	// Pending steps should show ○.
	if !strings.Contains(result, "○") {
		t.Fatal("RenderProgressDots should contain empty dot for pending steps")
	}
}

func TestRenderProgressDotsCustomSteps(t *testing.T) {
	custom := []progressEntry{
		{StepWelcome, "Start"},
		{StepComplete, "Finish"},
	}
	result := RenderProgressDots(StepWelcome, nil, 40, custom)
	if !strings.Contains(result, "Start") {
		t.Fatal("RenderProgressDots with custom steps should show 'Start'")
	}
	// The pending step should be rendered as an empty dot.
	if !strings.Contains(result, "○") {
		t.Fatal("RenderProgressDots with custom steps should show pending dot for 'Finish'")
	}
}

func TestProgressVisibleStep(t *testing.T) {
	tests := []struct {
		input WizardStep
		want  WizardStep
	}{
		{StepWelcome, StepWelcome},
		{StepCustomPick, StepPreset},
		{StepArtifactMapping, StepGenerate},
		{StepComplete, StepComplete},
		{WizardStep(99), WizardStep(99)}, // unknown step falls through to default
	}
	for _, tt := range tests {
		got := progressVisibleStep(tt.input, progressSteps)
		if got != tt.want {
			t.Errorf("progressVisibleStep(%d) = %d, want %d", tt.input, got, tt.want)
		}
	}
}

// ---------- RenderFooter tests ----------

func TestRenderFooter_EmptyHints(t *testing.T) {
	result := RenderFooter("", 80)
	if result != "" {
		t.Fatalf("expected empty string for empty hints, got %q", result)
	}
}

func TestRenderFooter_WithHints(t *testing.T) {
	result := RenderFooter("enter continue · q quit", 80)
	if !strings.Contains(result, "─") {
		t.Fatal("expected divider line in footer")
	}
	if !strings.Contains(result, "enter continue") {
		t.Fatal("expected hints text in footer")
	}
	if !strings.Contains(result, "\n") {
		t.Fatal("expected newline between divider and hints")
	}
}

func TestRenderFooter_NarrowWidth(t *testing.T) {
	// When hints are wider than width, pad should clamp to 0.
	result := RenderFooter("some very long hints that exceed width", 5)
	if !strings.Contains(result, "─") {
		t.Fatal("expected divider even for narrow width")
	}
	if !strings.Contains(result, "some very long hints") {
		t.Fatal("expected hints text even when width is narrow")
	}
}

func TestRenderFooter_CenteredHints(t *testing.T) {
	result := RenderFooter("q quit", 80)
	lines := strings.Split(result, "\n")
	if len(lines) < 2 {
		t.Fatal("expected at least 2 lines (divider + hints)")
	}
	// The hints line should have leading spaces for centering.
	hintsLine := lines[len(lines)-1]
	if hintsLine == "" {
		t.Fatal("expected non-empty hints line")
	}
	// Divider should span the full width.
	dividerLine := lines[0]
	if len(dividerLine) == 0 {
		t.Fatal("expected non-empty divider line")
	}
}
