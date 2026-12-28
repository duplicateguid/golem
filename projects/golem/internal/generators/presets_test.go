package generators

import (
	"os"
	"path/filepath"
	"testing"
)

// ---------- Requires() tests ----------

func TestDockerWorkflowGeneratorRequires(t *testing.T) {
	ctx := &WizardContext{Mapping: make(ArtifactMapping)}
	gen := NewDockerWorkflowGenerator(ctx)
	reqs := gen.Requires()
	want := []string{"CI Orchestrator"}
	if len(reqs) != len(want) {
		t.Fatalf("Expected %v, got %v", want, reqs)
	}
	for i, req := range reqs {
		if req != want[i] {
			t.Errorf("Expected %v, got %v", want, reqs)
		}
	}
}

func TestHelmWorkflowGeneratorRequires(t *testing.T) {
	ctx := &WizardContext{}
	gen := NewHelmWorkflowGenerator(ctx)
	reqs := gen.Requires()
	want := []string{"Taskfile Generation", "CI Orchestrator"}
	if len(reqs) != len(want) {
		t.Fatalf("Expected %v, got %v", want, reqs)
	}
	for i, req := range reqs {
		if req != want[i] {
			t.Errorf("Expected %v, got %v", want, reqs)
		}
	}
}

func TestWorkflowGeneratorRequiresBasic(t *testing.T) {
	ctx := &WizardContext{Mapping: make(ArtifactMapping)}
	gen := NewCIOrchestratorGenerator(ctx)
	reqs := gen.Requires()
	if len(reqs) != 0 {
		t.Errorf("Expected no requirements when no projects/containers/charts, got %v", reqs)
	}
}

func TestWorkflowGeneratorRequiresWithProjects(t *testing.T) {
	ctx := &WizardContext{
		Projects: []string{"myapp"},
		Mapping:  make(ArtifactMapping),
	}
	gen := NewCIOrchestratorGenerator(ctx)
	reqs := gen.Requires()
	if len(reqs) != 1 || reqs[0] != "Build Projects" {
		t.Errorf("Expected [Build Projects], got %v", reqs)
	}
}

func TestWorkflowGeneratorRequiresWithContainersAndCharts(t *testing.T) {
	ctx := &WizardContext{
		Projects:   []string{"myapp"},
		Containers: []string{"app"},
		Charts:     []string{"my-chart"},
		Mapping:    make(ArtifactMapping),
	}
	gen := NewCIOrchestratorGenerator(ctx)
	reqs := gen.Requires()

	expected := map[string]bool{
		"Build Projects":    true,
		"Build Containers":  true,
		"Build Helm Charts": true,
	}
	if len(reqs) != len(expected) {
		t.Fatalf("Expected %d requirements, got %d: %v", len(expected), len(reqs), reqs)
	}
	for _, r := range reqs {
		if !expected[r] {
			t.Errorf("Unexpected requirement: %q", r)
		}
	}
}

func TestDocsGeneratorRequires(t *testing.T) {
	gen := NewDocsGenerator()
	if reqs := gen.Requires(); reqs != nil {
		t.Errorf("Expected nil, got %v", reqs)
	}
}

func TestGHPagesWorkflowGeneratorRequires(t *testing.T) {
	gen := NewGHPagesWorkflowGenerator(&WizardContext{MajorVersion: "4"})
	if reqs := gen.Requires(); reqs != nil {
		t.Errorf("Expected nil, got %v", reqs)
	}
}

func TestTaskfileGeneratorRequires(t *testing.T) {
	ctx := &WizardContext{Mapping: make(ArtifactMapping)}
	gen := NewTaskfileGenerator(ctx)
	if reqs := gen.Requires(); reqs != nil {
		t.Errorf("Expected nil, got %v", reqs)
	}
}

func TestGitignoreGeneratorRequires(t *testing.T) {
	gen := NewGitignoreGenerator(nil)
	if reqs := gen.Requires(); reqs != nil {
		t.Errorf("Expected nil, got %v", reqs)
	}
}

// ---------- Description() tests ----------

