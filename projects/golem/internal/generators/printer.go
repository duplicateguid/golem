// Package generators provides the init wizard's modular file generators.
// printer.go contains styled terminal output helpers used by the wizard
// instead of charmbracelet/log, so that default output is clean (no timestamps).
package generators

import (
	"fmt"
	"io"
	"math"
	"os"
	"strings"
	"sync"

	"charm.land/lipgloss/v2"
)

// ── Output sink ────────────────────────────────────────────────────────────
// All printer functions write through the output sink so that the bubbletea
// progress model can capture and display output transiently.

// output is the destination for all printer output. Defaults to os.Stdout.
//
// It is guarded by outputMu because the sink is package-global while the
// functions that redirect it are not confined to a single goroutine: RenderPlan
// silences the sink for the duration of a pure render, and parallel callers
// (t.Parallel tests, and any concurrent render) would otherwise read and write
// this variable at the same time. That is a data race the race detector
// reports, not merely a theoretical one.
var (
	outputMu sync.RWMutex
	output   io.Writer = os.Stdout
)

// sink returns the current output destination under a read lock. Every printer
// write goes through it so no write observes a torn or concurrently-replaced
// sink.
func sink() io.Writer {
	outputMu.RLock()
	defer outputMu.RUnlock()
	return output
}

// SetOutput redirects printer output to the given writer.
func SetOutput(w io.Writer) {
	outputMu.Lock()
	defer outputMu.Unlock()
	output = w
}

// ResetOutput restores printer output to os.Stdout.
func ResetOutput() {
	outputMu.Lock()
	defer outputMu.Unlock()
	output = os.Stdout
}

// SilenceOutput discards printer output and returns a function that restores
// the sink that was installed when it was called. It restores the *previous*
// sink rather than os.Stdout, so silencing nested inside another redirect (the
// progress spinner, or the wizard's capture buffer) hands that redirect back
// intact instead of clobbering it with stdout.
//
// It exists so read-only APIs can guarantee they emit nothing: the printer is a
// human-facing terminal sink on os.Stdout, and a stray line from a pure render
// corrupts any caller whose stdout is machine-read.
func SilenceOutput() func() {
	outputMu.Lock()
	prev := output
	output = io.Discard
	outputMu.Unlock()
	return func() {
		outputMu.Lock()
		defer outputMu.Unlock()
		output = prev
	}
}

// write is the internal shorthand for writing to the sink.
func write(s string) { _, _ = fmt.Fprint(sink(), s) }

// writeln is the internal shorthand for writing a line to the sink.
func writeln(s string) { _, _ = fmt.Fprintln(sink(), s) }

// ── Section header ─────────────────────────────────────────────────────────

// PrintHeader prints a styled section header with a decorative line.
func PrintHeader(name string) {
	// Build "─── Name ──────────────────────"  (total width ~50)
	prefix := "─── "
	suffix := " "
	// Use lipgloss.Width for accurate visible-character measurement.
	visibleLen := lipgloss.Width(prefix) + lipgloss.Width(name) + lipgloss.Width(suffix)
	pad := 50 - visibleLen
	if pad < 3 {
		pad = 3
	}
	line := prefix + name + suffix + strings.Repeat("─", pad)
	writeln("")
	writeln(StyleHeader.Render(line))
}

// ── Status lines ───────────────────────────────────────────────────────────

// PrintStatus prints a green check-prefixed success message.
func PrintStatus(msg string) {
	sym := StyleSuccess.Render("  ✓ ")
	writeln(sym + StyleInfo.Render(msg))
}

// PrintSkip prints a dimmed skip message.
func PrintSkip(msg string) {
	sym := StyleSkip.Render("  ⊘ ")
	writeln(sym + StyleSkip.Render(msg))
}

// PrintWarn prints an amber warning message.
func PrintWarn(msg string) {
	sym := StyleWarn.Render("  ⚠ ")
	writeln(sym + StyleWarn.Render(msg))
}

// PrintInfo prints a general informational line.
func PrintInfo(msg string) {
	writeln(StyleInfo.Render("  " + msg))
}

// ── Banners ────────────────────────────────────────────────────────────────

