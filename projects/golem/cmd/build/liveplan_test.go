package build

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/builder"
	"github.com/duplicateguid/golem/projects/golem/internal/live"
	"github.com/duplicateguid/golem/projects/golem/internal/taskrunner"
)

func TestPlanFullBuild(t *testing.T) {
	const noTasks = "version: '3'\ntasks: {}\n"
	full := []string{"helm-charts/app/Chart.yaml", "projects/api/go.mod", "projects/web/package.json", "images/api/Dockerfile", "images/base/Dockerfile"}
	tests := []struct {
		name           string
		taskfile       string
		files          []string
		skipValidation bool
		genSBOM        bool
		want           map[string][]string
	}{
		{
			name: "everything", taskfile: noTasks, files: full, genSBOM: true,
			want: map[string][]string{
				stepValidateCharts: nil, stepBuildProjects: {"api", "web"}, stepRepoSBOM: nil,
				stepBuildCharts: nil, stepBuildImages: {"api", "base"},
			},
		},
		{
			name: "validation and SBOM off", taskfile: noTasks, files: full, skipValidation: true,
			want: map[string][]string{stepBuildProjects: {"api", "web"}, stepBuildCharts: nil, stepBuildImages: {"api", "base"}},
		},
		{
			name: "only projects", taskfile: noTasks, files: []string{"projects/api/go.mod"},
			want: map[string][]string{stepBuildProjects: {"api"}},
		},
		{
			name:     "what an overriding task builds is not known",
			taskfile: "version: '3'\ntasks:\n  build-projects:\n    cmds: [make]\n",
			files:    []string{"projects/api/go.mod", "images/api/Dockerfile"},
			want:     map[string][]string{stepBuildProjects: nil, stepBuildImages: {"api"}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			initTestDeps(t)
			dir := t.TempDir()
			t.Chdir(dir)
			containerDir = "./images"
			hasSubdirsFn = taskrunner.HasSubdirs
			discoverDockerfilesFn = builder.DiscoverDockerfiles
			writeFile(t, dir, "taskfile.yml", tt.taskfile)
			for _, f := range tt.files {
				writeFile(t, dir, f, "")
			}

			got := map[string][]string{}
			for _, s := range PlanFullBuild(dir, tt.skipValidation, tt.genSBOM) {
				got[s.Name] = itemNames(s.Items)
			}
			if len(got) != len(tt.want) {
				t.Errorf("steps = %v, want %v", got, tt.want)
			}
			for step, items := range tt.want {
				if have, ok := got[step]; !ok || !slices.Equal(have, items) {
					t.Errorf("step %q has items %v (planned: %v), want %v", step, have, ok, items)
				}
			}
		})
	}
}

func itemNames(items []live.ItemPlan) []string {
	var names []string
	for _, it := range items {
		names = append(names, it.Name)
	}
	return names
}

func writeFile(t *testing.T, dir, name, content string) {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}