func TestAllGeneratorsHaveDescription(t *testing.T) {
	ctx := &WizardContext{
		Containers: []string{"c"},
		Charts:     []string{"ch"},
		Projects:   []string{"p"},
		Mapping:    make(ArtifactMapping),
	}
	generators := []Generator{
		NewCIOrchestratorGenerator(ctx),
		NewBuildProjectsGenerator(ctx),
		NewDockerWorkflowGenerator(ctx),
		NewHelmWorkflowGenerator(ctx),
		NewGHPagesWorkflowGenerator(&WizardContext{MajorVersion: "4"}),
		NewDocsGenerator(),
		NewTaskfileGenerator(ctx),
		NewGitignoreGenerator(nil),
	}
	for _, gen := range generators {
		desc := gen.Description()
		if desc == "" {
			t.Errorf("Generator %q has empty Description()", gen.Name())
		}
		if len(desc) < 20 {
			t.Errorf("Generator %q has suspiciously short Description(): %q", gen.Name(), desc)
		}
	}
}

// ---------- Preset tests ----------

func TestPresetsCount(t *testing.T) {
	presets := Presets()
	if len(presets) != 4 {
		t.Errorf("Expected 4 presets, got %d", len(presets))
	}
}

func TestPresetStatusNotConfigured(t *testing.T) {
	ctx := &WizardContext{Existing: map[string]bool{}}
	applicableSet := map[string]bool{
		"Taskfile Generation": true,
		".gitignore Updates":  true,
	}
	p := Preset{
		Name:       "Test",
		Generators: []string{"Taskfile Generation", ".gitignore Updates"},
	}
	if status := p.Status(ctx, applicableSet); status != PresetNotConfigured {
		t.Errorf("Expected PresetNotConfigured, got %v", status)
	}
}

func TestPresetStatusFullyConfigured(t *testing.T) {
	ctx := &WizardContext{Existing: map[string]bool{
		"Taskfile Generation": true,
		".gitignore Updates":  true,
	}}
	applicableSet := map[string]bool{
		"Taskfile Generation": true,
		".gitignore Updates":  true,
	}
	p := Preset{
		Name:       "Test",
		Generators: []string{"Taskfile Generation", ".gitignore Updates"},
	}
	if status := p.Status(ctx, applicableSet); status != PresetFullyConfigured {
		t.Errorf("Expected PresetFullyConfigured, got %v", status)
	}
}

func TestPresetStatusPartiallyConfigured(t *testing.T) {
	ctx := &WizardContext{Existing: map[string]bool{
		"Taskfile Generation": true,
	}}
	applicableSet := map[string]bool{
		"Taskfile Generation": true,
		".gitignore Updates":  true,
	}
	p := Preset{
		Name:       "Test",
		Generators: []string{"Taskfile Generation", ".gitignore Updates"},
	}
	if status := p.Status(ctx, applicableSet); status != PresetPartiallyConfigured {
		t.Errorf("Expected PresetPartiallyConfigured, got %v", status)
	}
}

func TestPresetStatusIgnoresNonApplicable(t *testing.T) {
	ctx := &WizardContext{Existing: map[string]bool{
		"Taskfile Generation": true,
	}}
	applicableSet := map[string]bool{
		"Taskfile Generation": true,
		// Build Containers is NOT applicable
	}
	p := Preset{
		Name:       "Test",
		Generators: []string{"Taskfile Generation", "Build Containers"},
	}
	// Only Taskfile is applicable, and it's configured → fully configured
	if status := p.Status(ctx, applicableSet); status != PresetFullyConfigured {
		t.Errorf("Expected PresetFullyConfigured (non-applicable ignored), got %v", status)
	}
}

func TestPresetStatusLabel(t *testing.T) {
	if label := PresetNotConfigured.Label(); label != "" {
		t.Errorf("Expected empty string, got %q", label)
	}
	if label := PresetPartiallyConfigured.Label(); label == "" {
		t.Error("Expected non-empty label for partially configured")
	}
	if label := PresetFullyConfigured.Label(); label == "" {
		t.Error("Expected non-empty label for fully configured")
	}
}

