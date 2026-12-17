// Package generators — theme.go takes the init wizard's colours from the
// shared palette and defines its custom huh theme.
package generators

import (
	"os"
	"sync"

	"charm.land/huh/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/term"

	"github.com/duplicateguid/golem/projects/golem/internal/palette"
)

// ── Color palette ──────────────────────────────────────────────────────────

// DefaultPanelWidth is the preferred width used for all styled panels and boxes.
// The actual width is clamped to the terminal width at runtime via GetPanelWidth().
const DefaultPanelWidth = 64

// MaxContentWidth is the maximum width for centered content in fullscreen mode.
const MaxContentWidth = 100

// panelWidthOnce ensures terminal width detection runs only once.
var panelWidthOnce sync.Once

// cachedPanelWidth holds the resolved panel width.
var cachedPanelWidth int

// GetPanelWidth returns the panel width, clamped to the terminal width minus
// 2 columns for breathing room. The result is cached after the first call.
func GetPanelWidth() int {
	panelWidthOnce.Do(func() {
		cachedPanelWidth = DefaultPanelWidth
		if w, _, err := term.GetSize(os.Stdout.Fd()); err == nil && w > 0 {
			maxWidth := w - 2
			if maxWidth < cachedPanelWidth {
				cachedPanelWidth = maxWidth
			}
		}
		// Enforce a sane minimum so panels don't collapse entirely.
		if cachedPanelWidth < 40 {
			cachedPanelWidth = 40
		}
	})
	return cachedPanelWidth
}

// The package-level colours are the palette's values for a dark terminal.
var (
	// Primary — headers, active selections.
	ColorPrimary = palette.Brand.Color(true)
	// Secondary — borders, focused elements.
	ColorSecondary = palette.Accent.Color(true)
	// Accent — highlights, step counters.
	ColorAccent = palette.Info.Color(true)
	// Success — completed checks.
	ColorSuccess = palette.Success.Color(true)
	// Warning — warnings, partial status.
	ColorWarning = palette.Warning.Color(true)
	// Error — missing / not configured.
	ColorError = palette.Danger.Color(true)
	// Muted — skipped, not applicable, dimmed borders.
	ColorMuted = palette.Muted.Color(true)
	// Text — body text.
	ColorText = palette.Text.Color(true)
	// Surface — dark background.
	ColorSurface = palette.Surface.Color(true)
	// SubText — descriptions.
	ColorSubText = palette.SubText.Color(true)
	// Detail — status descriptions, secondary detail lines.
	ColorDetail = palette.Muted.Color(true)
	// KeyHint — keybinding hints.
	ColorKeyHint = palette.Muted.Color(true)
)

// ── Lipgloss styles (replace the old ad-hoc variables) ─────────────────────

var (
	// StyleHeader renders section headers with primary color.
	StyleHeader = lipgloss.NewStyle().
			Bold(true).
			Foreground(ColorPrimary)

	// StyleSuccess renders success/check messages.
	StyleSuccess = lipgloss.NewStyle().
			Foreground(ColorSuccess)

	// StyleError renders error/cross messages.
	StyleError = lipgloss.NewStyle().
			Foreground(ColorError)

	// StyleSkip renders skipped / not-applicable messages.
	StyleSkip = lipgloss.NewStyle().
			Foreground(ColorMuted)

	// StyleWarn renders warning messages.
	StyleWarn = lipgloss.NewStyle().
			Foreground(ColorWarning)

	// StyleInfo renders informational lines.
	StyleInfo = lipgloss.NewStyle().
			Foreground(ColorText)

	// StyleAccent renders accent-colored text.
	StyleAccent = lipgloss.NewStyle().
			Foreground(ColorAccent)

	// StyleBanner renders the welcome/complete banners.
	StyleBanner = lipgloss.NewStyle().
			Bold(true).
			Foreground(ColorSecondary)

	// StyleSubText renders secondary descriptive text.
	StyleSubText = lipgloss.NewStyle().
			Foreground(ColorSubText)

	// StylePanel renders a bordered panel box with rounded borders.
	StylePanel = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(ColorSecondary).
			Padding(1, 2)

	// StylePanelTitle renders panel title text.
	StylePanelTitle = lipgloss.NewStyle().
			Bold(true).
			Foreground(ColorAccent)

	// ── Progress dot styles ────────────────────────────────────────────

	// StyleProgressActive renders the active progress dot/label.
	StyleProgressActive = lipgloss.NewStyle().
				Bold(true).
				Foreground(ColorPrimary)

	// StyleProgressDone renders a completed progress dot/label.
	StyleProgressDone = lipgloss.NewStyle().
				Foreground(ColorSuccess)

	// StyleProgressPending renders a pending progress dot/label.
	StyleProgressPending = lipgloss.NewStyle().
				Foreground(ColorMuted)

	// StyleDivider renders decorative divider lines.
	StyleDivider = lipgloss.NewStyle().
			Foreground(ColorMuted)

	// StyleFooter renders the sticky bottom bar for key hints.
	StyleFooter = lipgloss.NewStyle().
			Foreground(ColorKeyHint).
			Padding(0, 2)

	// StyleKeyHint renders keybinding hints in the content footer.
	StyleKeyHint = lipgloss.NewStyle().
			Foreground(ColorKeyHint)
)

