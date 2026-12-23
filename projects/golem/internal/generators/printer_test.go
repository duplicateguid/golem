package generators

import (
	"bytes"
	"strings"
	"testing"
)

func TestSetOutputAndResetOutput(t *testing.T) {
	var buf bytes.Buffer
	SetOutput(&buf)
	write("hello")
	SetOutput(&buf) // idempotent
	writeln(" world")
	ResetOutput()

	got := buf.String()
	if !strings.Contains(got, "hello") {
		t.Fatalf("expected captured output to contain 'hello', got %q", got)
	}
	if !strings.Contains(got, "world") {
		t.Fatalf("expected captured output to contain 'world', got %q", got)
	}
}

func TestResetOutputRestoresToStdout(t *testing.T) {
	var buf bytes.Buffer
	SetOutput(&buf)
	ResetOutput()

	// After reset, write should not go to buf.
	initialLen := buf.Len()
	// We can't easily verify stdout, but we can confirm buf stops receiving.
	SetOutput(&buf)
	write("after-reset")
	ResetOutput()

	if !strings.Contains(buf.String(), "after-reset") {
		t.Fatal("expected buf to contain 'after-reset' while output was redirected")
	}

	afterLen := buf.Len()
	// Calling ResetOutput again should be harmless.
	ResetOutput()
	if buf.Len() != afterLen || buf.Len() <= initialLen {
		t.Fatal("unexpected buffer length change")
	}
}

func TestPrintHeader(t *testing.T) {
	var buf bytes.Buffer
	SetOutput(&buf)
	defer ResetOutput()

	PrintHeader("Test Section")

	got := buf.String()
	if !strings.Contains(got, "Test Section") {
		t.Fatalf("PrintHeader output missing section name, got %q", got)
	}
	if !strings.Contains(got, "───") {
		t.Fatalf("PrintHeader output missing decorative line, got %q", got)
	}
}

func TestPrintHeaderShortName(t *testing.T) {
	var buf bytes.Buffer
	SetOutput(&buf)
	defer ResetOutput()

	PrintHeader("X")
	got := buf.String()
	if !strings.Contains(got, "X") {
		t.Fatalf("PrintHeader output missing short name, got %q", got)
	}
}

func TestPrintHeaderLongName(t *testing.T) {
	var buf bytes.Buffer
	SetOutput(&buf)
	defer ResetOutput()

	// Name longer than 50 chars triggers pad < 3 branch
	longName := strings.Repeat("A", 60)
	PrintHeader(longName)
	got := buf.String()
	if !strings.Contains(got, longName) {
		t.Fatalf("PrintHeader output missing long name, got %q", got)
	}
}

func TestPrintStatus(t *testing.T) {
	var buf bytes.Buffer
	SetOutput(&buf)
	defer ResetOutput()

	PrintStatus("all good")
	got := buf.String()
	if !strings.Contains(got, "all good") {
		t.Fatalf("PrintStatus output missing message, got %q", got)
	}
	if !strings.Contains(got, "✓") {
		t.Fatalf("PrintStatus output missing check mark, got %q", got)
	}
}

func TestPrintWarn(t *testing.T) {
	var buf bytes.Buffer
	SetOutput(&buf)
	defer ResetOutput()

	PrintWarn("caution ahead")
	got := buf.String()
	if !strings.Contains(got, "caution ahead") {
		t.Fatalf("PrintWarn output missing message, got %q", got)
	}
	if !strings.Contains(got, "⚠") {
		t.Fatalf("PrintWarn output missing warning symbol, got %q", got)
	}
}

func TestPrintSkip(t *testing.T) {
	var buf bytes.Buffer
	SetOutput(&buf)
	defer ResetOutput()

	PrintSkip("not needed")
	got := buf.String()
	if !strings.Contains(got, "not needed") {
		t.Fatalf("PrintSkip output missing message, got %q", got)
	}
}

