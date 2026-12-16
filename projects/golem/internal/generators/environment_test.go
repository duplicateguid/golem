package generators

import (
	"testing"
)

func TestRenderEnvironmentCheck_ContainsToolInfo(t *testing.T) {
	tools := []ToolRequirement{
		{Name: "Taskfile", Binary: "task", Installed: true},
		{Name: "Docker CLI", Binary: "docker", Installed: false},
	}

	output := RenderEnvironmentCheck(tools, 80)

	for _, name := range []string{"Taskfile", "Docker CLI"} {
		assertContains(t, output, name)
	}
	assertContains(t, output, "✓")
	assertContains(t, output, "✗")
	assertContains(t, output, "Missing tool(s): Docker CLI")
}

func TestRenderEnvironmentCheck_AllInstalled(t *testing.T) {
	tools := []ToolRequirement{
		{Name: "Taskfile", Binary: "task", Installed: true},
		{Name: "Docker CLI", Binary: "docker", Installed: true},
	}

	output := RenderEnvironmentCheck(tools, 80)
	assertContains(t, output, "All tools are available")
}

func TestRenderEnvironmentInline_AllInstalled(t *testing.T) {
	tools := []ToolRequirement{
		{Name: "Taskfile", Binary: "task", Installed: true},
		{Name: "Docker CLI", Binary: "docker", Installed: true},
	}

	output := RenderEnvironmentInline(tools)
	assertContains(t, output, "Taskfile")
	assertContains(t, output, "Docker CLI")
	assertContains(t, output, "All tools are available")
	assertNotContains(t, output, "missing")
}

func TestRenderEnvironmentInline_Missing(t *testing.T) {
	tools := []ToolRequirement{
		{Name: "Taskfile", Binary: "task", Installed: true},
		{Name: "Docker CLI", Binary: "docker", Installed: false},
	}

	output := RenderEnvironmentInline(tools)
	assertContains(t, output, "Some tools are missing")
}

func TestRenderPreflightWarning(t *testing.T) {
	missing := []ToolRequirement{
		{Name: "Taskfile", Binary: "task", Installed: false},
		{Name: "Docker CLI", Binary: "docker", Installed: false},
	}

	output := RenderPreflightWarning(missing)
	assertContains(t, output, "Taskfile")
	assertContains(t, output, "Docker CLI")
	assertContains(t, output, "gol preflight")
	// removed-vocabulary:allow — the removed `gol init` command must never be referenced.
	assertNotContains(t, output, "env-only")
	assertNotContains(t, output, "gol init")
}

func TestRenderInstallComplete(t *testing.T) {
	tools := []ToolRequirement{
		{Name: "Taskfile", Binary: "task", Installed: true},
		{Name: "Docker CLI", Binary: "docker", Installed: false},
	}
	output := RenderInstallComplete(tools, 80)
	assertContains(t, output, "Taskfile")
	assertContains(t, output, "Docker CLI")
	assertContains(t, output, "installed successfully")
	assertContains(t, output, "could not be installed")
}
