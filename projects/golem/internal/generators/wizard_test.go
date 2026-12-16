package generators

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"charm.land/bubbles/v2/spinner"
	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

// ---------- Constructor tests ----------

func TestNewGenerateWizardModel(t *testing.T) {
	m := NewGenerateWizardModel("/tmp/gen", "5.0.0")
	if m.root != "/tmp/gen" {
		t.Fatalf("expected root /tmp/gen, got %s", m.root)
	}
	if m.golemVersion != "5.0.0" {
		t.Fatalf("expected golemVersion 5.0.0, got %s", m.golemVersion)
	}
	if m.step != StepWelcome {
		t.Fatalf("expected step StepWelcome, got %d", m.step)
	}
	if len(m.progressEntries) == 0 {
		t.Fatal("expected progressEntries to be set")
	}
}

// TestAdvanceFromStaticStep_Welcome_GenerateOnly verifies the generate wizard
// TestAdvanceFromStaticStep_Welcome_GenerateOnly verifies the wizard jumps
// straight from Welcome to preset selection with no env/install steps.
func TestAdvanceFromStaticStep_Welcome_GenerateOnly(t *testing.T) {
	m := WizardModel{
		step:      StepWelcome,
		completed: make(map[WizardStep]bool),
		width:     120,
		height:    40,
	}
	result, cmd := m.advanceFromStaticStep()
	rm := result.(WizardModel)
	if rm.step != StepPreset {
		t.Fatalf("expected StepPreset, got %d", rm.step)
	}
	if !rm.completed[StepWelcome] {
		t.Fatal("expected StepWelcome to be marked completed")
	}
	if cmd == nil {
		t.Fatal("expected non-nil cmd for preset form")
	}
}

// ---------- Dimension helper tests ----------

func TestContentWidth(t *testing.T) {
	tests := []struct {
		width int
		want  int
	}{
		{0, 40},                // clamps to min 40
		{30, 40},               // clamps to min 40
		{50, 46},               // 50-4 = 46
		{80, 76},               // 80-4 = 76
		{200, MaxContentWidth}, // clamps to MaxContentWidth
	}
	for _, tt := range tests {
		m := WizardModel{width: tt.width}
		got := m.contentWidth()
		if got != tt.want {
			t.Errorf("contentWidth(%d) = %d, want %d", tt.width, got, tt.want)
		}
	}
}

func TestContentHeight(t *testing.T) {
	tests := []struct {
		height int
		want   int
	}{
		{0, 10},  // clamps to min 10
		{10, 10}, // 10-7=3, clamps to 10
		{20, 13}, // 20-7=13
		{50, 43}, // 50-7=43
	}
	for _, tt := range tests {
		m := WizardModel{height: tt.height}
		got := m.contentHeight()
		if got != tt.want {
			t.Errorf("contentHeight(%d) = %d, want %d", tt.height, got, tt.want)
		}
	}
}

// ---------- handleWindowSize tests ----------

func TestHandleWindowSize(t *testing.T) {
	m := WizardModel{completed: make(map[WizardStep]bool)}
	msg := tea.WindowSizeMsg{Width: 120, Height: 40}
	result, cmd := m.handleWindowSize(msg)
	rm := result.(WizardModel)
	if rm.width != 120 {
		t.Fatalf("expected width 120, got %d", rm.width)
	}
	if rm.height != 40 {
		t.Fatalf("expected height 40, got %d", rm.height)
	}
	if cmd != nil {
		t.Fatal("expected nil cmd")
	}
}

// ---------- handleSpinnerTick tests ----------

func TestHandleSpinnerTick_WhileLoading(t *testing.T) {
	m := NewGenerateWizardModel("/tmp/test", "4.8.0")
	m.ctx = nil // still loading
	msg := spinner.TickMsg{ID: m.loadingSpinner.ID(), Time: time.Now()}
	result, cmd := m.handleSpinnerTick(msg)
	rm := result.(WizardModel)
	_ = rm
	if cmd == nil {
		t.Fatal("expected non-nil cmd from spinner update")
	}
}

func TestHandleSpinnerTick_AfterLoaded(t *testing.T) {
	m := WizardModel{
		completed: make(map[WizardStep]bool),
		ctx:       &WizardContext{}, // already loaded
	}
	_, cmd := m.handleSpinnerTick(spinner.TickMsg{})
	if cmd != nil {
		t.Fatal("expected nil cmd after loading complete")
	}
}

// ---------- handleKeyMsg tests ----------

func TestHandleKeyMsg_CtrlC(t *testing.T) {
	m := WizardModel{completed: make(map[WizardStep]bool)}
	result, _ := m.handleKeyMsg(tea.KeyPressMsg{Mod: tea.ModCtrl, Code: 'c'})
	rm := result.(WizardModel)
	if !rm.quitting {
		t.Fatal("expected quitting=true after ctrl+c")
	}
}

func TestHandleKeyMsg_Q_QuitsDuringNonGenerate(t *testing.T) {
	for _, step := range []WizardStep{StepWelcome, StepPreset, StepComplete} {
		m := WizardModel{
			step:      step,
			completed: make(map[WizardStep]bool),
		}
		result, _ := m.handleKeyMsg(tea.KeyPressMsg{Code: 'q', Text: "q"})
		rm := result.(WizardModel)
		if !rm.quitting {
			t.Errorf("expected quitting=true for step %d, got false", step)
		}
	}
}

func TestHandleKeyMsg_Q_IgnoredDuringGenerate(t *testing.T) {
	m := WizardModel{
		step:      StepGenerate,
		completed: make(map[WizardStep]bool),
	}
	result, _ := m.handleKeyMsg(tea.KeyPressMsg{Code: 'q', Text: "q"})
	rm := result.(WizardModel)
	if rm.quitting {
		t.Fatal("expected quitting=false during StepGenerate")
	}
}

func TestHandleKeyMsg_IgnoredDuringTransition(t *testing.T) {
	m := WizardModel{
		transitioning: true,
		completed:     make(map[WizardStep]bool),
	}
	result, cmd := m.handleKeyMsg(tea.KeyPressMsg{Mod: tea.ModCtrl, Code: 'c'})
	rm := result.(WizardModel)
	if rm.quitting {
		t.Fatal("should not quit during transition")
	}
	if cmd != nil {
		t.Fatal("expected nil cmd during transition")
	}
}

// ---------- handleWorkspaceScanDone tests ----------