func TestPresetApplicableGenerators(t *testing.T) {
	applicableSet := map[string]bool{
		"Taskfile Generation": true,
		".gitignore Updates":  true,
	}
	p := Preset{
		Name:       "Test",
		Generators: []string{"Taskfile Generation", "Build Containers", ".gitignore Updates"},
	}
	result := p.ApplicableGenerators(applicableSet)
	if len(result) != 2 {
		t.Errorf("Expected 2 applicable generators, got %d: %v", len(result), result)
	}
}

// ---------- ResolveDependencies tests ----------

func TestResolveDependenciesNoDeps(t *testing.T) {
	ctx := &WizardContext{Mapping: make(ArtifactMapping)}
	genByName := map[string]Generator{
		"Taskfile Generation": NewTaskfileGenerator(ctx),
		".gitignore Updates":  NewGitignoreGenerator(nil),
	}
	selected := map[string]bool{
		"Taskfile Generation": true,
		".gitignore Updates":  true,
	}
	expanded, autoIncluded := ResolveDependencies(selected, genByName)
	if len(expanded) != 2 {
		t.Errorf("Expected 2 generators, got %d", len(expanded))
	}
	if len(autoIncluded) != 0 {
		t.Errorf("Expected no auto-included, got %v", autoIncluded)
	}
}

func TestResolveDependenciesAddsTransitiveDeps(t *testing.T) {
	ctx := &WizardContext{
		Containers: []string{"app"},
		Charts:     []string{"my-chart"},
		Projects:   []string{"api"},
		Mapping:    make(ArtifactMapping),
	}
	genByName := map[string]Generator{
		"CI Orchestrator":     NewCIOrchestratorGenerator(ctx),
		"Build Projects":      NewBuildProjectsGenerator(ctx),
		"Build Containers":    NewDockerWorkflowGenerator(ctx),
		"Build Helm Charts":   NewHelmWorkflowGenerator(ctx),
		"Taskfile Generation": NewTaskfileGenerator(ctx),
	}
	// Select only CI Orchestrator — should pull in Build Projects, Build Containers, Build Helm Charts, and Taskfile
	selected := map[string]bool{
		"CI Orchestrator": true,
	}
	expanded, autoIncluded := ResolveDependencies(selected, genByName)

	if !expanded["Taskfile Generation"] {
		t.Error("Expected Taskfile Generation to be auto-included")
	}
	if !expanded["Build Projects"] {
		t.Error("Expected Build Projects to be auto-included")
	}
	if !expanded["Build Containers"] {
		t.Error("Expected Build Containers to be auto-included")
	}
	if !expanded["Build Helm Charts"] {
		t.Error("Expected Build Helm Charts to be auto-included")
	}
	if len(autoIncluded) != 4 {
		t.Errorf("Expected 4 auto-included, got %d: %v", len(autoIncluded), autoIncluded)
	}
}

func TestResolveDependenciesDoesNotDuplicateExisting(t *testing.T) {
	ctx := &WizardContext{Mapping: make(ArtifactMapping)}
	genByName := map[string]Generator{
		"CI Orchestrator":     NewCIOrchestratorGenerator(ctx),
		"Build Containers":    NewDockerWorkflowGenerator(ctx),
		"Taskfile Generation": NewTaskfileGenerator(ctx),
	}
	// Existing selections should not appear in autoIncluded; missing deps are added.
	selected := map[string]bool{
		"Build Containers":    true,
		"Taskfile Generation": true,
	}
	expanded, autoIncluded := ResolveDependencies(selected, genByName)
	if len(expanded) != 3 {
		t.Errorf("Expected 3 generators, got %d", len(expanded))
	}
	if !expanded["CI Orchestrator"] {
		t.Error("Expected CI Orchestrator to be auto-included")
	}
	if len(autoIncluded) != 1 || autoIncluded["CI Orchestrator"] != "Build Containers" {
		t.Errorf("Expected CI Orchestrator auto-included by Build Containers, got %v", autoIncluded)
	}
}

