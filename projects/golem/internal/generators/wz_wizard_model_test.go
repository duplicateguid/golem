package generators

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"charm.land/bubbles/v2/spinner"
	tea "charm.land/bubbletea/v2"
	"charm.land/huh/v2"
)

// wzCollectMsgs invokes cmd and flattens any tea.BatchMsg it produces into the
// concrete messages emitted by the individual sub-commands. It never runs a
// tea.Program, so the closures execute synchronously and deterministically.
func wzCollectMsgs(cmd tea.Cmd) []tea.Msg {
	if cmd == nil {
		return nil
	}
	msg := cmd()
	if batch, ok := msg.(tea.BatchMsg); ok {
		var out []tea.Msg
		for _, c := range batch {
			out = append(out, wzCollectMsgs(c)...)
		}
		return out
	}
	return []tea.Msg{msg}
}

// wzHasMsgType reports whether msgs contains a message whose concrete type name
// contains want.
func wzContainsTransitionTick(msgs []tea.Msg) bool {
	for _, m := range msgs {
		if _, ok := m.(transitionTickMsg); ok {
			return true
		}
	}
	return false
}

// ---------- Init ----------

func TestWzInit(t *testing.T) {
	m := NewGenerateWizardModel(t.TempDir(), "5.0.0")
	cmd := m.Init()
	if cmd == nil {
		t.Fatal("expected non-nil batch cmd from Init")
	}
	// The batch must produce at least one message when drained (window-size
	// request + workspace scan + spinner tick), and one of them is the
	// workspace scan result.
	msgs := wzCollectMsgs(cmd)
	if len(msgs) == 0 {
		t.Fatal("expected Init batch to yield messages")
	}
	foundScan := false
	for _, msg := range msgs {
		if _, ok := msg.(workspaceScanDoneMsg); ok {
			foundScan = true
		}
	}
	if !foundScan {
		t.Fatal("expected Init batch to include a workspaceScanDoneMsg")
	}
}

// ---------- Update dispatch ----------

