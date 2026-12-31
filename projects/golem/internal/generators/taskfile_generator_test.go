package generators

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"udit.ca/golem/internal/chartprofile"
)

func TestTaskfileGeneratorCreateNewHasTODOComments(t *testing.T) {
	tempDir := t.TempDir()
	ctx := &WizardContext{
		Root:       tempDir,
		Projects:   []string{"api"},
		Containers: []string{"runner"},
		Mapping:    ArtifactMapping{"runner": {"api"}},
	}
	gen := NewTaskfileGenerator(ctx)
	gen.confirmed = true

	if err := gen.Generate(tempDir); err != nil {
		t.Fatalf("Generate failed: %v", err)
	}

	content := readFileStr(t, filepath.Join(tempDir, "taskfile.yml"))
	assertContains(t, content, "TODO(golem)")
	assertContains(t, content, "Managed by golem")
	assertContains(t, content, "Required by golem")
}

func TestTaskfileGeneratorDetectWithProjects(t *testing.T) {
	ctx := &WizardContext{Projects: []string{"api"}, Mapping: make(ArtifactMapping)}
	gen := NewTaskfileGenerator(ctx)
	if !gen.Detect("") {
		t.Error("Detect should return true with projects")
	}
}

func TestTaskfileGeneratorDetectWithCharts(t *testing.T) {
	ctx := &WizardContext{Charts: []string{"chart"}, Mapping: make(ArtifactMapping)}
	gen := NewTaskfileGenerator(ctx)
	if !gen.Detect("") {
		t.Error("Detect should return true with charts")
	}
}

func TestTaskfileGeneratorDetectWithArtifactMapping(t *testing.T) {
	ctx := &WizardContext{
		Mapping: ArtifactMapping{"c1": {"p1"}},
	}
	gen := NewTaskfileGenerator(ctx)
	if !gen.Detect("") {
		t.Error("Detect should return true when mapping has artifacts")
	}
}

func TestTaskfileGeneratorDetectWithContainers(t *testing.T) {
	ctx := &WizardContext{Containers: []string{"my-app"}, Mapping: make(ArtifactMapping)}
	gen := NewTaskfileGenerator(ctx)
	if !gen.Detect("") {
		t.Error("Detect should return true with containers")
	}
}

func TestTaskfileGeneratorDetectEmpty(t *testing.T) {
	ctx := &WizardContext{Mapping: make(ArtifactMapping)}
	gen := NewTaskfileGenerator(ctx)
	if gen.Detect("") {
		t.Error("Detect should return false when no projects, charts, containers, or artifacts")
	}
}

func TestTaskfileGeneratorName(t *testing.T) {
	gen := NewTaskfileGenerator(&WizardContext{Mapping: make(ArtifactMapping)})
	if gen.Name() != "Taskfile Generation" {
		t.Errorf("expected 'Taskfile Generation', got %q", gen.Name())
	}
}

func TestTaskfileGeneratorDescriptionContent(t *testing.T) {
	gen := NewTaskfileGenerator(&WizardContext{Mapping: make(ArtifactMapping)})
	desc := gen.Description()
	if desc == "" {
		t.Error("expected non-empty description")
	}
	if !strings.Contains(desc, "taskfile.yml") {
		t.Error("expected description to mention taskfile.yml")
	}
}

func TestTaskfileGeneratorRequiresNil(t *testing.T) {
	gen := NewTaskfileGenerator(&WizardContext{Mapping: make(ArtifactMapping)})
	reqs := gen.Requires()
	if reqs != nil {
		t.Errorf("expected nil Requires, got %v", reqs)
	}
}

func TestTaskfileGeneratorSetConfirmed(t *testing.T) {
	tests := []struct {
		name  string
		value bool
	}{
		{"set true", true},
		{"set false", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gen := NewTaskfileGenerator(&WizardContext{Mapping: make(ArtifactMapping)})
			gen.SetConfirmed(tt.value)
			if gen.confirmed != tt.value {
				t.Errorf("expected confirmed=%v, got %v", tt.value, gen.confirmed)
			}
		})
	}
}

func TestTaskfileGeneratorGenerateNotConfirmed(t *testing.T) {
	tempDir := t.TempDir()
	ctx := &WizardContext{
		Root:     tempDir,
		Projects: []string{"api"},
		Mapping:  make(ArtifactMapping),
	}
	gen := NewTaskfileGenerator(ctx)
	// confirmed is false by default

	err := gen.Generate(tempDir)
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if FileExists(filepath.Join(tempDir, "taskfile.yml")) {
		t.Error("should not create taskfile when not confirmed")
	}
}

