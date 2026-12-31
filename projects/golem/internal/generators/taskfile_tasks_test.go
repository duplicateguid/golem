package generators

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDefaultTaskYAMLBranches(t *testing.T) {
	tests := []struct {
		name     string
		projects []string
		wantStr  string
	}{
		{
			name:     "with projects delegates to build-projects",
			projects: []string{"api"},
			wantStr:  "build-projects",
		},
		{
			name:     "without projects still delegates to build-projects",
			projects: nil,
			wantStr:  "build-projects",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gen := &TaskfileGenerator{ctx: &WizardContext{Projects: tt.projects, Mapping: make(ArtifactMapping)}}
			result := gen.defaultTaskYAML()
			if !strings.Contains(result, tt.wantStr) {
				t.Errorf("expected %q in defaultTaskYAML output, got %q", tt.wantStr, result)
			}
		})
	}
}

func TestBuildProjectsTaskYAMLUsesParallelDeps(t *testing.T) {
	tests := []struct {
		name         string
		projects     []string
		wantContains []string
	}{
		{
			name:     "single project",
			projects: []string{"api"},
			wantContains: []string{
				"deps:",
				"- build-api",
			},
		},
		{
			name:     "multiple projects",
			projects: []string{"api", "svc"},
			wantContains: []string{
				"deps:",
				"- build-api",
				"- build-svc",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gen := &TaskfileGenerator{ctx: &WizardContext{Projects: tt.projects, Mapping: make(ArtifactMapping)}}
			result := gen.buildProjectsTaskYAML()

			for _, want := range tt.wantContains {
				assertContains(t, result, want)
			}
			// Per-project builds run in parallel via deps; no aggregate
			// clean-projects step and no sequential shell-outs.
			assertNotContains(t, result, "clean-projects")
			assertNotContains(t, result, "cmd: |")
			assertNotContains(t, result, "task build-")
		})
	}
}

func TestBuildProjectsTaskYAMLNoProjectsUnchanged(t *testing.T) {
	gen := &TaskfileGenerator{ctx: &WizardContext{Mapping: make(ArtifactMapping)}}
	result := gen.buildProjectsTaskYAML()

	assertContains(t, result, "No projects detected")
	assertContains(t, result, "cmd: 'echo")
}

func TestProjectBuildTaskYAMLDetectsLanguage(t *testing.T) {
	tests := []struct {
		name     string
		marker   string
		content  string
		wantCmd  string
		wantTODO bool
	}{
		{name: "go", marker: "go.mod", content: "module x\n", wantCmd: "gol build go api"},
		{name: "java", marker: "pom.xml", content: "<project></project>", wantCmd: "gol build java api"},
		{name: "dotnet", marker: "api.csproj", content: "<Project></Project>", wantCmd: "gol build dotnet api"},
		{name: "python", marker: "requirements.txt", content: "requests\n", wantCmd: "gol build python api"},
		{name: "pnpm", marker: "pnpm-lock.yaml", content: "", wantCmd: "gol build pnpm api"},
		{name: "blood", marker: "package.blood", content: "Package {}\n", wantCmd: "gol build blood api"},
		{name: "unknown", marker: "README.md", content: "hi\n", wantTODO: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			mkProject(t, root, "api", tt.marker, tt.content)
			gen := &TaskfileGenerator{ctx: &WizardContext{Root: root, Projects: []string{"api"}, Mapping: make(ArtifactMapping)}}

			result := gen.projectBuildTaskYAML("api")

			// clean-project dependency is kept in both cases.
			assertContains(t, result, "task: clean-project")
			if tt.wantTODO {
				assertContains(t, result, "TODO: implement build for api")
				return
			}
			assertContains(t, result, tt.wantCmd+" {{.SKIP_VALIDATION_ARG}} {{.VERBOSE_ARG}}")
			assertNotContains(t, result, "TODO: implement build")
		})
	}
}

// ---------- installChartsTaskYAML uses HELM_TIMEOUT variable ----------

