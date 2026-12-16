package main

import (
	"fmt"
	"io"
	"strings"

	"charm.land/bubbles/v2/list"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

// pluginDelegate renders plugin items with status icons.
type pluginDelegate struct {
	base list.DefaultDelegate
}

func newItemDelegate() pluginDelegate {
	return pluginDelegate{base: list.NewDefaultDelegate()}
}

// Height returns the item height.
func (d pluginDelegate) Height() int { return d.base.Height() }

// Spacing returns the spacing between items.
func (d pluginDelegate) Spacing() int { return d.base.Spacing() }

// Update handles delegate messages.
func (d pluginDelegate) Update(_ tea.Msg, _ *list.Model) tea.Cmd { return nil }

// Render renders a single list item with status icon.
func (d pluginDelegate) Render(w io.Writer, m list.Model, index int, item list.Item) {
	pi, ok := item.(PluginItem)
	if !ok {
		return
	}

	selected := index == m.Index()
	icon := pluginIcon(pi)

	title := fmt.Sprintf("%s %s", icon, pi.Name)
	desc := pi.Description()

	titleStyle := d.normalTitleStyle()
	descStyle := d.normalDescStyle()
	if selected {
		titleStyle = d.selectedTitleStyle()
		descStyle = d.selectedDescStyle()
	}

	content := fmt.Sprintf("%s\n%s", titleStyle.Render(title), descStyle.Render(desc))

	// Truncate to width
	maxWidth := m.Width()
	for _, line := range strings.Split(content, "\n") {
		truncated := lipgloss.NewStyle().MaxWidth(maxWidth).Render(line)
		_, _ = fmt.Fprintln(w, truncated)
	}
}

func (d pluginDelegate) normalTitleStyle() lipgloss.Style {
	return lipgloss.NewStyle().
		Foreground(adaptive(colorCharcoal, colorPaleGray))
}

func (d pluginDelegate) normalDescStyle() lipgloss.Style {
	return lipgloss.NewStyle().
		Foreground(adaptive(colorDarkGray, colorLightGray))
}

func (d pluginDelegate) selectedTitleStyle() lipgloss.Style {
	return lipgloss.NewStyle().
		Foreground(adaptive(colorPurple, colorLavender)).
		Bold(true).
		PaddingLeft(1).
		BorderLeft(true).
		BorderStyle(lipgloss.ThickBorder()).
		BorderLeftForeground(adaptive(colorPurple, colorLavender))
}

func (d pluginDelegate) selectedDescStyle() lipgloss.Style {
	return lipgloss.NewStyle().
		Foreground(adaptive(colorMutedPurple, colorLightLavender)).
		PaddingLeft(1).
		BorderLeft(true).
		BorderStyle(lipgloss.ThickBorder()).
		BorderLeftForeground(adaptive(colorPurple, colorLavender))
}