func TestResolveDependenciesHandlesMutualDependencies(t *testing.T) {
	ctx := &WizardContext{
		Containers: []string{"app"},
		Mapping:    make(ArtifactMapping),
	}
	genByName := map[string]Generator{
		"CI Orchestrator":  NewCIOrchestratorGenerator(ctx),
		"Build Containers": NewDockerWorkflowGenerator(ctx),
	}
	selected := map[string]bool{
		"Build Containers": true,
	}
	expanded, autoIncluded := ResolveDependencies(selected, genByName)
	if len(expanded) != 2 {
		t.Fatalf("Expected 2 generators, got %d: %v", len(expanded), expanded)
	}
	if !expanded["CI Orchestrator"] {
		t.Error("Expected CI Orchestrator to be auto-included")
	}
	if len(autoIncluded) != 1 || autoIncluded["CI Orchestrator"] != "Build Containers" {
		t.Errorf("Expected CI Orchestrator auto-included by Build Containers, got %v", autoIncluded)
	}
}

// ---------- WizardContext.Existing detection tests ----------

func TestWizardContextDetectsExistingTaskfile(t *testing.T) {
	tempDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(tempDir, "taskfile.yml"), []byte("version: 3"), 0644); err != nil {
		t.Fatal(err)
	}

	ctx := NewWizardContext(tempDir)
	if !ctx.Existing["Taskfile Generation"] {
		t.Error("Expected Taskfile Generation to be detected as existing")
	}
}

func TestWizardContextDetectsExistingWorkflows(t *testing.T) {
	tempDir := t.TempDir()
	wfDir := filepath.Join(tempDir, ".github", "workflows")
	if err := os.MkdirAll(wfDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wfDir, "ci.yaml"), []byte("name: ci"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wfDir, "build_docker.yaml"), []byte("name: docker"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wfDir, "build_helm.yaml"), []byte("name: helm"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wfDir, "build_projects.yaml"), []byte("name: build projects"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wfDir, "documentation.yaml"), []byte("name: documentation"), 0644); err != nil {
		t.Fatal(err)
	}

	ctx := NewWizardContext(tempDir)
	if !ctx.Existing["CI Orchestrator"] {
		t.Error("Expected CI Orchestrator to be detected")
	}
	if !ctx.Existing["Build Projects"] {
		t.Error("Expected Build Projects to be detected")
	}
	if !ctx.Existing["Build Containers"] {
		t.Error("Expected Build Containers to be detected")
	}
	if !ctx.Existing["Build Helm Charts"] {
		t.Error("Expected Build Helm Charts to be detected")
	}
	if !ctx.Existing["GitHub Pages Workflow"] {
		t.Error("Expected GitHub Pages Workflow to be detected")
	}
}

func TestWizardContextDetectsExistingDocsDir(t *testing.T) {
	tempDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(tempDir, "docs"), 0755); err != nil {
		t.Fatal(err)
	}

	ctx := NewWizardContext(tempDir)
	if !ctx.Existing["Documentation"] {
		t.Error("Expected Documentation to be detected when docs/ exists")
	}
}

func TestWizardContextDetectsExistingGitignore(t *testing.T) {
	tempDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(tempDir, ".gitignore"), []byte("node_modules/\nartifacts/\nlogs/\ndocs/public/\ndocs/resources/_gen/\ndocs/.hugo_build.lock\ndocs/go.sum\n"), 0644); err != nil {
		t.Fatal(err)
	}

	ctx := NewWizardContext(tempDir)
	if !ctx.Existing[".gitignore Updates"] {
		t.Error("Expected .gitignore Updates to be detected")
	}
}

func TestWizardContextNoExistingOnCleanRepo(t *testing.T) {
	tempDir := t.TempDir()
	ctx := NewWizardContext(tempDir)
	for name, exists := range ctx.Existing {
		if exists {
			t.Errorf("Expected %q to not be existing in clean repo", name)
		}
	}
}

