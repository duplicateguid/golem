// Package generators — wizard.go implements the fullscreen bubbletea model
// for the interactive init wizard. It renders a vertical layout with progress
// dots at the top, centered content, and a sticky footer with key hints.
package generators

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"charm.land/bubbles/v2/spinner"
	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	"charm.land/huh/v2"
	"charm.land/lipgloss/v2"
)

// ── Messages ───────────────────────────────────────────────────────────────

// formCompleteMsg signals that the active huh form completed normally.
type formCompleteMsg struct{}

// formCancelMsg signals that the active huh form was cancelled (Ctrl+C).
type formCancelMsg struct{}

// genStepDoneMsg signals that one generator step finished successfully.
type genStepDoneMsg struct {
	name   string
	output string // captured stdout output
}

// genStepErrorMsg signals that a generator step failed.
type genStepErrorMsg struct {
	name string
	err  error
}

// startGenMsg tells the model to kick off the next generator step.
type startGenMsg struct{}

// transitionTickMsg signals that a step transition animation frame has elapsed.
type transitionTickMsg struct{}

// ── Model ──────────────────────────────────────────────────────────────────

// WizardModel is the top-level bubbletea model for the fullscreen init wizard.
type WizardModel struct {
	// ── Dimensions ──
	width  int
	height int

	// ── Workspace data ──
	root            string
	golemVersion    string
	ctx             *WizardContext
	allGenerators   []Generator
	genByName       map[string]Generator
	applicableSet   map[string]bool
	applicableOrder []string
	notApplicable   []Generator

	// ── Selection state ──
	selectedNames   map[string]bool
	autoIncluded    map[string]string
	chosenPreset    string
	chosenPresetPtr *string // heap-allocated target for huh Select; survives value-receiver copies

	// ── Steps ──
	step      WizardStep
	completed map[WizardStep]bool

	// ── huh form (active step's embedded form, nil when no form is active) ──
	form         *huh.Form
	customPicked *[]string // pointer to MultiSelect result for custom picker

	// ── Workflow keep selection ──
	keepPicked *[]string // pointer to MultiSelect result for workflow keep picker

	// ── Artifact mapping (tabbed component) ──
	artifactTabs *ArtifactTabsModel

	// ── Generation ──
	genSteps     []GeneratorStep
	genIndex     int
	skippedNames []string
	filesCreated int
	logLines     []string
	logViewport  viewport.Model
	genDone      bool

	// ── Outcome ──
	err      error
	quitting bool

	// ── Progress ──
	progressEntries []progressEntry // steps shown in the progress dots

	// ── Loading spinner ──
	loadingSpinner spinner.Model

	// ── Transition ──
	transitioning bool // true during brief step transition
}

// NewGenerateWizardModel creates the interactive wizard for bare
// `gol generate`. It runs the preset/generator/keep-selection flow and
// generation only: environment checks and tool installation are owned by
// the preflight and the tools plugin. golemVersion tags generated workflow images.
func NewGenerateWizardModel(root, golemVersion string) WizardModel {
	s := spinner.New()
	s.Spinner = spinner.MiniDot
	s.Style = lipgloss.NewStyle().Foreground(ColorAccent)

	return WizardModel{
		root:            root,
		golemVersion:    golemVersion,
		step:            StepWelcome,
		completed:       make(map[WizardStep]bool),
		progressEntries: progressSteps,
		loadingSpinner:  s,
	}
}

// Err returns any error that occurred during the wizard.
func (m WizardModel) Err() error { return m.err }

// ── tea.Model interface ────────────────────────────────────────────────────

func (m WizardModel) Init() tea.Cmd {
	return tea.Batch(tea.RequestWindowSize, m.initWorkspace(), m.loadingSpinner.Tick)
}

func (m WizardModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		return m.handleWindowSize(msg)
	case spinner.TickMsg:
		return m.handleSpinnerTick(msg)
	case transitionTickMsg:
		m.transitioning = false
		return m, nil
	case tea.KeyMsg:
		return m.handleKeyMsg(msg)
	case workspaceScanDoneMsg:
		return m.handleWorkspaceScanDone(msg)
	case formCompleteMsg:
		return m.handleFormComplete()
	case formCancelMsg:
		m.quitting = true
		return m, tea.Quit
	case startGenMsg:
		return m, m.runNextGenerator()
	case genStepDoneMsg:
		return m.handleGenStepDone(msg)
	case genStepErrorMsg:
		return m.handleGenStepError(msg)
	}

	return m.forwardToSubComponent(msg)
}