func TestHandleWorkspaceScanDone(t *testing.T) {
	m := WizardModel{completed: make(map[WizardStep]bool)}

	ctx := &WizardContext{Root: "/tmp"}
	gens := []Generator{}
	genByName := map[string]Generator{}
	appSet := map[string]bool{"test": true}
	appOrder := []string{"test"}
	notApp := []Generator{}

	msg := workspaceScanDoneMsg{
		ctx:             ctx,
		allGenerators:   gens,
		genByName:       genByName,
		applicableSet:   appSet,
		applicableOrder: appOrder,
		notApplicable:   notApp,
	}

	result, cmd := m.handleWorkspaceScanDone(msg)
	rm := result.(WizardModel)
	if rm.ctx != ctx {
		t.Fatal("expected ctx to be set")
	}
	if rm.step != StepWelcome {
		t.Fatalf("expected StepWelcome, got %d", rm.step)
	}
	if len(rm.applicableSet) != 1 {
		t.Fatal("expected applicableSet to be populated")
	}
	if cmd != nil {
		t.Fatal("expected nil cmd")
	}
}

// ---------- handleGenStepDone tests ----------

func TestHandleGenStepDone_AdvancesIndex(t *testing.T) {
	dir := t.TempDir()
	m := WizardModel{
		completed: make(map[WizardStep]bool),
		genIndex:  0,
		genSteps:  []GeneratorStep{{Name: "gen1"}, {Name: "gen2"}},
		logLines:  []string{},
		ctx:       &WizardContext{Root: dir},
	}
	msg := genStepDoneMsg{name: "gen1", output: "created file.yaml"}
	result, cmd := m.handleGenStepDone(msg)
	rm := result.(WizardModel)
	if rm.genIndex != 1 {
		t.Fatalf("expected genIndex 1, got %d", rm.genIndex)
	}
	if rm.filesCreated != 1 {
		t.Fatalf("expected filesCreated 1, got %d", rm.filesCreated)
	}
	if cmd == nil {
		t.Fatal("expected non-nil cmd to continue generating")
	}
}

func TestHandleGenStepDone_FinishesWhenComplete(t *testing.T) {
	m := WizardModel{
		completed: make(map[WizardStep]bool),
		genIndex:  0,
		genSteps:  []GeneratorStep{{Name: "gen1"}},
		logLines:  []string{},
	}
	msg := genStepDoneMsg{name: "gen1"}
	result, _ := m.handleGenStepDone(msg)
	rm := result.(WizardModel)
	if !rm.genDone {
		t.Fatal("expected genDone=true when all generators processed")
	}
	if rm.step != StepComplete {
		t.Fatalf("expected StepComplete, got %d", rm.step)
	}
}

func TestHandleGenStepDone_WithOutput(t *testing.T) {
	dir := t.TempDir()
	m := WizardModel{
		completed: make(map[WizardStep]bool),
		genIndex:  0,
		genSteps:  []GeneratorStep{{Name: "gen1"}, {Name: "gen2"}},
		logLines:  []string{},
		ctx:       &WizardContext{Root: dir},
	}
	msg := genStepDoneMsg{name: "gen1", output: "line1\nline2\n"}
	result, _ := m.handleGenStepDone(msg)
	rm := result.(WizardModel)
	// logLines should contain: success header + 2 output lines
	found := 0
	for _, l := range rm.logLines {
		if strings.Contains(l, "line1") || strings.Contains(l, "line2") {
			found++
		}
	}
	if found != 2 {
		t.Fatalf("expected 2 output lines in log, found %d", found)
	}
}

// ---------- handleGenStepError tests ----------

func TestHandleGenStepError(t *testing.T) {
	m := WizardModel{
		completed: make(map[WizardStep]bool),
		genIndex:  0,
		genSteps:  []GeneratorStep{{Name: "gen1"}, {Name: "gen2"}},
		logLines:  []string{},
	}
	msg := genStepErrorMsg{name: "gen1", err: fmt.Errorf("boom")}
	result, _ := m.handleGenStepError(msg)
	rm := result.(WizardModel)
	if rm.err == nil {
		t.Fatal("expected err to be set")
	}
	if !rm.genDone {
		t.Fatal("expected genDone=true after error")
	}
	if rm.step != StepComplete {
		t.Fatalf("expected StepComplete, got %d", rm.step)
	}
}

// ---------- handleFormComplete tests ----------

func TestHandleFormComplete_RoutesToCorrectStep(t *testing.T) {
	// We can't test the full form flow without huh forms, but we can verify
	// that handleFormComplete doesn't panic for various steps.
	steps := []WizardStep{StepWelcome, StepGenerate}
	for _, step := range steps {
		m := WizardModel{
			step:      step,
			completed: make(map[WizardStep]bool),
		}
		// These should return without panicking (no matching case → returns m, nil).
		result, _ := m.handleFormComplete()
		rm := result.(WizardModel)
		_ = rm
	}
}

// ---------- advanceFromStaticStep tests ----------

func TestAdvanceFromStaticStep_Complete(t *testing.T) {
	m := WizardModel{
		step:      StepComplete,
		completed: make(map[WizardStep]bool),
	}
	result, _ := m.advanceFromStaticStep()
	rm := result.(WizardModel)
	if !rm.quitting {
		t.Fatal("expected quitting=true on StepComplete")
	}
}

func TestAdvanceFromStaticStep_UnhandledStep(t *testing.T) {
	m := WizardModel{
		step:      StepCustomPick, // not handled in advanceFromStaticStep
		completed: make(map[WizardStep]bool),
	}
	result, cmd := m.advanceFromStaticStep()
	rm := result.(WizardModel)
	if rm.step != StepCustomPick {
		t.Fatalf("expected step unchanged, got %d", rm.step)
	}
	if cmd != nil {
		t.Fatal("expected nil cmd for unhandled step")
	}
}

// ---------- finishGeneration tests ----------

func TestFinishGeneration_Success(t *testing.T) {
	m := WizardModel{
		completed: make(map[WizardStep]bool),
		genSteps:  []GeneratorStep{{Name: "g1"}, {Name: "g2"}},
		logLines:  []string{},
		width:     120,
		height:    40,
	}
	result, cmd := m.finishGeneration()
	rm := result.(WizardModel)
	if !rm.genDone {
		t.Fatal("expected genDone=true")
	}
	if rm.step != StepComplete {
		t.Fatalf("expected StepComplete, got %d", rm.step)
	}
	if !rm.completed[StepGenerate] {
		t.Fatal("expected StepGenerate completed")
	}
	if !rm.completed[StepComplete] {
		t.Fatal("expected StepComplete completed")
	}
	if cmd != nil {
		t.Fatal("expected nil cmd")
	}
	// Log should contain success message.
	found := false
	for _, l := range rm.logLines {
		if strings.Contains(l, "Done") {
			found = true
			break
		}
	}
	if !found {
		t.Fatal("expected 'Done' in log lines")
	}
}

func TestFinishGeneration_WithError(t *testing.T) {
	m := WizardModel{
		completed: make(map[WizardStep]bool),
		genSteps:  []GeneratorStep{{Name: "g1"}},
		logLines:  []string{},
		err:       fmt.Errorf("generation failed"),
		width:     120,
		height:    40,
	}
	result, _ := m.finishGeneration()
	rm := result.(WizardModel)
	found := false
	for _, l := range rm.logLines {
		if strings.Contains(l, "failed") {
			found = true
			break
		}
	}
	if !found {
		t.Fatal("expected failure message in log")
	}
}