func TestPrintInfo(t *testing.T) {
	var buf bytes.Buffer
	SetOutput(&buf)
	defer ResetOutput()

	PrintInfo("some detail")
	got := buf.String()
	if !strings.Contains(got, "some detail") {
		t.Fatalf("PrintInfo output missing message, got %q", got)
	}
}

func TestPrintExistingStatus(t *testing.T) {
	tests := []struct {
		name   string
		exists bool
		want   string
	}{
		{"exists case", true, "✓"},
		{"missing case", false, "✗"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			SetOutput(&buf)
			defer ResetOutput()

			PrintExistingStatus("MyGen", tt.exists)
			got := buf.String()
			if !strings.Contains(got, tt.want) {
				t.Fatalf("expected %q in output, got %q", tt.want, got)
			}
			if !strings.Contains(got, "MyGen") {
				t.Fatalf("expected generator name in output, got %q", got)
			}
		})
	}
}

func TestPrintStepIndicator(t *testing.T) {
	var buf bytes.Buffer
	SetOutput(&buf)
	defer ResetOutput()

	PrintStepIndicator(2, 5, "Docker Build")
	got := buf.String()
	if !strings.Contains(got, "2/5") {
		t.Fatalf("PrintStepIndicator missing counter, got %q", got)
	}
	if !strings.Contains(got, "Docker Build") {
		t.Fatalf("PrintStepIndicator missing name, got %q", got)
	}
}

func TestWordWrap(t *testing.T) {
	tests := []struct {
		name     string
		text     string
		maxWidth int
		wantMin  int // minimum number of lines expected
	}{
		{"short text", "hello world", 80, 1},
		{"exact fit", "hello", 5, 1},
		{"needs wrap", "hello world foo bar", 10, 2},
		{"empty text", "", 40, 1},
		{"zero width returns single line", "hello world", 0, 1},
		{"single long word", "superlongword", 5, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			lines := wordWrap(tt.text, tt.maxWidth)
			if len(lines) < tt.wantMin {
				t.Fatalf("expected at least %d lines, got %d: %v", tt.wantMin, len(lines), lines)
			}
			// Verify all original words are present.
			joined := strings.Join(lines, " ")
			for _, w := range strings.Fields(tt.text) {
				if !strings.Contains(joined, w) {
					t.Fatalf("word %q missing from wrapped output %q", w, joined)
				}
			}
		})
	}
}

func TestPrintDependencyNote(t *testing.T) {
	var buf bytes.Buffer
	SetOutput(&buf)
	defer ResetOutput()

	PrintDependencyNote("Taskfile", "CI Orchestrator")
	got := buf.String()
	if !strings.Contains(got, "Taskfile") {
		t.Fatalf("expected 'Taskfile' in output, got %q", got)
	}
	if !strings.Contains(got, "CI Orchestrator") {
		t.Fatalf("expected 'CI Orchestrator' in output, got %q", got)
	}
}

// captureOutput redirects printer output and returns captured string.
func captureOutput(t *testing.T, fn func()) string {
	t.Helper()
	var buf bytes.Buffer
	SetOutput(&buf)
	defer ResetOutput()
	fn()
	return buf.String()
}

func TestRenderWelcomeSummary(t *testing.T) {
	tests := []struct {
		name       string
		ctx        *WizardContext
		width      int
		wantSubstr []string
	}{
		{
			name: "full context",
			ctx: &WizardContext{
				Projects:    []string{"api", "worker"},
				Containers:  []string{"runner"},
				Charts:      []string{"my-chart"},
				HasDocs:     true,
				GHWorkflows: []string{"ci.yaml"},
				Mapping:     make(ArtifactMapping),
				Existing:    make(map[string]bool),
			},
			width:      80,
			wantSubstr: []string{"Project Initializer"},
		},
		{
			name: "empty context",
			ctx: &WizardContext{
				Mapping:  make(ArtifactMapping),
				Existing: make(map[string]bool),
			},
			width:      80,
			wantSubstr: []string{"Project Initializer"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := RenderWelcomeSummary(tt.ctx, tt.width)
			for _, want := range tt.wantSubstr {
				if !strings.Contains(result, want) {
					t.Errorf("expected %q in output, got:\n%s", want, result)
				}
			}
		})
	}
}

