package builder

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// layoutRepo is a working directory whose projects and charts are renamed.
func layoutRepo(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	t.Chdir(root)
	for _, dir := range []string{"apps/web/coverage", "deploy/charts/web"} {
		if err := os.MkdirAll(filepath.Join(root, filepath.FromSlash(dir)), 0o750); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(".golem.yaml", []byte("dirs: {projects: apps, helm-charts: deploy/charts}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return root
}

func TestResolveProjectDir_LayoutFile(t *testing.T) {
	layoutRepo(t)
	if got, want := ResolveProjectDir("web", ""), filepath.Join("apps", "web"); got != want {
		t.Errorf("ResolveProjectDir() = %q, want %q", got, want)
	}
}

func TestBuildCharts_LayoutFile(t *testing.T) {
	root := layoutRepo(t)
	fake, cleanup := installFakeRunner(nil)
	defer cleanup()
	if err := BuildCharts(root, "1.0.0", "helm:test", "never"); err != nil {
		t.Fatal(err)
	}
	if len(fake.Args) != 1 || !slices.Contains(fake.Args[0], "HELM_CHARTS_DIR=deploy/charts") {
		t.Errorf("docker calls = %+v, want one passing HELM_CHARTS_DIR=deploy/charts", fake.Args)
	}
}

func TestStagePnpmCoverage_LayoutFile(t *testing.T) {
	root := layoutRepo(t)
	project := filepath.Join(root, "apps", "web")
	if err := os.WriteFile(filepath.Join(project, "coverage", "lcov.info"), []byte("SF:src/a.ts\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out := t.TempDir()
	if err := stagePnpmCoverage(project, out); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(out, "test-results", "lcov.info"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "SF:apps/web/src/a.ts") {
		t.Errorf("coverage = %q, want paths under apps/web/", data)
	}
}