func (m WizardModel) handleWindowSize(msg tea.WindowSizeMsg) (tea.Model, tea.Cmd) {
	m.width = msg.Width
	m.height = msg.Height
	m.logViewport.SetWidth(m.contentWidth() - 2)
	m.logViewport.SetHeight(m.contentHeight() - 2)
	return m, nil
}

func (m WizardModel) handleSpinnerTick(msg spinner.TickMsg) (tea.Model, tea.Cmd) {
	if m.ctx == nil {
		var cmd tea.Cmd
		m.loadingSpinner, cmd = m.loadingSpinner.Update(msg)
		return m, cmd
	}
	return m, nil
}

func (m WizardModel) handleKeyMsg(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if m.transitioning {
		return m, nil
	}
	switch msg.String() {
	case "ctrl+c":
		m.quitting = true
		return m, tea.Quit
	case "q":
		if m.step != StepGenerate {
			m.quitting = true
			return m, tea.Quit
		}
	case "enter":
		if m.form == nil && m.artifactTabs == nil {
			return m.advanceFromStaticStep()
		}
	}
	return m.forwardToSubComponent(msg)
}

func (m WizardModel) handleWorkspaceScanDone(msg workspaceScanDoneMsg) (tea.Model, tea.Cmd) {
	m.ctx = msg.ctx
	m.allGenerators = msg.allGenerators
	m.genByName = msg.genByName
	m.applicableSet = msg.applicableSet
	m.applicableOrder = msg.applicableOrder
	m.notApplicable = msg.notApplicable
	m.step = StepWelcome
	return m, nil
}

func (m WizardModel) handleGenStepDone(msg genStepDoneMsg) (tea.Model, tea.Cmd) {
	m.filesCreated++
	m.logLines = append(m.logLines,
		StyleSuccess.Render(fmt.Sprintf("  ✓ %s", msg.name)))
	appendOutputLines(&m.logLines, msg.output, StyleSubText)
	m.genIndex++
	m.updateLogViewport()
	if m.genIndex >= len(m.genSteps) {
		return m.finishGeneration()
	}
	return m, m.runNextGenerator()
}

func (m WizardModel) handleGenStepError(msg genStepErrorMsg) (tea.Model, tea.Cmd) {
	m.logLines = append(m.logLines,
		StyleError.Render(fmt.Sprintf("  ✗ %s — %v", msg.name, msg.err)))
	m.err = msg.err
	m.updateLogViewport()
	return m.finishGeneration()
}

// appendOutputLines splits non-empty output lines and appends them with
// the given style to dst. This deduplicates the pattern used by both
// install and generation step handlers.
func appendOutputLines(dst *[]string, output string, style lipgloss.Style) {
	if output == "" {
		return
	}
	for _, line := range strings.Split(strings.TrimRight(output, "\n"), "\n") {
		if line != "" {
			*dst = append(*dst, style.Render("    "+line))
		}
	}
}

// forwardToSubComponent routes unhandled messages to the active
// sub-component (artifact tabs, huh form, or viewport).
func (m WizardModel) forwardToSubComponent(msg tea.Msg) (tea.Model, tea.Cmd) {
	if m.step == StepArtifactMapping && m.artifactTabs != nil {
		updated, cmd := m.artifactTabs.Update(msg)
		m.artifactTabs = &updated
		return m, cmd
	}

	if m.form != nil {
		return m.updateForm(msg)
	}

	if m.step == StepGenerate || m.step == StepComplete {
		var cmd tea.Cmd
		m.logViewport, cmd = m.logViewport.Update(msg)
		return m, cmd
	}

	return m, nil
}

func (m WizardModel) View() tea.View {
	// The wizard runs fullscreen; v2 controls the alternate screen buffer via
	// the View rather than a program option.
	v := tea.NewView(m.viewContent())
	v.AltScreen = true
	return v
}