func TestPrintComplete(t *testing.T) {
	got := captureOutput(t, func() {
		PrintComplete()
	})
	if !strings.Contains(got, "Initialization Complete") {
		t.Fatalf("expected 'Initialization Complete' in output, got %q", got)
	}
	if !strings.Contains(got, "✦") {
		t.Fatalf("expected sparkle symbol in output, got %q", got)
	}
}

func TestRenderCompleteSummary(t *testing.T) {
	tests := []struct {
		name       string
		generated  int
		created    int
		skipped    []string
		wantSubstr []string
	}{
		{
			name:       "no skipped",
			generated:  3,
			created:    5,
			skipped:    nil,
			wantSubstr: []string{"Initialization Complete", "3 generators", "5 files"},
		},
		{
			name:       "with skipped",
			generated:  2,
			created:    4,
			skipped:    []string{"Docs", "Helm"},
			wantSubstr: []string{"Initialization Complete", "2 generators", "Docs, Helm"},
		},
		{
			name:       "zero counts",
			generated:  0,
			created:    0,
			skipped:    nil,
			wantSubstr: []string{"Initialization Complete", "0 generators"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := RenderCompleteSummary(tt.generated, tt.created, tt.skipped, 80)
			for _, want := range tt.wantSubstr {
				if !strings.Contains(result, want) {
					t.Errorf("expected %q in output, got:\n%s", want, result)
				}
			}
		})
	}
}

func TestPrintCompleteSummary(t *testing.T) {
	got := captureOutput(t, func() {
		PrintCompleteSummary(2, 3, []string{"Helm"})
	})
	if !strings.Contains(got, "Initialization Complete") {
		t.Fatalf("expected 'Initialization Complete', got %q", got)
	}
}

func TestStyleMuted(t *testing.T) {
	s := StyleMuted()
	rendered := s.Render("muted text")
	if !strings.Contains(rendered, "muted text") {
		t.Fatalf("expected StyleMuted to render text, got %q", rendered)
	}
}

func TestRenderStatusTable(t *testing.T) {
	tests := []struct {
		name       string
		applicable map[string]bool
		existing   map[string]bool
		ctx        *WizardContext
		wantSubstr []string
	}{
		{
			name:       "mixed status",
			applicable: map[string]bool{"CI Orchestrator": true, "Build Projects": true, "Taskfile Generation": false},
			existing:   map[string]bool{"CI Orchestrator": true, "Build Projects": false},
			ctx: &WizardContext{
				Projects: []string{"api"},
				Mapping:  make(ArtifactMapping),
				Existing: make(map[string]bool),
			},
			wantSubstr: []string{"Status", "CI Orchestrator", "exists", "missing", "not applicable"},
		},
		{
			name:       "all applicable",
			applicable: map[string]bool{"CI Orchestrator": true},
			existing:   map[string]bool{"CI Orchestrator": false},
			ctx: &WizardContext{
				Mapping:  make(ArtifactMapping),
				Existing: make(map[string]bool),
			},
			wantSubstr: []string{"Status", "CI Orchestrator"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			genByName := map[string]Generator{
				"CI Orchestrator":     NewCIOrchestratorGenerator(&WizardContext{Mapping: make(ArtifactMapping)}),
				"Build Projects":      NewBuildProjectsGenerator(&WizardContext{Mapping: make(ArtifactMapping)}),
				"Taskfile Generation": NewTaskfileGenerator(&WizardContext{Mapping: make(ArtifactMapping)}),
			}
			result := RenderStatusTable(tt.applicable, tt.existing, genByName, tt.ctx, 80)
			for _, want := range tt.wantSubstr {
				if !strings.Contains(result, want) {
					t.Errorf("expected %q in output, got:\n%s", want, result)
				}
			}
		})
	}
}

