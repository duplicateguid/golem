package palette

import (
	"image/color"

	"charm.land/lipgloss/v2"
)

// Role is what a colour means. Colour is chosen by role, never by hue.
type Role int

// The nine semantic roles, the three neutral ones and the selection tint.
const (
	Brand Role = iota
	Accent
	Info
	Success
	Update
	Warning
	Danger
	Required
	Muted
	Text
	SubText
	Surface
	Tint
)

// Value is one role for a dark and for a light terminal: in true colour, in
// the 256-colour palette and in the 16 ANSI colours.
type Value struct {
	Dark, Light       string
	Dark256, Light256 uint8
	Dark16, Light16   uint8
}

// Roles holds the value of every role.
var Roles = map[Role]Value{
	Brand:    {Dark: "#9D90FF", Light: "#5A46E0", Dark256: 141, Light256: 62, Dark16: 13, Light16: 5},
	Accent:   {Dark: "#FF6AC1", Light: "#B5207A", Dark256: 205, Light256: 126, Dark16: 13, Light16: 5},
	Info:     {Dark: "#4FC3F7", Light: "#056896", Dark256: 75, Light256: 24, Dark16: 14, Light16: 6},
	Success:  {Dark: "#5EEA8F", Light: "#0D7034", Dark256: 78, Light256: 22, Dark16: 10, Light16: 2},
	Update:   {Dark: "#FFC857", Light: "#875400", Dark256: 221, Light256: 94, Dark16: 11, Light16: 3},
	Warning:  {Dark: "#FF9F5A", Light: "#9C4506", Dark256: 215, Light256: 130, Dark16: 11, Light16: 3},
	Danger:   {Dark: "#FF7089", Light: "#C21E3A", Dark256: 204, Light256: 125, Dark16: 9, Light16: 1},
	Required: {Dark: "#C49BFF", Light: "#7A3FD1", Dark256: 177, Light256: 98, Dark16: 13, Light16: 5},
	Muted:    {Dark: "#9EA3B6", Light: "#5C6070", Dark256: 248, Light256: 241, Dark16: 7, Light16: 8},
	Text:     {Dark: "#E4E6F0", Light: "#1B1C26", Dark256: 254, Light256: 234, Dark16: 15, Light16: 0},
	SubText:  {Dark: "#B8BCCC", Light: "#3F4352", Dark256: 250, Light256: 238, Dark16: 7, Light16: 8},
	Surface:  {Dark: "#1A1B26", Light: "#FFFFFF", Dark256: 234, Light256: 231, Dark16: 0, Light16: 15},
	Tint:     {Dark: "#32304D", Light: "#EBE9FB", Dark256: 237, Light256: 255, Dark16: 0, Light16: 7},
}

// Color is the true colour of r on a dark or a light background.
func (r Role) Color(isDark bool) color.Color {
	v := Roles[r]
	if isDark {
		return lipgloss.Color(v.Dark)
	}
	return lipgloss.Color(v.Light)
}

// PillText is the text colour on a pill filled with a role.
func PillText(isDark bool) color.Color {
	if isDark {
		return lipgloss.Color("#000000")
	}
	return lipgloss.Color("#FFFFFF")
}