func TestWzUpdateDispatch(t *testing.T) {
	t.Run("window size", func(t *testing.T) {
		m := NewGenerateWizardModel(t.TempDir(), "5.0.0")
		res, _ := m.Update(tea.WindowSizeMsg{Width: 111, Height: 42})
		rm := res.(WizardModel)
		if rm.width != 111 {
			t.Fatalf("expected width 111, got %d", rm.width)
		}
		if rm.height != 42 {
			t.Fatalf("expected height 42, got %d", rm.height)
		}
	})

	t.Run("spinner tick while loading", func(t *testing.T) {
		m := NewGenerateWizardModel(t.TempDir(), "5.0.0") // ctx nil → loading
		res, cmd := m.Update(spinner.TickMsg{})
		if _, ok := res.(WizardModel); !ok {
			t.Fatalf("expected WizardModel, got %T", res)
		}
		if cmd == nil {
			t.Fatal("expected spinner to keep ticking while loading")
		}
	})

	t.Run("enter advances welcome step", func(t *testing.T) {
		m := newBaseModel(t)
		m.step = StepWelcome
		res, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
		rm := res.(WizardModel)
		if rm.step != StepPreset {
			t.Fatalf("expected StepPreset after enter, got %d", rm.step)
		}
		if !rm.completed[StepWelcome] {
			t.Fatal("expected StepWelcome to be completed")
		}
		if cmd == nil {
			t.Fatal("expected non-nil cmd for preset form")
		}
	})

	t.Run("workspace scan done stores context", func(t *testing.T) {
		m := NewGenerateWizardModel(t.TempDir(), "5.0.0")
		ctx := &WizardContext{Root: "/scan/root"}
		msg := workspaceScanDoneMsg{
			ctx:           ctx,
			genByName:     map[string]Generator{"g": &mockGenerator{name: "g"}},
			applicableSet: map[string]bool{"g": true},
		}
		res, _ := m.Update(msg)
		rm := res.(WizardModel)
		if rm.ctx != ctx {
			t.Fatal("expected ctx to be stored from scan message")
		}
		if !rm.applicableSet["g"] {
			t.Fatal("expected applicableSet copied from scan message")
		}
		if rm.step != StepWelcome {
			t.Fatalf("expected StepWelcome after scan, got %d", rm.step)
		}
	})

	t.Run("form complete routed", func(t *testing.T) {
		m := newBaseModel(t)
		m.step = StepWelcome // unhandled by handleFormComplete → returns m, nil
		res, cmd := m.Update(formCompleteMsg{})
		if _, ok := res.(WizardModel); !ok {
			t.Fatalf("expected WizardModel, got %T", res)
		}
		if cmd != nil {
			t.Fatal("expected nil cmd for form complete on non-form step")
		}
	})

	t.Run("gen step done advances", func(t *testing.T) {
		dir := t.TempDir()
		m := newBaseModel(t)
		m.ctx.Root = dir
		m.genSteps = []GeneratorStep{{Name: "g1"}, {Name: "g2"}}
		res, cmd := m.Update(genStepDoneMsg{name: "g1", output: "ok"})
		rm := res.(WizardModel)
		if rm.genIndex != 1 {
			t.Fatalf("expected genIndex 1, got %d", rm.genIndex)
		}
		if rm.filesCreated != 1 {
			t.Fatalf("expected filesCreated 1, got %d", rm.filesCreated)
		}
		if cmd == nil {
			t.Fatal("expected cmd to run next generator")
		}
	})

	t.Run("gen step error finishes", func(t *testing.T) {
		m := newBaseModel(t)
		m.genSteps = []GeneratorStep{{Name: "g1"}}
		res, _ := m.Update(genStepErrorMsg{name: "g1", err: errors.New("boom")})
		rm := res.(WizardModel)
		if rm.err == nil {
			t.Fatal("expected err set after gen step error")
		}
		if rm.step != StepComplete {
			t.Fatalf("expected StepComplete, got %d", rm.step)
		}
	})

	t.Run("unknown message forwarded to subcomponent", func(t *testing.T) {
		m := newBaseModel(t)
		m.step = StepWelcome // no form, no tabs → default path returns m, nil
		type wzBogusMsg struct{}
		res, cmd := m.Update(wzBogusMsg{})
		if _, ok := res.(WizardModel); !ok {
			t.Fatalf("expected WizardModel, got %T", res)
		}
		if cmd != nil {
			t.Fatal("expected nil cmd for unhandled message at welcome step")
		}
	})
}

// ---------- View ----------

func TestWzViewReturnsAltScreenView(t *testing.T) {
	m := newBaseModel(t)
	m.step = StepWelcome
	m.width = 100 // <= MaxContentWidth+8 so we exercise the non-centered return

	view := m.View()
	if !view.AltScreen {
		t.Fatal("expected wizard View to enable AltScreen")
	}
	rendered := view.Content
	if !strings.Contains(rendered, "Welcome") {
		t.Fatalf("expected rendered view to include the Welcome progress label, got:\n%s", rendered)
	}
	if strings.TrimSpace(rendered) == "" {
		t.Fatal("expected non-empty rendered content")
	}
}

// ---------- initWorkspace command ----------

