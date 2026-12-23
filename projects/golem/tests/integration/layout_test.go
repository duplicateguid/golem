//go:build integration && linux

package integration

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// layoutFixture is a repository whose three source directories are renamed by
// its .golem.yaml.
func layoutFixture() repoFixture {
	return repoFixture{
		versionYAML: "major: 1\nminor: 0\npatch: 0\n",
		files: map[string]string{
			".golem.yaml":                  "dirs:\n  projects: apps\n  images: docker\n  helm-charts: deploy/charts\n",
			"apps/api/go.mod":              "module example.com/api\n\ngo 1.25.3\n",
			"docker/runner/Dockerfile":     "FROM scratch\nLABEL golem.depends-on=\"api\"\n",
			"deploy/charts/web/Chart.yaml": "apiVersion: v2\nname: web\nversion: 1.0.0\n",
		},
	}
}

func TestLayoutFile_Detect(t *testing.T) {
	out, exit := runGolemWithExit(t, layoutFixture().scaffold(t), "ci", "detect", "--github-output")
	if exit != 0 {
		t.Fatalf("exit = %d\n%s", exit, out)
	}
	for _, want := range []string{"has-projects=true", "has-containers=true", "has-charts=true", "docker-needs-projects=true", "helm-charts-dir=deploy/charts"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
}

func TestLayoutFile_Build(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want string // in the docker command line
	}{
		{"charts", []string{"build", "charts"}, "HELM_CHARTS_DIR=deploy/charts"},
		{"images", []string{"build", "images"}, "/docker/runner"},
		{"one image", []string{"build", "images", "runner"}, "/docker/runner"},
		{"one project", []string{"build", "go", "api"}, "/apps/api"},
		{"whole pipeline builds the images", []string{"build", "--skip-validation"}, "/docker/runner"},
		{"whole pipeline builds the charts", []string{"build", "--skip-validation"}, "HELM_CHARTS_DIR=deploy/charts"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dockerDir, logFile := stubToolCapture(t, "docker")
			taskDir := layoutTaskStub(t)
			fixture := layoutFixture()
			// The stub task stands in for the project build.
			fixture.files["taskfile.yml"] = "version: '3'\ntasks:\n  build-projects: {cmds: [\"true\"]}\n"
			out, exit := runGolemWithStubs(t, fixture.scaffold(t), []string{dockerDir, taskDir}, tt.args...)
			if exit != 0 {
				t.Fatalf("exit = %d\n%s", exit, out)
			}
			if log := optionalStubLog(t, logFile); !strings.Contains(log, tt.want) {
				t.Errorf("docker was not called with %q:\n%s\n--- output ---\n%s", tt.want, log, out)
			}
		})
	}
}

func TestLayoutFile_Generate(t *testing.T) {
	dir := layoutFixture().scaffold(t)
	if out, exit := runGolemWithExit(t, dir, "generate", "all"); exit != 0 {
		t.Fatalf("exit = %d\n%s", exit, out)
	}
	for name, want := range map[string]string{
		"sonar-project.properties": "sonar.sources=apps/api",
		"taskfile.yml":             "gol build go api",
	} {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(data), want) {
			t.Errorf("%s lacks %q:\n%s", name, want, data)
		}
	}
}

func TestLayoutFile_InvalidStopsTheCommand(t *testing.T) {
	tests := []struct{ name, file, content, want string }{
		{"unknown key", ".golem.yaml", "dirs:\n  containers: docker\n", "containers"},
		{"missing directory", ".golem.yaml", "dirs:\n  images: dokcer\n", "dokcer"},
		{"other file name", ".golem.yml", "dirs:\n  images: docker\n", ".golem.yaml"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := repoFixture{versionYAML: "major: 1\nminor: 0\npatch: 0\n", files: map[string]string{tt.file: tt.content}}.scaffold(t)
			for _, args := range [][]string{{"build"}, {"ci", "detect"}} {
				if out, exit := runGolemWithExit(t, dir, args...); exit == 0 || !strings.Contains(out, tt.want) {
					t.Errorf("gol %v: exit = %d, want a failure naming %q:\n%s", args, exit, tt.want, out)
				}
			}
			if out, exit := runGolemWithExit(t, dir, "version"); exit != 0 {
				t.Errorf("gol version must still work: exit = %d\n%s", exit, out)
			}
		})
	}
}

// layoutTaskStub is a task stub that lists the build-projects task and accepts
// every run.
func layoutTaskStub(t *testing.T) string {
	t.Helper()
	return stubToolScript(t, "task", `case "$*" in *--list-all*) echo '{"tasks":[{"name":"build-projects"}]}' ;; esac
exit 0`)
}
