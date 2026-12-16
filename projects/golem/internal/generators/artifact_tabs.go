// Package generators — artifact_tabs.go implements a tabbed bubbletea
// component for the container–artifact mapping step. It shows a horizontal
// tab bar of container names with left/right navigation, and a per-container
// multi-select list of project dependencies with up/down + space to toggle.
// Visited tabs display a green checkmark. After all tabs are visited the user
// can press enter for a summary tree view, then enter again to proceed.
package generators

import (
	"fmt"
	"sort"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

// ── ArtifactTabsModel ──────────────────────────────────────────────────────

// ArtifactTabsModel is a custom bubbletea sub-model for the tabbed
// container-to-project artifact mapping UI.
type ArtifactTabsModel struct {
	containers []string          // container directory names (tab labels)
	projects   []string          // project directory names (selectable items)
	selections map[string][]bool // per-container selection state indexed by project position
	visited    map[int]bool      // tabs the user has entered
	activeTab  int               // currently focused tab index
	cursor     int               // vertical cursor within the project list
	width      int               // available render width
}

// NewArtifactTabsModel creates the tabbed artifact mapping component.
func NewArtifactTabsModel(containers, projects []string, width int) ArtifactTabsModel {
	sel := make(map[string][]bool, len(containers))
	for _, c := range containers {
		sel[c] = make([]bool, len(projects))
	}
	visited := make(map[int]bool)
	// The first tab is immediately visible, so mark it visited.
	if len(containers) > 0 {
		visited[0] = true
	}
	return ArtifactTabsModel{
		containers: containers,
		projects:   projects,
		selections: sel,
		visited:    visited,
		width:      width,
	}
}

// Mapping converts the internal boolean selections into an ArtifactMapping.
func (m ArtifactTabsModel) Mapping() ArtifactMapping {
	mapping := make(ArtifactMapping, len(m.containers))
	for _, c := range m.containers {
		var selected []string
		for i, on := range m.selections[c] {
			if on {
				selected = append(selected, m.projects[i])
			}
		}
		if len(selected) > 0 {
			sort.Strings(selected)
			mapping[c] = selected
		}
	}
	return mapping
}

// allVisited returns true when every tab has been visited.
func (m ArtifactTabsModel) allVisited() bool {
	for i := range m.containers {
		if !m.visited[i] {
			return false
		}
	}
	return true
}

// ── tea.Model interface ────────────────────────────────────────────────────

func (m ArtifactTabsModel) Init() tea.Cmd { return nil }

func (m ArtifactTabsModel) Update(msg tea.Msg) (ArtifactTabsModel, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.KeyMsg:
		return m.updateEditor(msg)
	}
	return m, nil
}

func (m ArtifactTabsModel) updateEditor(msg tea.KeyMsg) (ArtifactTabsModel, tea.Cmd) {
	switch msg.String() {
	case "left", "shift+tab":
		if m.activeTab > 0 {
			m.activeTab--
			m.visited[m.activeTab] = true
			m.cursor = 0
		}
	case "right", "tab":
		if m.activeTab < len(m.containers)-1 {
			m.activeTab++
			m.visited[m.activeTab] = true
			m.cursor = 0
		}
	case "up":
		if m.cursor > 0 {
			m.cursor--
		}
	case "down":
		if len(m.projects) > 0 && m.cursor < len(m.projects)-1 {
			m.cursor++
		}
	case " ", "space":
		if len(m.projects) > 0 {
			c := m.containers[m.activeTab]
			m.selections[c][m.cursor] = !m.selections[c][m.cursor]
		}
	case "enter":
		if m.allVisited() {
			return m, func() tea.Msg { return formCompleteMsg{} }
		}
		return m, nil
	case "ctrl+c":
		return m, func() tea.Msg { return formCancelMsg{} }
	}
	return m, nil
}

// ── View ───────────────────────────────────────────────────────────────────

func (m ArtifactTabsModel) View() tea.View {
	return tea.NewView(m.viewContent())
}

// viewContent renders the model to a plain string.
func (m ArtifactTabsModel) viewContent() string {
	return m.viewEditor()
}