func TestWzInitWorkspaceCmd(t *testing.T) {
	// A bare workspace makes the always-applicable generators (docs, gitignore,
	// etc.) detect while the workspace-dependent ones (docker/helm/build) do
	// not, exercising both branches of the scan loop.
	dir := t.TempDir()
	m := NewGenerateWizardModel(dir, "5.2.1")

	cmd := m.initWorkspace()
	if cmd == nil {
		t.Fatal("expected non-nil initWorkspace cmd")
	}
	msg := cmd()
	scan, ok := msg.(workspaceScanDoneMsg)
	if !ok {
		t.Fatalf("expected workspaceScanDoneMsg, got %T", msg)
	}
	if scan.ctx == nil {
		t.Fatal("expected scan to carry a WizardContext")
	}
	if scan.ctx.Root != dir {
		t.Fatalf("expected ctx.Root %q, got %q", dir, scan.ctx.Root)
	}
	if scan.ctx.MajorVersion != "5" {
		t.Fatalf("expected MajorVersion 5, got %q", scan.ctx.MajorVersion)
	}
	if len(scan.allGenerators) == 0 {
		t.Fatal("expected allGenerators to be populated")
	}
	if len(scan.genByName) != len(scan.allGenerators) {
		t.Fatalf("expected genByName to index every generator: %d vs %d",
			len(scan.genByName), len(scan.allGenerators))
	}
	if len(scan.applicableOrder) == 0 {
		t.Fatal("expected at least one applicable generator in a bare workspace")
	}
	if len(scan.notApplicable) == 0 {
		t.Fatal("expected at least one non-applicable generator in a bare workspace")
	}
	// applicableSet and applicableOrder must agree.
	for _, name := range scan.applicableOrder {
		if !scan.applicableSet[name] {
			t.Fatalf("applicableOrder lists %q but applicableSet omits it", name)
		}
	}
}

// ---------- runNextGenerator command ----------

func TestWzRunNextGeneratorCmd(t *testing.T) {
	t.Run("success emits done message", func(t *testing.T) {
		gen := &mockGenerator{name: "g1"}
		m := newBaseModel(t)
		m.genSteps = []GeneratorStep{{Name: "g1", Gen: gen}}
		m.genIndex = 0

		cmd := m.runNextGenerator()
		if cmd == nil {
			t.Fatal("expected non-nil cmd")
		}
		msg := cmd()
		done, ok := msg.(genStepDoneMsg)
		if !ok {
			t.Fatalf("expected genStepDoneMsg, got %T", msg)
		}
		if done.name != "g1" {
			t.Fatalf("expected done for g1, got %q", done.name)
		}
		if !gen.generated {
			t.Fatal("expected generator Generate to have run")
		}
		if !gen.confirmed {
			t.Fatal("expected generator to be pre-confirmed")
		}
	})

	t.Run("error emits error message", func(t *testing.T) {
		gen := &mockGenerator{name: "boomgen", generateErr: errors.New("kaboom")}
		m := newBaseModel(t)
		m.genSteps = []GeneratorStep{{Name: "boomgen", Gen: gen}}
		m.genIndex = 0

		msg := m.runNextGenerator()()
		errMsg, ok := msg.(genStepErrorMsg)
		if !ok {
			t.Fatalf("expected genStepErrorMsg, got %T", msg)
		}
		if errMsg.name != "boomgen" {
			t.Fatalf("expected error for boomgen, got %q", errMsg.name)
		}
		if errMsg.err == nil || !strings.Contains(errMsg.err.Error(), "kaboom") {
			t.Fatalf("expected wrapped kaboom error, got %v", errMsg.err)
		}
	})

	t.Run("no command past the last step", func(t *testing.T) {
		m := newBaseModel(t)
		m.genSteps = []GeneratorStep{{Name: "g1"}}
		m.genIndex = 1 // past the end
		if cmd := m.runNextGenerator(); cmd != nil {
			t.Fatal("expected nil cmd when genIndex is past the last step")
		}
	})
}

// ---------- startGeneration command + backup branch ----------

func TestWzStartGenerationEmitsStartGenMsg(t *testing.T) {
	dir := t.TempDir()
	// Seed an unmarked workflow so BackupUnmarkedWorkflows reports count > 0.
	wfDir := filepath.Join(dir, ghWorkflowsDir)
	if err := os.MkdirAll(wfDir, 0o755); err != nil {
		t.Fatalf("mkdir workflows: %v", err)
	}
	if err := os.WriteFile(filepath.Join(wfDir, "ci.yaml"), []byte("name: ci\n"), 0o644); err != nil {
		t.Fatalf("write workflow: %v", err)
	}

	m := newBaseModel(t)
	m.ctx.Root = dir
	m.genSteps = []GeneratorStep{{Name: "g1", Gen: &mockGenerator{name: "g1"}}}

	prev := AutoOverwrite
	t.Cleanup(func() { AutoOverwrite = prev })

	res, cmd := m.startGeneration()
	rm := res.(WizardModel)
	if rm.err != nil {
		t.Fatalf("expected no error, got %v", rm.err)
	}
	logContent := strings.Join(rm.logLines, "\n")
	if !strings.Contains(logContent, "Backed up") {
		t.Fatalf("expected a backup log line for the unmarked workflow, got:\n%s", logContent)
	}
	if cmd == nil {
		t.Fatal("expected non-nil cmd from startGeneration")
	}
	msg := cmd()
	if _, ok := msg.(startGenMsg); !ok {
		t.Fatalf("expected startGenMsg, got %T", msg)
	}
}

