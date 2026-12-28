package generators

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// ---------- detectExisting tests ----------

func TestDetectExistingAllPresent(t *testing.T) {
	dir := t.TempDir()
	wfDir := filepath.Join(dir, ".github", "workflows")
	mkdirs(t, wfDir, filepath.Join(dir, "docs"))
	for _, f := range []string{"ci.yaml", "build_projects.yaml", "build_docker.yaml", "build_helm.yaml", "documentation.yaml"} {
		if err := os.WriteFile(filepath.Join(wfDir, f), []byte("name: test"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "taskfile.yml"), []byte("version: 3"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".gitignore"), []byte("artifacts/\nlogs/\ndocs/public/\ndocs/resources/_gen/\ndocs/.hugo_build.lock\ndocs/go.sum\n"), 0644); err != nil {
		t.Fatal(err)
	}

	ctx := NewWizardContext(dir)
	expected := map[string]bool{
		"Taskfile Generation":   true,
		"CI Orchestrator":       true,
		"Build Projects":        true,
		"Build Containers":      true,
		"Build Helm Charts":     true,
		"GitHub Pages Workflow": true,
		"Documentation":         true,
		".gitignore Updates":    true,
	}
	for k, v := range expected {
		if ctx.Existing[k] != v {
			t.Errorf("expected Existing[%q]=%v, got %v", k, v, ctx.Existing[k])
		}
	}
}

func TestDetectExistingNonePresent(t *testing.T) {
	dir := t.TempDir()
	ctx := NewWizardContext(dir)
	for _, name := range []string{"Taskfile Generation", "CI Orchestrator", "Build Projects", "Build Containers", ".gitignore Updates"} {
		if ctx.Existing[name] {
			t.Errorf("expected Existing[%q]=false for empty dir", name)
		}
	}
}

func TestDetectExistingDirectReusableWorkflows(t *testing.T) {
	dir := t.TempDir()
	wfDir := filepath.Join(dir, ".github", "workflows")
	mkdirs(t, wfDir)
	ciContent := strings.Join([]string{
		"uses: duplicateguid/golem/.github/workflows/golem-build-projects.yaml@v4",
		"uses: duplicateguid/golem/.github/workflows/golem-build-docker.yaml@v4",
		"uses: duplicateguid/golem/.github/workflows/golem-build-helm.yaml@v4",
	}, "\n")
	if err := os.WriteFile(filepath.Join(wfDir, "ci.yaml"), []byte(ciContent), 0644); err != nil {
		t.Fatal(err)
	}

	ctx := NewWizardContext(dir)
	for _, name := range []string{"Build Projects", "Build Containers", "Build Helm Charts"} {
		if !ctx.Existing[name] {
			t.Errorf("expected Existing[%q]=true for ci.yaml direct reference", name)
		}
	}
}

func TestDetectExistingGitignoreWithoutArtifacts(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".gitignore"), []byte("node_modules/\n.env\n"), 0644); err != nil {
		t.Fatal(err)
	}
	ctx := NewWizardContext(dir)
	if ctx.Existing[".gitignore Updates"] {
		t.Error("expected .gitignore Updates=false when artifacts/ is not in .gitignore")
	}
}

// ── WizardContext.detectExisting tests ─────────────────────────────────────
func TestDetectExistingWithPartialWorkflows(t *testing.T) {
	tempDir := t.TempDir()
	wfDir := filepath.Join(tempDir, ".github", "workflows")
	mkdirs(t, wfDir)
	if err := os.WriteFile(filepath.Join(wfDir, "ci.yaml"), []byte("name: ci"), 0644); err != nil {
		t.Fatal(err)
	}
	// Only ci.yaml exists, others do not

	ctx := NewWizardContext(tempDir)
	if !ctx.Existing["CI Orchestrator"] {
		t.Error("CI Orchestrator should be detected")
	}
	if ctx.Existing["Build Projects"] {
		t.Error("Build Projects should not be detected")
	}
	if ctx.Existing["Build Containers"] {
		t.Error("Build Containers should not be detected")
	}
}

func TestDetectExistingWithTaskfileOnly(t *testing.T) {
	tempDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(tempDir, "taskfile.yml"), []byte("version: 3"), 0644); err != nil {
		t.Fatal(err)
	}

	ctx := NewWizardContext(tempDir)
	if !ctx.Existing["Taskfile Generation"] {
		t.Error("Taskfile Generation should be detected")
	}
	if ctx.Existing["CI Orchestrator"] {
		t.Error("CI Orchestrator should not be detected without ci.yaml")
	}
}

func TestDetectExistingGitignoreReadError(t *testing.T) {
	// When .gitignore doesn't exist, the existing flag should be false
	tempDir := t.TempDir()
	ctx := NewWizardContext(tempDir)
	if ctx.Existing[".gitignore Updates"] {
		t.Error(".gitignore Updates should not be detected in clean dir")
	}
}