// innerWidth returns the usable text width inside a StylePanel box.
// StylePanel has Padding(1,2) → 4 cols + RoundedBorder → 2 cols = 6 total.
func (m ArtifactTabsModel) innerWidth() int {
	w := m.width - 6
	if w < 30 {
		w = 30
	}
	return w
}

func (m ArtifactTabsModel) viewEditor() string {
	var rows []string

	// ── Title ──────────────────────────────────────────────────────────
	rows = append(rows, StylePanelTitle.Render("Map Container Dependencies"))
	rows = append(rows,
		StyleSubText.Render("Select which project artifacts each container requires."))
	rows = append(rows, "")

	// ── Tab bar ────────────────────────────────────────────────────────
	rows = append(rows, m.renderTabBar())
	rows = append(rows, "")

	// ── Project list for active tab ────────────────────────────────────
	if len(m.projects) == 0 {
		rows = append(rows, StyleSkip.Render("  (no projects detected)"))
	} else {
		container := m.containers[m.activeTab]
		sel := m.selections[container]
		for i, proj := range m.projects {
			// Cursor indicator.
			var prefix string
			if i == m.cursor {
				prefix = StyleAccent.Render("  ▸ ")
			} else {
				prefix = "    "
			}

			// Checkbox + label — styled as separate segments to avoid ANSI nesting.
			if sel[i] {
				rows = append(rows,
					prefix+StyleSuccess.Render("✓  "+proj))
			} else {
				rows = append(rows,
					prefix+lipgloss.NewStyle().Foreground(ColorMuted).Render("○  ")+
						StyleInfo.Render(proj))
			}
		}
	}

	// ── Hint line ──────────────────────────────────────────────────────
	rows = append(rows, "")
	hints := "←→ switch container · ↑↓ navigate · space toggle"
	if m.allVisited() {
		hints += " · enter confirm"
	} else {
		unvisited := 0
		for i := range m.containers {
			if !m.visited[i] {
				unvisited++
			}
		}
		hints += fmt.Sprintf(" · visit %d more tab(s)", unvisited)
	}
	hints += " · q quit"
	rows = append(rows, StyleKeyHint.Render(hints))

	content := strings.Join(rows, "\n")
	style := StylePanel.
		BorderForeground(ColorSecondary).
		Width(m.width)
	return style.Render(content)
}

func (m ArtifactTabsModel) renderTabBar() string {
	inner := m.innerWidth()
	var tabs []string

	sepPlain := " │ "

	for i, name := range m.containers {
		// Build label and checkmark as separate pieces to avoid nesting
		// ANSI inside another lipgloss.Render call (which causes escape leaks).
		var tabStr string

		if i == m.activeTab {
			// Active tab: bold + accent + underline.
			tabStyle := lipgloss.NewStyle().
				Bold(true).
				Foreground(ColorAccent).
				Underline(true)
			tabStr = tabStyle.Render(name)
			if m.visited[i] {
				tabStr += " " + StyleSuccess.Render("✓")
			}
		} else if m.visited[i] {
			// Visited but not active: success color + checkmark.
			tabStr = lipgloss.NewStyle().Foreground(ColorSuccess).Render(name) +
				" " + StyleSuccess.Render("✓")
		} else {
			// Unvisited: muted.
			tabStr = lipgloss.NewStyle().Foreground(ColorMuted).Render(name)
		}

		tabs = append(tabs, tabStr)
	}

	line := strings.Join(tabs, lipgloss.NewStyle().Foreground(ColorMuted).Render(sepPlain))

	// If the tab bar is wider than the panel, truncate gracefully.
	if lipgloss.Width(line) > inner {
		// Show only the active tab with prev/next indicators.
		var parts []string
		if m.activeTab > 0 {
			parts = append(parts, lipgloss.NewStyle().Foreground(ColorMuted).Render("◂ "))
		}
		parts = append(parts, tabs[m.activeTab])
		if m.activeTab < len(m.containers)-1 {
			parts = append(parts, lipgloss.NewStyle().Foreground(ColorMuted).Render(" ▸"))
		}
		cnt := fmt.Sprintf("  %d/%d", m.activeTab+1, len(m.containers))
		parts = append(parts, lipgloss.NewStyle().Foreground(ColorMuted).Render(cnt))
		line = strings.Join(parts, "")
	}

	return line
}
