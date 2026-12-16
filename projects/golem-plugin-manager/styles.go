package main

import (
	"image/color"
	"os"

	"charm.land/lipgloss/v2"
)

// lightDark picks a colour for the terminal's detected background.
var lightDark = lipgloss.LightDark(lipgloss.HasDarkBackground(os.Stdin, os.Stdout))

func adaptive(light, dark string) color.Color {
	return lightDark(lipgloss.Color(light), lipgloss.Color(dark))
}

// Color palette constants shared across styles.
const (
	colorWhite         = "#FFFFFF"
	colorDarkGray      = "#666666"
	colorLightGray     = "#999999"
	colorPurple        = "#5A56E0"
	colorLavender      = "#7B6FFF"
	colorBlack         = "#000000"
	colorGreen         = "#00AA00"
	colorBrightGreen   = "#00FF00"
	colorAmber         = "#AA8800"
	colorYellow        = "#FFCC00"
	colorMidGray       = "#333333"
	colorSilver        = "#CCCCCC"
	colorRed           = "#CC0000"
	colorBrightRed     = "#FF4444"
	colorOrange        = "#AA6600"
	colorBrightOrange  = "#FFAA00"
	colorCharcoal      = "#1A1A1A"
	colorPaleGray      = "#DDDDDD"
	colorMutedPurple   = "#7A77C0"
	colorLightLavender = "#9B8FEF"
)

var (
	// Title bar style.
	titleStyle = lipgloss.NewStyle().
			Bold(true).
			Foreground(adaptive(colorWhite, colorWhite)).
			Background(adaptive(colorPurple, colorLavender)).
			Padding(0, 1)

	// Status/info line.
	statusStyle = lipgloss.NewStyle().
			Foreground(adaptive(colorDarkGray, colorLightGray))

	// Installed + enabled icon.
	enabledIcon = lipgloss.NewStyle().
			Foreground(adaptive(colorGreen, colorBrightGreen)).
			Render("●")

	// Installed + disabled icon.
	disabledIcon = lipgloss.NewStyle().
			Foreground(adaptive(colorAmber, colorYellow)).
			Render("○")

	// Available (not installed) icon.
	availableIcon = lipgloss.NewStyle().
			Foreground(adaptive(colorLightGray, colorDarkGray)).
			Render("◇")

	// Success action messages.
	successStyle = lipgloss.NewStyle().
			Foreground(adaptive(colorGreen, colorBrightGreen))

	// Error action messages.
	errorStyle = lipgloss.NewStyle().
			Foreground(adaptive(colorRed, colorBrightRed))

	// Confirmation prompt.
	confirmStyle = lipgloss.NewStyle().
			Bold(true).
			Foreground(adaptive(colorBlack, colorWhite)).
			Background(adaptive(colorYellow, colorAmber)).
			Padding(0, 1)

	// Help text.
	helpStyle = lipgloss.NewStyle().
			Foreground(adaptive(colorLightGray, colorDarkGray))

	// Warning text.
	warningStyle = lipgloss.NewStyle().
			Foreground(adaptive(colorOrange, colorBrightOrange))

	// Detail view header.
	detailHeaderStyle = lipgloss.NewStyle().
				Bold(true).
				Foreground(adaptive(colorPurple, colorLavender)).
				MarginBottom(1)

	// Detail view label.
	detailLabelStyle = lipgloss.NewStyle().
				Bold(true).
				Foreground(adaptive(colorMidGray, colorSilver)).
				Width(12)

	// Detail view value.
	detailValueStyle = lipgloss.NewStyle().
				Foreground(adaptive(colorDarkGray, colorLightGray))
)

// pluginIcon returns the status icon for a plugin item.
func pluginIcon(item PluginItem) string {
	if !item.Installed {
		return availableIcon
	}
	if item.Enabled {
		return enabledIcon
	}
	return disabledIcon
}