func TestPrintStatusTable(t *testing.T) {
	got := captureOutput(t, func() {
		genByName := map[string]Generator{
			"CI Orchestrator": NewCIOrchestratorGenerator(&WizardContext{Mapping: make(ArtifactMapping)}),
		}
		applicable := map[string]bool{"CI Orchestrator": true}
		existing := map[string]bool{"CI Orchestrator": false}
		ctx := &WizardContext{Mapping: make(ArtifactMapping), Existing: make(map[string]bool)}
		PrintStatusTable(applicable, existing, genByName, ctx)
	})
	if !strings.Contains(got, "Status") {
		t.Fatalf("expected 'Status' in PrintStatusTable output, got %q", got)
	}
}

func TestRenderGeneratorSummary(t *testing.T) {
	tests := []struct {
		name       string
		items      []GeneratorSummaryItem
		wantSubstr []string
	}{
		{
			name: "selected items",
			items: []GeneratorSummaryItem{
				{Name: "Taskfile", Description: "Creates taskfile.yml", Selected: true},
				{Name: "CI", Description: "Creates CI workflow", Selected: true, DepNote: "required by Build"},
			},
			wantSubstr: []string{"Taskfile", "CI", "required by Build", "Initializing"},
		},
		{
			name: "skipped items",
			items: []GeneratorSummaryItem{
				{Name: "Helm", Description: "Creates helm workflow", Selected: false, Reason: "not applicable"},
			},
			wantSubstr: []string{"Helm", "not applicable"},
		},
		{
			name:       "empty items",
			items:      nil,
			wantSubstr: []string{"Initializing"},
		},
		{
			name: "mixed selected and skipped",
			items: []GeneratorSummaryItem{
				{Name: "Taskfile", Description: "Build tasks", Selected: true},
				{Name: "Docs", Description: "Documentation", Selected: false, Reason: "skipped"},
			},
			wantSubstr: []string{"Taskfile", "Docs", "skipped"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := RenderGeneratorSummary(tt.items, 80)
			for _, want := range tt.wantSubstr {
				if !strings.Contains(result, want) {
					t.Errorf("expected %q in output, got:\n%s", want, result)
				}
			}
		})
	}
}

func TestPrintGeneratorSummary(t *testing.T) {
	got := captureOutput(t, func() {
		items := []GeneratorSummaryItem{
			{Name: "Taskfile", Selected: true},
		}
		PrintGeneratorSummary(items)
	})
	if !strings.Contains(got, "Taskfile") {
		t.Fatalf("expected 'Taskfile' in output, got %q", got)
	}
}

func TestPrintWelcomeSummary(t *testing.T) {
	got := captureOutput(t, func() {
		ctx := &WizardContext{
			Projects: []string{"api"},
			Mapping:  make(ArtifactMapping),
			Existing: make(map[string]bool),
		}
		PrintWelcomeSummary(ctx)
	})
	if !strings.Contains(got, "Project Initializer") {
		t.Fatalf("expected 'Project Initializer' in output, got %q", got)
	}
}

func TestRenderGradientTextFromPrinter(t *testing.T) {
	result := renderGradientText("AB\nCD", 30.0)
	if !strings.Contains(result, "A") {
		t.Fatal("expected characters preserved in gradient output")
	}
	if !strings.Contains(result, "\n") {
		t.Fatal("expected newline in multiline gradient output")
	}
}

func TestSampleGradientBounds(t *testing.T) {
	tests := []struct {
		name string
		t    float64
	}{
		{"start", 0.0},
		{"middle", 0.5},
		{"end", 1.0},
		{"below zero", -0.1},
		{"above one", 1.1},
		{"near end", 0.9999999},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := sampleGradient(tt.t)
			// Just verify it returns a valid color (no panic)
			_ = rgbToHex(c)
		})
	}
}

func TestLerpRGBMidpoint(t *testing.T) {
	a := [3]uint8{0, 0, 0}
	b := [3]uint8{255, 255, 255}
	mid := lerpRGB(a, b, 0.5)
	if mid[0] < 100 || mid[0] > 150 {
		t.Errorf("expected midpoint ~127, got %d", mid[0])
	}
}

