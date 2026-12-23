package generators

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/layout"
)

// TestRenderPlanFollowsLayoutFile renders a repository whose three source
// directories are all renamed and requires that everything is detected there and
// that no generated file names a conventional directory.
func TestRenderPlanFollowsLayoutFile(t *testing.T) {
	root := t.TempDir()
	for name, content := range map[string]string{
		layout.FileName:                "dirs:\n  projects: apps\n  images: docker\n  helm-charts: deploy/charts\n",
		"apps/api/go.mod":              "module example.com/api\n\ngo 1.25.3\n",
		"docker/runner/Dockerfile":     "FROM scratch\nLABEL golem.depends-on=\"api\"\n",
		"deploy/charts/web/Chart.yaml": "apiVersion: v2\nname: web\nversion: 1.0.0\n",
	} {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	shape := DetectRepoShape(root)
	if !shape.HasProjects || !shape.HasContainers || !shape.HasCharts || !shape.DockerNeedsProjects || shape.HelmChartsDir != "deploy/charts" {
		t.Errorf("DetectRepoShape() = %+v, want everything detected in the renamed directories", shape)
	}
	if err := ValidateContainerDirs(root); err != nil {
		t.Errorf("ValidateContainerDirs() error = %v", err)
	}

	ctx := NewWizardContext(root)
	loadArtifactMapping(ctx)
	if !NewDockerWorkflowGenerator(ctx).Detect(root) || !NewHelmWorkflowGenerator(ctx).Detect(root) {
		t.Error("the image and chart generators must detect the renamed directories")
	}
	stage := NewTaskfileGenerator(ctx).detectStagingNeeds()["runner"]
	if !strings.Contains(stage, "cp -r artifacts/projects/api/* docker/runner/artifacts/api/") {
		t.Errorf("staging task does not copy into docker/runner:\n%s", stage)
	}
	if build := NewTaskfileGenerator(ctx).projectBuildTaskYAML("api"); !strings.Contains(build, "gol build go api") {
		t.Errorf("the language of apps/api was not detected:\n%s", build)
	}
	sonar := NewSonarGenerator(ctx)
	for _, kv := range sonar.managedKeys() {
		if strings.HasPrefix(kv.value, "projects/") || strings.Contains(kv.value, ",projects/") {
			t.Errorf("%s = %q names projects/", kv.key, kv.value)
		}
		if kv.key == "sonar.sources" && kv.value != "apps/api" {
			t.Errorf("sonar.sources = %q, want apps/api", kv.value)
		}
	}
	if err := InjectDockerfileLabels(root, "runner", ContainerLabels{DependsOn: "api,web"}, false); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(root, "docker", "runner", "Dockerfile"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "api,web") {
		t.Errorf("labels were not written to docker/runner/Dockerfile:\n%s", data)
	}
}