// golemBanner is the giant retro block-letter ASCII art for GOLEM.
const golemBanner = ` ██████╗  ██████╗ ██╗     ███████╗███╗   ███╗
██╔════╝ ██╔═══██╗██║     ██╔════╝████╗ ████║
██║  ███╗██║   ██║██║     █████╗  ██╔████╔██║
██║   ██║██║   ██║██║     ██╔══╝  ██║╚██╔╝██║
╚██████╔╝╚██████╔╝███████╗███████╗██║ ╚═╝ ██║
 ╚═════╝  ╚═════╝ ╚══════╝╚══════╝╚═╝     ╚═╝`

// gradientStops defines the color stops for the Tokyo Night angled gradient.
var gradientStops = [][3]uint8{
	{0x7a, 0xa2, 0xf7}, // soft blue
	{0x7d, 0xcf, 0xff}, // sky cyan
	{0xbb, 0x9a, 0xf7}, // muted purple
	{0x9e, 0xce, 0x6a}, // soft green
	{0x7a, 0xa2, 0xf7}, // soft blue (wrap)
}

// lerpRGB linearly interpolates between two RGB colors.
func lerpRGB(a, b [3]uint8, t float64) [3]uint8 {
	return [3]uint8{
		uint8(float64(a[0]) + t*(float64(b[0])-float64(a[0]))),
		uint8(float64(a[1]) + t*(float64(b[1])-float64(a[1]))),
		uint8(float64(a[2]) + t*(float64(b[2])-float64(a[2]))),
	}
}

// rgbToHex converts an RGB triplet to a hex color string.
func rgbToHex(c [3]uint8) string {
	return fmt.Sprintf("#%02x%02x%02x", c[0], c[1], c[2])
}

// sampleGradient returns the interpolated color at position t ∈ [0,1]
// across the gradient stops.
func sampleGradient(t float64) [3]uint8 {
	if t <= 0 {
		return gradientStops[0]
	}
	if t >= 1 {
		return gradientStops[len(gradientStops)-1]
	}
	scaled := t * float64(len(gradientStops)-1)
	idx := int(scaled)
	frac := scaled - float64(idx)
	if idx >= len(gradientStops)-1 {
		return gradientStops[len(gradientStops)-1]
	}
	return lerpRGB(gradientStops[idx], gradientStops[idx+1], frac)
}

// gradientAxis holds precomputed projection parameters for an angled gradient.
type gradientAxis struct {
	cosA, sinA float64
	minProj    float64
	projRange  float64
}

// newGradientAxis computes the projection axis for the given angle and text grid.
func newGradientAxis(lines []string, angleDeg float64) gradientAxis {
	rad := angleDeg * math.Pi / 180.0
	g := gradientAxis{cosA: math.Cos(rad), sinA: math.Sin(rad)}

	g.minProj = math.MaxFloat64
	maxProj := -math.MaxFloat64
	for r, line := range lines {
		for c := range []rune(line) {
			p := float64(r)*g.cosA + float64(c)*g.sinA
			if p < g.minProj {
				g.minProj = p
			}
			if p > maxProj {
				maxProj = p
			}
		}
	}
	g.projRange = maxProj - g.minProj
	if g.projRange == 0 {
		g.projRange = 1
	}
	return g
}

// colorAt returns the gradient-interpolated hex color for position (row, col).
func (g gradientAxis) colorAt(row, col int) string {
	p := float64(row)*g.cosA + float64(col)*g.sinA
	t := (p - g.minProj) / g.projRange
	return rgbToHex(sampleGradient(t))
}

// renderGradientText applies a smooth angled gradient to ASCII art text.
// The angle is in degrees; ~30° gives a gentle diagonal sweep.
func renderGradientText(text string, angleDeg float64) string {
	lines := strings.Split(strings.Trim(text, "\n"), "\n")
	axis := newGradientAxis(lines, angleDeg)

	var result []string
	for r, line := range lines {
		var sb strings.Builder
		for c, ch := range []rune(line) {
			if ch == ' ' {
				sb.WriteRune(' ')
				continue
			}
			styled := lipgloss.NewStyle().
				Bold(true).
				Foreground(lipgloss.Color(axis.colorAt(r, c))).
				Render(string(ch))
			sb.WriteString(styled)
		}
		result = append(result, sb.String())
	}
	return strings.Join(result, "\n")
}

