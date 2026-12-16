// Package ui holds the plugin's lipgloss styling: core's Tokyo Night palette
// (projects/golem/internal/generators/theme.go), switched off entirely under
// NO_COLOR, TERM=dumb or a non-terminal output.
package ui

import (
	"charm.land/huh/v2"
	"charm.land/lipgloss/v2"
)

// Core's palette.
var (
	colorPrimary = lipgloss.Color("#7aa2f7")
	colorAccent  = lipgloss.Color("#7dcfff")
	colorSuccess = lipgloss.Color("#9ece6a")
	colorWarning = lipgloss.Color("#e0af68")
	colorError   = lipgloss.Color("#f7768e")
	colorMuted   = lipgloss.Color("#565f89")
)

// Styler renders text, plainly when color is off.
type Styler struct {
	color bool
}

// NewStyler returns a styler; color is on only when every condition allows.
func NewStyler(getenv func(string) string, terminal bool) Styler {
	return Styler{color: terminal && getenv("NO_COLOR") == "" && getenv("TERM") != "dumb"}
}

// Color reports whether styling is on.
func (s Styler) Color() bool { return s.color }

func (s Styler) render(st lipgloss.Style, text string) string {
	if !s.color {
		return text
	}
	return st.Render(text)
}

// Title renders a heading.
func (s Styler) Title(text string) string {
	return s.render(lipgloss.NewStyle().Bold(true).Foreground(colorAccent), text)
}

// Bold renders emphasis.
func (s Styler) Bold(text string) string { return s.render(lipgloss.NewStyle().Bold(true), text) }

// OK renders success.
func (s Styler) OK(text string) string {
	return s.render(lipgloss.NewStyle().Foreground(colorSuccess), text)
}

// Warn renders a warning.
func (s Styler) Warn(text string) string {
	return s.render(lipgloss.NewStyle().Foreground(colorWarning), text)
}

// Err renders a failure.
func (s Styler) Err(text string) string {
	return s.render(lipgloss.NewStyle().Foreground(colorError), text)
}

// Muted renders secondary text.
func (s Styler) Muted(text string) string {
	return s.render(lipgloss.NewStyle().Foreground(colorMuted), text)
}

// Info renders an informational accent.
func (s Styler) Info(text string) string {
	return s.render(lipgloss.NewStyle().Foreground(colorPrimary), text)
}

// FormTheme is the huh theme: Charm with core's accents, or the colorless
// base theme when styling is off.
func (s Styler) FormTheme() huh.Theme {
	if !s.color {
		return huh.ThemeFunc(huh.ThemeBase)
	}
	return huh.ThemeFunc(func(isDark bool) *huh.Styles {
		st := huh.ThemeCharm(isDark)
		st.Focused.Title = st.Focused.Title.Foreground(colorAccent)
		st.Focused.SelectedPrefix = st.Focused.SelectedPrefix.Foreground(colorSuccess)
		st.Focused.SelectedOption = st.Focused.SelectedOption.Foreground(colorSuccess)
		st.Focused.FocusedButton = st.Focused.FocusedButton.Background(colorPrimary)
		return st
	})
}
