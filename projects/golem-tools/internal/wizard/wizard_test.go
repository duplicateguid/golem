package wizard

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/huh/v2"

	"github.com/duplicateguid/golem/projects/golem-tools/internal/install"
	"github.com/duplicateguid/golem/projects/golem-tools/internal/status"
	"github.com/duplicateguid/golem/projects/golem-tools/internal/sys"
	"github.com/duplicateguid/golem/projects/golem-tools/internal/ui"
	"github.com/duplicateguid/golem/projects/golem-tools/manifest"
)

func wizardManifest(t *testing.T) manifest.Manifest {
	t.Helper()
	m, err := manifest.Parse([]byte("registries:\n  - type: standard\n    ref: v4.320.0\npackages:\n"+
		"  - name: cli/cli@v2.65.0\n    tags: [required]\n"+
		"  - name: privtool@v1.2.0\n    tags: [required]\n"+
		"  - name: jqlang/jq@jq-1.7.1\n    tags: [required]\n"+
		"  - name: mikefarah/yq@v4.40.0\n    tags: [required]\n"+
		"  - name: docker/cli@v27.5.1\n    tags: [required]\n"), "v2.60.1")
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func wizardStatuses(t *testing.T, m manifest.Manifest) []status.ToolStatus {
	t.Helper()
	core := &status.CoreReport{SchemaVersion: 1, Tools: []status.CoreTool{
		{Binary: "gh", Found: "2.70.0", Verdict: "in-range"},
		{Binary: "privtool", Found: "0.9.0", Verdict: "out-of-range"},
		{Binary: "jq", Verdict: "missing"},
		{Binary: "docker", Found: "27.5.1", Verdict: "in-range"},
	}}
	return status.Collect(m, core, sys.Env{LookPath: func(string) (string, error) { return "", errors.New("no") }})
}

func TestBuildChoices(t *testing.T) {
	m := wizardManifest(t)
	choices := BuildChoices(wizardStatuses(t, m), m)
	if len(choices.Tools) != 4 {
		t.Fatalf("tools = %+v, want the four installable tools", choices.Tools)
	}
	want := []struct {
		key, label string
		pre        bool
	}{
		{"gh", "gh        2.70.0 → 2.65.0  ok", false},
		{"privtool", "privtool  0.9.0 → 1.2.0  below minimum", true},
		{"jq", "jq        — → 1.7.1  missing", true},
		{"yq", "yq        — → 4.40.0  not installed", true},
	}
	for i, w := range want {
		c := choices.Tools[i]
		if c.Key != w.key || c.Label != w.label || c.Preselected != w.pre {
			t.Errorf("choice %d = %+v, want %+v", i, c, w)
		}
	}
	if !slices.Equal(choices.CheckOnly, []string{"docker"}) {
		t.Errorf("check-only = %v, want docker", choices.CheckOnly)
	}
	if got := BuildChoices(nil, m); len(got.Tools) != 0 || len(got.CheckOnly) != 0 {
		t.Errorf("no statuses = %+v, want nothing", got)
	}
}

func TestAnswersAndSelectionToPlan(t *testing.T) {
	m := wizardManifest(t)
	a := NewAnswers(BuildChoices(wizardStatuses(t, m), m))
	if got := a.All(); !slices.Equal(got, []string{"privtool", "jq", "yq"}) {
		t.Fatalf("preselected = %v", got)
	}
	cases := []struct {
		name     string
		selected []string
		want     []string
		wantErr  bool
	}{
		{name: "nothing", selected: nil, want: []string{}},
		{name: "manifest order", selected: []string{"yq", "jq", "privtool"}, want: []string{"privtool", "jq", "yq"}},
		{name: "docker is check-only", selected: []string{"docker"}, wantErr: true},
		{name: "unknown", selected: []string{"nope"}, wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p, err := SelectionToPlan(m, tc.selected)
			if (err != nil) != tc.wantErr {
				t.Fatalf("err = %v", err)
			}
			if !tc.wantErr && !slices.Equal(append([]string{}, p.Binaries()...), tc.want) {
				t.Fatalf("plan = %v, want %v", p.Binaries(), tc.want)
			}
		})
	}
}

