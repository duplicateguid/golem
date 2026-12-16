package main

import (
	"fmt"
	"os/exec"
	"strings"

	"charm.land/bubbles/v2/list"
	tea "charm.land/bubbletea/v2"
)

const msgNotInstalled = "⚠ %s is not installed"

// Messages

type pluginsLoadedMsg struct {
	items []PluginItem
	err   error
}

type actionCompleteMsg struct {
	action string
	plugin string
	output string
	err    error
}

// Model

type model struct {
	list          list.Model
	loading       bool
	statusMsg     string // transient action feedback
	err           error
	width         int
	height        int
	confirming    bool
	confirmAction string
	confirmPlugin string
	showDetail    bool
	detailPlugin  PluginItem
}

func newModel() model {
	l := list.New(nil, newItemDelegate(), 0, 0)
	l.Title = "Golem Plugin Manager"
	l.SetShowStatusBar(true)
	l.SetFilteringEnabled(true)
	l.Styles.Title = titleStyle

	return model{
		list:    l,
		loading: true,
	}
}

// Init starts the installed plugins fetch.
func (m model) Init() tea.Cmd {
	return fetchAllCmd()
}

func fetchAllCmd() tea.Cmd {
	return func() tea.Msg {
		// Currently loads only installed plugins. Registry integration
		// for discovering available plugins is planned for a future release.
		installed, err := FetchInstalled()
		if err != nil {
			return pluginsLoadedMsg{err: err}
		}
		items := MergeState(installed)
		return pluginsLoadedMsg{items: items}
	}
}

// Update dispatches messages to helpers.
func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		return m.handleWindowSize(msg)
	case pluginsLoadedMsg:
		return m.handlePluginsLoaded(msg)
	case actionCompleteMsg:
		return m.handleActionComplete(msg)
	case tea.KeyPressMsg:
		return m.handleKeyMsg(msg)
	default:
		return m.updateList(msg)
	}
}

func (m model) handleWindowSize(msg tea.WindowSizeMsg) (model, tea.Cmd) {
	m.width = msg.Width
	m.height = msg.Height
	m.list.SetSize(msg.Width, msg.Height-2)
	return m, nil
}

func (m model) handlePluginsLoaded(msg pluginsLoadedMsg) (model, tea.Cmd) {
	m.loading = false
	if msg.err != nil {
		m.err = msg.err
		return m, nil
	}
	items := make([]list.Item, len(msg.items))
	for i, p := range msg.items {
		items[i] = p
	}
	m.list.SetItems(items)
	return m, nil
}

func (m model) handleActionComplete(msg actionCompleteMsg) (model, tea.Cmd) {
	m.loading = false
	if msg.err != nil {
		errDetail := strings.TrimSpace(msg.output)
		if errDetail == "" {
			errDetail = msg.err.Error()
		}
		m.statusMsg = errorStyle.Render(fmt.Sprintf("✗ %s %s failed: %s", msg.action, msg.plugin, errDetail))
		return m, nil
	}
	m.statusMsg = successStyle.Render(fmt.Sprintf("✓ %s %s succeeded", msg.action, msg.plugin))
	return m, fetchAllCmd()
}

func (m model) handleKeyMsg(msg tea.KeyPressMsg) (model, tea.Cmd) {
	// Always allow quit
	if msg.String() == "q" || msg.String() == "ctrl+c" {
		return m, tea.Quit
	}

	// Detail view mode
	if m.showDetail {
		return m.handleDetailKey(msg)
	}

	// Handle confirmation mode
	if m.confirming {
		return m.handleConfirmKey(msg)
	}

	// Block actions while loading
	if m.loading {
		return m, nil
	}

	// Don't handle custom keys while filtering
	if m.list.FilterState() == list.Filtering {
		return m.updateList(msg)
	}

	switch msg.String() {
	case "enter":
		return m.handleEnterDetail()
	case "i":
		return m.handleInstall()
	case "u":
		return m.handleUpdate()
	case "x":
		return m.handleRemove()
	case "e":
		return m.handleToggleEnabled()
	case "r":
		return m.handleRefresh()
	default:
		return m.updateList(msg)
	}
}

func (m model) handleDetailKey(msg tea.KeyPressMsg) (model, tea.Cmd) {
	switch msg.String() {
	case "esc", "backspace":
		m.showDetail = false
		return m, nil
	case "i":
		return m.handleInstall()
	case "u":
		return m.handleUpdate()
	case "x":
		return m.handleRemove()
	case "e":
		return m.handleToggleEnabled()
	default:
		return m, nil
	}
}

func (m model) handleConfirmKey(msg tea.KeyPressMsg) (model, tea.Cmd) {
	switch msg.String() {
	case "y", "Y":
		return m.handleConfirm(true)
	case "n", "N", "esc":
		return m.handleConfirm(false)
	default:
		return m, nil
	}
}

func (m model) updateList(msg tea.Msg) (model, tea.Cmd) {
	var cmd tea.Cmd
	m.list, cmd = m.list.Update(msg)
	return m, cmd
}

