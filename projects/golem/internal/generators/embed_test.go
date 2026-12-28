package generators

import (
	"strings"
	"testing"
)

func TestTemplatesFSContainsWorkflows(t *testing.T) {
	entries, err := TemplatesFS.ReadDir("templates/workflows")
	if err != nil {
		t.Fatalf("failed to read templates/workflows: %v", err)
	}
	if len(entries) == 0 {
		t.Error("expected at least one workflow template")
	}

	foundCI := false
	for _, e := range entries {
		if e.Name() == "ci.yaml.tmpl" {
			foundCI = true
		}
	}
	if !foundCI {
		t.Error("expected ci.yaml.tmpl in workflows templates")
	}
}

func TestTemplatesFSContainsDocs(t *testing.T) {
	entries, err := TemplatesFS.ReadDir("templates/docs")
	if err != nil {
		t.Fatalf("failed to read templates/docs: %v", err)
	}
	if len(entries) == 0 {
		t.Error("expected at least one docs template")
	}

	foundHugo := false
	for _, e := range entries {
		if e.Name() == "hugo.toml.tmpl" {
			foundHugo = true
		}
	}
	if !foundHugo {
		t.Error("expected hugo.toml.tmpl in docs templates")
	}
}

func TestTemplatesFSContainsTaskfile(t *testing.T) {
	entries, err := TemplatesFS.ReadDir("templates/taskfile")
	if err != nil {
		t.Fatalf("failed to read templates/taskfile: %v", err)
	}
	if len(entries) == 0 {
		t.Error("expected at least one taskfile template")
	}
}

func TestMustLoadTemplateValid(t *testing.T) {
	content := MustLoadTemplate("templates/workflows/ci.yaml.tmpl")
	if content == "" {
		t.Error("expected non-empty content from ci.yaml.tmpl")
	}
	if !strings.Contains(content, "name:") && !strings.Contains(content, "{{") {
		t.Error("template should contain YAML or template directives")
	}
}

func TestMustLoadTemplatePanicsOnInvalidPath(t *testing.T) {
	defer func() {
		r := recover()
		if r == nil {
			t.Error("expected panic for invalid template path")
		}
		msg, ok := r.(string)
		if !ok {
			t.Errorf("expected string panic, got %T", r)
		}
		if !strings.Contains(msg, "not found") {
			t.Errorf("expected 'not found' in panic message, got %q", msg)
		}
	}()
	MustLoadTemplate("templates/nonexistent.tmpl")
}

func TestMustLoadTemplateAllWorkflowTemplates(t *testing.T) {
	templates := []string{
		"templates/workflows/ci.yaml.tmpl",
	}
	for _, tmpl := range templates {
		content := MustLoadTemplate(tmpl)
		if content == "" {
			t.Errorf("template %s returned empty content", tmpl)
		}
	}
}

func TestMustLoadTemplateAllDocsTemplates(t *testing.T) {
	templates := []string{
		"templates/docs/hugo.toml.tmpl",
		"templates/docs/go.mod.tmpl",
		"templates/docs/_index.md.tmpl",
		"templates/docs/docs_index.md.tmpl",
		"templates/docs/getting-started.md.tmpl",
		"templates/docs/configuration.md.tmpl",
		"templates/docs/contributing.md.tmpl",
		"templates/docs/adrs_index.md.tmpl",
		"templates/docs/mise.toml.tmpl",
		"templates/docs/documentation.yaml.tmpl",
	}
	for _, tmpl := range templates {
		content := MustLoadTemplate(tmpl)
		if content == "" {
			t.Errorf("template %s returned empty content", tmpl)
		}
	}
}

func TestTemplatesFSReadFileDirectly(t *testing.T) {
	data, err := TemplatesFS.ReadFile("templates/workflows/ci.yaml.tmpl")
	if err != nil {
		t.Fatalf("ReadFile failed: %v", err)
	}
	if len(data) == 0 {
		t.Error("expected non-empty data")
	}
}