// viewContent renders the model to a plain string.
func (m WizardModel) viewContent() string {
	if m.width == 0 || m.ctx == nil {
		// Still loading — show centered spinner.
		loadingMsg := m.loadingSpinner.View() + "  Scanning workspace…"
		padTop := m.height / 3
		if padTop < 1 {
			padTop = 1
		}
		padLeft := (m.width - lipgloss.Width(loadingMsg)) / 2
		if padLeft < 0 {
			padLeft = 0
		}
		return strings.Repeat("\n", padTop) + strings.Repeat(" ", padLeft) + loadingMsg
	}

	w := m.contentWidth()
	var sections []string

	// ── Progress dots (top) ──
	progressDots := RenderProgressDots(m.step, m.completed, w, m.progressEntries)
	sections = append(sections, "", progressDots)

	// ── Thin divider ──
	divWidth := w
	if divWidth > MaxContentWidth {
		divWidth = MaxContentWidth
	}
	sections = append(sections, StyleDivider.Render(strings.Repeat("─", divWidth)))

	// ── Content area ──
	if m.transitioning {
		// Brief blank frame for transition effect.
		sections = append(sections, "")
	} else {
		content := m.renderContent()
		sections = append(sections, content)
	}

	body := strings.Join(sections, "\n")

	// ── Sticky footer with key hints ──
	hints := m.keyHints()
	footer := RenderFooter(hints, w)

	// Calculate available height for content vs footer.
	bodyLines := strings.Count(body, "\n") + 1
	footerLines := strings.Count(footer, "\n") + 1
	availableLines := m.height - footerLines
	if bodyLines < availableLines {
		body += strings.Repeat("\n", availableLines-bodyLines)
	}

	// Center horizontally if terminal is very wide.
	if m.width > MaxContentWidth+8 {
		padLeft := (m.width - MaxContentWidth) / 2
		padStr := strings.Repeat(" ", padLeft)
		var centeredLines []string
		for _, line := range strings.Split(body+"\n"+footer, "\n") {
			centeredLines = append(centeredLines, padStr+line)
		}
		return strings.Join(centeredLines, "\n")
	}

	return body + "\n" + footer
}

// ── Internal: dimensions ───────────────────────────────────────────────────

func (m WizardModel) contentWidth() int {
	// Full width minus horizontal padding and right-edge safety.
	w := m.width - 4
	if w > MaxContentWidth {
		w = MaxContentWidth
	}
	if w < 40 {
		w = 40
	}
	return w
}

// contentHeight returns the height available for the main content area,
// accounting for the progress dots (3 lines) and footer (2 lines).
func (m WizardModel) contentHeight() int {
	h := m.height - 7 // progress(3) + footer(2) + spacing(2)
	if h < 10 {
		h = 10
	}
	return h
}

// ── Internal: workspace scan ───────────────────────────────────────────────

type workspaceScanDoneMsg struct {
	ctx             *WizardContext
	allGenerators   []Generator
	genByName       map[string]Generator
	applicableSet   map[string]bool
	applicableOrder []string
	notApplicable   []Generator
}

func (m WizardModel) initWorkspace() tea.Cmd {
	root := m.root
	golemVersion := m.golemVersion
	return func() tea.Msg {
		ctx := NewWizardContext(root)
		ctx.MajorVersion = ParseMajorVersion(golemVersion)
		ctx.CLIVersion = golemVersion

		allGens := AllGenerators(ctx)

		genByName := make(map[string]Generator, len(allGens))
		applicableSet := make(map[string]bool)
		var applicableOrder []string
		var notApplicable []Generator

		for _, gen := range allGens {
			genByName[gen.Name()] = gen
			if gen.Detect(root) {
				applicableSet[gen.Name()] = true
				applicableOrder = append(applicableOrder, gen.Name())
			} else {
				notApplicable = append(notApplicable, gen)
			}
		}

		return workspaceScanDoneMsg{
			ctx:             ctx,
			allGenerators:   allGens,
			genByName:       genByName,
			applicableSet:   applicableSet,
			applicableOrder: applicableOrder,
			notApplicable:   notApplicable,
		}
	}
}

// ── Internal: static step advancement ──────────────────────────────────────

func (m WizardModel) advanceFromStaticStep() (tea.Model, tea.Cmd) {
	switch m.step {
	case StepWelcome:
		m.completed[StepWelcome] = true
		// Environment checks belong to the preflight and tool install to the
		// opt-in tools plugin, so
		// the wizard goes straight from Welcome to preset selection.
		return m.startPresetSelection()

	case StepComplete:
		m.quitting = true
		return m, tea.Quit
	}
	return m, nil
}