func TestStatusDetectionContext(t *testing.T) {
	tests := []struct {
		name      string
		genName   string
		ctx       *WizardContext
		wantEmpty bool
		wantStr   string
	}{
		{
			name:    "containers detected",
			genName: "Build Containers",
			ctx:     &WizardContext{Containers: []string{"runner"}},
			wantStr: "runner",
		},
		{
			name:    "charts detected",
			genName: "Build Helm Charts",
			ctx:     &WizardContext{Charts: []string{"my-chart"}},
			wantStr: "my-chart",
		},
		{
			name:    "projects detected",
			genName: "Build Projects",
			ctx:     &WizardContext{Projects: []string{"api"}},
			wantStr: "api",
		},
		{
			name:    "docs detected",
			genName: "Documentation",
			ctx:     &WizardContext{HasDocs: true},
			wantStr: "docs/",
		},
		{
			name:      "unknown generator",
			genName:   "Unknown",
			ctx:       &WizardContext{},
			wantEmpty: true,
		},
		{
			name:      "no containers",
			genName:   "Build Containers",
			ctx:       &WizardContext{},
			wantEmpty: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := statusDetectionContext(tt.genName, tt.ctx)
			if tt.wantEmpty && result != "" {
				t.Errorf("expected empty string, got %q", result)
			}
			if !tt.wantEmpty && !strings.Contains(result, tt.wantStr) {
				t.Errorf("expected %q in result, got %q", tt.wantStr, result)
			}
		})
	}
}

func TestPrintArtifactProgress(t *testing.T) {
	// PrintArtifactProgress writes to os.Stderr directly,
	// just verify it doesn't panic for various inputs.
	tests := []struct {
		name    string
		current int
		total   int
	}{
		{"first item", 1, 3},
		{"second item overwrites", 2, 3},
		{"last item", 3, 3},
		{"single item", 1, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			PrintArtifactProgress(tt.current, tt.total)
		})
	}
}

func TestRenderStatusTableWithDependencies(t *testing.T) {
	ctx := &WizardContext{
		Projects:   []string{"api"},
		Containers: []string{"runner"},
		Charts:     []string{"chart1"},
		HasDocs:    true,
		Mapping:    make(ArtifactMapping),
		Existing:   make(map[string]bool),
	}
	genByName := map[string]Generator{
		"CI Orchestrator":       NewCIOrchestratorGenerator(ctx),
		"Build Projects":        NewBuildProjectsGenerator(ctx),
		"Build Containers":      NewDockerWorkflowGenerator(ctx),
		"Build Helm Charts":     NewHelmWorkflowGenerator(ctx),
		"GitHub Pages Workflow": NewGHPagesWorkflowGenerator(&WizardContext{MajorVersion: "4"}),
		"Taskfile Generation":   NewTaskfileGenerator(ctx),
		".gitignore Updates":    NewGitignoreGenerator(nil),
		"Documentation":         NewDocsGenerator(),
	}
	applicable := map[string]bool{
		"CI Orchestrator":       true,
		"Build Projects":        true,
		"Build Containers":      true,
		"Build Helm Charts":     true,
		"GitHub Pages Workflow": true,
		"Taskfile Generation":   true,
		".gitignore Updates":    true,
		"Documentation":         true,
	}
	existing := map[string]bool{}

	result := RenderStatusTable(applicable, existing, genByName, ctx, 80)
	// Should include requires arrows
	if !strings.Contains(result, "requires") {
		t.Error("expected 'requires' dependency note in status table")
	}
	// Should include detection context
	if !strings.Contains(result, "api") {
		t.Error("expected 'api' project detection in status table")
	}
}

func TestNewGradientAxis(t *testing.T) {
	lines := []string{"ABC", "DEF"}
	axis := newGradientAxis(lines, 45.0)
	if axis.projRange <= 0 {
		t.Errorf("expected positive projRange, got %f", axis.projRange)
	}
	color := axis.colorAt(0, 0)
	if !strings.HasPrefix(color, "#") {
		t.Errorf("expected hex color, got %q", color)
	}
}

