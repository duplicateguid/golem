package plugin

import (
	"slices"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/plugin/index"
)

// boolPtr returns a pointer to b, mirroring how manifests express the
// tri-state enabled field (nil/absent = enabled).
func boolPtr(b bool) *bool { return &b }

// discovered builds a DiscoveredPlugin carrying only the fields CheckPlugins
// inspects: the manifest name and enabled state. No filesystem access.
func discovered(name string, enabled *bool) *DiscoveredPlugin {
	return &DiscoveredPlugin{Manifest: &PluginManifest{Name: name, Enabled: enabled}}
}

// TestRegistrySets: semver is the one mandatory plugin (spec §6.1), and
// nothing is recommended.
func TestRegistrySets(t *testing.T) {
	got := MandatoryPlugins()
	if len(got) != 1 || got[0].Name != "semver" || !got[0].Mandatory || got[0].Range != "^1.0.0" {
		t.Fatalf("MandatoryPlugins() = %+v, want semver ^1.0.0", got)
	}
	if got := RecommendedPlugins(); len(got) != 0 {
		t.Fatalf("RecommendedPlugins() should be empty, got %d: %+v", len(got), got)
	}
	if got := AllRequirements(); len(got) != 1 {
		t.Fatalf("AllRequirements() = %+v, want semver alone", got)
	}
}

// TestMandatoryRepoIsSeeded: every mandatory plugin's repo is a seed repo
// that provides it, so a fresh install can resolve it by name.
func TestMandatoryRepoIsSeeded(t *testing.T) {
	for _, req := range MandatoryPlugins() {
		found := false
		for _, e := range index.Seed() {
			if e.Repo == req.Repo && slices.Contains(e.Provides, req.Name) {
				found = true
			}
		}
		if !found {
			t.Errorf("%s: seed has no %s entry providing it", req.Name, req.Repo)
		}
	}
}

func TestAccessorsReturnCopies(t *testing.T) {
	// Mutating the returned slice must not affect subsequent reads.
	got := MandatoryPlugins()
	got[0].Name = "intruder"
	if MandatoryPlugins()[0].Name == "intruder" {
		t.Fatal("MandatoryPlugins() leaked a mutable alias to the registry")
	}
}

func TestAllRequirementsUnionAndOrder(t *testing.T) {
	// Parameterized over synthetic sets via the pure helper so the test does
	// not depend on the (empty) compiled-in registry.
	mandatory := []PluginRequirement{{Name: "m1", Mandatory: true}, {Name: "m2", Mandatory: true}}
	recommended := []PluginRequirement{{Name: "r1"}}

	report := checkPlugins(nil, mandatory, recommended)
	// With nothing discovered, both mandatory plugins are missing and the
	// recommended one warns — a smoke check that the union is processed.
	if len(report.Missing) != 2 {
		t.Fatalf("expected 2 missing mandatory, got %d: %+v", len(report.Missing), report.Missing)
	}
	if len(report.Warnings) != 1 {
		t.Fatalf("expected 1 recommended warning, got %d: %+v", len(report.Warnings), report.Warnings)
	}
}

func TestFindRequirement(t *testing.T) {
	// The compiled-in registry is empty, so every lookup misses in F0.
	tests := []struct {
		name      string
		lookup    string
		wantFound bool
	}{
		{name: "empty_registry_miss", lookup: "generate", wantFound: false},
		{name: "empty_registry_other_miss", lookup: "", wantFound: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, found := FindRequirement(tt.lookup)
			if found != tt.wantFound {
				t.Fatalf("FindRequirement(%q) found = %v, want %v", tt.lookup, found, tt.wantFound)
			}
			if !found && got != nil {
				t.Fatalf("FindRequirement(%q) returned non-nil requirement on miss: %+v", tt.lookup, got)
			}
		})
	}
}

func TestCheckPluginsRegistry(t *testing.T) {
	// The exported entry point uses the compiled-in registry: only semver is
	// checked, whatever else is discovered.
	others := []*DiscoveredPlugin{discovered("generate", boolPtr(false)), discovered("report", nil)}
	if report := CheckPlugins(append(others, discovered("semver", nil))); report.HasFindings() {
		t.Fatalf("with semver installed, report = %+v, want no findings", report)
	}
	report := CheckPlugins(others)
	if len(report.Missing) != 1 || report.Missing[0].Name != "semver" {
		t.Fatalf("without semver, report = %+v, want semver missing", report)
	}
}