func TestInstallChartsTaskYAML_UsesHelmTimeoutVariable(t *testing.T) {
	tempDir := t.TempDir()
	chartDir := filepath.Join(tempDir, "helm-charts", "my-chart")
	if err := os.MkdirAll(chartDir, 0755); err != nil {
		t.Fatal(err)
	}

	gen := &TaskfileGenerator{ctx: &WizardContext{
		Root:    tempDir,
		Charts:  []string{"my-chart"},
		Mapping: make(ArtifactMapping),
	}}

	result := gen.installChartsTaskYAML()
	assertContains(t, result, "CLUSTER_ARG")
	assertContains(t, result, "HELM_TIMEOUT_ARG")
	assertContains(t, result, "gol deploy chart my-chart {{.CLUSTER_ARG}} {{.HELM_TIMEOUT_ARG}} {{.PROFILE_ARG}} {{.NAMESPACE_ARG}} {{.VERBOSE_ARG}}")
	assertContains(t, result, "VERBOSE_ARG")
	if strings.Contains(result, "helm upgrade --install") {
		t.Error("install-charts should use gol deploy chart, not helm upgrade --install")
	}
	if strings.Contains(result, "vars:") {
		t.Error("install-charts should not have task-level vars:")
	}
}

func TestTestChartsTaskYAML_UsesGolemTestChartCommand(t *testing.T) {
	gen := &TaskfileGenerator{ctx: &WizardContext{
		Charts:  []string{"my-chart"},
		Mapping: make(ArtifactMapping),
	}}

	result := gen.testChartsTaskYAML()
	assertContains(t, result, "CLUSTER_ARG")
	assertContains(t, result, "HELM_TIMEOUT_ARG")
	assertContains(t, result, "gol test chart my-chart {{.CLUSTER_ARG}} {{.HELM_TIMEOUT_ARG}} {{.NAMESPACE_ARG}} {{.VERBOSE_ARG}}")
	assertContains(t, result, "VERBOSE_ARG")
	if strings.Contains(result, "helm test") {
		t.Error("test-charts should use gol test chart, not helm test")
	}
	if strings.Contains(result, "vars:") {
		t.Error("test-charts should not have task-level vars:")
	}
}

func TestInstallChartsTaskYAML_ReorderCommentMultipleCharts(t *testing.T) {
	tests := []struct {
		name     string
		charts   []string
		wantTODO bool
	}{
		{
			name:     "single chart has no reorder comment",
			charts:   []string{"only-chart"},
			wantTODO: false,
		},
		{
			name:     "multiple charts have reorder comment",
			charts:   []string{"alpha", "beta"},
			wantTODO: true,
		},
		{
			name:     "three charts have reorder comment",
			charts:   []string{"a", "b", "c"},
			wantTODO: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tempDir := t.TempDir()
			for _, chart := range tt.charts {
				if err := os.MkdirAll(filepath.Join(tempDir, "helm-charts", chart), 0755); err != nil {
					t.Fatal(err)
				}
			}

			gen := &TaskfileGenerator{ctx: &WizardContext{
				Root:    tempDir,
				Charts:  tt.charts,
				Mapping: make(ArtifactMapping),
			}}

			result := gen.installChartsTaskYAML()
			hasTODO := strings.Contains(result, "# TODO: Please re-order the chart installs")
			if hasTODO != tt.wantTODO {
				t.Errorf("reorder TODO comment present = %v, want %v\nGot:\n%s", hasTODO, tt.wantTODO, result)
			}
		})
	}
}

func TestTestChartsTaskYAML_ReorderCommentMultipleCharts(t *testing.T) {
	tests := []struct {
		name     string
		charts   []string
		wantTODO bool
	}{
		{
			name:     "single chart has no reorder comment",
			charts:   []string{"only-chart"},
			wantTODO: false,
		},
		{
			name:     "multiple charts have reorder comment",
			charts:   []string{"alpha", "beta"},
			wantTODO: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gen := &TaskfileGenerator{ctx: &WizardContext{
				Charts:  tt.charts,
				Mapping: make(ArtifactMapping),
			}}

			result := gen.testChartsTaskYAML()
			hasTODO := strings.Contains(result, "TODO")
			if tt.wantTODO && !hasTODO {
				t.Error("expected TODO reorder comment for multiple charts")
			}
			if !tt.wantTODO && hasTODO {
				t.Error("did not expect TODO comment for single chart")
			}
		})
	}
}