// RenderWelcomeSummary returns the welcome banner and workspace summary as a string.
func RenderWelcomeSummary(ctx *WizardContext, width int) string {
	// Render the giant GOLEM banner with a smooth angled gradient.
	artBlock := renderGradientText(golemBanner, 30.0)

	// Subtitle beneath the banner.
	subtitle := StyleSubText.Render("  Project Initializer")

	var sections []string
	sections = append(sections, artBlock, subtitle, "")

	content := strings.Join(sections, "\n")
	if width <= 0 {
		width = GetPanelWidth()
	}
	style := StylePanel.
		BorderForeground(ColorSecondary).
		Width(width)
	return style.Render(content)
}

// PrintWelcomeSummary renders a single combined panel containing the welcome
// banner and the workspace summary with items listed on separate lines.
func PrintWelcomeSummary(ctx *WizardContext) {
	writeln(RenderWelcomeSummary(ctx, 0))
	writeln("")
}

// PrintComplete renders the completion banner with a summary.
func PrintComplete() {
	writeln("")
	title := StyleSuccess.Bold(true).Render("✦  Initialization Complete")
	hint := StyleSubText.Render("  Review the generated files and customize as needed.")
	content := title + "\n" + hint

	style := StylePanel.
		BorderForeground(ColorSuccess).
		Width(GetPanelWidth())
	panel := style.Render(content)

	writeln(panel)
}

// RenderCompleteSummary returns the completion summary panel as a string.
func RenderCompleteSummary(generated int, filesCreated int, skippedNames []string, width int) string {
	title := StyleSuccess.Bold(true).Render("✦  Initialization Complete")

	statsLine := StyleInfo.Render(fmt.Sprintf("  Generated:  %d generators, %d files", generated, filesCreated))

	var skippedLine string
	if len(skippedNames) > 0 {
		skippedLine = StyleSkip.Render(fmt.Sprintf("  Skipped:    %s", strings.Join(skippedNames, ", ")))
	}

	hint := StyleSubText.Render("\n  Next: review generated files and commit.")

	content := title + "\n" + statsLine
	if skippedLine != "" {
		content += "\n" + skippedLine
	}
	content += hint

	if width <= 0 {
		width = GetPanelWidth()
	}
	style := StylePanel.
		BorderForeground(ColorSuccess).
		Width(width)
	return style.Render(content)
}

// PrintCompleteSummary renders the completion banner with generated/skipped counts.
func PrintCompleteSummary(generated int, filesCreated int, skippedNames []string) {
	writeln("")
	writeln(RenderCompleteSummary(generated, filesCreated, skippedNames, 0))
}

// ── Detection / status display ─────────────────────────────────────────────

// StyleMuted returns a muted style (function to parallel StyleInfo etc.).
func StyleMuted() lipgloss.Style {
	return StyleSkip
}

// statusCategory groups generators under a themed heading.
type statusCategory struct {
	Title string
	Names []string
}

// statusCategories defines the fixed grouping and order of generators.
var statusCategories = []statusCategory{
	{"CI/CD Workflows", []string{
		"CI Orchestrator",
		"Build Projects",
		"Build Containers",
		"Build Helm Charts",
		"GitHub Pages Workflow",
	}},
	{"Build Infrastructure", []string{
		"Taskfile Generation",
		".gitignore Updates",
	}},
	{"Documentation", []string{
		"Documentation",
	}},
}

// statusDetectionContext returns a human-readable line describing what was
// detected for the given generator, or "" if nothing relevant.
func statusDetectionContext(name string, ctx *WizardContext) string {
	switch name {
	case "Build Containers":
		if len(ctx.Containers) > 0 {
			return "Detected containers: " + strings.Join(ctx.Containers, ", ")
		}
	case "Build Helm Charts":
		if len(ctx.Charts) > 0 {
			return "Detected charts: " + strings.Join(ctx.Charts, ", ")
		}
	case "Build Projects":
		if len(ctx.Projects) > 0 {
			return "Detected projects: " + strings.Join(ctx.Projects, ", ")
		}
	case "Documentation":
		if ctx.HasDocs {
			return "Detected: docs/"
		}
	}
	return ""
}