func TestCheckPluginsClassification(t *testing.T) {
	mandatoryA := PluginRequirement{Name: "alpha", Repo: "duplicateguid/golem", Mandatory: true}
	mandatoryB := PluginRequirement{Name: "bravo", Mandatory: true}
	recommendedC := PluginRequirement{Name: "charlie"}

	tests := []struct {
		name         string
		discovered   []*DiscoveredPlugin
		mandatory    []PluginRequirement
		recommended  []PluginRequirement
		wantMissing  []string
		wantDisabled []string
		wantWarnings int
	}{
		{
			name:         "mandatory_missing",
			discovered:   nil,
			mandatory:    []PluginRequirement{mandatoryA},
			wantMissing:  []string{"alpha"},
			wantDisabled: nil,
			wantWarnings: 0,
		},
		{
			name:         "mandatory_present_enabled_satisfied",
			discovered:   []*DiscoveredPlugin{discovered("alpha", boolPtr(true))},
			mandatory:    []PluginRequirement{mandatoryA},
			wantMissing:  nil,
			wantDisabled: nil,
			wantWarnings: 0,
		},
		{
			name:         "mandatory_present_absent_enabled_field_satisfied",
			discovered:   []*DiscoveredPlugin{discovered("alpha", nil)},
			mandatory:    []PluginRequirement{mandatoryA},
			wantMissing:  nil,
			wantDisabled: nil,
			wantWarnings: 0,
		},
		{
			name:         "mandatory_disabled",
			discovered:   []*DiscoveredPlugin{discovered("alpha", boolPtr(false))},
			mandatory:    []PluginRequirement{mandatoryA},
			wantMissing:  nil,
			wantDisabled: []string{"alpha"},
			wantWarnings: 0,
		},
		{
			name: "multiple_mandatory_mixed",
			discovered: []*DiscoveredPlugin{
				discovered("bravo", boolPtr(false)),
			},
			mandatory:    []PluginRequirement{mandatoryA, mandatoryB},
			wantMissing:  []string{"alpha"},
			wantDisabled: []string{"bravo"},
			wantWarnings: 0,
		},
		{
			name:         "recommended_missing_warns",
			discovered:   nil,
			recommended:  []PluginRequirement{recommendedC},
			wantMissing:  nil,
			wantDisabled: nil,
			wantWarnings: 1,
		},
		{
			name:         "recommended_disabled_warns",
			discovered:   []*DiscoveredPlugin{discovered("charlie", boolPtr(false))},
			recommended:  []PluginRequirement{recommendedC},
			wantMissing:  nil,
			wantDisabled: nil,
			wantWarnings: 1,
		},
		{
			name:         "recommended_present_enabled_no_warning",
			discovered:   []*DiscoveredPlugin{discovered("charlie", boolPtr(true))},
			recommended:  []PluginRequirement{recommendedC},
			wantMissing:  nil,
			wantDisabled: nil,
			wantWarnings: 0,
		},
		{
			name: "combined_missing_disabled_and_warning",
			discovered: []*DiscoveredPlugin{
				discovered("bravo", boolPtr(false)),
			},
			mandatory:    []PluginRequirement{mandatoryA, mandatoryB},
			recommended:  []PluginRequirement{recommendedC},
			wantMissing:  []string{"alpha"},
			wantDisabled: []string{"bravo"},
			wantWarnings: 1,
		},
		{
			name:         "nil_plugin_and_manifest_ignored",
			discovered:   []*DiscoveredPlugin{nil, {Manifest: nil}, discovered("alpha", boolPtr(true))},
			mandatory:    []PluginRequirement{mandatoryA},
			wantMissing:  nil,
			wantDisabled: nil,
			wantWarnings: 0,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			report := checkPlugins(tt.discovered, tt.mandatory, tt.recommended)
			assertNames(t, "missing", report.Missing, tt.wantMissing)
			assertNames(t, "disabled", report.Disabled, tt.wantDisabled)
			if len(report.Warnings) != tt.wantWarnings {
				t.Fatalf("warnings = %d (%+v), want %d", len(report.Warnings), report.Warnings, tt.wantWarnings)
			}
			wantFindings := len(tt.wantMissing) > 0 || len(tt.wantDisabled) > 0
			if report.HasFindings() != wantFindings {
				t.Fatalf("HasFindings() = %v, want %v", report.HasFindings(), wantFindings)
			}
		})
	}
}

// assertNames checks that the requirement slice contains exactly want names in
// order.
func assertNames(t *testing.T, label string, got []PluginRequirement, want []string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%s: got %d entries %+v, want %d %v", label, len(got), got, len(want), want)
	}
	for i, name := range want {
		if got[i].Name != name {
			t.Fatalf("%s[%d].Name = %q, want %q", label, i, got[i].Name, name)
		}
	}
}
