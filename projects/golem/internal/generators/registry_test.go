package generators

import "testing"

func TestAllGenerators_CanonicalList(t *testing.T) {
	ctx := &WizardContext{
		Containers: []string{"c"},
		Charts:     []string{"ch"},
		Projects:   []string{"p"},
		Mapping:    make(ArtifactMapping),
	}
	gens := AllGenerators(ctx)

	want := []string{
		"CI Orchestrator",
		"Build Projects",
		"Build Containers",
		"Build Helm Charts",
		"GitHub Pages Workflow",
		"Documentation",
		"Taskfile Generation",
		"SonarQube Properties",
		".gitignore Updates",
	}
	if len(gens) != len(want) {
		t.Fatalf("AllGenerators returned %d generators, want %d", len(gens), len(want))
	}
	for i, name := range want {
		if gens[i].Name() != name {
			t.Errorf("generator[%d] = %q, want %q", i, gens[i].Name(), name)
		}
	}
}