func (m model) selectedPlugin() (PluginItem, bool) {
	item := m.list.SelectedItem()
	if item == nil {
		return PluginItem{}, false
	}
	pi, ok := item.(PluginItem)
	return pi, ok
}

// currentPlugin returns the plugin to act on (detail or selected).
func (m model) currentPlugin() (PluginItem, bool) {
	if m.showDetail {
		return m.detailPlugin, true
	}
	return m.selectedPlugin()
}

func (m model) handleEnterDetail() (model, tea.Cmd) {
	pi, ok := m.selectedPlugin()
	if !ok {
		return m, nil
	}
	m.showDetail = true
	m.detailPlugin = pi
	return m, nil
}

func (m model) handleInstall() (model, tea.Cmd) {
	pi, ok := m.currentPlugin()
	if !ok {
		return m, nil
	}
	if pi.Installed {
		m.statusMsg = warningStyle.Render(fmt.Sprintf("⚠ %s is already installed", pi.Name))
		return m, nil
	}
	if pi.Source == "" {
		m.statusMsg = errorStyle.Render(fmt.Sprintf("✗ no install source for %s", pi.Name))
		return m, nil
	}
	m.loading = true
	m.showDetail = false
	m.statusMsg = statusStyle.Render(fmt.Sprintf("Installing %s...", pi.Name))
	return m, runPluginInstall(pi)
}

func (m model) handleUpdate() (model, tea.Cmd) {
	pi, ok := m.currentPlugin()
	if !ok {
		return m, nil
	}
	if !pi.Installed {
		m.statusMsg = warningStyle.Render(fmt.Sprintf(msgNotInstalled, pi.Name))
		return m, nil
	}
	if !pi.UpdateAvailable {
		m.statusMsg = statusStyle.Render(fmt.Sprintf("%s is already up to date", pi.Name))
		return m, nil
	}
	m.loading = true
	m.showDetail = false
	m.statusMsg = statusStyle.Render(fmt.Sprintf("Updating %s...", pi.Name))
	return m, runPluginAction("update", pi.Name)
}

func (m model) handleRemove() (model, tea.Cmd) {
	pi, ok := m.currentPlugin()
	if !ok {
		return m, nil
	}
	if !pi.Installed {
		m.statusMsg = warningStyle.Render(fmt.Sprintf(msgNotInstalled, pi.Name))
		return m, nil
	}
	m.confirming = true
	m.confirmAction = "remove"
	m.confirmPlugin = pi.Name
	return m, nil
}

func (m model) handleToggleEnabled() (model, tea.Cmd) {
	pi, ok := m.currentPlugin()
	if !ok {
		return m, nil
	}
	if !pi.Installed {
		m.statusMsg = warningStyle.Render(fmt.Sprintf(msgNotInstalled, pi.Name))
		return m, nil
	}
	action := "enable"
	if pi.Enabled {
		action = "disable"
	}
	m.loading = true
	m.showDetail = false
	m.statusMsg = statusStyle.Render(fmt.Sprintf("%s %s...", gerund(action), pi.Name))
	return m, runPluginAction(action, pi.Name)
}

func (m model) handleRefresh() (model, tea.Cmd) {
	m.loading = true
	m.statusMsg = statusStyle.Render("Refreshing...")
	return m, fetchAllCmd()
}

func (m model) handleConfirm(confirmed bool) (model, tea.Cmd) {
	m.confirming = false
	if !confirmed {
		m.statusMsg = ""
		return m, nil
	}
	m.loading = true
	m.statusMsg = statusStyle.Render(fmt.Sprintf("Removing %s...", m.confirmPlugin))
	return m, runPluginAction(m.confirmAction, m.confirmPlugin)
}

// Commands

func runPluginAction(action, name string) tea.Cmd {
	return func() tea.Msg {
		args := buildActionArgs(action, name)
		// CombinedOutput is correct here and is deliberately not changed to
		// Output(), unlike FetchInstalled. This output is rendered to a human,
		// never parsed, so merged stderr cannot corrupt anything — and when an
		// action fails, the reason is on stderr. Output() would discard exactly
		// the text the user needs, trading a parsing bug this path does not
		// have for a diagnostic loss it would. The real defect at this line was
		// PATH resolution, fixed by golemBin().
		out, err := exec.Command(golemBin(), args...).CombinedOutput()
		return actionCompleteMsg{action: action, plugin: name, output: string(out), err: err}
	}
}

func buildActionArgs(action, name string) []string {
	switch action {
	case "update":
		return []string{"plugin", "update", name}
	case "remove":
		return []string{"plugin", "remove", name, "--yes"}
	case "enable":
		return []string{"plugin", "enable", name}
	case "disable":
		return []string{"plugin", "disable", name}
	default:
		return []string{"plugin", action, name}
	}
}

func runPluginInstall(pi PluginItem) tea.Cmd {
	return func() tea.Msg {
		args := buildInstallArgs(pi)
		// See runPluginAction: human-facing output, so CombinedOutput stays.
		out, err := exec.Command(golemBin(), args...).CombinedOutput()
		return actionCompleteMsg{action: "install", plugin: pi.Name, output: string(out), err: err}
	}
}

