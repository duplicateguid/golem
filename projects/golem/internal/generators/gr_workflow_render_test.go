package generators

import (
	"path/filepath"
	"testing"
)

// grStubTemplate swaps a package-level template string to an unparseable body
// for the duration of the test, restoring it afterwards. It lets the workflow
// generators' render-error branches be exercised without a production change.
func grStubTemplate(t *testing.T, target *string, body string) {
	t.Helper()
	orig := *target
	*target = body
	t.Cleanup(func() { *target = orig })
}

// grBrokenTemplate is a body that fails template.Parse (an unterminated action),
// so every RenderTemplate call using it returns an error.
const grBrokenTemplate = "{{ .Unclosed "

// TestGrCIOrchestratorRenderErrors covers the three render-error branches of the
// CI orchestrator: Generate, Render, and RenderEject each propagate a template
// failure instead of writing or returning content.
func TestGrCIOrchestratorRenderErrors(t *testing.T) {
	t.Run("generate propagates thin template error", func(t *testing.T) {
		grStubTemplate(t, &ciThinTmpl, grBrokenTemplate)
		gen := NewCIOrchestratorGenerator(&WizardContext{})
		gen.SetConfirmed(true)

		root := t.TempDir()
		err := gen.Generate(root)
		if err == nil {
			t.Fatal("expected Generate to fail on a broken thin template")
		}
		if FileExists(filepath.Join(root, ghWorkflowsDir, ciWorkflowFile)) {
			t.Error("no ci.yaml should be written when rendering fails")
		}
	})

	t.Run("render propagates thin template error", func(t *testing.T) {
		grStubTemplate(t, &ciThinTmpl, grBrokenTemplate)
		gen := NewCIOrchestratorGenerator(&WizardContext{})

		files, err := gen.Render("")
		if err == nil {
			t.Fatal("expected Render to fail on a broken thin template")
		}
		if files != nil {
			t.Errorf("no files should be returned on error, got %v", files)
		}
	})

	t.Run("render-eject propagates fat template error", func(t *testing.T) {
		grStubTemplate(t, &ciOrchestratorTmpl, grBrokenTemplate)
		gen := NewCIOrchestratorGenerator(&WizardContext{Mapping: make(ArtifactMapping)})

		files, err := gen.RenderEject("")
		if err == nil {
			t.Fatal("expected RenderEject to fail on a broken fat template")
		}
		if files != nil {
			t.Errorf("no files should be returned on error, got %v", files)
		}
	})
}

// TestGrGHPagesRenderErrors covers the render-error branches of the GitHub Pages
// workflow generator: both Generate and Render surface a template failure.
func TestGrGHPagesRenderErrors(t *testing.T) {
	t.Run("generate propagates template error", func(t *testing.T) {
		grStubTemplate(t, &hugoWorkflowTmpl, grBrokenTemplate)
		gen := NewGHPagesWorkflowGenerator(&WizardContext{})
		gen.SetConfirmed(true)

		root := t.TempDir()
		err := gen.Generate(root)
		if err == nil {
			t.Fatal("expected Generate to fail on a broken workflow template")
		}
		if FileExists(filepath.Join(root, ghWorkflowsDir, docsWorkflowFile)) {
			t.Error("no documentation.yaml should be written when rendering fails")
		}
	})

	t.Run("render propagates template error", func(t *testing.T) {
		grStubTemplate(t, &hugoWorkflowTmpl, grBrokenTemplate)
		gen := NewGHPagesWorkflowGenerator(&WizardContext{})

		files, err := gen.Render("")
		if err == nil {
			t.Fatal("expected Render to fail on a broken workflow template")
		}
		if files != nil {
			t.Errorf("no files should be returned on error, got %v", files)
		}
	})
}