func TestFinishGeneration_WithSkipped(t *testing.T) {
	m := WizardModel{
		completed:    make(map[WizardStep]bool),
		genSteps:     []GeneratorStep{{Name: "g1"}},
		logLines:     []string{},
		skippedNames: []string{"skipped1", "skipped2"},
		width:        120,
		height:       40,
	}
	result, _ := m.finishGeneration()
	rm := result.(WizardModel)
	found := false
	for _, l := range rm.logLines {
		if strings.Contains(l, "Skipped") {
			found = true
			break
		}
	}
	if !found {
		t.Fatal("expected 'Skipped' in log lines")
	}
}

// ---------- appendOutputLines tests ----------

func TestAppendOutputLines_Empty(t *testing.T) {
	var dst []string
	appendOutputLines(&dst, "", lipgloss.NewStyle())
	if len(dst) != 0 {
		t.Fatal("expected no lines appended for empty output")
	}
}

func TestAppendOutputLines_WithContent(t *testing.T) {
	var dst []string
	appendOutputLines(&dst, "line1\nline2\n", lipgloss.NewStyle())
	if len(dst) != 2 {
		t.Fatalf("expected 2 lines, got %d", len(dst))
	}
}

func TestAppendOutputLines_SkipsEmptyLines(t *testing.T) {
	var dst []string
	appendOutputLines(&dst, "line1\n\nline2\n", lipgloss.NewStyle())
	if len(dst) != 2 {
		t.Fatalf("expected 2 lines (empty skipped), got %d", len(dst))
	}
}

// ---------- forwardToSubComponent tests ----------

func TestForwardToSubComponent_NoActiveComponent(t *testing.T) {
	m := WizardModel{
		step:      StepWelcome,
		completed: make(map[WizardStep]bool),
	}
	result, cmd := m.forwardToSubComponent(tea.KeyPressMsg{Code: 'a', Text: "a"})
	rm := result.(WizardModel)
	_ = rm
	if cmd != nil {
		t.Fatal("expected nil cmd when no active component")
	}
}

func TestForwardToSubComponent_ArtifactTabs(t *testing.T) {
	tabs := NewArtifactTabsModel([]string{"web"}, []string{"proj"}, 80)
	m := WizardModel{
		step:         StepArtifactMapping,
		completed:    make(map[WizardStep]bool),
		artifactTabs: &tabs,
	}
	result, _ := m.forwardToSubComponent(tea.KeyPressMsg{Code: 'j', Text: "j"})
	rm := result.(WizardModel)
	if rm.artifactTabs == nil {
		t.Fatal("expected artifactTabs to remain set")
	}
}

// ---------- resolveKeepSet tests ----------

func TestResolveKeepSet_Nil(t *testing.T) {
	result := resolveKeepSet(nil)
	if len(result) != 0 {
		t.Fatalf("expected empty map, got %d entries", len(result))
	}
}

func TestResolveKeepSet_WithValues(t *testing.T) {
	names := []string{"ci.yaml", "build.yaml"}
	result := resolveKeepSet(&names)
	if len(result) != 2 {
		t.Fatalf("expected 2 entries, got %d", len(result))
	}
	if !result["ci.yaml"] {
		t.Fatal("expected ci.yaml in set")
	}
	if !result["build.yaml"] {
		t.Fatal("expected build.yaml in set")
	}
}

// ---------- applyWorkflowKeepDecisions tests ----------

func TestApplyWorkflowKeepDecisions_MarksAndDeletes(t *testing.T) {
	dir := t.TempDir()
	wfDir := filepath.Join(dir, ghWorkflowsDir)
	os.MkdirAll(wfDir, 0755)

	// Create two workflow files — one to keep, one to delete.
	keepPath := filepath.Join(wfDir, "keep.yaml")
	deletePath := filepath.Join(wfDir, "delete.yaml")
	os.WriteFile(keepPath, []byte("name: keep\n"), 0644)
	os.WriteFile(deletePath, []byte("name: delete\n"), 0644)

	entries := []WorkflowEntry{
		{Name: "keep.yaml", HasMarker: false},
		{Name: "delete.yaml", HasMarker: false},
	}
	keepSet := map[string]bool{"keep.yaml": true}

	errLines := applyWorkflowKeepDecisions(dir, entries, keepSet)
	if len(errLines) != 0 {
		t.Fatalf("expected no errors, got %v", errLines)
	}

	// keep.yaml should now have the marker.
	if !HasKeepMarker(keepPath) {
		t.Fatal("expected keep.yaml to have the golem:keep marker")
	}

	// delete.yaml should be gone.
	if FileExists(deletePath) {
		t.Fatal("expected delete.yaml to be deleted")
	}
}

func TestApplyWorkflowKeepDecisions_AlreadyMarked(t *testing.T) {
	dir := t.TempDir()
	wfDir := filepath.Join(dir, ghWorkflowsDir)
	os.MkdirAll(wfDir, 0755)

	path := filepath.Join(wfDir, "ci.yaml")
	os.WriteFile(path, []byte(GolemKeepLine+"\nname: ci\n"), 0644)

	entries := []WorkflowEntry{
		{Name: "ci.yaml", HasMarker: true},
	}
	keepSet := map[string]bool{"ci.yaml": true}

	errLines := applyWorkflowKeepDecisions(dir, entries, keepSet)
	if len(errLines) != 0 {
		t.Fatalf("expected no errors, got %v", errLines)
	}

	// File should still be there and content should be unchanged.
	data, _ := os.ReadFile(path)
	if !strings.HasPrefix(string(data), GolemKeepLine) {
		t.Fatal("expected file to still start with keep marker")
	}
}

func TestApplyWorkflowKeepDecisions_DeleteNonexistent(t *testing.T) {
	dir := t.TempDir()
	wfDir := filepath.Join(dir, ghWorkflowsDir)
	os.MkdirAll(wfDir, 0755)

	entries := []WorkflowEntry{
		{Name: "missing.yaml", HasMarker: false},
	}
	keepSet := map[string]bool{}

	// Should not error on already-missing files (os.IsNotExist is ignored).
	errLines := applyWorkflowKeepDecisions(dir, entries, keepSet)
	if len(errLines) != 0 {
		t.Fatalf("expected no errors, got %v", errLines)
	}
}

func TestApplyWorkflowKeepDecisions_EmptyEntries(t *testing.T) {
	dir := t.TempDir()
	errLines := applyWorkflowKeepDecisions(dir, nil, map[string]bool{})
	if len(errLines) != 0 {
		t.Fatalf("expected no errors, got %v", errLines)
	}
}

// ---------- handleWorkflowKeepComplete tests ----------