func TestFormTogglesBoundSelection(t *testing.T) {
	m := wizardManifest(t)
	choices := BuildChoices(wizardStatuses(t, m), m)
	a := NewAnswers(choices)
	form := NewForm(choices, a).WithTheme(ui.Styler{}.FormTheme())
	form.Init()
	// The cursor starts on the first preselected option (privtool); space
	// deselects it.
	var model huh.Model = form
	model, _ = model.Update(tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
	if got := a.Selected; !slices.Equal(got, []string{"jq", "yq"}) {
		t.Fatalf("after toggling privtool off: %v, want [jq yq]", got)
	}
	// Up to gh and select it.
	model, _ = model.Update(tea.KeyPressMsg{Code: tea.KeyUp})
	_, _ = model.Update(tea.KeyPressMsg{Code: 'x', Text: "x"})
	if got := a.Selected; !slices.Equal(got, []string{"gh", "jq", "yq"}) {
		t.Fatalf("after selecting gh: %v, want [gh jq yq]", got)
	}
	if view := form.View(); !strings.Contains(view, "Tools") || strings.Contains(view, "Required by golem core") {
		t.Errorf("view lacks the single tools group:\n%s", view)
	}
}

func TestConfirmTitleAndToolsText(t *testing.T) {
	if got := confirmTitle(nil); !strings.Contains(got, "Nothing selected") {
		t.Errorf("empty confirm = %q", got)
	}
	if got := confirmTitle([]string{"gh", "jq"}); got != "Install 2 tool(s): gh, jq?" {
		t.Errorf("confirm = %q", got)
	}
	d := toolsDescription(Choices{CheckOnly: []string{"docker"}})
	if !strings.Contains(d, "preselected") || !strings.Contains(d, "install them yourself: docker.") {
		t.Errorf("description = %q", d)
	}
	if d := toolsDescription(Choices{}); strings.Contains(d, "Check-only") {
		t.Errorf("description without check-only tools = %q", d)
	}
}

func TestNewFormWithoutInstallableTools(t *testing.T) {
	c := Choices{CheckOnly: []string{"docker"}}
	form := NewForm(c, NewAnswers(c)).WithTheme(ui.Styler{}.FormTheme())
	form.Init()
	if view := form.View(); !strings.Contains(view, "Tools") || strings.Contains(view, "[ ]") {
		t.Errorf("a form with nothing to select must show a note, not a selector:\n%s", view)
	}
}

func TestProgressModel(t *testing.T) {
	events := make(chan tea.Msg, EventBuffer)
	cancelled := 0
	m := NewProgressModel(events, func() { cancelled++ }, ui.Styler{})
	if m.Init() == nil {
		t.Fatal("Init must start the spinner and the event wait")
	}
	if view := m.View().Content; !strings.Contains(view, "· Install packages") {
		t.Errorf("a step not yet started must show as pending:\n%s", view)
	}
	steps := []tea.Msg{
		StepStartedMsg{Step: install.StepConfig},
		StepFinishedMsg{Step: install.StepConfig, Outcome: install.Outcome{Note: "/r/config"}},
		StepFinishedMsg{Step: install.StepAqua, Outcome: install.Outcome{Skipped: true, Note: "already installed"}},
		StepStartedMsg{Step: install.StepPackages},
		StepFinishedMsg{Step: install.StepPackages, Outcome: install.Outcome{Err: errors.New("aqua install: exit 1")}},
	}
	var model tea.Model = m
	for _, msg := range steps {
		var cmd tea.Cmd
		model, cmd = model.Update(msg)
		if cmd == nil {
			t.Fatalf("%T must re-arm the event wait", msg)
		}
	}
	view := model.View().Content
	for _, want := range []string{"✓ Update the aqua global config (/r/config)", "- Prepare aqua (already installed)", "✗ Install packages (aqua install: exit 1)"} {
		if !strings.Contains(view, want) {
			t.Errorf("view lacks %q:\n%s", want, view)
		}
	}

	model, _ = model.Update(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	model, _ = model.Update(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	if cancelled != 1 || !strings.Contains(model.View().Content, "Cancelling") {
		t.Fatalf("ctrl+c cancelled %d times; want exactly once with a notice", cancelled)
	}
	model, cmd := model.Update(DoneMsg{Err: errors.New("boom")})
	if cmd == nil || cmd() != (tea.QuitMsg{}) {
		t.Fatal("DoneMsg must quit")
	}
	done, _, err := model.(ProgressModel).Finished()
	if !done || err == nil {
		t.Fatalf("Finished = %v, %v", done, err)
	}
	if _, cmd := model.Update(struct{}{}); cmd != nil {
		t.Error("unknown messages are ignored")
	}
}

func TestProgressRunningLineAndEventWait(t *testing.T) {
	events := make(chan tea.Msg, 1)
	m := NewProgressModel(events, func() {}, ui.Styler{})
	model, _ := m.Update(StepStartedMsg{Step: install.StepPackages})
	if !strings.Contains(model.View().Content, " Install packages") {
		t.Error("running step must show")
	}
	events <- DoneMsg{}
	if got, ok := m.wait()().(DoneMsg); !ok || got.Err != nil {
		t.Errorf("wait returned %#v", got)
	}
	tick := m.spinner.Tick()
	if _, cmd := m.Update(tick); cmd == nil {
		t.Error("spinner ticks must keep ticking")
	}
}

func TestTextReporter(t *testing.T) {
	var lines []string
	r := TextReporter{Out: func(s string) { lines = append(lines, s) }}
	r.Start(install.StepConfig)
	r.Finish(install.StepConfig, install.Outcome{Note: "ok"})
	r.Finish(install.StepAqua, install.Outcome{Skipped: true})
	r.Finish(install.StepPackages, install.Outcome{Err: errors.New("bad")})
	want := []string{"→ Update the aqua global config…", "✓ Update the aqua global config (ok)", "- Prepare aqua", "✗ Install packages (bad)"}
	if !slices.Equal(lines, want) {
		t.Fatalf("lines = %q, want %q", lines, want)
	}
}

// wizardFakeRunner plays aqua for RunProgress: `aqua install` fails.
type wizardFakeRunner struct{}

func (wizardFakeRunner) Run(_ context.Context, c sys.Command) error {
	if slices.Equal(c.Args, []string{"-v"}) {
		_, _ = io.WriteString(c.Stdout, "aqua version 2.60.1")
		return nil
	}
	if slices.Contains(c.Args, "install") {
		return errors.New("install failed")
	}
	return nil
}

func TestRunProgressHeadless(t *testing.T) {
	m := wizardManifest(t)
	home := t.TempDir()
	aqua := filepath.Join(t.TempDir(), "aqua")
	if err := os.WriteFile(aqua, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	vars := map[string]string{"HOME": home}
	env := sys.Env{Getenv: func(k string) string { return vars[k] }, Environ: func() []string { return nil },
		LookPath: func(b string) (string, error) {
			if b == "aqua" {
				return aqua, nil
			}
			return "", errors.New("no")
		}, HomeDir: func() (string, error) { return home, nil }}
	run := wizardFakeRunner{}
	e := &install.Engine{Manifest: m, Run: run, Env: env, Output: io.Discard,
		Options: install.Options{Home: home, StateDir: filepath.Join(home, "state")},
		Aqua:    install.Aqua{Version: "v2.60.1", MinVersion: "v2.47.0", Run: run, Env: env, Output: io.Discard}}
	plan, err := SelectionToPlan(m, []string{"gh"})
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	_, err = RunProgress(context.Background(), e, plan, ui.Styler{}, tea.WithInput(nil), tea.WithOutput(&out), tea.WithoutRenderer())
	if err == nil || !strings.Contains(err.Error(), "install failed") {
		t.Fatalf("err = %v, want the engine's failure", err)
	}
}