// startPresetSelection transitions to the preset picker step, building the
// preset form and kicking off a brief transition animation. Shared by the
// all-tools-installed path and the generation-only (bare `gol generate`)
// path so both enter selection identically.
func (m WizardModel) startPresetSelection() (tea.Model, tea.Cmd) {
	m.step = StepPreset
	m.transitioning = true
	m.form = m.buildPresetForm()
	formCmd := m.form.Init()
	transCmd := tea.Tick(60*time.Millisecond, func(time.Time) tea.Msg {
		return transitionTickMsg{}
	})
	return m, tea.Batch(formCmd, transCmd)
}

// ── Internal: huh form management ──────────────────────────────────────────

func (m WizardModel) updateForm(msg tea.Msg) (tea.Model, tea.Cmd) {
	model, cmd := m.form.Update(msg)
	m.form = model.(*huh.Form)

	// Check if the form transitioned to a terminal state.
	if m.form.State == huh.StateCompleted {
		return m, func() tea.Msg { return formCompleteMsg{} }
	}
	if m.form.State == huh.StateAborted {
		return m, func() tea.Msg { return formCancelMsg{} }
	}

	return m, cmd
}

func (m WizardModel) handleFormComplete() (tea.Model, tea.Cmd) {
	switch m.step {
	case StepPreset:
		return m.handlePresetComplete()
	case StepCustomPick:
		return m.handleCustomPickComplete()
	case StepWorkflowKeep:
		return m.handleWorkflowKeepComplete()
	case StepArtifactMapping:
		return m.handleArtifactTabsComplete()
	}
	return m, nil
}

// ── Internal: preset form ──────────────────────────────────────────────────

func (m *WizardModel) buildPresetForm() *huh.Form {
	presetList := Presets()
	const customChoice = "Custom"

	options := make([]huh.Option[string], 0, len(presetList)+1)
	for _, p := range presetList {
		options = append(options, huh.NewOption(p.Name, p.Name).Selected(false))
	}
	options = append(options, huh.NewOption(customChoice+" — pick individual generators", customChoice))

	// Pre-select the first preset that isn't fully configured.
	for i, p := range presetList {
		status := p.Status(m.ctx, m.applicableSet)
		if status != PresetFullyConfigured {
			options[i] = options[i].Selected(true)
			break
		}
	}

	// Allocate a heap-stable string for the huh Select value target.
	// Because WizardModel uses value receivers, bubbletea copies the struct on
	// each Update(); a direct &m.chosenPreset would point into a stale copy.
	// Using a pointer indirection (same pattern as customPicked) ensures the
	// form writes to a location that survives across copies.
	var chosen string
	m.chosenPresetPtr = &chosen

	f := huh.NewForm(
		huh.NewGroup(
			huh.NewSelect[string]().
				Title("How would you like to initialize this project?").
				Description("Choose a preset or pick generators individually.").
				Options(options...).
				Value(m.chosenPresetPtr),
		),
	).WithTheme(GolemTheme()).WithWidth(m.contentWidth() - 4).WithShowHelp(false)

	// Set custom submit/cancel commands (don't quit the parent program).
	f.SubmitCmd = func() tea.Msg { return formCompleteMsg{} }
	f.CancelCmd = func() tea.Msg { return formCancelMsg{} }

	return f
}

func (m WizardModel) handlePresetComplete() (tea.Model, tea.Cmd) {
	m.completed[StepPreset] = true

	// Dereference the heap-stable pointer that huh wrote into.
	if m.chosenPresetPtr != nil {
		m.chosenPreset = *m.chosenPresetPtr
	}

	if m.chosenPreset == "Custom" {
		m.step = StepCustomPick
		m.form = m.buildCustomPickForm()
		cmd := m.form.Init()
		return m, cmd
	}

	// Apply the chosen preset.
	m.selectedNames = make(map[string]bool)
	for _, p := range Presets() {
		if p.Name == m.chosenPreset {
			for _, name := range p.ApplicableGenerators(m.applicableSet) {
				m.selectedNames[name] = true
			}
			break
		}
	}

	return m.afterSelection()
}

// ── Internal: custom pick form ─────────────────────────────────────────────

