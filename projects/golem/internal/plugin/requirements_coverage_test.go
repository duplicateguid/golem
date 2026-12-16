package plugin

import "testing"

// TestFindRequirement_Table covers the lookup hit path (which returns a copy
// pointer) and the miss path. Because the compiled-in registries are empty in
// F0, the hit path is only reachable by temporarily seeding a registry var,
// which is restored via t.Cleanup.
func TestFindRequirement_Table(t *testing.T) {
	origMandatory := mandatoryRequirements
	origRecommended := recommendedRequirements
	t.Cleanup(func() {
		mandatoryRequirements = origMandatory
		recommendedRequirements = origRecommended
	})

	mandatoryRequirements = []PluginRequirement{
		{Name: "generate", Repo: "duplicateguid/golem", TagPrefix: "plugin-generate/", Mandatory: true},
	}
	recommendedRequirements = []PluginRequirement{
		{Name: "lint", Repo: "duplicateguid/golem", TagPrefix: "plugin-lint/", Mandatory: false},
	}

	tests := []struct {
		name     string
		lookup   string
		wantOK   bool
		wantName string
		wantMand bool
	}{
		{"mandatory hit", "generate", true, "generate", true},
		{"recommended hit", "lint", true, "lint", false},
		{"miss", "nope", false, "", false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := FindRequirement(tc.lookup)
			if ok != tc.wantOK {
				t.Fatalf("ok = %v, want %v", ok, tc.wantOK)
			}
			if !tc.wantOK {
				if got != nil {
					t.Fatalf("expected nil requirement on miss, got %+v", got)
				}
				return
			}
			if got == nil {
				t.Fatal("expected non-nil requirement on hit")
			}
			if got.Name != tc.wantName {
				t.Errorf("Name = %q, want %q", got.Name, tc.wantName)
			}
			if got.Mandatory != tc.wantMand {
				t.Errorf("Mandatory = %v, want %v", got.Mandatory, tc.wantMand)
			}
		})
	}

	// The returned pointer must never alias the registry.
	got, ok := FindRequirement("generate")
	if !ok || got == nil {
		t.Fatal("expected to find seeded requirement")
	}
	got.Name = "mutated"
	if mandatoryRequirements[0].Name != "generate" {
		t.Errorf("registry was mutated through returned pointer: %q", mandatoryRequirements[0].Name)
	}
}