// ---------- startPresetSelection batch ----------

func TestWzStartPresetSelectionEmitsTransitionTick(t *testing.T) {
	m := newBaseModel(t)
	m.applicableSet = map[string]bool{}
	res, cmd := m.startPresetSelection()
	rm := res.(WizardModel)
	if rm.step != StepPreset {
		t.Fatalf("expected StepPreset, got %d", rm.step)
	}
	if rm.form == nil {
		t.Fatal("expected preset form to be built")
	}
	if !rm.transitioning {
		t.Fatal("expected transitioning=true")
	}
	if cmd == nil {
		t.Fatal("expected non-nil batch cmd")
	}
	if !wzContainsTransitionTick(wzCollectMsgs(cmd)) {
		t.Fatal("expected batch to include a transitionTickMsg")
	}
}

// ---------- updateForm terminal states ----------

func TestWzUpdateFormTerminalStates(t *testing.T) {
	cases := []struct {
		name    string
		state   huh.FormState
		wantMsg tea.Msg
	}{
		{"completed", huh.StateCompleted, formCompleteMsg{}},
		{"aborted", huh.StateAborted, formCancelMsg{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := newBaseModel(t)
			m.step = StepPreset
			m.form = m.buildPresetForm()
			// A non-normal state makes huh.Form.Update a no-op, so updateForm
			// observes the terminal state and emits the matching signal.
			m.form.State = tc.state

			res, cmd := m.updateForm(tea.KeyPressMsg{Code: 'j', Text: "j"})
			if _, ok := res.(WizardModel); !ok {
				t.Fatalf("expected WizardModel, got %T", res)
			}
			if cmd == nil {
				t.Fatal("expected non-nil signal cmd")
			}
			got := cmd()
			switch tc.wantMsg.(type) {
			case formCompleteMsg:
				if _, ok := got.(formCompleteMsg); !ok {
					t.Fatalf("expected formCompleteMsg, got %T", got)
				}
			case formCancelMsg:
				if _, ok := got.(formCancelMsg); !ok {
					t.Fatalf("expected formCancelMsg, got %T", got)
				}
			}
		})
	}
}

// ---------- handleFormComplete remaining routes ----------

func TestWzHandleFormCompleteRoutesKeepAndArtifacts(t *testing.T) {
	prev := AutoOverwrite
	t.Cleanup(func() { AutoOverwrite = prev })
	AutoOverwrite = true

	t.Run("workflow keep step", func(t *testing.T) {
		m := newBaseModel(t)
		m.step = StepWorkflowKeep
		empty := []string{}
		m.keepPicked = &empty
		res, _ := m.handleFormComplete()
		rm := res.(WizardModel)
		if !rm.completed[StepWorkflowKeep] {
			t.Fatal("expected StepWorkflowKeep completed")
		}
		// With no containers/projects, keep-complete proceeds to generation.
		if rm.step != StepGenerate {
			t.Fatalf("expected StepGenerate, got %d", rm.step)
		}
	})

	t.Run("artifact mapping step", func(t *testing.T) {
		m := newBaseModel(t)
		m.step = StepArtifactMapping
		tabs := NewArtifactTabsModel(nil, nil, 40)
		m.artifactTabs = &tabs
		res, _ := m.handleFormComplete()
		rm := res.(WizardModel)
		if rm.artifactTabs != nil {
			t.Fatal("expected artifactTabs cleared after completion")
		}
		if rm.step != StepGenerate {
			t.Fatalf("expected StepGenerate, got %d", rm.step)
		}
	})
}