func (m *WizardModel) buildCustomPickForm() *huh.Form {
	options := make([]huh.Option[string], 0, len(m.applicableOrder))
	for _, name := range m.applicableOrder {
		options = append(options, huh.NewOption(name, name).Selected(true))
	}

	var picked []string

	f := huh.NewForm(
		huh.NewGroup(
			huh.NewMultiSelect[string]().
				Title("Which generators would you like to run?").
				Description("All applicable generators are pre-selected. Deselect any you want to skip.").
				Options(options...).
				Value(&picked),
		),
	).WithTheme(GolemTheme()).WithWidth(m.contentWidth() - 4).WithShowHelp(false)

	f.SubmitCmd = func() tea.Msg { return formCompleteMsg{} }
	f.CancelCmd = func() tea.Msg { return formCancelMsg{} }

	// Store the slice pointer in the model so we can read it on complete.
	m.customPicked = &picked

	return f
}

func (m WizardModel) handleCustomPickComplete() (tea.Model, tea.Cmd) {
	m.completed[StepCustomPick] = true
	m.selectedNames = make(map[string]bool)
	if m.customPicked != nil {
		for _, name := range *m.customPicked {
			m.selectedNames[name] = true
		}
	}
	return m.afterSelection()
}

// ── Internal: after selection (resolve deps → generate) ────────────────────

func (m WizardModel) afterSelection() (tea.Model, tea.Cmd) {
	m.selectedNames, m.autoIncluded = ResolveDependencies(m.selectedNames, m.genByName)

	// Build the generation steps directly (no summary screen).
	m.genSteps = nil
	m.skippedNames = nil
	for _, name := range m.applicableOrder {
		if m.selectedNames[name] {
			m.genSteps = append(m.genSteps, GeneratorStep{
				Name: name,
				Gen:  m.genByName[name],
			})
		} else {
			m.skippedNames = append(m.skippedNames, name)
		}
	}

	// If there are existing workflow files, show the keep-selection step.
	entries := ListWorkflowEntries(m.ctx.Root)
	if len(entries) > 0 {
		m.step = StepWorkflowKeep
		m.form = m.buildWorkflowKeepForm(entries)
		cmd := m.form.Init()
		return m, cmd
	}

	// Check if we need artifact mapping (Build Containers selected + has projects).
	if m.selectedNames["Build Containers"] && len(m.ctx.Projects) > 0 && len(m.ctx.Containers) > 0 {
		m.step = StepArtifactMapping
		tabs := NewArtifactTabsModel(m.ctx.Containers, m.ctx.Projects, m.contentWidth()-4)
		m.artifactTabs = &tabs
		m.form = nil
		return m, nil
	}

	return m.startGeneration()
}

// ── Internal: workflow keep form ───────────────────────────────────────────

func (m *WizardModel) buildWorkflowKeepForm(entries []WorkflowEntry) *huh.Form {
	options := make([]huh.Option[string], 0, len(entries))
	for _, e := range entries {
		opt := huh.NewOption(e.Name, e.Name)
		if e.HasMarker {
			opt = opt.Selected(true)
		}
		options = append(options, opt)
	}

	var picked []string

	f := huh.NewForm(
		huh.NewGroup(
			huh.NewMultiSelect[string]().
				Title("Which existing workflow files do you want to keep?").
				Description("Selected files will be preserved (golem:keep marker added).\nDeselected files will be deleted before generation.").
				Options(options...).
				Value(&picked),
		),
	).WithTheme(GolemTheme()).WithWidth(m.contentWidth() - 4).WithShowHelp(false)

	f.SubmitCmd = func() tea.Msg { return formCompleteMsg{} }
	f.CancelCmd = func() tea.Msg { return formCancelMsg{} }

	m.keepPicked = &picked
	return f
}

func (m WizardModel) handleWorkflowKeepComplete() (tea.Model, tea.Cmd) {
	m.completed[StepWorkflowKeep] = true

	keepSet := resolveKeepSet(m.keepPicked)
	errs := applyWorkflowKeepDecisions(m.ctx.Root, ListWorkflowEntries(m.ctx.Root), keepSet)
	m.logLines = append(m.logLines, errs...)

	// Continue to artifact mapping if needed, otherwise start generation.
	if m.selectedNames["Build Containers"] && len(m.ctx.Projects) > 0 && len(m.ctx.Containers) > 0 {
		m.step = StepArtifactMapping
		tabs := NewArtifactTabsModel(m.ctx.Containers, m.ctx.Projects, m.contentWidth()-4)
		m.artifactTabs = &tabs
		m.form = nil
		return m, nil
	}

	return m.startGeneration()
}