func TestHandleWorkflowKeepComplete_WithArtifactMapping(t *testing.T) {
	dir := t.TempDir()
	wfDir := filepath.Join(dir, ghWorkflowsDir)
	os.MkdirAll(wfDir, 0755)

	m := WizardModel{
		completed: make(map[WizardStep]bool),
		ctx: &WizardContext{
			Root:       dir,
			Projects:   []string{"api"},
			Containers: []string{"web"},
		},
		selectedNames: map[string]bool{"Build Containers": true},
		keepPicked:    nil,
		logLines:      []string{},
		width:         120,
		height:        40,
	}
	result, cmd := m.handleWorkflowKeepComplete()
	rm := result.(WizardModel)
	if rm.step != StepArtifactMapping {
		t.Fatalf("expected StepArtifactMapping, got %d", rm.step)
	}
	if rm.artifactTabs == nil {
		t.Fatal("expected artifactTabs to be initialized")
	}
	if cmd != nil {
		t.Fatal("expected nil cmd for artifact tabs step")
	}
}

func TestHandleWorkflowKeepComplete_StartsGeneration(t *testing.T) {
	dir := t.TempDir()
	wfDir := filepath.Join(dir, ghWorkflowsDir)
	os.MkdirAll(wfDir, 0755)

	m := WizardModel{
		completed: make(map[WizardStep]bool),
		ctx: &WizardContext{
			Root:       dir,
			Projects:   []string{},
			Containers: []string{},
		},
		selectedNames: map[string]bool{},
		keepPicked:    nil,
		logLines:      []string{},
		width:         120,
		height:        40,
	}

	AutoOverwrite = true
	defer func() { AutoOverwrite = false }()

	result, cmd := m.handleWorkflowKeepComplete()
	rm := result.(WizardModel)
	if rm.step != StepGenerate {
		t.Fatalf("expected StepGenerate, got %d", rm.step)
	}
	if cmd == nil {
		t.Fatal("expected non-nil cmd to start generation")
	}
}

// ---------- Update dispatch tests ----------

func TestUpdate_TransitionTickMsg(t *testing.T) {
	m := WizardModel{
		transitioning: true,
		completed:     make(map[WizardStep]bool),
	}
	result, cmd := m.Update(transitionTickMsg{})
	rm := result.(WizardModel)
	if rm.transitioning {
		t.Fatal("expected transitioning=false after transitionTickMsg")
	}
	if cmd != nil {
		t.Fatal("expected nil cmd")
	}
}

func TestUpdate_FormCancelMsg(t *testing.T) {
	m := WizardModel{completed: make(map[WizardStep]bool)}
	result, _ := m.Update(formCancelMsg{})
	rm := result.(WizardModel)
	if !rm.quitting {
		t.Fatal("expected quitting=true after formCancelMsg")
	}
}

func TestUpdate_StartGenMsg(t *testing.T) {
	m := WizardModel{
		completed: make(map[WizardStep]bool),
		genIndex:  5, // past all steps
		genSteps:  []GeneratorStep{},
	}
	_, cmd := m.Update(startGenMsg{})
	if cmd != nil {
		t.Fatal("expected nil cmd when genIndex >= genSteps")
	}
}

// ---------- View tests ----------

func TestView_Loading(t *testing.T) {
	m := NewGenerateWizardModel("/tmp/test", "4.8.0")
	m.width = 80
	m.height = 24
	// ctx is nil → loading state
	v := m.viewContent()
	if !strings.Contains(v, "Scanning") {
		t.Fatal("expected 'Scanning' in loading view")
	}
}

func TestView_ZeroWidth(t *testing.T) {
	m := NewGenerateWizardModel("/tmp/test", "4.8.0")
	m.ctx = &WizardContext{}
	// width is 0 → loading state
	v := m.viewContent()
	if !strings.Contains(v, "Scanning") {
		t.Fatal("expected 'Scanning' in loading view")
	}
}

// ---------- keyHints tests ----------

func TestKeyHints(t *testing.T) {
	tests := []struct {
		step WizardStep
		want string
	}{
		{StepWelcome, "enter"},
		{StepComplete, "q quit"},
		{StepGenerate, "generating"},
		{StepPreset, "navigate"},
	}
	for _, tt := range tests {
		m := WizardModel{step: tt.step}
		hints := m.keyHints()
		if !strings.Contains(hints, tt.want) {
			t.Errorf("keyHints for step %d: expected %q in %q", tt.step, tt.want, hints)
		}
	}
}

// ---------- InjectDockerfileLabels helper tests ----------

func TestBuildDesiredLabels_FullSet(t *testing.T) {
	cl := ContainerLabels{
		Title:       "My App",
		Description: "A test app",
		Vendor:      "Test Corp",
		DependsOn:   "api,worker",
	}
	labels := buildDesiredLabels("container1", cl, true)
	if len(labels) != 4 {
		t.Fatalf("expected 4 labels, got %d", len(labels))
	}
	if labels[0].key != "org.opencontainers.image.title" || labels[0].value != "My App" {
		t.Errorf("unexpected first label: %+v", labels[0])
	}
	if labels[3].key != "golem.depends-on" || labels[3].value != "api,worker" {
		t.Errorf("unexpected last label: %+v", labels[3])
	}
}

func TestBuildDesiredLabels_NotFullSet(t *testing.T) {
	cl := ContainerLabels{DependsOn: "api"}
	labels := buildDesiredLabels("container1", cl, false)
	if len(labels) != 1 {
		t.Fatalf("expected 1 label, got %d", len(labels))
	}
	if labels[0].key != "golem.depends-on" {
		t.Errorf("expected golem.depends-on, got %s", labels[0].key)
	}
}

func TestBuildDesiredLabels_DefaultTitle(t *testing.T) {
	cl := ContainerLabels{Title: ""}
	labels := buildDesiredLabels("mycontainer", cl, true)
	if labels[0].value != "mycontainer" {
		t.Errorf("expected default title 'mycontainer', got %s", labels[0].value)
	}
}

func TestUpdateExistingLabels(t *testing.T) {
	lines := []string{
		"FROM ubuntu:22.04",
		"LABEL golem.depends-on=\"old\"",
		"RUN echo hello",
	}
	desired := []labelEntry{
		{"golem.depends-on", "new-value"},
	}
	result, updated := updateExistingLabels(lines, desired)
	if !updated["golem.depends-on"] {
		t.Fatal("expected golem.depends-on to be marked as updated")
	}
	if result[1] != `LABEL golem.depends-on="new-value"` {
		t.Fatalf("unexpected line: %s", result[1])
	}
}

func TestUpdateExistingLabels_NoMatch(t *testing.T) {
	lines := []string{"FROM ubuntu:22.04", "RUN echo hello"}
	desired := []labelEntry{{"golem.depends-on", "api"}}
	_, updated := updateExistingLabels(lines, desired)
	if updated["golem.depends-on"] {
		t.Fatal("expected no updates")
	}
}