// ---------- buildPresetForm pre-selection + form commands ----------

func TestWzBuildPresetFormPreselectAndCmds(t *testing.T) {
	m := newBaseModel(t)
	// Mark the first generator of the first preset as applicable but not yet
	// configured so the pre-selection loop selects that preset and breaks.
	presets := Presets()
	if len(presets) == 0 || len(presets[0].Generators) == 0 {
		t.Fatal("expected at least one preset with generators")
	}
	firstGen := presets[0].Generators[0]
	m.applicableSet = map[string]bool{firstGen: true}
	m.ctx.Existing = map[string]bool{} // nothing configured → PresetNotConfigured

	f := m.buildPresetForm()
	if f == nil {
		t.Fatal("expected non-nil preset form")
	}
	if m.chosenPresetPtr == nil {
		t.Fatal("expected chosenPresetPtr to be allocated")
	}
	if f.SubmitCmd == nil || f.CancelCmd == nil {
		t.Fatal("expected submit/cancel commands to be wired")
	}
	if _, ok := f.SubmitCmd().(formCompleteMsg); !ok {
		t.Fatal("expected SubmitCmd to emit formCompleteMsg")
	}
	if _, ok := f.CancelCmd().(formCancelMsg); !ok {
		t.Fatal("expected CancelCmd to emit formCancelMsg")
	}
}

func TestWzBuildCustomPickFormCmds(t *testing.T) {
	m := newBaseModel(t)
	m.applicableOrder = []string{"gen1", "gen2"}
	f := m.buildCustomPickForm()
	if m.customPicked == nil {
		t.Fatal("expected customPicked to be allocated")
	}
	if _, ok := f.SubmitCmd().(formCompleteMsg); !ok {
		t.Fatal("expected SubmitCmd to emit formCompleteMsg")
	}
	if _, ok := f.CancelCmd().(formCancelMsg); !ok {
		t.Fatal("expected CancelCmd to emit formCancelMsg")
	}
}

func TestWzBuildWorkflowKeepFormCmds(t *testing.T) {
	m := newBaseModel(t)
	entries := []WorkflowEntry{
		{Name: "ci.yaml", HasMarker: true},
		{Name: "build.yaml", HasMarker: false},
	}
	f := m.buildWorkflowKeepForm(entries)
	if m.keepPicked == nil {
		t.Fatal("expected keepPicked to be allocated")
	}
	if _, ok := f.SubmitCmd().(formCompleteMsg); !ok {
		t.Fatal("expected SubmitCmd to emit formCompleteMsg")
	}
	if _, ok := f.CancelCmd().(formCancelMsg); !ok {
		t.Fatal("expected CancelCmd to emit formCancelMsg")
	}
}

// ---------- applyWorkflowKeepDecisions error branches ----------

func TestWzApplyWorkflowKeepDecisionsErrors(t *testing.T) {
	dir := t.TempDir()
	wfDir := filepath.Join(dir, ghWorkflowsDir)
	if err := os.MkdirAll(wfDir, 0o755); err != nil {
		t.Fatalf("mkdir workflows: %v", err)
	}

	// "keep" an entry whose file is missing → AddKeepMarker fails (read error).
	// "delete" an entry that is a non-empty directory → os.Remove fails with a
	// non-IsNotExist error (ENOTEMPTY).
	nonEmptyDir := filepath.Join(wfDir, "dir.yaml")
	if err := os.MkdirAll(nonEmptyDir, 0o755); err != nil {
		t.Fatalf("mkdir entry: %v", err)
	}
	if err := os.WriteFile(filepath.Join(nonEmptyDir, "child"), []byte("x"), 0o644); err != nil {
		t.Fatalf("write child: %v", err)
	}

	entries := []WorkflowEntry{
		{Name: "missing.yaml", HasMarker: false}, // to keep, but file absent
		{Name: "dir.yaml", HasMarker: false},     // to delete, but it's a dir
	}
	keepSet := map[string]bool{"missing.yaml": true}

	errLines := applyWorkflowKeepDecisions(dir, entries, keepSet)
	if len(errLines) != 2 {
		t.Fatalf("expected 2 error log lines, got %d: %v", len(errLines), errLines)
	}
	joined := strings.Join(errLines, "\n")
	if !strings.Contains(joined, "Failed to mark missing.yaml") {
		t.Fatalf("expected mark failure line, got:\n%s", joined)
	}
	if !strings.Contains(joined, "Failed to delete dir.yaml") {
		t.Fatalf("expected delete failure line, got:\n%s", joined)
	}
}