// ── Custom huh theme ───────────────────────────────────────────────────────

// GolemTheme returns a huh.Theme styled with the shared palette.
//
// huh v2 models a theme as a function of the terminal's light/dark mode, so we
// return a huh.ThemeFunc that derives its base styles from huh.ThemeCharm and
// then overrides the relevant field styles with the palette's dark or light
// values.
func GolemTheme() huh.Theme {
	return huh.ThemeFunc(func(isDark bool) *huh.Styles {
		s := huh.ThemeCharm(isDark)
		primary, secondary := palette.Brand.Color(isDark), palette.Accent.Color(isDark)
		success, muted := palette.Success.Color(isDark), palette.Muted.Color(isDark)
		text, subText := palette.Text.Color(isDark), palette.SubText.Color(isDark)

		// Focused state
		s.Focused.Base = s.Focused.Base.BorderForeground(secondary)
		s.Focused.Title = s.Focused.Title.Foreground(primary).Bold(true)
		s.Focused.Description = s.Focused.Description.Foreground(subText)
		s.Focused.SelectedOption = s.Focused.SelectedOption.Foreground(success)
		s.Focused.UnselectedOption = s.Focused.UnselectedOption.Foreground(text)
		s.Focused.SelectSelector = s.Focused.SelectSelector.Foreground(secondary)
		s.Focused.MultiSelectSelector = s.Focused.MultiSelectSelector.Foreground(secondary)
		s.Focused.SelectedPrefix = s.Focused.SelectedPrefix.Foreground(success)
		s.Focused.UnselectedPrefix = s.Focused.UnselectedPrefix.Foreground(muted)
		s.Focused.FocusedButton = s.Focused.FocusedButton.Background(primary).
			Foreground(palette.PillText(isDark))
		s.Focused.BlurredButton = s.Focused.BlurredButton.Foreground(muted)

		// Blurred state — same but slightly muted
		s.Blurred.Base = s.Blurred.Base.BorderForeground(muted)
		s.Blurred.Title = s.Blurred.Title.Foreground(primary)
		s.Blurred.Description = s.Blurred.Description.Foreground(muted)
		s.Blurred.SelectedOption = s.Blurred.SelectedOption.Foreground(success)
		s.Blurred.UnselectedOption = s.Blurred.UnselectedOption.Foreground(muted)
		s.Blurred.SelectSelector = s.Blurred.SelectSelector.Foreground(muted)
		s.Blurred.MultiSelectSelector = s.Blurred.MultiSelectSelector.Foreground(muted)
		s.Blurred.SelectedPrefix = s.Blurred.SelectedPrefix.Foreground(success)
		s.Blurred.UnselectedPrefix = s.Blurred.UnselectedPrefix.Foreground(muted)

		return s
	})
}