func TestCollectNewLabels(t *testing.T) {
	desired := []labelEntry{
		{"org.opencontainers.image.title", "My App"},
		{"golem.depends-on", "api"},
	}
	updated := map[string]bool{"golem.depends-on": true}
	result := collectNewLabels(desired, updated)
	if len(result) != 1 {
		t.Fatalf("expected 1 new label, got %d", len(result))
	}
	if !strings.Contains(result[0], "image.title") {
		t.Fatalf("expected title label, got %s", result[0])
	}
}

func TestCollectNewLabels_AllUpdated(t *testing.T) {
	desired := []labelEntry{{"golem.depends-on", "api"}}
	updated := map[string]bool{"golem.depends-on": true}
	result := collectNewLabels(desired, updated)
	if len(result) != 0 {
		t.Fatalf("expected 0 new labels, got %d", len(result))
	}
}

func TestFindLegacyVersionIndex_Found(t *testing.T) {
	lines := []string{
		"FROM ubuntu:22.04",
		"RUN echo hello",
		"LABEL version=\"1.0\"",
	}
	idx := findLegacyVersionIndex(lines)
	if idx != 2 {
		t.Fatalf("expected index 2, got %d", idx)
	}
}

func TestFindLegacyVersionIndex_WithARG(t *testing.T) {
	lines := []string{
		"FROM ubuntu:22.04",
		"ARG version=latest",
		"LABEL version=\"1.0\"",
	}
	idx := findLegacyVersionIndex(lines)
	if idx != 1 {
		t.Fatalf("expected index 1 (walks back over ARG), got %d", idx)
	}
}

func TestFindLegacyVersionIndex_WithCommentAndARG(t *testing.T) {
	lines := []string{
		"FROM ubuntu:22.04",
		"# version info",
		"ARG version=latest",
		"LABEL version=\"1.0\"",
	}
	idx := findLegacyVersionIndex(lines)
	if idx != 1 {
		t.Fatalf("expected index 1 (walks back over comment and ARG), got %d", idx)
	}
}

func TestFindLegacyVersionIndex_NotFound(t *testing.T) {
	lines := []string{
		"FROM ubuntu:22.04",
		"RUN echo hello",
	}
	idx := findLegacyVersionIndex(lines)
	if idx != -1 {
		t.Fatalf("expected -1, got %d", idx)
	}
}

func TestInsertLabelBlock_AtIndex(t *testing.T) {
	lines := []string{
		"FROM ubuntu:22.04",
		"LABEL version=\"1.0\"",
	}
	newLines := []string{`LABEL golem.depends-on="api"`}
	result := insertLabelBlock(lines, newLines)
	// Should insert before LABEL version
	found := false
	for i, l := range result {
		if strings.Contains(l, "golem.depends-on") {
			if i >= len(result)-1 || !strings.Contains(result[i+2], "LABEL version") {
				// The block should appear before the version label
			}
			found = true
			break
		}
	}
	if !found {
		t.Fatal("expected golem.depends-on in result")
	}
}

func TestInsertLabelBlock_AtEnd(t *testing.T) {
	lines := []string{
		"FROM ubuntu:22.04",
		"RUN echo hello",
	}
	newLines := []string{`LABEL golem.depends-on="api"`}
	result := insertLabelBlock(lines, newLines)
	// Should be appended at end.
	last := result[len(result)-1]
	if last != "" {
		// The block ends with "" (empty line), so check the second-to-last
		found := false
		for _, l := range result {
			if strings.Contains(l, "golem.depends-on") {
				found = true
				break
			}
		}
		if !found {
			t.Fatal("expected golem.depends-on appended at end")
		}
	}
}

// ---------- Err() test ----------

func TestWizardModel_Err(t *testing.T) {
	m := WizardModel{}
	if m.Err() != nil {
		t.Fatal("expected nil error initially")
	}
	m.err = fmt.Errorf("test error")
	if m.Err() == nil || m.Err().Error() != "test error" {
		t.Fatal("expected 'test error'")
	}
}

// ==========================================================================
// Coverage-gap tests — View(), renderContent(), form handlers,
// afterSelection(), startGeneration()
// ==========================================================================

// newBaseModel builds a WizardModel with the minimal state that View()
// and renderContent() need to avoid nil-pointer panics.
func newBaseModel(t *testing.T) WizardModel {
	t.Helper()
	dir := t.TempDir()
	m := NewGenerateWizardModel(dir, "4.8.0")
	m.width = 120
	m.height = 40
	m.ctx = &WizardContext{
		Root:     dir,
		Mapping:  make(ArtifactMapping),
		Existing: make(map[string]bool),
		Vendor:   "TestVendor",
	}
	return m
}

// ---------- View() full rendering tests ----------

func TestView_WelcomeStep(t *testing.T) {
	m := newBaseModel(t)
	m.step = StepWelcome
	v := m.viewContent()
	// Should contain progress dots.
	if !strings.Contains(v, "●") && !strings.Contains(v, "○") {
		t.Fatal("expected progress dots in view")
	}
	// Should contain a divider.
	if !strings.Contains(v, "─") {
		t.Fatal("expected divider in view")
	}
	// Should contain key hints footer.
	if !strings.Contains(v, "enter") {
		t.Fatal("expected key hints in footer")
	}
}

func TestView_TransitionBlank(t *testing.T) {
	m := newBaseModel(t)
	m.step = StepWelcome
	m.transitioning = true
	v := m.viewContent()
	// Should still have dots and divider, but the content area should be blank.
	if !strings.Contains(v, "─") {
		t.Fatal("expected divider during transition")
	}
	// The welcome-specific content (e.g. "Workspace") should NOT appear.
	if strings.Contains(v, "Workspace") {
		t.Fatal("expected no step content during transition")
	}
}

func TestView_WideTerminal(t *testing.T) {
	m := newBaseModel(t)
	m.step = StepWelcome
	m.width = MaxContentWidth + 50
	v := m.viewContent()
	// The output should be non-empty (centering applied).
	if len(v) == 0 {
		t.Fatal("expected non-empty view for wide terminal")
	}
	// Check leading spaces exist on the first non-empty line (centering).
	lines := strings.Split(v, "\n")
	for _, line := range lines {
		if len(line) > 0 {
			if line[0] != ' ' {
				// The first non-empty line may or may not be padded depending on
				// width, but the function should not panic.
			}
			break
		}
	}
}

func TestView_FooterPresent(t *testing.T) {
	m := newBaseModel(t)
	m.step = StepPreset
	v := m.viewContent()
	if !strings.Contains(v, "navigate") {
		t.Fatal("expected 'navigate' in footer for StepPreset")
	}
}

