package generators

import (
	"image/color"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/palette"
)

func TestGetPanelWidthMinimum(t *testing.T) {
	// GetPanelWidth uses sync.Once so we can only test the cached result.
	w := GetPanelWidth()
	if w < 40 {
		t.Fatalf("GetPanelWidth() = %d, want >= 40", w)
	}
}

func TestGetPanelWidthConsistency(t *testing.T) {
	// Repeated calls must return the same cached value.
	w1 := GetPanelWidth()
	w2 := GetPanelWidth()
	if w1 != w2 {
		t.Fatalf("GetPanelWidth() returned different values: %d vs %d", w1, w2)
	}
}

func TestColorConstants(t *testing.T) {
	// Verify color constants are valid, opaque lipgloss v2 color values.
	colors := map[string]color.Color{
		"ColorPrimary":   ColorPrimary,
		"ColorSecondary": ColorSecondary,
		"ColorAccent":    ColorAccent,
		"ColorSuccess":   ColorSuccess,
		"ColorWarning":   ColorWarning,
		"ColorError":     ColorError,
		"ColorMuted":     ColorMuted,
		"ColorText":      ColorText,
		"ColorSurface":   ColorSurface,
		"ColorSubText":   ColorSubText,
		"ColorDetail":    ColorDetail,
		"ColorKeyHint":   ColorKeyHint,
	}
	for name, val := range colors {
		if val == nil {
			t.Errorf("%s is nil", name)
			continue
		}
		// A parsed hex color is fully opaque, so RGBA alpha is at full range.
		if _, _, _, a := val.RGBA(); a != 0xffff {
			t.Errorf("%s alpha = %#x, want fully opaque (0xffff)", name, a)
		}
	}
}

func TestLerpRGB(t *testing.T) {
	a := [3]uint8{0, 0, 0}
	b := [3]uint8{100, 200, 50}

	// t=0 → a
	got := lerpRGB(a, b, 0)
	if got != a {
		t.Fatalf("lerpRGB(a, b, 0) = %v, want %v", got, a)
	}

	// t=1 → b
	got = lerpRGB(a, b, 1)
	if got != b {
		t.Fatalf("lerpRGB(a, b, 1) = %v, want %v", got, b)
	}

	// t=0.5 → midpoint
	mid := lerpRGB(a, b, 0.5)
	if mid[0] != 50 || mid[1] != 100 || mid[2] != 25 {
		t.Fatalf("lerpRGB(a, b, 0.5) = %v, want [50, 100, 25]", mid)
	}
}

func TestRgbToHex(t *testing.T) {
	tests := []struct {
		input [3]uint8
		want  string
	}{
		{[3]uint8{0, 0, 0}, "#000000"},
		{[3]uint8{255, 255, 255}, "#ffffff"},
		{[3]uint8{0xff, 0x29, 0x75}, "#ff2975"},
	}
	for _, tt := range tests {
		got := rgbToHex(tt.input)
		if got != tt.want {
			t.Errorf("rgbToHex(%v) = %q, want %q", tt.input, got, tt.want)
		}
	}
}

func TestSampleGradient(t *testing.T) {
	// t=0 → first stop
	first := sampleGradient(0)
	if first != gradientStops[0] {
		t.Fatalf("sampleGradient(0) = %v, want %v", first, gradientStops[0])
	}

	// t=1 → last stop
	last := sampleGradient(1)
	if last != gradientStops[len(gradientStops)-1] {
		t.Fatalf("sampleGradient(1) = %v, want %v", last, gradientStops[len(gradientStops)-1])
	}

	// t<0 → clamp to first
	neg := sampleGradient(-0.5)
	if neg != gradientStops[0] {
		t.Fatalf("sampleGradient(-0.5) = %v, want %v", neg, gradientStops[0])
	}

	// t>1 → clamp to last
	over := sampleGradient(1.5)
	if over != gradientStops[len(gradientStops)-1] {
		t.Fatalf("sampleGradient(1.5) = %v, want %v", over, gradientStops[len(gradientStops)-1])
	}

	// t=0.5 → somewhere in the middle, not equal to first or last
	mid := sampleGradient(0.5)
	if mid == gradientStops[0] || mid == gradientStops[len(gradientStops)-1] {
		t.Fatalf("sampleGradient(0.5) should not equal first or last stop, got %v", mid)
	}
}

func TestRenderGradientText(t *testing.T) {
	result := renderGradientText("AB\nCD", 30.0)
	// Should contain the original characters.
	if !strings.Contains(result, "A") || !strings.Contains(result, "D") {
		t.Fatalf("renderGradientText missing original characters, got %q", result)
	}
	// Should produce multiple lines.
	lines := strings.Split(result, "\n")
	if len(lines) < 2 {
		t.Fatalf("expected at least 2 lines, got %d", len(lines))
	}
}

func TestGolemTheme(t *testing.T) {
	theme := GolemTheme()
	if theme == nil {
		t.Fatal("GolemTheme() returned nil")
	}
}

func TestGolemThemeFollowsTheBackground(t *testing.T) {
	for _, isDark := range []bool{true, false} {
		got := GolemTheme().Theme(isDark).Focused.Title.GetForeground()
		if want := palette.Brand.Color(isDark); got != want {
			t.Errorf("isDark=%v: title is %v, want %v", isDark, got, want)
		}
	}
}
