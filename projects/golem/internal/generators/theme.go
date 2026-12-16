// Package generators — theme.go defines a Tokyo Night–inspired color
// palette and a custom huh theme for the init wizard.
package generators

import (
	"os"
	"sync"

	"charm.land/huh/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/term"
)

// ── Tokyo Night color palette ──────────────────────────────────────────────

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

var (
	// Primary — soft blue; headers, active selections.
	ColorPrimary = lipgloss.Color("#7aa2f7")
	// Secondary — muted purple; borders, focused elements.
	ColorSecondary = lipgloss.Color("#bb9af7")
	// Accent — sky cyan; highlights, step counters.
	ColorAccent = lipgloss.Color("#7dcfff")
	// Success — soft green; completed checks.
	ColorSuccess = lipgloss.Color("#9ece6a")
	// Warning — warm amber; warnings, partial status.
	ColorWarning = lipgloss.Color("#e0af68")
	// Error — soft red; missing / not configured.
	ColorError = lipgloss.Color("#f7768e")
	// Muted — dim grey-blue; skipped, not applicable, dimmed borders.
	ColorMuted = lipgloss.Color("#565f89")
	// Text — soft white; body text.
	ColorText = lipgloss.Color("#c0caf5")
	// Surface — dark background.
	ColorSurface = lipgloss.Color("#1a1b26")
	// SubText — muted lavender; descriptions.
	ColorSubText = lipgloss.Color("#a9b1d6")
	// Detail — dim blue-grey; status descriptions, secondary detail lines.
	ColorDetail = lipgloss.Color("#737aa2")
	// KeyHint — soft blue; keybinding hints.
	ColorKeyHint = lipgloss.Color("#7aa2f7")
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

// GolemTheme returns a huh.Theme styled with the Tokyo Night palette.
//
// huh v2 models a theme as a function of the terminal's light/dark mode, so we
// return a huh.ThemeFunc that derives its base styles from huh.ThemeCharm and
// then overrides the relevant field styles with the Tokyo Night palette.
func GolemTheme() huh.Theme {
	return huh.ThemeFunc(func(isDark bool) *huh.Styles {
		s := huh.ThemeCharm(isDark)

		// Focused state
		s.Focused.Base = s.Focused.Base.BorderForeground(ColorSecondary)
		s.Focused.Title = s.Focused.Title.Foreground(ColorPrimary).Bold(true)
		s.Focused.Description = s.Focused.Description.Foreground(ColorSubText)
		s.Focused.SelectedOption = s.Focused.SelectedOption.Foreground(ColorSuccess)
		s.Focused.UnselectedOption = s.Focused.UnselectedOption.Foreground(ColorText)
		s.Focused.SelectSelector = s.Focused.SelectSelector.Foreground(ColorSecondary)
		s.Focused.MultiSelectSelector = s.Focused.MultiSelectSelector.Foreground(ColorSecondary)
		s.Focused.SelectedPrefix = s.Focused.SelectedPrefix.Foreground(ColorSuccess)
		s.Focused.UnselectedPrefix = s.Focused.UnselectedPrefix.Foreground(ColorMuted)
		s.Focused.FocusedButton = s.Focused.FocusedButton.Background(ColorPrimary).Foreground(ColorSurface)
		s.Focused.BlurredButton = s.Focused.BlurredButton.Foreground(ColorMuted)

		// Blurred state — same but slightly muted
		s.Blurred.Base = s.Blurred.Base.BorderForeground(ColorMuted)
		s.Blurred.Title = s.Blurred.Title.Foreground(ColorPrimary)
		s.Blurred.Description = s.Blurred.Description.Foreground(ColorMuted)
		s.Blurred.SelectedOption = s.Blurred.SelectedOption.Foreground(ColorSuccess)
		s.Blurred.UnselectedOption = s.Blurred.UnselectedOption.Foreground(ColorMuted)
		s.Blurred.SelectSelector = s.Blurred.SelectSelector.Foreground(ColorMuted)
		s.Blurred.MultiSelectSelector = s.Blurred.MultiSelectSelector.Foreground(ColorMuted)
		s.Blurred.SelectedPrefix = s.Blurred.SelectedPrefix.Foreground(ColorSuccess)
		s.Blurred.UnselectedPrefix = s.Blurred.UnselectedPrefix.Foreground(ColorMuted)

		return s
	})
}
