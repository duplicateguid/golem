package generators

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/config"
)

// stubNoRemotes makes every docker remote lookup fail, as it does when none is
// configured. It restores the original on cleanup.
func stubNoRemotes(t *testing.T) {
	t.Helper()
	orig := getDockerRemoteFn
	getDockerRemoteFn = func(string) (*config.DockerRemoteConfig, error) {
		return nil, fmt.Errorf("not configured")
	}
	t.Cleanup(func() { getDockerRemoteFn = orig })
}

// makeDir creates dir (and parents) under root, failing the test on error.
func makeDir(t *testing.T, root, dir string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(root, dir), 0o755); err != nil {
		t.Fatalf("creating %s: %v", dir, err)
	}
}

// writeDockerfile writes a container Dockerfile with an optional
// golem.depends-on label under images/<name>/Dockerfile.
func writeDockerfile(t *testing.T, root, name, dependsOn string) {
	t.Helper()
	dir := filepath.Join(root, "images", name)
	makeDir(t, root, filepath.Join("images", name))
	content := "FROM scratch\n"
	if dependsOn != "" {
		content += fmt.Sprintf("LABEL golem.depends-on=%q\n", dependsOn)
	}
	if err := os.WriteFile(filepath.Join(dir, "Dockerfile"), []byte(content), 0o644); err != nil {
		t.Fatalf("writing Dockerfile: %v", err)
	}
}

func TestDetectRepoShape(t *testing.T) {
	tests := []struct {
		name  string
		setup func(t *testing.T, root string)
		want  RepoShape
	}{
		{
			name:  "all-empty",
			setup: func(_ *testing.T, _ string) {},
			want:  RepoShape{HelmChartsDir: "helm-charts"},
		},
		{
			name: "projects-only",
			setup: func(t *testing.T, root string) {
				makeDir(t, root, filepath.Join("projects", "api"))
			},
			want: RepoShape{HasProjects: true, HelmChartsDir: "helm-charts"},
		},
		{
			name: "containers-only",
			setup: func(t *testing.T, root string) {
				writeDockerfile(t, root, "svc", "")
			},
			want: RepoShape{HasContainers: true, HelmChartsDir: "helm-charts"},
		},
		{
			name: "charts-only",
			setup: func(t *testing.T, root string) {
				makeDir(t, root, filepath.Join("helm-charts", "web"))
			},
			want: RepoShape{HasCharts: true, HelmChartsDir: "helm-charts"},
		},
		{
			name: "mixed-no-docker-deps",
			setup: func(t *testing.T, root string) {
				makeDir(t, root, filepath.Join("projects", "api"))
				writeDockerfile(t, root, "svc", "")
				makeDir(t, root, filepath.Join("helm-charts", "web"))
			},
			want: RepoShape{HasProjects: true, HasContainers: true, HasCharts: true, HelmChartsDir: "helm-charts"},
		},
		{
			name: "docker-needs-projects",
			setup: func(t *testing.T, root string) {
				makeDir(t, root, filepath.Join("projects", "api"))
				writeDockerfile(t, root, "runner", "api")
			},
			want: RepoShape{HasProjects: true, HasContainers: true, DockerNeedsProjects: true, HelmChartsDir: "helm-charts"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stubNoRemotes(t)
			root := t.TempDir()
			tt.setup(t, root)

			got := DetectRepoShape(root)
			if got != tt.want {
				t.Errorf("DetectRepoShape() = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestDetectRepoShapeRegistryOverrides(t *testing.T) {
	orig := getDockerRemoteFn
	getDockerRemoteFn = func(name string) (*config.DockerRemoteConfig, error) {
		switch name {
		case "prerelease":
			return &config.DockerRemoteConfig{URL: "custom-prerelease.example.com"}, nil
		case "release":
			return &config.DockerRemoteConfig{URL: "custom-release.example.com"}, nil
		default:
			return nil, fmt.Errorf("not configured")
		}
	}
	t.Cleanup(func() { getDockerRemoteFn = orig })

	root := t.TempDir()
	makeDir(t, root, filepath.Join("projects", "api"))

	got := DetectRepoShape(root)
	want := RepoShape{
		HasProjects:        true,
		PrereleaseRegistry: "custom-prerelease.example.com",
		ReleaseRegistry:    "custom-release.example.com",
		HelmChartsDir:      "helm-charts",
	}
	if got != want {
		t.Errorf("DetectRepoShape() = %+v, want %+v", got, want)
	}
}