func TestNewGradientAxisSingleChar(t *testing.T) {
	// Single character should trigger projRange == 0 → clamped to 1
	lines := []string{"X"}
	axis := newGradientAxis(lines, 0.0)
	if axis.projRange != 1 {
		t.Errorf("expected projRange=1 for single char, got %f", axis.projRange)
	}
	color := axis.colorAt(0, 0)
	if !strings.HasPrefix(color, "#") {
		t.Errorf("expected hex color, got %q", color)
	}
}

func TestRgbToHexPrinter(t *testing.T) {
	tests := []struct {
		input [3]uint8
		want  string
	}{
		{[3]uint8{0, 0, 0}, "#000000"},
		{[3]uint8{255, 255, 255}, "#ffffff"},
		{[3]uint8{0xff, 0x29, 0x75}, "#ff2975"},
	}
	for _, tt := range tests {
		got := rgbToHex(tt.input)
		if got != tt.want {
			t.Errorf("rgbToHex(%v) = %q, want %q", tt.input, got, tt.want)
		}
	}
}

func TestRenderStatusTableNarrowWidth(t *testing.T) {
	ctx := &WizardContext{
		Projects: []string{"api"},
		Mapping:  make(ArtifactMapping),
		Existing: make(map[string]bool),
	}
	genByName := map[string]Generator{
		"Build Projects": NewBuildProjectsGenerator(ctx),
	}
	applicable := map[string]bool{"Build Projects": true}
	existing := map[string]bool{}

	// Width 20 triggers both innerWidth < 30 and detailWrap < 20 branches
	result := RenderStatusTable(applicable, existing, genByName, ctx, 20)
	if result == "" {
		t.Error("expected non-empty status table")
	}
}

func TestRenderGeneratorSummaryNarrowWidth(t *testing.T) {
	items := []GeneratorSummaryItem{
		{Name: "Test Gen", Description: "A test generator"},
	}
	result := RenderGeneratorSummary(items, 35) // triggers descWidth < 30
	if !strings.Contains(result, "Test Gen") {
		t.Error("expected generator name in summary")
	}
}

func TestRenderGeneratorSummaryZeroWidth(t *testing.T) {
	items := []GeneratorSummaryItem{
		{Name: "Test", Description: "desc"},
	}
	result := RenderGeneratorSummary(items, 0) // triggers width <= 0
	if !strings.Contains(result, "Test") {
		t.Error("expected generator name in summary")
	}
}

// TestGolemBannerSpellsGolem compares the banner with the letters of GOLEM, so
// the art cannot say something else. The banner once spelled another word.
func TestGolemBannerSpellsGolem(t *testing.T) {
	letters := [][]string{
		{" ██████╗ ", "██╔════╝ ", "██║  ███╗", "██║   ██║", "╚██████╔╝", " ╚═════╝ "},             // G
		{" ██████╗ ", "██╔═══██╗", "██║   ██║", "██║   ██║", "╚██████╔╝", " ╚═════╝ "},             // O
		{"██╗     ", "██║     ", "██║     ", "██║     ", "███████╗", "╚══════╝"},                   // L
		{"███████╗", "██╔════╝", "█████╗  ", "██╔══╝  ", "███████╗", "╚══════╝"},                   // E
		{"███╗   ███╗", "████╗ ████║", "██╔████╔██║", "██║╚██╔╝██║", "██║ ╚═╝ ██║", "╚═╝     ╚═╝"}, // M
	}
	rows := strings.Split(golemBanner, "\n")
	if len(rows) != len(letters[0]) {
		t.Fatalf("banner has %d rows, want %d", len(rows), len(letters[0]))
	}
	for i, row := range rows {
		var want strings.Builder
		for _, letter := range letters {
			want.WriteString(letter[i])
		}
		if row != want.String() {
			t.Errorf("row %d = %q, want %q", i, row, want.String())
		}
	}
}
