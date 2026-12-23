package deploy

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/builder"
	"github.com/duplicateguid/golem/projects/golem/internal/config"
	"github.com/duplicateguid/golem/projects/golem/internal/live"
)

func stepNames(plan []live.StepPlan) []string {
	var names []string
	for _, s := range plan {
		names = append(names, s.Name)
	}
	return names
}

func TestPlanFullDeploy(t *testing.T) {
	registries := []string{"one.example.com", "two.example.com"}
	push := []string{"Push images to one.example.com", "Push images to two.example.com"}
	tests := []struct {
		name    string
		dirs    []string
		runTest bool
		want    []string
	}{
		{"images and charts", []string{"images", "helm-charts"}, false, append(slices.Clone(push), stepInstallCharts)},
		{"with chart tests", []string{"helm-charts"}, true, []string{stepInstallCharts, stepTestCharts}},
		{"no charts means no chart tests", []string{"images"}, true, push},
		{"nothing to deploy", nil, true, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Cleanup(stubGuard(&hasSubdirsFn, func(path string) bool { return slices.Contains(tt.dirs, filepath.Base(path)) }))
			t.Cleanup(stubGuard(&builderDiscoverDockerfiles, func(string) ([]builder.DockerImage, error) {
				return []builder.DockerImage{{Name: "api"}}, nil
			}))

			// The build plans its own steps from the directory, which is empty.
			plan := planFullDeploy(testDeps(), t.TempDir(), &config.ClusterConfig{Registries: registries}, false, tt.runTest)

			if got := stepNames(plan); !slices.Equal(got, tt.want) {
				t.Errorf("steps = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestPlanImages(t *testing.T) {
	t.Cleanup(stubGuard(&builderDiscoverDockerfiles, func(string) ([]builder.DockerImage, error) {
		return []builder.DockerImage{{Name: "api"}}, nil
	}))
	tests := []struct {
		name      string
		skipBuild bool
		want      []string
	}{
		{"build and push", false, []string{stepBuildImages, "Push images to one.example.com"}},
		{"push only", true, []string{"Push images to one.example.com"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			plan := planImages("images", tt.skipBuild, []string{"one.example.com"})
			if got := stepNames(plan); !slices.Equal(got, tt.want) {
				t.Errorf("steps = %v, want %v", got, tt.want)
			}
			if items := plan[0].Items; len(items) != 1 || items[0].Name != "api" {
				t.Errorf("items = %v, want the image api", items)
			}
		})
	}
}