func TestTaskfileGeneratorGenerateConfirmed(t *testing.T) {
	tempDir := t.TempDir()
	ctx := &WizardContext{
		Root:     tempDir,
		Projects: []string{"svc"},
		Mapping:  make(ArtifactMapping),
	}
	gen := NewTaskfileGenerator(ctx)
	gen.SetConfirmed(true)

	err := gen.Generate(tempDir)
	if err != nil {
		t.Fatalf("Generate failed: %v", err)
	}

	content := readFileStr(t, filepath.Join(tempDir, "taskfile.yml"))
	assertContains(t, content, "version:")
	assertContains(t, content, "build-svc")
}

func TestTaskfileGeneratorDetectTableDriven(t *testing.T) {
	tests := []struct {
		name string
		ctx  *WizardContext
		want bool
	}{
		{
			name: "has projects",
			ctx:  &WizardContext{Projects: []string{"api"}, Mapping: make(ArtifactMapping)},
			want: true,
		},
		{
			name: "has charts",
			ctx:  &WizardContext{Charts: []string{"chart1"}, Mapping: make(ArtifactMapping)},
			want: true,
		},
		{
			name: "has artifact mapping",
			ctx:  &WizardContext{Mapping: ArtifactMapping{"c1": {"p1"}}},
			want: true,
		},
		{
			name: "has containers",
			ctx:  &WizardContext{Containers: []string{"my-app"}, Mapping: make(ArtifactMapping)},
			want: true,
		},
		{
			name: "empty",
			ctx:  &WizardContext{Mapping: make(ArtifactMapping)},
			want: false,
		},
		{
			name: "projects and charts",
			ctx:  &WizardContext{Projects: []string{"api"}, Charts: []string{"chart"}, Mapping: make(ArtifactMapping)},
			want: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gen := NewTaskfileGenerator(tt.ctx)
			got := gen.Detect("")
			if got != tt.want {
				t.Errorf("Detect() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestListContainerDirs(t *testing.T) {
	tmp := t.TempDir()

	// Create flat and nested container directories with Dockerfiles.
	for _, rel := range []string{"runner", "base/secure/go", "base/secure/java/17"} {
		dir := filepath.Join(tmp, filepath.FromSlash(rel))
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "Dockerfile"), []byte("FROM scratch\n"), 0644); err != nil {
			t.Fatal(err)
		}
	}

	// Create a directory without a Dockerfile — immediate subdirs are still
	// discovered (flat layout backward compat), but nested dirs without
	// Dockerfiles are not.
	if err := os.MkdirAll(filepath.Join(tmp, "no-docker"), 0755); err != nil {
		t.Fatal(err)
	}

	got := listContainerDirs(tmp)

	// "base" is an immediate subdir so it appears; nested "base/secure/go" and
	// "base/secure/java/17" are included because they contain Dockerfiles.
	want := []string{"base", "base/secure/go", "base/secure/java/17", "no-docker", "runner"}
	if len(got) != len(want) {
		t.Fatalf("expected %d entries, got %d: %v", len(want), len(got), got)
	}
	for i, w := range want {
		if got[i] != w {
			t.Errorf("entry[%d] = %q, want %q", i, got[i], w)
		}
	}
}

func TestListContainerDirs_MissingDir(t *testing.T) {
	got := listContainerDirs("/nonexistent/path/12345")
	if got != nil {
		t.Errorf("expected nil for missing dir, got %v", got)
	}
}

func TestListContainerDirs_EmptyDir(t *testing.T) {
	tmp := t.TempDir()
	got := listContainerDirs(tmp)
	if got != nil {
		t.Errorf("expected nil for empty dir, got %v", got)
	}
}

func TestTaskfileGeneratorCreateWithChartsOnly(t *testing.T) {
	tempDir := t.TempDir()
	ctx := &WizardContext{
		Root:    tempDir,
		Charts:  []string{"my-chart"},
		Mapping: make(ArtifactMapping),
	}
	gen := NewTaskfileGenerator(ctx)
	gen.confirmed = true

	if err := gen.Generate(tempDir); err != nil {
		t.Fatalf("Generate failed: %v", err)
	}

	content := readFileStr(t, filepath.Join(tempDir, "taskfile.yml"))
	assertContains(t, content, "install-charts")
	assertContains(t, content, "my-chart")
}

func TestMergeTaskfileInvalidYAML(t *testing.T) {
	tempDir := t.TempDir()
	taskfilePath := filepath.Join(tempDir, "taskfile.yml")
	// Use YAML that has an empty document (empty string → empty document)
	if err := os.WriteFile(taskfilePath, []byte(""), 0644); err != nil {
		t.Fatal(err)
	}

	gen := &TaskfileGenerator{
		ctx:       &WizardContext{Projects: []string{"api"}, Mapping: make(ArtifactMapping)},
		confirmed: true,
	}
	err := gen.mergeTaskfile(taskfilePath)
	if err == nil {
		t.Error("expected error for empty YAML document")
	}
}

func TestMergeTaskfileNonMappingRoot(t *testing.T) {
	tempDir := t.TempDir()
	taskfilePath := filepath.Join(tempDir, "taskfile.yml")
	if err := os.WriteFile(taskfilePath, []byte("- item1\n- item2\n"), 0644); err != nil {
		t.Fatal(err)
	}

	gen := &TaskfileGenerator{
		ctx:       &WizardContext{Projects: []string{"api"}, Mapping: make(ArtifactMapping)},
		confirmed: true,
	}
	err := gen.mergeTaskfile(taskfilePath)
	if err == nil {
		t.Error("expected error for non-mapping root")
	}
}

func TestMergeTaskfileNonexistentFile(t *testing.T) {
	gen := &TaskfileGenerator{
		ctx:       &WizardContext{Projects: []string{"api"}, Mapping: make(ArtifactMapping)},
		confirmed: true,
	}
	err := gen.mergeTaskfile("/nonexistent/path/taskfile.yml")
	if err == nil {
		t.Fatal("expected error for nonexistent file")
	}
	assertContains(t, err.Error(), "reading taskfile")
}

func TestCreateTaskfileWriteError(t *testing.T) {
	// A regular file where the parent directory must be makes the write fail
	// with ENOTDIR for every uid, unlike a read-only directory, which root
	// ignores.
	tempDir := t.TempDir()
	blocker := filepath.Join(tempDir, "blocker")
	if err := os.WriteFile(blocker, []byte("not a directory"), 0644); err != nil {
		t.Fatal(err)
	}

	gen := &TaskfileGenerator{
		ctx:       &WizardContext{Projects: []string{"api"}, Mapping: make(ArtifactMapping)},
		confirmed: true,
	}

	orig := AutoOverwrite
	AutoOverwrite = true
	defer func() { AutoOverwrite = orig }()

	err := gen.createTaskfile(filepath.Join(blocker, "taskfile.yml"))
	if err == nil {
		t.Fatal("expected an error when the taskfile cannot be written")
	}
	assertContains(t, err.Error(), "writing taskfile")
}

// ---------- chart-overrides seeding ----------

func TestSeedChartOverrides_SeedsNoClusterDirectory(t *testing.T) {
	tempDir := t.TempDir()

	gen := &TaskfileGenerator{ctx: &WizardContext{
		Root:    tempDir,
		Charts:  []string{"alpha-chart", "beta-chart"},
		Mapping: make(ArtifactMapping),
	}}

	if err := gen.seedChartOverrides(tempDir); err != nil {
		t.Fatalf("seedChartOverrides failed: %v", err)
	}

	entries, err := os.ReadDir(filepath.Join(tempDir, chartprofile.RootDir))
	if err != nil {
		t.Fatalf("expected the override root to exist: %v", err)
	}
	if len(entries) != 0 {
		t.Errorf("override root holds %d entries, want none", len(entries))
	}
}

func TestSeedChartOverrides_NoCharts(t *testing.T) {
	tempDir := t.TempDir()
	gen := &TaskfileGenerator{ctx: &WizardContext{
		Root:    tempDir,
		Mapping: make(ArtifactMapping),
	}}

	if err := gen.seedChartOverrides(tempDir); err != nil {
		t.Fatalf("seedChartOverrides failed: %v", err)
	}

	// chart-overrides directory should not be created when there are no charts.
	if _, err := os.Stat(filepath.Join(tempDir, "chart-overrides")); err == nil {
		t.Error("chart-overrides directory should not be created when there are no charts")
	}
}
