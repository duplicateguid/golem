package ci

import (
	"bytes"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/generators"
)

// shapeFixtures enumerates the representative repo shapes plus their exact
// rendered JSON and --github-output forms. The two rendered forms are the CI
// API contract, so they are asserted byte-for-byte.
var shapeFixtures = []struct {
	name         string
	shape        generators.RepoShape
	wantJSON     string
	wantGHOutput string
}{
	{
		name:  "all-empty",
		shape: generators.RepoShape{},
		wantJSON: `{"has-projects":false,"has-containers":false,"has-charts":false,` +
			`"docker-needs-projects":false,"prerelease-registry":"","release-registry":"","helm-charts-dir":""}`,
		wantGHOutput: "has-projects=false\nhas-containers=false\nhas-charts=false\n" +
			"docker-needs-projects=false\nprerelease-registry=\nrelease-registry=\nhelm-charts-dir=\n",
	},
	{
		name:  "projects-only",
		shape: generators.RepoShape{HasProjects: true},
		wantJSON: `{"has-projects":true,"has-containers":false,"has-charts":false,` +
			`"docker-needs-projects":false,"prerelease-registry":"","release-registry":"","helm-charts-dir":""}`,
		wantGHOutput: "has-projects=true\nhas-containers=false\nhas-charts=false\n" +
			"docker-needs-projects=false\nprerelease-registry=\nrelease-registry=\nhelm-charts-dir=\n",
	},
	{
		name:  "containers-only",
		shape: generators.RepoShape{HasContainers: true},
		wantJSON: `{"has-projects":false,"has-containers":true,"has-charts":false,` +
			`"docker-needs-projects":false,"prerelease-registry":"","release-registry":"","helm-charts-dir":""}`,
		wantGHOutput: "has-projects=false\nhas-containers=true\nhas-charts=false\n" +
			"docker-needs-projects=false\nprerelease-registry=\nrelease-registry=\nhelm-charts-dir=\n",
	},
	{
		name:  "charts-only",
		shape: generators.RepoShape{HasCharts: true},
		wantJSON: `{"has-projects":false,"has-containers":false,"has-charts":true,` +
			`"docker-needs-projects":false,"prerelease-registry":"","release-registry":"","helm-charts-dir":""}`,
		wantGHOutput: "has-projects=false\nhas-containers=false\nhas-charts=true\n" +
			"docker-needs-projects=false\nprerelease-registry=\nrelease-registry=\nhelm-charts-dir=\n",
	},
	{
		name: "mixed",
		shape: generators.RepoShape{
			HasProjects:        true,
			HasContainers:      true,
			HasCharts:          true,
			PrereleaseRegistry: "custom-prerelease.example.com",
			ReleaseRegistry:    "custom-release.example.com",
		},
		wantJSON: `{"has-projects":true,"has-containers":true,"has-charts":true,` +
			`"docker-needs-projects":false,"prerelease-registry":"custom-prerelease.example.com",` +
			`"release-registry":"custom-release.example.com","helm-charts-dir":""}`,
		wantGHOutput: "has-projects=true\nhas-containers=true\nhas-charts=true\n" +
			"docker-needs-projects=false\nprerelease-registry=custom-prerelease.example.com\n" +
			"release-registry=custom-release.example.com\nhelm-charts-dir=\n",
	},
	{
		name: "docker-needs-projects",
		shape: generators.RepoShape{
			HasProjects:         true,
			HasContainers:       true,
			DockerNeedsProjects: true,
		},
		wantJSON: `{"has-projects":true,"has-containers":true,"has-charts":false,` +
			`"docker-needs-projects":true,"prerelease-registry":"","release-registry":"","helm-charts-dir":""}`,
		wantGHOutput: "has-projects=true\nhas-containers=true\nhas-charts=false\n" +
			"docker-needs-projects=true\nprerelease-registry=\nrelease-registry=\nhelm-charts-dir=\n",
	},
}

func TestWriteShapeJSON(t *testing.T) {
	for _, tt := range shapeFixtures {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			if err := writeShape(&buf, tt.shape, false); err != nil {
				t.Fatalf("writeShape() error = %v", err)
			}
			got := strings.TrimRight(buf.String(), "\n")
			if got != tt.wantJSON {
				t.Errorf("JSON output = %q, want %q", got, tt.wantJSON)
			}
		})
	}
}

func TestWriteShapeGithubOutput(t *testing.T) {
	for _, tt := range shapeFixtures {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			if err := writeShape(&buf, tt.shape, true); err != nil {
				t.Fatalf("writeShape() error = %v", err)
			}
			if got := buf.String(); got != tt.wantGHOutput {
				t.Errorf("github-output = %q, want %q", got, tt.wantGHOutput)
			}
		})
	}
}

// TestDetectCmdRun exercises the full command wiring through the getwd and
// shape-source seams so no real repository is required.
func TestDetectCmdRun(t *testing.T) {
	origGetwd, origDetect := getwdFn, detectShapeFn
	t.Cleanup(func() { getwdFn, detectShapeFn = origGetwd, origDetect })

	getwdFn = func() (string, error) { return "/fake/repo", nil }
	detectShapeFn = func(root string) generators.RepoShape {
		if root != "/fake/repo" {
			t.Errorf("detectShapeFn root = %q, want /fake/repo", root)
		}
		return generators.RepoShape{HasProjects: true, HasCharts: true}
	}

	t.Run("default json", func(t *testing.T) {
		cmd := NewCICmd()
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetArgs([]string{"detect"})
		if err := cmd.Execute(); err != nil {
			t.Fatalf("Execute() error = %v", err)
		}
		want := `{"has-projects":true,"has-containers":false,"has-charts":true,` +
			`"docker-needs-projects":false,"prerelease-registry":"","release-registry":"","helm-charts-dir":""}` + "\n"
		if out.String() != want {
			t.Errorf("output = %q, want %q", out.String(), want)
		}
	})

	t.Run("github-output flag", func(t *testing.T) {
		cmd := NewCICmd()
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetArgs([]string{"detect", "--github-output"})
		if err := cmd.Execute(); err != nil {
			t.Fatalf("Execute() error = %v", err)
		}
		want := "has-projects=true\nhas-containers=false\nhas-charts=true\n" +
			"docker-needs-projects=false\nprerelease-registry=\nrelease-registry=\nhelm-charts-dir=\n"
		if out.String() != want {
			t.Errorf("output = %q, want %q", out.String(), want)
		}
	})
}