func buildInstallArgs(pi PluginItem) []string {
	if pi.FromSource {
		return []string{"plugin", "install", pi.Name, "--from-source", pi.Source}
	}
	return []string{"plugin", "install", pi.Source}
}

// View renders the UI as a full-screen tea.View.
func (m model) View() tea.View {
	v := tea.NewView(m.render())
	v.AltScreen = true
	return v
}

func (m model) render() string {
	if m.err != nil && m.list.Items() == nil {
		return errorStyle.Render(fmt.Sprintf("Error: %v\nPress q to quit.", m.err))
	}

	if m.showDetail {
		return m.renderDetail()
	}

	return m.renderList()
}

func (m model) renderList() string {
	var b strings.Builder

	if m.confirming {
		_, _ = fmt.Fprintf(&b, "%s\n\n", m.list.View())
		_, _ = fmt.Fprintf(&b, "%s Remove plugin %q? (y/n)", confirmStyle.Render(" CONFIRM "), m.confirmPlugin)
		return b.String()
	}

	_, _ = fmt.Fprintf(&b, "%s\n", m.list.View())

	if m.statusMsg != "" {
		_, _ = fmt.Fprintf(&b, "%s", m.statusMsg)
	} else {
		_, _ = fmt.Fprintf(&b, "%s", m.contextHelp())
	}

	return b.String()
}

func (m model) renderDetail() string {
	pi := m.detailPlugin
	var b strings.Builder

	// Header
	_, _ = fmt.Fprintf(&b, "\n  %s\n\n", detailHeaderStyle.Render(pi.Name))

	// Fields
	writeDetailField(&b, "Version", m.detailVersion(pi))
	if pi.Author != "" {
		writeDetailField(&b, "Author", pi.Author)
	}
	if pi.Desc != "" {
		writeDetailField(&b, "Description", pi.Desc)
	}
	writeDetailField(&b, "Status", m.detailStatus(pi))
	if pi.Source != "" {
		sourceLabel := pi.Source
		if pi.FromSource {
			sourceLabel += " (from-source)"
		}
		writeDetailField(&b, "Source", sourceLabel)
	}
	if pi.SourceType != "" {
		writeDetailField(&b, "Install type", pi.SourceType)
	}
	if pi.Command != "" && pi.Command != pi.Name {
		writeDetailField(&b, "Command", "gol "+pi.Command)
	}

	_, _ = fmt.Fprintf(&b, "\n")

	// Action feedback or help
	if m.statusMsg != "" {
		_, _ = fmt.Fprintf(&b, "  %s\n", m.statusMsg)
	}

	_, _ = fmt.Fprintf(&b, "  %s", m.detailHelp(pi))

	return b.String()
}

func writeDetailField(b *strings.Builder, label, value string) {
	_, _ = fmt.Fprintf(b, "  %s %s\n",
		detailLabelStyle.Render(label+":"),
		detailValueStyle.Render(value))
}

func (m model) detailVersion(pi PluginItem) string {
	if pi.Installed {
		v := pi.InstalledVersion
		if pi.UpdateAvailable {
			v += " → " + pi.AvailableVersion
		}
		return v
	}
	return "unknown"
}

func (m model) detailStatus(pi PluginItem) string {
	if !pi.Installed {
		return "◇ Not installed"
	}
	if pi.Enabled {
		return "● Installed, Enabled"
	}
	return "○ Installed, Disabled"
}

func (m model) detailHelp(pi PluginItem) string {
	var actions []string
	if !pi.Installed {
		actions = append(actions, "i install")
	}
	if pi.Installed {
		if pi.Enabled {
			actions = append(actions, "e disable")
		} else {
			actions = append(actions, "e enable")
		}
		if pi.UpdateAvailable {
			actions = append(actions, "u update")
		}
		actions = append(actions, "x remove")
	}
	actions = append(actions, "Esc back", "q quit")
	return helpStyle.Render(strings.Join(actions, " · "))
}

func (m model) contextHelp() string {
	pi, ok := m.selectedPlugin()
	if !ok {
		return helpStyle.Render("r refresh · / filter · q quit")
	}

	var actions []string
	actions = append(actions, "Enter details")
	if !pi.Installed {
		actions = append(actions, "i install")
	}
	if pi.Installed {
		if pi.Enabled {
			actions = append(actions, "e disable")
		} else {
			actions = append(actions, "e enable")
		}
		if pi.UpdateAvailable {
			actions = append(actions, "u update")
		}
		actions = append(actions, "x remove")
	}
	actions = append(actions, "r refresh", "/ filter", "q quit")
	return helpStyle.Render(strings.Join(actions, " · "))
}

func capitalize(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// gerund returns the "-ing" form of an action verb.
func gerund(action string) string {
	known := map[string]string{
		"install": "Installing",
		"update":  "Updating",
		"remove":  "Removing",
		"enable":  "Enabling",
		"disable": "Disabling",
	}
	if g, ok := known[action]; ok {
		return g
	}
	return capitalize(action) + "ing"
}
