// Package ui holds the plugin's lipgloss styling, switched off under NO_COLOR,
// TERM=dumb or a non-terminal output.
package ui

import (
	"charm.land/huh/v2"
	"charm.land/lipgloss/v2"
)

var (
	colorAccent  = lipgloss.Color("#7dcfff")
	colorSuccess = lipgloss.Color("#9ece6a")
	colorWarning = lipgloss.Color("#e0af68")
	colorMuted   = lipgloss.Color("#565f89")
)

// Styler renders text, plainly when color is off.
type Styler struct{ color bool }

// NewStyler returns a styler; color is on only when every condition allows.
func NewStyler(getenv func(string) string, terminal bool) Styler {
	return Styler{color: terminal && getenv("NO_COLOR") == "" && getenv("TERM") != "dumb"}
}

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

// OK renders success.
func (s Styler) OK(text string) string {
	return s.render(lipgloss.NewStyle().Foreground(colorSuccess), text)
}

// Warn renders a warning.
func (s Styler) Warn(text string) string {
	return s.render(lipgloss.NewStyle().Foreground(colorWarning), text)
}

// Muted renders secondary text.
func (s Styler) Muted(text string) string {
	return s.render(lipgloss.NewStyle().Foreground(colorMuted), text)
}

// FormTheme is the huh theme, colorless when styling is off.
func (s Styler) FormTheme() huh.Theme {
	if !s.color {
		return huh.ThemeFunc(huh.ThemeBase)
	}
	return huh.ThemeFunc(huh.ThemeDracula)
}