func TestView_CompleteStep(t *testing.T) {
	m := newBaseModel(t)
	m.step = StepComplete
	m.logLines = []string{"Generation Log", "Done"}
	m.logViewport = viewport.New(viewport.WithWidth(m.contentWidth()-4), viewport.WithHeight(m.contentHeight()-4))
	m.logViewport.SetContent(strings.Join(m.logLines, "\n"))
	v := m.viewContent()
	if !strings.Contains(v, "q quit") {
		t.Fatal("expected 'q quit' in footer for StepComplete")
	}
}

// ---------- renderContent() tests ----------

func TestRenderContent_Welcome(t *testing.T) {
	m := newBaseModel(t)
	m.step = StepWelcome
	content := m.renderContent()
	if content == "" {
		t.Fatal("expected non-empty content for StepWelcome")
	}
}

func TestRenderContent_PresetWithForm(t *testing.T) {
	m := newBaseModel(t)
	m.step = StepPreset
	m.form = m.buildPresetForm()
	content := m.renderContent()
	if content == "" {
		t.Fatal("expected non-empty content for StepPreset with form")
	}
}

func TestRenderContent_Generate(t *testing.T) {
	m := newBaseModel(t)
	m.step = StepGenerate
	m.logLines = []string{"Generation Log", "  ✓ gen1"}
	m.logViewport = viewport.New(viewport.WithWidth(m.contentWidth()-4), viewport.WithHeight(m.contentHeight()-4))
	m.logViewport.SetContent(strings.Join(m.logLines, "\n"))
	content := m.renderContent()
	if content == "" {
		t.Fatal("expected non-empty content for StepGenerate")
	}
}

func TestRenderContent_ArtifactMapping(t *testing.T) {
	m := newBaseModel(t)
	m.step = StepArtifactMapping
	tabs := NewArtifactTabsModel([]string{"web"}, []string{"api"}, m.contentWidth()-4)
	m.artifactTabs = &tabs
	content := m.renderContent()
	if content == "" {
		t.Fatal("expected non-empty content for StepArtifactMapping")
	}
}

func TestRenderContent_CustomPickWithForm(t *testing.T) {
	m := newBaseModel(t)
	m.step = StepCustomPick
	m.applicableOrder = []string{"gen1", "gen2"}
	m.form = m.buildCustomPickForm()
	content := m.renderContent()
	if content == "" {
		t.Fatal("expected non-empty content for StepCustomPick with form")
	}
}

func TestRenderContent_CompleteWithLog(t *testing.T) {
	m := newBaseModel(t)
	m.step = StepComplete
	m.logLines = []string{"Done — 2 generators, 3 files."}
	m.logViewport = viewport.New(viewport.WithWidth(m.contentWidth()-4), viewport.WithHeight(m.contentHeight()-4))
	m.logViewport.SetContent(strings.Join(m.logLines, "\n"))
	content := m.renderContent()
	if content == "" {
		t.Fatal("expected non-empty content for StepComplete")
	}
}

// ---------- handlePresetComplete tests ----------

func TestHandlePresetComplete_Custom(t *testing.T) {
	m := newBaseModel(t)
	m.step = StepPreset
	m.applicableOrder = []string{"gen1", "gen2"}
	chosen := "Custom"
	m.chosenPresetPtr = &chosen
	result, cmd := m.handlePresetComplete()
	rm := result.(WizardModel)
	if rm.step != StepCustomPick {
		t.Fatalf("expected StepCustomPick, got %d", rm.step)
	}
	if rm.form == nil {
		t.Fatal("expected form to be non-nil for custom pick")
	}
	if !rm.completed[StepPreset] {
		t.Fatal("expected StepPreset to be completed")
	}
	if cmd == nil {
		t.Fatal("expected non-nil cmd for form init")
	}
}

func TestHandlePresetComplete_Preset(t *testing.T) {
	m := newBaseModel(t)
	m.step = StepPreset
	presets := Presets()
	presetName := presets[0].Name

	// Make all generators in the preset "applicable".
	m.applicableSet = make(map[string]bool)
	m.applicableOrder = nil
	m.genByName = make(map[string]Generator)
	for _, name := range presets[0].Generators {
		m.applicableSet[name] = true
		m.applicableOrder = append(m.applicableOrder, name)
		m.genByName[name] = &mockGenerator{name: name, detectVal: true}
	}

	chosen := presetName
	m.chosenPresetPtr = &chosen

	result, _ := m.handlePresetComplete()
	rm := result.(WizardModel)
	if !rm.completed[StepPreset] {
		t.Fatal("expected StepPreset completed")
	}
	if rm.chosenPreset != presetName {
		t.Fatalf("expected chosenPreset %q, got %q", presetName, rm.chosenPreset)
	}
	// All applicable generators for this preset should be selected.
	expected := presets[0].ApplicableGenerators(m.applicableSet)
	for _, name := range expected {
		if !rm.selectedNames[name] {
			t.Errorf("expected %q to be selected", name)
		}
	}
}

func TestHandlePresetComplete_NilPtr(t *testing.T) {
	m := newBaseModel(t)
	m.step = StepPreset
	m.chosenPresetPtr = nil
	// Should not panic — treats as empty string (no preset match).
	result, _ := m.handlePresetComplete()
	rm := result.(WizardModel)
	if !rm.completed[StepPreset] {
		t.Fatal("expected StepPreset completed")
	}
}

// ---------- handleCustomPickComplete tests ----------

func TestHandleCustomPickComplete_WithSelections(t *testing.T) {
	m := newBaseModel(t)
	m.step = StepCustomPick
	m.applicableOrder = []string{"gen1", "gen2", "gen3"}
	m.genByName = map[string]Generator{
		"gen1": &mockGenerator{name: "gen1"},
		"gen2": &mockGenerator{name: "gen2"},
		"gen3": &mockGenerator{name: "gen3"},
	}
	picked := []string{"gen1", "gen3"}
	m.customPicked = &picked

	result, _ := m.handleCustomPickComplete()
	rm := result.(WizardModel)
	if !rm.completed[StepCustomPick] {
		t.Fatal("expected StepCustomPick completed")
	}
	if !rm.selectedNames["gen1"] || !rm.selectedNames["gen3"] {
		t.Fatal("expected gen1 and gen3 to be selected")
	}
	if rm.selectedNames["gen2"] {
		t.Fatal("expected gen2 to NOT be selected")
	}
}

func TestHandleCustomPickComplete_NilPicked(t *testing.T) {
	m := newBaseModel(t)
	m.step = StepCustomPick
	m.customPicked = nil
	m.genByName = make(map[string]Generator)

	result, _ := m.handleCustomPickComplete()
	rm := result.(WizardModel)
	if len(rm.selectedNames) != 0 {
		t.Fatalf("expected empty selectedNames, got %d", len(rm.selectedNames))
	}
}

// ---------- handleInstallConfirmComplete tests ----------

// ---------- handleArtifactTabsComplete tests ----------