func TestInstallChartsTaskYAML_IncludesOverrideValues(t *testing.T) {
	tests := []struct {
		name       string
		charts     []string
		setupFiles func(t *testing.T, root string) // create env-specific values files
		wantParts  []string
	}{
		{
			name:   "no values files uses gol deploy chart",
			charts: []string{"my-chart"},
			wantParts: []string{
				"gol deploy chart my-chart {{.CLUSTER_ARG}} {{.HELM_TIMEOUT_ARG}} {{.PROFILE_ARG}} {{.NAMESPACE_ARG}} {{.VERBOSE_ARG}}",
			},
		},
		{
			name:   "single values file uses gol deploy chart",
			charts: []string{"my-chart"},
			setupFiles: func(t *testing.T, root string) {
				t.Helper()
				dir := filepath.Join(root, "helm-charts", "my-chart")
				if err := os.WriteFile(filepath.Join(dir, "dev.my-chart-values.yaml"), []byte(""), 0644); err != nil {
					t.Fatal(err)
				}
			},
			wantParts: []string{
				"gol deploy chart my-chart {{.CLUSTER_ARG}} {{.HELM_TIMEOUT_ARG}} {{.PROFILE_ARG}} {{.NAMESPACE_ARG}} {{.VERBOSE_ARG}}",
			},
		},
		{
			name:   "multiple values files uses gol deploy chart",
			charts: []string{"my-chart"},
			setupFiles: func(t *testing.T, root string) {
				t.Helper()
				dir := filepath.Join(root, "helm-charts", "my-chart")
				if err := os.WriteFile(filepath.Join(dir, "dev.my-chart-values.yaml"), []byte(""), 0644); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, "prod.my-chart-values.yaml"), []byte(""), 0644); err != nil {
					t.Fatal(err)
				}
			},
			wantParts: []string{
				"gol deploy chart my-chart {{.CLUSTER_ARG}} {{.HELM_TIMEOUT_ARG}} {{.PROFILE_ARG}} {{.NAMESPACE_ARG}} {{.VERBOSE_ARG}}",
			},
		},
		{
			name:   "multiple charts each get gol deploy chart",
			charts: []string{"alpha", "beta"},
			wantParts: []string{
				"gol deploy chart alpha {{.CLUSTER_ARG}} {{.HELM_TIMEOUT_ARG}} {{.PROFILE_ARG}} {{.NAMESPACE_ARG}} {{.VERBOSE_ARG}}",
				"gol deploy chart beta {{.CLUSTER_ARG}} {{.HELM_TIMEOUT_ARG}} {{.PROFILE_ARG}} {{.NAMESPACE_ARG}} {{.VERBOSE_ARG}}",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tempDir := t.TempDir()
			for _, chart := range tt.charts {
				if err := os.MkdirAll(filepath.Join(tempDir, "helm-charts", chart), 0755); err != nil {
					t.Fatal(err)
				}
			}
			if tt.setupFiles != nil {
				tt.setupFiles(t, tempDir)
			}

			gen := &TaskfileGenerator{ctx: &WizardContext{
				Root:    tempDir,
				Charts:  tt.charts,
				Mapping: make(ArtifactMapping),
			}}

			result := gen.installChartsTaskYAML()
			for _, want := range tt.wantParts {
				if !strings.Contains(result, want) {
					t.Errorf("installChartsTaskYAML() missing %q\nGot:\n%s", want, result)
				}
			}
			if strings.Contains(result, "--values chart-overrides/") {
				t.Errorf("installChartsTaskYAML() should not contain --values chart-overrides/\nGot:\n%s", result)
			}
			if strings.Contains(result, "helm upgrade --install") {
				t.Errorf("installChartsTaskYAML() should not contain helm upgrade --install\nGot:\n%s", result)
			}
		})
	}
}

// mkProject creates projects/<name> under root holding one marker file.
func mkProject(t *testing.T, root, name, marker, content string) {
	t.Helper()
	dir := filepath.Join(root, "projects", name)
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, marker), []byte(content), 0644); err != nil {
		t.Fatalf("write marker: %v", err)
	}
}
