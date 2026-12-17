package main

import (
	"image/color"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/ansi"
	"github.com/lucasb-eyer/go-colorful"
)

//go:generate go -C ../golem run ./internal/palette/gen

// theme is what the terminal can show: its colour depth, its background and
// whether it takes more than ASCII.
type theme struct {
	profile colorprofile.Profile
	dark    bool
	noColor bool // NO_COLOR is set
	ascii   bool // the locale is not UTF-8
}

// newTheme reads the terminal's environment. The colour profile and the
// background are corrected once the terminal reports them.
func newTheme(lookup func(string) (string, bool)) theme {
	_, noColor := lookup("NO_COLOR")
	return theme{profile: colorprofile.TrueColor, dark: true, noColor: noColor, ascii: !utf8Locale(lookup)}
}

// utf8Locale reads the locale the way the C library ranks its variables.
func utf8Locale(lookup func(string) (string, bool)) bool {
	for _, name := range []string{"LC_ALL", "LC_CTYPE", "LANG"} {
		if v, ok := lookup(name); ok && v != "" {
			v = strings.ReplaceAll(strings.ToLower(v), "-", "")
			return strings.Contains(v, "utf8")
		}
	}
	return false
}

// coloured reports whether any colour may be used.
func (t theme) coloured() bool { return !t.noColor && t.profile >= colorprofile.ANSI }

// pick returns the role's colour at the terminal's depth.
func (t theme) pick(r Role) color.Color {
	v := Roles[r]
	index := v.Light256
	ansi16 := v.Light16
	if t.dark {
		index, ansi16 = v.Dark256, v.Dark16
	}
	switch t.profile {
	case colorprofile.ANSI:
		return ansi.BasicColor(ansi16)
	case colorprofile.ANSI256:
		return lipgloss.ANSIColor(index)
	default:
		return r.Color(t.dark)
	}
}

func (t theme) pillText() color.Color {
	white := !t.dark
	switch {
	case t.profile == colorprofile.ANSI && white:
		return ansi.BrightWhite
	case t.profile == colorprofile.ANSI:
		return ansi.Black
	case t.profile == colorprofile.ANSI256 && white:
		return lipgloss.ANSIColor(231)
	case t.profile == colorprofile.ANSI256:
		return lipgloss.ANSIColor(16)
	default:
		return PillText(t.dark)
	}
}

// fg is text in a role.
func (t theme) fg(r Role) lipgloss.Style {
	s := lipgloss.NewStyle()
	if !t.coloured() {
		return s
	}
	s = s.Foreground(t.pick(r))
	if r == Warning && t.profile == colorprofile.ANSI {
		s = s.Bold(true)
	}
	return s
}

// selected adds to s the look of the selected row: the tint, reverse video in
// 16 colours, or bold without colour.
func (t theme) selected(s lipgloss.Style) lipgloss.Style {
	switch {
	case !t.coloured():
		return s.Bold(true)
	case t.profile == colorprofile.ANSI:
		return s.Reverse(true)
	default:
		return s.Background(t.pick(Tint))
	}
}

// pill is text on a filled badge, or in brackets without colour.
func (t theme) pill(r Role, text string) string {
	if !t.coloured() {
		return "[" + text + "]"
	}
	return lipgloss.NewStyle().Foreground(t.pillText()).Background(t.pick(r)).Render(text)
}

// title is bold text in a gradient from Brand to Accent. Below true colour it
// is solid Brand.
func (t theme) title(text string) string {
	bold := t.fg(Brand).Bold(true)
	if !t.coloured() || t.profile != colorprofile.TrueColor {
		return bold.Render(text)
	}
	from, _ := colorful.MakeColor(Brand.Color(t.dark))
	to, _ := colorful.MakeColor(Accent.Color(t.dark))
	runes := []rune(text)
	var b strings.Builder
	for i, r := range runes {
		step := float64(i) / float64(max(1, len(runes)-1))
		b.WriteString(bold.Foreground(lipgloss.Color(from.BlendLab(to, step).Clamped().Hex())).Render(string(r)))
	}
	return b.String()
}

// glyphs are every non-letter the screen draws, with an ASCII set for a
// locale without UTF-8.
type glyphs struct {
	enabled, disabled, broken, warn, available, stale, queued, marked string
	bar, update, arrow, sep, check, refresh, unknown, ellipsis        string
	activeLeft, activeRight                                           string
	topLeft, topRight, bottomLeft, bottomRight, horizontal, vertical  string
	spinner                                                           []string
}

var unicodeGlyphs = glyphs{
	enabled: "●", disabled: "○", broken: "✗", warn: "!", available: "◇", stale: "⚠", queued: "…",
	marked: "◆", bar: "▌", update: "↑", arrow: "→", sep: "·", check: "✓", refresh: "⟳", unknown: "–",
	ellipsis: "…", activeLeft: "▌", activeRight: "▐",
	topLeft: "╭", topRight: "╮", bottomLeft: "╰", bottomRight: "╯", horizontal: "─", vertical: "│",
	spinner: []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"},
}

var asciiGlyphs = glyphs{
	enabled: "*", disabled: "o", broken: "x", warn: "!", available: "+", stale: "!", queued: ".",
	marked: "#", bar: ">", update: "^", arrow: "->", sep: "-", check: "ok", refresh: "@", unknown: "-",
	ellipsis: "...", activeLeft: "[", activeRight: "]",
	topLeft: "+", topRight: "+", bottomLeft: "+", bottomRight: "+", horizontal: "-", vertical: "|",
	spinner: []string{"-", "\\", "|", "/"},
}

func (t theme) glyphs() glyphs {
	if t.ascii {
		return asciiGlyphs
	}
	return unicodeGlyphs
}