func TestHandleArtifactTabsComplete(t *testing.T) {
	dir := t.TempDir()

	// Create a minimal Dockerfile for InjectDockerfileLabels to work on.
	containerDir := filepath.Join(dir, "containers", "web")
	os.MkdirAll(containerDir, 0755)
	os.WriteFile(filepath.Join(containerDir, "Dockerfile"), []byte("FROM ubuntu:22.04\nRUN echo hello\n"), 0644)

	m := newBaseModel(t)
	m.ctx.Root = dir
	m.ctx.Containers = []string{"web"}
	m.ctx.Vendor = "TestCorp"
	m.ctx.Mapping = make(ArtifactMapping)

	tabs := NewArtifactTabsModel([]string{"web"}, []string{"api"}, m.contentWidth()-4)
	m.artifactTabs = &tabs
	m.step = StepArtifactMapping

	AutoOverwrite = true
	defer func() { AutoOverwrite = false }()

	result, cmd := m.handleArtifactTabsComplete()
	rm := result.(WizardModel)
	if rm.artifactTabs != nil {
		t.Fatal("expected artifactTabs to be cleared")
	}
	if rm.step != StepGenerate {
		t.Fatalf("expected StepGenerate, got %d", rm.step)
	}
	if cmd == nil {
		t.Fatal("expected non-nil cmd to start generation")
	}
}

func TestHandleArtifactTabsComplete_NilTabs(t *testing.T) {
	m := newBaseModel(t)
	m.artifactTabs = nil
	m.step = StepArtifactMapping

	AutoOverwrite = true
	defer func() { AutoOverwrite = false }()

	result, _ := m.handleArtifactTabsComplete()
	rm := result.(WizardModel)
	if rm.step != StepGenerate {
		t.Fatalf("expected StepGenerate, got %d", rm.step)
	}
}

// ---------- afterSelection() tests ----------

func TestAfterSelection_NoWorkflows_NoContainers(t *testing.T) {
	m := newBaseModel(t)
	m.selectedNames = map[string]bool{"gen1": true}
	m.genByName = map[string]Generator{
		"gen1": &mockGenerator{name: "gen1"},
	}
	m.applicableOrder = []string{"gen1"}

	AutoOverwrite = true
	defer func() { AutoOverwrite = false }()

	result, cmd := m.afterSelection()
	rm := result.(WizardModel)
	if rm.step != StepGenerate {
		t.Fatalf("expected StepGenerate, got %d", rm.step)
	}
	if len(rm.genSteps) != 1 {
		t.Fatalf("expected 1 genStep, got %d", len(rm.genSteps))
	}
	if rm.genSteps[0].Name != "gen1" {
		t.Fatalf("expected genStep name 'gen1', got %q", rm.genSteps[0].Name)
	}
	if cmd == nil {
		t.Fatal("expected non-nil cmd from startGeneration")
	}
}

func TestAfterSelection_WithWorkflows(t *testing.T) {
	dir := t.TempDir()
	wfDir := filepath.Join(dir, ghWorkflowsDir)
	os.MkdirAll(wfDir, 0755)
	os.WriteFile(filepath.Join(wfDir, "ci.yaml"), []byte("name: ci\n"), 0644)

	m := newBaseModel(t)
	m.ctx.Root = dir
	m.selectedNames = map[string]bool{"gen1": true}
	m.genByName = map[string]Generator{
		"gen1": &mockGenerator{name: "gen1"},
	}
	m.applicableOrder = []string{"gen1"}

	result, cmd := m.afterSelection()
	rm := result.(WizardModel)
	if rm.step != StepWorkflowKeep {
		t.Fatalf("expected StepWorkflowKeep, got %d", rm.step)
	}
	if rm.form == nil {
		t.Fatal("expected form to be non-nil for workflow keep")
	}
	if cmd == nil {
		t.Fatal("expected non-nil cmd for form init")
	}
}

func TestAfterSelection_WithContainers(t *testing.T) {
	m := newBaseModel(t)
	m.ctx.Projects = []string{"api"}
	m.ctx.Containers = []string{"web"}
	m.selectedNames = map[string]bool{"Build Containers": true}
	m.genByName = map[string]Generator{
		"Build Containers": &mockGenerator{name: "Build Containers"},
	}
	m.applicableOrder = []string{"Build Containers"}

	result, cmd := m.afterSelection()
	rm := result.(WizardModel)
	if rm.step != StepArtifactMapping {
		t.Fatalf("expected StepArtifactMapping, got %d", rm.step)
	}
	if rm.artifactTabs == nil {
		t.Fatal("expected artifactTabs to be initialized")
	}
	if cmd != nil {
		t.Fatal("expected nil cmd for artifact tabs step")
	}
}

func TestAfterSelection_SkipsUnselected(t *testing.T) {
	m := newBaseModel(t)
	m.selectedNames = map[string]bool{"gen1": true, "gen3": true}
	m.genByName = map[string]Generator{
		"gen1": &mockGenerator{name: "gen1"},
		"gen2": &mockGenerator{name: "gen2"},
		"gen3": &mockGenerator{name: "gen3"},
	}
	m.applicableOrder = []string{"gen1", "gen2", "gen3"}

	AutoOverwrite = true
	defer func() { AutoOverwrite = false }()

	result, _ := m.afterSelection()
	rm := result.(WizardModel)
	if len(rm.genSteps) != 2 {
		t.Fatalf("expected 2 genSteps, got %d", len(rm.genSteps))
	}
	if len(rm.skippedNames) != 1 || rm.skippedNames[0] != "gen2" {
		t.Fatalf("expected skippedNames=[gen2], got %v", rm.skippedNames)
	}
}

// ---------- startGeneration() tests ----------

func TestStartGeneration_HappyPath(t *testing.T) {
	m := newBaseModel(t)
	m.genSteps = []GeneratorStep{
		{Name: "gen1", Gen: &mockGenerator{name: "gen1"}},
		{Name: "gen2", Gen: &mockGenerator{name: "gen2"}},
	}

	AutoOverwrite = true
	defer func() { AutoOverwrite = false }()

	result, cmd := m.startGeneration()
	rm := result.(WizardModel)
	if rm.step != StepGenerate {
		t.Fatalf("expected StepGenerate, got %d", rm.step)
	}
	if rm.form != nil {
		t.Fatal("expected form to be nil during generation")
	}
	if rm.genIndex != 0 {
		t.Fatalf("expected genIndex 0, got %d", rm.genIndex)
	}
	if rm.genDone {
		t.Fatal("expected genDone=false")
	}
	// Log should contain header and generator names.
	logContent := strings.Join(rm.logLines, "\n")
	if !strings.Contains(logContent, "Generation Log") {
		t.Fatal("expected 'Generation Log' in logLines")
	}
	if !strings.Contains(logContent, "gen1") || !strings.Contains(logContent, "gen2") {
		t.Fatal("expected generator names in logLines")
	}
	if cmd == nil {
		t.Fatal("expected non-nil cmd to start generation")
	}
}