// resolveKeepSet builds a set of workflow filenames that the user chose to keep.
func resolveKeepSet(keepPicked *[]string) map[string]bool {
	keepSet := make(map[string]bool)
	if keepPicked != nil {
		for _, name := range *keepPicked {
			keepSet[name] = true
		}
	}
	return keepSet
}

// applyWorkflowKeepDecisions processes workflow entries: files in keepSet get
// a golem:keep marker if they don't already have one; files not in keepSet
// are deleted. Returns any error log lines produced during processing.
func applyWorkflowKeepDecisions(root string, entries []WorkflowEntry, keepSet map[string]bool) []string {
	wfDir := filepath.Join(root, ghWorkflowsDir)
	var errLines []string
	for _, e := range entries {
		path := filepath.Join(wfDir, e.Name)
		if keepSet[e.Name] {
			if !e.HasMarker {
				if _, err := AddKeepMarker(path); err != nil {
					errLines = append(errLines,
						StyleError.Render(fmt.Sprintf("  ✗ Failed to mark %s: %v", e.Name, err)))
				}
			}
		} else {
			if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
				errLines = append(errLines,
					StyleError.Render(fmt.Sprintf("  ✗ Failed to delete %s: %v", e.Name, err)))
			}
		}
	}
	return errLines
}

// ── Internal: artifact tabs completion ─────────────────────────────────────

func (m WizardModel) handleArtifactTabsComplete() (tea.Model, tea.Cmd) {
	if m.artifactTabs != nil {
		for k, v := range m.artifactTabs.Mapping() {
			m.ctx.Mapping[k] = v
		}
	}
	m.artifactTabs = nil

	// Inject OCI labels (title, description, vendor, depends-on) into
	// each container's Dockerfile.  Capture output in a buffer so that
	// status messages don't leak to raw stdout while the TUI is active.
	var ociLabelLines []string
	var ociLabelBuf bytes.Buffer
	SetOutput(&ociLabelBuf)
	for _, container := range m.ctx.Containers {
		deps := m.ctx.Mapping[container]
		cl := ContainerLabels{
			Title:     container,
			Vendor:    m.ctx.Vendor,
			DependsOn: strings.Join(deps, ","),
		}
		ociLabelBuf.Reset()
		if err := InjectDockerfileLabels(m.ctx.Root, container, cl, true); err != nil {
			ociLabelLines = append(ociLabelLines, StyleError.Render(fmt.Sprintf("Warning: failed to inject OCI labels for %s: %v", container, err)))
		} else if s := strings.TrimSpace(ociLabelBuf.String()); s != "" {
			for _, line := range strings.Split(s, "\n") {
				ociLabelLines = append(ociLabelLines, StyleSubText.Render("    "+strings.TrimSpace(line)))
			}
		}
	}
	ResetOutput()

	return m.startGeneration(ociLabelLines...)
}

// ── Internal: generation ───────────────────────────────────────────────────

func (m WizardModel) startGeneration(extraLogLines ...string) (tea.Model, tea.Cmd) {
	m.step = StepGenerate
	m.form = nil
	m.genIndex = 0
	m.genDone = false

	// Build a brief header listing selected generators.
	var genNames []string
	for _, s := range m.genSteps {
		genNames = append(genNames, s.Name)
	}
	m.logLines = []string{
		StylePanelTitle.Render("Generation Log"),
		"",
		StyleSubText.Render("  Running: " + strings.Join(genNames, ", ")),
		"",
	}
	// Append any lines produced before generation started (e.g. OCI label output).
	m.logLines = append(m.logLines, extraLogLines...)

	m.logViewport = viewport.New(viewport.WithWidth(m.contentWidth()-4), viewport.WithHeight(m.contentHeight()-4))
	m.updateLogViewport()

	// Enable AutoOverwrite so generators don't try to run huh prompts.
	AutoOverwrite = true

	// Back up existing unmarked workflows before generating new ones.
	// Files with the golem:keep marker are preserved in place.
	if count, err := BackupUnmarkedWorkflows(m.ctx.Root); err != nil {
		m.logLines = append(m.logLines,
			StyleError.Render(fmt.Sprintf("  ✗ Workflow backup — %v", err)))
		m.err = err
		m.updateLogViewport()
		return m.finishGeneration()
	} else if count > 0 {
		m.logLines = append(m.logLines,
			StyleSuccess.Render(fmt.Sprintf("  ✓ Backed up %d unmarked workflow(s) to .github/workflows.old/", count)))
		m.updateLogViewport()
	}

	return m, func() tea.Msg { return startGenMsg{} }
}

