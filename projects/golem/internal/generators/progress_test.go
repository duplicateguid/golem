package generators

import (
	"errors"
	"strings"
	"testing"
	"time"
)

// mockGenerator implements Generator for testing RunWithProgress.
type mockGenerator struct {
	name        string
	desc        string
	requires    []string
	detectVal   bool
	confirmed   bool
	promptErr   error
	generateErr error
	generated   bool
}

func (g *mockGenerator) Name() string          { return g.name }
func (g *mockGenerator) Description() string   { return g.desc }
func (g *mockGenerator) Requires() []string    { return g.requires }
func (g *mockGenerator) Detect(string) bool    { return g.detectVal }
func (g *mockGenerator) SetConfirmed(v bool)   { g.confirmed = v }
func (g *mockGenerator) Prompt() error         { return g.promptErr }
func (g *mockGenerator) Generate(string) error { g.generated = true; return g.generateErr }

func TestRunWithProgressAllSuccess(t *testing.T) {
	steps := []GeneratorStep{
		{Name: "step1", Gen: &mockGenerator{name: "step1"}},
		{Name: "step2", Gen: &mockGenerator{name: "step2"}},
	}
	results, filesCreated := RunWithProgress(steps, t.TempDir(), true, true)

	if len(results) != 2 {
		t.Fatalf("expected 2 results, got %d", len(results))
	}
	if filesCreated != 2 {
		t.Fatalf("expected 2 files created, got %d", filesCreated)
	}
	for _, r := range results {
		if r.Err != nil {
			t.Fatalf("expected no error for %s, got %v", r.Name, r.Err)
		}
	}
}

func TestRunWithProgressGenerateError(t *testing.T) {
	genErr := errors.New("generate failed")
	steps := []GeneratorStep{
		{Name: "ok", Gen: &mockGenerator{name: "ok"}},
		{Name: "fail", Gen: &mockGenerator{name: "fail", generateErr: genErr}},
		{Name: "skipped", Gen: &mockGenerator{name: "skipped"}},
	}
	results, filesCreated := RunWithProgress(steps, t.TempDir(), true, true)

	if len(results) != 2 {
		t.Fatalf("expected 2 results (stops at failure), got %d", len(results))
	}
	if filesCreated != 1 {
		t.Fatalf("expected 1 file created, got %d", filesCreated)
	}
	if results[1].Err == nil || results[1].Err.Error() != "generate failed" {
		t.Fatalf("expected generate error on second step, got %v", results[1].Err)
	}
}

func TestRunWithProgressPromptError(t *testing.T) {
	promptErr := errors.New("prompt cancelled")
	steps := []GeneratorStep{
		{Name: "fail", Gen: &mockGenerator{name: "fail", promptErr: promptErr}},
	}
	// autoYes=false so Prompt() is called.
	results, filesCreated := RunWithProgress(steps, t.TempDir(), true, false)

	if len(results) != 1 {
		t.Fatalf("expected 1 result, got %d", len(results))
	}
	if filesCreated != 0 {
		t.Fatalf("expected 0 files created, got %d", filesCreated)
	}
	if results[0].Err == nil {
		t.Fatal("expected prompt error")
	}
}

func TestRunWithProgressSetsConfirmed(t *testing.T) {
	gen := &mockGenerator{name: "test"}
	steps := []GeneratorStep{
		{Name: "test", Gen: gen},
	}
	RunWithProgress(steps, t.TempDir(), true, true)
	if !gen.confirmed {
		t.Fatal("expected SetConfirmed(true) to be called")
	}
}

func TestRunWithProgressEmptySteps(t *testing.T) {
	results, filesCreated := RunWithProgress(nil, t.TempDir(), true, true)
	if len(results) != 0 {
		t.Fatalf("expected 0 results, got %d", len(results))
	}
	if filesCreated != 0 {
		t.Fatalf("expected 0 files created, got %d", filesCreated)
	}
}

func TestRunWithProgressNonVerbose(t *testing.T) {
	steps := []GeneratorStep{
		{Name: "quick", Gen: &mockGenerator{name: "quick"}},
	}
	results, filesCreated := RunWithProgress(steps, t.TempDir(), false, true)
	if len(results) != 1 || results[0].Err != nil {
		t.Fatalf("expected 1 successful result, got %v", results)
	}
	if filesCreated != 1 {
		t.Fatalf("expected 1 file created, got %d", filesCreated)
	}
}