// RenderStatusTable returns the status panel with grouped categories,
// descriptions, detection context, and dependency relationships.
func RenderStatusTable(applicableSet map[string]bool, existing map[string]bool,
	genByName map[string]Generator, ctx *WizardContext, width int) string {

	if width <= 0 {
		width = GetPanelWidth()
	}

	// Available width for text inside the panel (subtract border + padding).
	// StylePanel has Padding(1, 2) = 2 cols each side, DoubleBorder = 1 col each side.
	innerWidth := width - 6
	if innerWidth < 30 {
		innerWidth = 30
	}
	// Detail indent is 7 spaces ("       "), so wrappable width is reduced.
	detailWrap := innerWidth - 7
	if detailWrap < 20 {
		detailWrap = 20
	}

	detailStyle := lipgloss.NewStyle().Foreground(ColorDetail)

	title := StylePanelTitle.Render("Status")
	var sections []string
	sections = append(sections, title)

	for _, cat := range statusCategories {
		// Category heading.
		catHeader := StyleAccent.Bold(true).Render("  " + cat.Title)
		var catLines []string
		catLines = append(catLines, "", catHeader)

		for j, name := range cat.Names {
			gen, ok := genByName[name]
			if !ok {
				continue
			}

			// Determine status.
			var icon, status string
			var iconStyle, statusStyle lipgloss.Style

			if !applicableSet[name] {
				icon = "⊘"
				status = "not applicable"
				iconStyle = lipgloss.NewStyle().Foreground(ColorMuted)
				statusStyle = lipgloss.NewStyle().Foreground(ColorMuted)
			} else if existing[name] {
				icon = "✓"
				status = "exists"
				iconStyle = lipgloss.NewStyle().Foreground(ColorSuccess)
				statusStyle = lipgloss.NewStyle().Foreground(ColorSuccess)
			} else {
				icon = "✗"
				status = "missing"
				iconStyle = lipgloss.NewStyle().Foreground(ColorError)
				statusStyle = lipgloss.NewStyle().Foreground(ColorError)
			}

			// Main line: icon + name + status.
			nameStyle := StyleInfo
			if !applicableSet[name] {
				nameStyle = lipgloss.NewStyle().Foreground(ColorMuted)
			}
			line := "    " + iconStyle.Render(icon) + "  " + nameStyle.Render(name) +
				"  " + statusStyle.Render(status)
			catLines = append(catLines, line)

			// Description — word-wrapped with consistent indent, dim color.
			desc := gen.Description()
			if desc != "" {
				for _, wl := range wordWrap(desc, detailWrap) {
					catLines = append(catLines, detailStyle.Render("       "+wl))
				}
			}

			// Detection context (only for applicable generators).
			if applicableSet[name] {
				if det := statusDetectionContext(name, ctx); det != "" {
					for _, wl := range wordWrap(det, detailWrap) {
						catLines = append(catLines, detailStyle.Render("       "+wl))
					}
				}
			}

			// Dependencies (only for applicable generators).
			if applicableSet[name] {
				if deps := gen.Requires(); len(deps) > 0 {
					depLine := "→ requires " + strings.Join(deps, ", ")
					catLines = append(catLines, detailStyle.Render("       "+depLine))
				}
			}

			// Blank line between generators (except after the last in a category).
			if j < len(cat.Names)-1 {
				catLines = append(catLines, "")
			}
		}

		sections = append(sections, strings.Join(catLines, "\n"))
	}

	content := strings.Join(sections, "\n")
	style := StylePanel.
		BorderForeground(ColorMuted).
		Width(width)
	return style.Render(content)
}

// PrintStatusTable prints the combined status table for all generators
// inside a bordered panel with grouped categories.
func PrintStatusTable(applicableSet map[string]bool, existing map[string]bool,
	genByName map[string]Generator, ctx *WizardContext) {
	s := RenderStatusTable(applicableSet, existing, genByName, ctx, 0)
	if s != "" {
		writeln(s)
		writeln("")
	}
}

// ── Existing status (legacy, kept for per-generator use) ───────────────────

// PrintExistingStatus prints a check/cross status line for a generator.
func PrintExistingStatus(name string, exists bool) {
	if exists {
		sym := StyleSuccess.Render("  ✓ ")
		writeln(sym + StyleInfo.Render(name))
	} else {
		sym := StyleError.Render("  ✗ ")
		writeln(sym + StyleInfo.Render(name))
	}
}

// ── Dependency notes ───────────────────────────────────────────────────────

