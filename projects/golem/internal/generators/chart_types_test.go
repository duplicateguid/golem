package generators

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"udit.ca/golem/internal/chartprofile"
)

const (
	libraryChartYAML     = "apiVersion: v2\nname: common\ntype: library\n"
	applicationChartYAML = "apiVersion: v2\nname: app\ntype: application\n"
)

// chartRepo writes a repository with one chart per entry of charts, keyed by
// chart name, holding that Chart.yaml. An empty value writes no Chart.yaml.
func chartRepo(t *testing.T, charts map[string]string) *WizardContext {
	t.Helper()
	root := t.TempDir()
	ctx := &WizardContext{Root: root, Mapping: make(ArtifactMapping)}
	for name, metadata := range charts {
		dir := filepath.Join(root, "helm-charts", name)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if metadata != "" {
			if err := os.WriteFile(filepath.Join(dir, chartMetadataFile), []byte(metadata), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		ctx.Charts = append(ctx.Charts, name)
	}
	slices.Sort(ctx.Charts)
	return ctx
}

func TestChartTasksLeaveOutLibraryCharts(t *testing.T) {
	cases := []struct {
		name   string
		charts map[string]string
		want   []string
	}{
		{name: "no charts"},
		{name: "library only", charts: map[string]string{"common": libraryChartYAML}},
		{
			name:   "library beside application",
			charts: map[string]string{"common": libraryChartYAML, "app": applicationChartYAML},
			want:   []string{"app"},
		},
		{
			name:   "untyped, missing and invalid metadata are deployable",
			charts: map[string]string{"bare": "", "broken": "type: [", "plain": "name: plain\n"},
			want:   []string{"bare", "broken", "plain"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := chartRepo(t, tc.charts)
			if got := ctx.deployableCharts(); !slices.Equal(got, tc.want) {
				t.Errorf("deployableCharts() = %v, want %v", got, tc.want)
			}
			assertChartOutput(t, NewTaskfileGenerator(ctx), tc.want)
		})
	}
}

// assertChartOutput checks that the tasks, vars and chart-overrides directory
// of gen cover exactly the charts in want.
func assertChartOutput(t *testing.T, gen *TaskfileGenerator, want []string) {
	t.Helper()
	present := len(want) > 0

	var tasks []string
	for _, task := range gen.requiredTasks() {
		if task.name == "install-charts" || task.name == "test-charts" {
			tasks = append(tasks, task.yaml)
		}
	}
	if (len(tasks) == 2) != present {
		t.Errorf("chart tasks = %d, want present=%v", len(tasks), present)
	}
	joined := strings.Join(tasks, "\n")
	for _, chart := range gen.ctx.Charts {
		if got := strings.Contains(joined, " chart "+chart+" "); got != slices.Contains(want, chart) {
			t.Errorf("chart %q in tasks = %v", chart, got)
		}
	}

	var root yaml.Node
	if err := yaml.Unmarshal([]byte("vars: {}\n"), &root); err != nil {
		t.Fatal(err)
	}
	if added := gen.mergeChartVars(root.Content[0]); (added > 0) != present {
		t.Errorf("mergeChartVars added %d, want present=%v", added, present)
	}

	if err := gen.seedChartOverrides(gen.ctx.Root); err != nil {
		t.Fatal(err)
	}
	if got := DirExists(filepath.Join(gen.ctx.Root, chartprofile.RootDir)); got != present {
		t.Errorf("chart-overrides exists = %v, want %v", got, present)
	}
}