func TestRunWithProgressNonVerbosePromptError(t *testing.T) {
	promptErr := errors.New("user cancelled")
	steps := []GeneratorStep{
		{Name: "fail", Gen: &mockGenerator{name: "fail", promptErr: promptErr}},
	}
	results, filesCreated := RunWithProgress(steps, t.TempDir(), false, false)
	if len(results) != 1 {
		t.Fatalf("expected 1 result, got %d", len(results))
	}
	if filesCreated != 0 {
		t.Fatalf("expected 0 files created, got %d", filesCreated)
	}
	if results[0].Err == nil {
		t.Fatal("expected prompt error in non-verbose mode")
	}
}

func TestStepResultFields(t *testing.T) {
	r := StepResult{Name: "myStep", Err: errors.New("oops")}
	if r.Name != "myStep" {
		t.Fatalf("expected name 'myStep', got %q", r.Name)
	}
	if r.Err == nil || r.Err.Error() != "oops" {
		t.Fatalf("expected error 'oops', got %v", r.Err)
	}
}

func TestStripAnsi(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  string
	}{
		{"plain text", "hello", "hello"},
		{"CSI sequence", "\033[31mhello\033[0m", "hello"},
		{"mixed", "abc\033[1;32mdef\033[0mghi", "abcdefghi"},
		{"empty", "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := stripAnsi(tt.input)
			if got != tt.want {
				t.Fatalf("stripAnsi(%q) = %q, want %q", tt.input, got, tt.want)
			}
		})
	}
}

func TestStepProgressWrite(t *testing.T) {
	sp := newStepProgress(1, 3, "test")

	n, err := sp.Write([]byte("line one\nline two\n"))
	if err != nil {
		t.Fatalf("Write error: %v", err)
	}
	if n != 18 {
		t.Fatalf("expected 18 bytes written, got %d", n)
	}

	sp.mu.Lock()
	if len(sp.lines) != 2 {
		t.Fatalf("expected 2 captured lines, got %d", len(sp.lines))
	}
	if sp.lines[0] != "line one" || sp.lines[1] != "line two" {
		t.Fatalf("unexpected lines: %v", sp.lines)
	}
	sp.mu.Unlock()
}

func TestStepProgressWriteTruncation(t *testing.T) {
	sp := newStepProgress(1, 1, "test")

	// Write more than 3 lines — should keep only last 3.
	for i := 0; i < 5; i++ {
		_, _ = sp.Write([]byte("line\n"))
	}

	sp.mu.Lock()
	if len(sp.lines) != 3 {
		t.Fatalf("expected 3 lines (truncated), got %d", len(sp.lines))
	}
	sp.mu.Unlock()
}

func TestStepProgressWritePartialLine(t *testing.T) {
	sp := newStepProgress(1, 1, "test")

	_, _ = sp.Write([]byte("partial"))
	sp.mu.Lock()
	if len(sp.lines) != 0 {
		t.Fatal("expected no complete lines yet")
	}
	sp.mu.Unlock()

	_, _ = sp.Write([]byte(" end\n"))
	sp.mu.Lock()
	if len(sp.lines) != 1 || !strings.Contains(sp.lines[0], "partial end") {
		t.Fatalf("expected 'partial end', got %v", sp.lines)
	}
	sp.mu.Unlock()
}

func TestGeneratorStepFields(t *testing.T) {
	gen := &mockGenerator{name: "myGen"}
	gs := GeneratorStep{Name: "step", Gen: gen}
	if gs.Name != "step" {
		t.Fatalf("expected name 'step', got %q", gs.Name)
	}
	if gs.Gen.Name() != "myGen" {
		t.Fatalf("expected gen name 'myGen', got %q", gs.Gen.Name())
	}
}

func TestRunWithProgressNonVerboseGenerateError(t *testing.T) {
	genErr := errors.New("generate exploded")
	steps := []GeneratorStep{
		{Name: "ok", Gen: &mockGenerator{name: "ok"}},
		{Name: "fail", Gen: &mockGenerator{name: "fail", generateErr: genErr}},
		{Name: "never", Gen: &mockGenerator{name: "never"}},
	}
	results, filesCreated := RunWithProgress(steps, t.TempDir(), false, true)
	if len(results) != 2 {
		t.Fatalf("expected 2 results, got %d", len(results))
	}
	if filesCreated != 1 {
		t.Fatalf("expected 1 file created, got %d", filesCreated)
	}
	if results[1].Err == nil || !strings.Contains(results[1].Err.Error(), "exploded") {
		t.Fatalf("expected 'exploded' error, got %v", results[1].Err)
	}
}

func TestRunWithProgressMultipleSuccessNonVerbose(t *testing.T) {
	steps := []GeneratorStep{
		{Name: "a", Gen: &mockGenerator{name: "a"}},
		{Name: "b", Gen: &mockGenerator{name: "b"}},
		{Name: "c", Gen: &mockGenerator{name: "c"}},
	}
	results, filesCreated := RunWithProgress(steps, t.TempDir(), false, true)
	if len(results) != 3 {
		t.Fatalf("expected 3 results, got %d", len(results))
	}
	if filesCreated != 3 {
		t.Fatalf("expected 3 files created, got %d", filesCreated)
	}
}