// PrintDependencyNote explains why a generator was auto-included.
func PrintDependencyNote(name, requiredBy string) {
	sym := StyleAccent.Render("  ↳ ")
	writeln(sym + StyleInfo.Render(fmt.Sprintf("%s (required by %s)", name, requiredBy)))
}

// ── Step progress ──────────────────────────────────────────────────────────

// PrintStepIndicator renders a step progress line: [1/5] Generator Name
func PrintStepIndicator(current, total int, name string) {
	counter := StyleAccent.Render(fmt.Sprintf("[%d/%d]", current, total))
	label := StyleHeader.Render(name)
	write(fmt.Sprintf("\n%s %s\n", counter, label))
}

// ── Generator summary (non-interactive) ────────────────────────────────────

// GeneratorSummaryItem describes one generator for the summary display.
type GeneratorSummaryItem struct {
	Name        string
	Description string // 1-2 sentence explanation
	Selected    bool
	DepNote     string // e.g. "required by Docker Build Workflow", or ""
	Reason      string // e.g. "not applicable", "skipped", or ""
}

// RenderGeneratorSummary returns the generator summary panel as a string.
func RenderGeneratorSummary(items []GeneratorSummaryItem, width int) string {
	title := StylePanelTitle.Render("Initializing the following for you")

	if width <= 0 {
		width = GetPanelWidth()
	}
	descWidth := width - 10
	if descWidth < 30 {
		descWidth = 30
	}

	var rows []string
	rows = append(rows, title)
	rows = append(rows, "") // blank line after title

	for _, item := range items {
		if item.Selected {
			sym := StyleSuccess.Render("  ▸ ")
			label := StyleHeader.Render(item.Name)
			line := sym + label
			if item.DepNote != "" {
				line += "  " + StyleSubText.Render(item.DepNote)
			}
			rows = append(rows, line)
			if item.Description != "" {
				for _, dl := range strings.Split(item.Description, "\n") {
					for _, wl := range wordWrap(dl, descWidth) {
						rows = append(rows, StyleSubText.Render("      "+wl))
					}
				}
			}
		} else {
			sym := StyleSkip.Render("  ⊘ ")
			label := StyleSkip.Render(item.Name)
			line := sym + label
			if item.Reason != "" {
				line += "  " + StyleSkip.Render(item.Reason)
			}
			rows = append(rows, line)
			if item.Description != "" {
				for _, dl := range strings.Split(item.Description, "\n") {
					for _, wl := range wordWrap(dl, descWidth) {
						rows = append(rows, StyleSkip.Render("      "+wl))
					}
				}
			}
		}
	}

	content := strings.Join(rows, "\n")
	style := StylePanel.
		BorderForeground(ColorMuted).
		Width(width)
	return style.Render(content)
}

// PrintGeneratorSummary renders a non-interactive panel listing which
// generators will run (▸) and which are skipped/not-applicable (⊘).
func PrintGeneratorSummary(items []GeneratorSummaryItem) {
	writeln("")
	writeln(RenderGeneratorSummary(items, 0))
}

// ── Artifact mapping progress ──────────────────────────────────────────────

// PrintArtifactProgress renders a progress line for artifact mapping,
// overwriting the previous line in-place:
// "Artifact mapping (1/3 containers)"
func PrintArtifactProgress(current, total int) {
	counter := StyleAccent.Render(fmt.Sprintf("(%d/%d containers)", current, total))
	label := StyleInfo.Render("  Artifact mapping ")
	if current > 1 {
		// Overwrite the previous progress line.
		_, _ = fmt.Fprint(os.Stderr, "\033[A\033[2K\r")
	}
	_, _ = fmt.Fprintf(os.Stderr, "%s%s\n", label, counter)
}

// ── Helpers ────────────────────────────────────────────────────────────────

// wordWrap splits text into lines no wider than maxWidth, breaking at word
// boundaries. If a single word exceeds maxWidth it is kept intact on its own line.
func wordWrap(text string, maxWidth int) []string {
	if maxWidth <= 0 {
		return []string{text}
	}
	words := strings.Fields(text)
	if len(words) == 0 {
		return []string{""}
	}

	var lines []string
	current := words[0]
	for _, w := range words[1:] {
		if len(current)+1+len(w) > maxWidth {
			lines = append(lines, current)
			current = w
		} else {
			current += " " + w
		}
	}
	lines = append(lines, current)
	return lines
}
