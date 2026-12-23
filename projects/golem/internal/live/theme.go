package live

import (
	"fmt"
	"os"
	"strings"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/term"

	"github.com/duplicateguid/golem/projects/golem/internal/palette"
)

// defaultWidth is assumed when the terminal does not tell its size.
const defaultWidth = 80

// theme holds the styles for a dark or a light terminal.
type theme struct {
	brand, accent, info, success, danger, warning, muted, text, bold lipgloss.Style
}

func newTheme(dark bool) theme {
	fg := func(r palette.Role) lipgloss.Style {
		return lipgloss.NewStyle().Foreground(r.Color(dark))
	}
	return theme{
		brand:   fg(palette.Brand).Bold(true),
		accent:  fg(palette.Accent),
		info:    fg(palette.Info),
		success: fg(palette.Success),
		danger:  fg(palette.Danger),
		warning: fg(palette.Warning),
		muted:   fg(palette.Muted),
		text:    fg(palette.Text),
		bold:    fg(palette.Text).Bold(true),
	}
}

const spinnerFrames = "⠋⠙⠹⠸⠼⠴⠦⠧⠇⠏"

var spinnerRunes = []rune(spinnerFrames)

// glyph is the coloured mark of a status.
func (th theme) glyph(s Status, frame int) string {
	switch s {
	case Running:
		return th.info.Render(string(spinnerRunes[frame%len(spinnerRunes)]))
	case Done:
		return th.success.Render("✓")
	case Failed:
		return th.danger.Render("✗")
	case Skipped:
		return th.muted.Render("⊘")
	case Waiting:
		return th.muted.Render("○")
	default:
		return " "
	}
}

func (th theme) nameStyle(s Status) lipgloss.Style {
	switch s {
	case Running:
		return th.bold
	case Failed:
		return th.danger
	case Waiting, Skipped:
		return th.muted
	case Done:
		return th.text
	default:
		return th.text
	}
}

// formatDuration is short enough for a column: 0.4s, 12.3s, 4:05, 1:02:03.
func formatDuration(d time.Duration) string {
	if d < time.Minute {
		return fmt.Sprintf("%.1fs", d.Truncate(100*time.Millisecond).Seconds())
	}
	s := int(d.Seconds())
	if s < 3600 {
		return fmt.Sprintf("%d:%02d", s/60, s%60)
	}
	return fmt.Sprintf("%d:%02d:%02d", s/3600, s/60%60, s%60)
}

// plural is "1 image" or "3 images".
func plural(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

// pad fills s with spaces to width columns, cutting it when it is longer.
func pad(s string, width int) string {
	s = ansi.Truncate(s, width, "…")
	return s + strings.Repeat(" ", max(0, width-ansi.StringWidth(s)))
}

func terminalWidth() int {
	if w, _, err := term.GetSize(os.Stdout.Fd()); err == nil && w > 0 {
		return w
	}
	return defaultWidth
}