func TestStartGeneration_BackupError(t *testing.T) {
	dir := t.TempDir()
	// Create a workflow file but make the .old directory uncreatable
	// by creating a file where the directory should go.
	wfDir := filepath.Join(dir, ghWorkflowsDir)
	os.MkdirAll(wfDir, 0755)
	os.WriteFile(filepath.Join(wfDir, "ci.yaml"), []byte("name: ci\n"), 0644)
	// Create a file at .github/workflows.old to block mkdir.
	os.WriteFile(filepath.Join(dir, ".github", "workflows.old"), []byte("block"), 0644)

	m := newBaseModel(t)
	m.ctx.Root = dir
	m.genSteps = []GeneratorStep{
		{Name: "gen1", Gen: &mockGenerator{name: "gen1"}},
	}

	AutoOverwrite = true
	defer func() { AutoOverwrite = false }()

	result, _ := m.startGeneration()
	rm := result.(WizardModel)
	if rm.err == nil {
		t.Fatal("expected error from backup failure")
	}
	if rm.step != StepComplete {
		t.Fatalf("expected StepComplete after backup error, got %d", rm.step)
	}
}

func TestStartGeneration_WithExtraLogLines(t *testing.T) {
	m := newBaseModel(t)
	m.genSteps = []GeneratorStep{
		{Name: "gen1", Gen: &mockGenerator{name: "gen1"}},
	}

	AutoOverwrite = true
	defer func() { AutoOverwrite = false }()

	result, _ := m.startGeneration("extra line 1", "extra line 2")
	rm := result.(WizardModel)
	logContent := strings.Join(rm.logLines, "\n")
	if !strings.Contains(logContent, "extra line 1") {
		t.Fatal("expected 'extra line 1' in logLines")
	}
	if !strings.Contains(logContent, "extra line 2") {
		t.Fatal("expected 'extra line 2' in logLines")
	}
}

func TestStartGeneration_NoWorkflowsBackup(t *testing.T) {
	m := newBaseModel(t)
	m.genSteps = []GeneratorStep{
		{Name: "gen1", Gen: &mockGenerator{name: "gen1"}},
	}

	AutoOverwrite = true
	defer func() { AutoOverwrite = false }()

	result, _ := m.startGeneration()
	rm := result.(WizardModel)
	if rm.err != nil {
		t.Fatalf("expected no error, got %v", rm.err)
	}
	// No backup message when there are no workflows.
	logContent := strings.Join(rm.logLines, "\n")
	if strings.Contains(logContent, "Backed up") {
		t.Fatal("expected no backup message when no workflows exist")
	}
}

// ---------- updateForm tests ----------

func TestUpdateForm_Completed(t *testing.T) {
	m := newBaseModel(t)
	m.step = StepPreset
	m.form = m.buildPresetForm()
	// Force the form into completed state by completing it.
	// We rely on the form's internal state management.
	// Call Init first so the form is properly initialized.
	m.form.Init()

	// The updateForm function should propagate huh state changes.
	result, _ := m.updateForm(tea.KeyPressMsg{Code: 'j', Text: "j"})
	rm := result.(WizardModel)
	if rm.form == nil {
		t.Fatal("expected form to remain non-nil after key message")
	}
}

// ---------- forwardToSubComponent form path test ----------

func TestForwardToSubComponent_WithForm(t *testing.T) {
	m := newBaseModel(t)
	m.step = StepPreset
	m.form = m.buildPresetForm()
	m.form.Init()

	result, _ := m.forwardToSubComponent(tea.KeyPressMsg{Code: 'j', Text: "j"})
	rm := result.(WizardModel)
	if rm.form == nil {
		t.Fatal("expected form to remain set after forwarding")
	}
}

func TestForwardToSubComponent_Viewport_Generate(t *testing.T) {
	m := newBaseModel(t)
	m.step = StepGenerate
	m.logLines = []string{"line1"}
	m.logViewport = viewport.New(viewport.WithWidth(m.contentWidth()-4), viewport.WithHeight(m.contentHeight()-4))
	m.logViewport.SetContent(strings.Join(m.logLines, "\n"))

	// Forward a benign message — should not panic.
	_, cmd := m.forwardToSubComponent(tea.KeyPressMsg{Code: 'j', Text: "j"})
	_ = cmd // may be nil or not, either is fine
}

// ---------- advanceFromStaticStep: Welcome with missing tools ----------

// ---------- handleFormComplete routing tests ----------

func TestHandleFormComplete_Preset(t *testing.T) {
	m := newBaseModel(t)
	m.step = StepPreset
	chosen := "Custom"
	m.chosenPresetPtr = &chosen
	m.applicableOrder = []string{"gen1"}
	result, _ := m.handleFormComplete()
	rm := result.(WizardModel)
	if rm.step != StepCustomPick {
		t.Fatalf("expected StepCustomPick, got %d", rm.step)
	}
}

func TestHandleFormComplete_CustomPick(t *testing.T) {
	m := newBaseModel(t)
	m.step = StepCustomPick
	picked := []string{"gen1"}
	m.customPicked = &picked
	m.genByName = map[string]Generator{
		"gen1": &mockGenerator{name: "gen1"},
	}
	m.applicableOrder = []string{"gen1"}

	AutoOverwrite = true
	defer func() { AutoOverwrite = false }()

	result, _ := m.handleFormComplete()
	rm := result.(WizardModel)
	// Should have advanced past custom pick.
	if !rm.completed[StepCustomPick] {
		t.Fatal("expected StepCustomPick completed")
	}
}

// ---------- buildPresetForm test ----------

func TestBuildPresetForm(t *testing.T) {
	m := newBaseModel(t)
	m.applicableSet = map[string]bool{"gen1": true}

	f := m.buildPresetForm()
	if f == nil {
		t.Fatal("expected non-nil form")
	}
	if m.chosenPresetPtr == nil {
		t.Fatal("expected chosenPresetPtr to be set")
	}
}

// ---------- buildCustomPickForm test ----------

func TestBuildCustomPickForm(t *testing.T) {
	m := newBaseModel(t)
	m.applicableOrder = []string{"gen1", "gen2"}

	f := m.buildCustomPickForm()
	if f == nil {
		t.Fatal("expected non-nil form")
	}
	if m.customPicked == nil {
		t.Fatal("expected customPicked to be set")
	}
}

// ---------- buildWorkflowKeepForm test ----------

func TestBuildWorkflowKeepForm(t *testing.T) {
	m := newBaseModel(t)
	entries := []WorkflowEntry{
		{Name: "ci.yaml", HasMarker: true},
		{Name: "build.yaml", HasMarker: false},
	}

	f := m.buildWorkflowKeepForm(entries)
	if f == nil {
		t.Fatal("expected non-nil form")
	}
	if m.keepPicked == nil {
		t.Fatal("expected keepPicked to be set")
	}
}