func (m WizardModel) runNextGenerator() tea.Cmd {
	if m.genIndex >= len(m.genSteps) {
		return nil
	}
	step := m.genSteps[m.genIndex]
	root := m.ctx.Root
	return func() tea.Msg {
		gen := step.Gen
		gen.SetConfirmed(true)

		// Capture output from the generator.
		var buf bytes.Buffer
		SetOutput(&buf)
		defer ResetOutput()

		if err := gen.Generate(root); err != nil {
			return genStepErrorMsg{name: step.Name, err: err}
		}
		return genStepDoneMsg{name: step.Name, output: buf.String()}
	}
}

func (m WizardModel) finishGeneration() (tea.Model, tea.Cmd) {
	m.genDone = true
	m.completed[StepGenerate] = true
	m.step = StepComplete
	m.completed[StepComplete] = true

	m.logLines = append(m.logLines, "")
	if m.err != nil {
		m.logLines = append(m.logLines, StyleError.Render("  Generation failed. Press q to exit."))
	} else {
		m.logLines = append(m.logLines,
			StyleSuccess.Render(fmt.Sprintf("  ✦ Done — %d generators, %d files created.", len(m.genSteps), m.filesCreated)),
		)
		if len(m.skippedNames) > 0 {
			m.logLines = append(m.logLines,
				StyleSkip.Render(fmt.Sprintf("  Skipped: %s", strings.Join(m.skippedNames, ", "))))
		}
		m.logLines = append(m.logLines, "")
		m.logLines = append(m.logLines,
			StyleSubText.Render("  Next: review generated files and commit."))
		m.logLines = append(m.logLines, "")
		m.logLines = append(m.logLines,
			StyleProgressPending.Render("  Press q to exit."))
	}
	m.updateLogViewport()
	return m, nil
}

func (m *WizardModel) updateLogViewport() {
	content := strings.Join(m.logLines, "\n")
	m.logViewport.SetContent(content)

	// Once generation is complete, shrink the viewport to fit the actual
	// content so there are no excess blank lines inside the panel.
	if m.genDone {
		lines := strings.Count(content, "\n") + 1
		maxH := m.contentHeight() - 4
		if lines < maxH {
			m.logViewport.SetHeight(lines)
		} else {
			m.logViewport.SetHeight(maxH)
		}
	}

	m.logViewport.GotoBottom()
}

// ── Internal: content rendering ────────────────────────────────────────────

func (m WizardModel) renderContent() string {
	w := m.contentWidth()

	var body string
	switch m.step {
	case StepWelcome:
		body = RenderWelcomeSummary(m.ctx, w)

	case StepPreset, StepCustomPick, StepWorkflowKeep:
		if m.form != nil {
			body = m.form.View()
		}

	case StepArtifactMapping:
		if m.artifactTabs != nil {
			body = m.artifactTabs.viewContent()
		} else if m.form != nil {
			body = m.form.View()
		}

	case StepGenerate, StepComplete:
		vpContent := m.logViewport.View()
		body = StylePanel.
			BorderForeground(ColorAccent).
			Width(w).
			Render(vpContent)
	}

	return body
}

// keyHints returns context-sensitive keybinding hints for the current step.
func (m WizardModel) keyHints() string {
	switch m.step {
	case StepWelcome:
		return "enter continue · q quit"
	case StepPreset, StepCustomPick, StepWorkflowKeep:
		return "↑↓ navigate · enter select · q quit"
	case StepArtifactMapping:
		return "q quit"
	case StepGenerate:
		return "generating… · ctrl+c abort"
	case StepComplete:
		return "q quit"
	default:
		return ""
	}
}