func TestRunWithProgressVerboseNoAutoYesGenerateSuccess(t *testing.T) {
	gen := &mockGenerator{name: "test"}
	steps := []GeneratorStep{
		{Name: "test", Gen: gen},
	}
	results, filesCreated := RunWithProgress(steps, t.TempDir(), true, false)
	if len(results) != 1 || results[0].Err != nil {
		t.Fatalf("expected success, got %v", results)
	}
	if filesCreated != 1 {
		t.Fatalf("expected 1 file created, got %d", filesCreated)
	}
	if !gen.generated {
		t.Fatal("expected generator to be called")
	}
}

func TestRunWithProgressVerboseGenerateError(t *testing.T) {
	genErr := errors.New("verbose gen fail")
	steps := []GeneratorStep{
		{Name: "ok", Gen: &mockGenerator{name: "ok"}},
		{Name: "fail", Gen: &mockGenerator{name: "fail", generateErr: genErr}},
		{Name: "skipped", Gen: &mockGenerator{name: "skipped"}},
	}
	results, filesCreated := RunWithProgress(steps, t.TempDir(), true, false)
	if len(results) != 2 {
		t.Fatalf("expected 2 results, got %d", len(results))
	}
	if filesCreated != 1 {
		t.Fatalf("expected 1 file created, got %d", filesCreated)
	}
}

func TestStepProgressStartStop(t *testing.T) {
	sp := newStepProgress(1, 1, "test")
	sp.start()
	// Write some lines while spinner is running
	_, _ = sp.Write([]byte("line1\nline2\n"))
	sp.stop()
	// Verify it doesn't panic after stop
	sp.mu.Lock()
	defer sp.mu.Unlock()
	if len(sp.lines) != 2 {
		t.Fatalf("expected 2 lines, got %d", len(sp.lines))
	}
}

func TestStepProgressStartStopWithTickerFire(t *testing.T) {
	sp := newStepProgress(1, 3, "ticker-test")
	sp.start()
	_, _ = sp.Write([]byte("output line\n"))
	// Wait long enough for the ticker to fire (ticker is 80ms)
	time.Sleep(150 * time.Millisecond)
	sp.stop()
}

func TestStepProgressRenderResult(t *testing.T) {
	tests := []struct {
		name string
		err  error
	}{
		{"success", nil},
		{"failure", errors.New("oops")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sp := newStepProgress(1, 1, "test-step")
			// renderResult writes to stderr; just verify no panic
			sp.renderResult(tt.err)
		})
	}
}

func TestMockGeneratorInterface(t *testing.T) {
	gen := &mockGenerator{
		name:      "test-gen",
		desc:      "test description",
		requires:  []string{"dep1"},
		detectVal: true,
	}
	if gen.Name() != "test-gen" {
		t.Error("unexpected Name")
	}
	if gen.Description() != "test description" {
		t.Error("unexpected Description")
	}
	if len(gen.Requires()) != 1 || gen.Requires()[0] != "dep1" {
		t.Error("unexpected Requires")
	}
	if !gen.Detect("") {
		t.Error("expected Detect to return true")
	}
	gen.SetConfirmed(true)
	if !gen.confirmed {
		t.Error("expected confirmed to be true")
	}
}

func TestStepProgressRender(t *testing.T) {
	sp := newStepProgress(1, 3, "test-render")
	// Write some lines so render has content
	_, _ = sp.Write([]byte("output line 1\noutput line 2\n"))
	// Call render directly — it writes to stderr, just verify no panic
	sp.render(0)
	sp.render(3)
}

func TestStepProgressRenderEmptyLines(t *testing.T) {
	sp := newStepProgress(2, 5, "empty")
	// render with no captured lines
	sp.render(0)
}

func TestStepProgressWriteEmptyLines(t *testing.T) {
	sp := newStepProgress(1, 1, "test")
	_, _ = sp.Write([]byte("\n\n\n"))
	sp.mu.Lock()
	// Empty/blank lines should be skipped
	if len(sp.lines) != 0 {
		t.Errorf("expected 0 lines (blanks skipped), got %d", len(sp.lines))
	}
	sp.mu.Unlock()
}

func TestStepProgressClearTransient(t *testing.T) {
	sp := newStepProgress(1, 1, "test")
	sp.linesShown = 3
	// Just verify no panic
	sp.clearTransient()
	if sp.linesShown != 0 {
		t.Errorf("expected linesShown=0 after clear, got %d", sp.linesShown)
	}
}