// ---------- handleArtifactTabsComplete mapping loop + inject error ----------

func TestWzHandleArtifactTabsCompleteMappingAndInjectError(t *testing.T) {
	dir := t.TempDir()
	// Create the Dockerfile path as a DIRECTORY so FileExists reports it but
	// os.ReadFile fails with EISDIR, forcing InjectDockerfileLabels to error.
	if err := os.MkdirAll(filepath.Join(dir, "containers", "web", "Dockerfile"), 0o755); err != nil {
		t.Fatalf("mkdir dockerfile-as-dir: %v", err)
	}

	m := newBaseModel(t)
	m.ctx.Root = dir
	m.ctx.Containers = []string{"web"} // Dockerfile path is a dir → inject fails
	m.ctx.Vendor = "TestCorp"
	m.ctx.Mapping = make(ArtifactMapping)
	m.step = StepArtifactMapping

	tabs := NewArtifactTabsModel([]string{"web"}, []string{"api"}, 40)
	// Force a selection so Mapping() is non-empty and the copy loop body runs.
	tabs.selections["web"] = []bool{true}
	m.artifactTabs = &tabs

	prev := AutoOverwrite
	t.Cleanup(func() { AutoOverwrite = prev })
	AutoOverwrite = true

	res, cmd := m.handleArtifactTabsComplete()
	rm := res.(WizardModel)
	if rm.artifactTabs != nil {
		t.Fatal("expected artifactTabs cleared")
	}
	// The container→project mapping must have been copied into the context.
	if got := rm.ctx.Mapping["web"]; len(got) != 1 || got[0] != "api" {
		t.Fatalf("expected ctx.Mapping[web]=[api], got %v", got)
	}
	if rm.step != StepGenerate {
		t.Fatalf("expected StepGenerate, got %d", rm.step)
	}
	// The failed OCI-label injection must be surfaced in the generation log.
	if !strings.Contains(strings.Join(rm.logLines, "\n"), "failed to inject OCI labels for web") {
		t.Fatalf("expected inject warning in log, got:\n%s", strings.Join(rm.logLines, "\n"))
	}
	if cmd == nil {
		t.Fatal("expected non-nil cmd to start generation")
	}
}

// ---------- renderContent artifact-mapping form fallback ----------

func TestWzRenderContentArtifactMappingFormFallback(t *testing.T) {
	m := newBaseModel(t)
	m.step = StepArtifactMapping
	m.artifactTabs = nil // fall through to the form branch
	m.form = m.buildPresetForm()
	m.form.Init()

	body := m.renderContent()
	if strings.TrimSpace(body) == "" {
		t.Fatal("expected non-empty rendered form fallback for artifact mapping step")
	}
}

// ---------- keyHints ----------

func TestWzKeyHints(t *testing.T) {
	cases := []struct {
		name string
		step WizardStep
		want string
	}{
		{"artifact mapping", StepArtifactMapping, "q quit"},
		{"unknown default", WizardStep(999), ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := WizardModel{step: tc.step}
			got := m.keyHints()
			if got != tc.want {
				t.Fatalf("keyHints(%d) = %q, want %q", tc.step, got, tc.want)
			}
		})
	}
}