func TestWizardContextGitignoreWithoutArtifactsEntry(t *testing.T) {
	tempDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(tempDir, ".gitignore"), []byte("node_modules/\n"), 0644); err != nil {
		t.Fatal(err)
	}

	ctx := NewWizardContext(tempDir)
	if ctx.Existing[".gitignore Updates"] {
		t.Error("Expected .gitignore Updates to not be detected without artifacts/ entry")
	}
}

// ---------- Empty generators list edge case ----------

func TestPresetStatusEmptyGeneratorsList(t *testing.T) {
	ctx := &WizardContext{Existing: map[string]bool{}}
	applicableSet := map[string]bool{
		"Taskfile Generation": true,
	}
	p := Preset{
		Name:       "Empty",
		Generators: []string{},
	}
	// No generators means nothing to configure — should be FullyConfigured
	if status := p.Status(ctx, applicableSet); status != PresetFullyConfigured {
		t.Errorf("Expected PresetFullyConfigured for empty generators list, got %v", status)
	}
}

func TestPresetApplicableGeneratorsEmptySet(t *testing.T) {
	applicableSet := map[string]bool{}
	p := Preset{
		Name:       "Test",
		Generators: []string{"Taskfile Generation", "CI Orchestrator"},
	}
	result := p.ApplicableGenerators(applicableSet)
	if len(result) != 0 {
		t.Errorf("Expected 0 applicable generators with empty set, got %d: %v", len(result), result)
	}
}

// ---------- All-excluded preset ----------

func TestPresetStatusAllExcluded(t *testing.T) {
	ctx := &WizardContext{Existing: map[string]bool{}}
	applicableSet := map[string]bool{} // nothing is applicable
	p := Preset{
		Name:       "All Excluded",
		Generators: []string{"Build Containers", "Build Helm Charts"},
	}
	// All generators are non-applicable → total=0 → FullyConfigured
	if status := p.Status(ctx, applicableSet); status != PresetFullyConfigured {
		t.Errorf("Expected PresetFullyConfigured when all generators are excluded, got %v", status)
	}
}

func TestPresetStatusLabelValues(t *testing.T) {
	cases := []struct {
		status PresetStatus
		empty  bool
	}{
		{PresetNotConfigured, true},
		{PresetPartiallyConfigured, false},
		{PresetFullyConfigured, false},
	}
	for _, tc := range cases {
		label := tc.status.Label()
		if tc.empty && label != "" {
			t.Errorf("PresetStatus %v: expected empty label, got %q", tc.status, label)
		}
		if !tc.empty && label == "" {
			t.Errorf("PresetStatus %v: expected non-empty label", tc.status)
		}
	}
}

func TestPresetsAllHaveNames(t *testing.T) {
	for _, p := range Presets() {
		if p.Name == "" {
			t.Error("preset has empty Name")
		}
		if p.Description == "" {
			t.Errorf("preset %q has empty Description", p.Name)
		}
		if len(p.Generators) == 0 {
			t.Errorf("preset %q has no generators", p.Name)
		}
	}
}

func TestResolveDependenciesEmptySelection(t *testing.T) {
	ctx := &WizardContext{Mapping: make(ArtifactMapping)}
	genByName := map[string]Generator{
		"Taskfile Generation": NewTaskfileGenerator(ctx),
	}
	selected := map[string]bool{}
	expanded, autoIncluded := ResolveDependencies(selected, genByName)
	if len(expanded) != 0 {
		t.Errorf("Expected 0 generators, got %d", len(expanded))
	}
	if len(autoIncluded) != 0 {
		t.Errorf("Expected no auto-included, got %v", autoIncluded)
	}
}

func TestResolveDependenciesUnknownGenerator(t *testing.T) {
	genByName := map[string]Generator{}
	selected := map[string]bool{
		"Nonexistent Generator": true,
	}
	expanded, autoIncluded := ResolveDependencies(selected, genByName)
	if !expanded["Nonexistent Generator"] {
		t.Error("unknown generator should still be in expanded set")
	}
	if len(autoIncluded) != 0 {
		t.Errorf("should not auto-include anything for unknown generator, got %v", autoIncluded)
	}
}
