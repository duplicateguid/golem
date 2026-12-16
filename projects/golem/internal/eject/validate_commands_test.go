package eject

import (
	"strings"
	"testing"
)

// TestValidateSeeds_Pinned pins the exact seeded command strings for the
// validate command. Changing these is a deliberate, reviewed act.
func TestValidateSeeds_Pinned(t *testing.T) {
	cmd := validateCommand()

	want := map[string]string{
		"validate-charts":   validateChartsSeed,
		"validate-security": validateSecuritySeed,
	}
	for _, s := range cmd.Steps {
		if w, ok := want[s.TaskName]; ok {
			if s.Seed != w {
				t.Errorf("%s seed = %q, want %q", s.TaskName, s.Seed, w)
			}
			delete(want, s.TaskName)
		}
	}
	for name := range want {
		t.Errorf("validate command missing step %q", name)
	}

	// Pin the exact seeded golem invocations required by the issue table.
	if !strings.Contains(validateChartsSeed, "gol validate charts") {
		t.Errorf("validate-charts seed must invoke `gol validate charts`; got %q", validateChartsSeed)
	}
	if !strings.Contains(validateSecuritySeed, "gol validate security") {
		t.Errorf("validate-security seed must invoke `gol validate security`; got %q", validateSecuritySeed)
	}
}

// TestValidateChartsStep_SharedWithBuild verifies the validate-charts step is
// identical across the validate and build commands so an ejected task overrides
// both pipelines' pre-build validation.
func TestValidateChartsStep_SharedWithBuild(t *testing.T) {
	dir := t.TempDir()

	build, err := CommandFor("build", dir)
	if err != nil {
		t.Fatalf("CommandFor(build): %v", err)
	}
	validate, err := CommandFor("validate", dir)
	if err != nil {
		t.Fatalf("CommandFor(validate): %v", err)
	}

	buildStep := stepByName(t, build, "validate-charts")
	validateStep := stepByName(t, validate, "validate-charts")

	if buildStep.Seed != validateStep.Seed {
		t.Errorf("validate-charts seed differs between build (%q) and validate (%q)",
			buildStep.Seed, validateStep.Seed)
	}
	if buildStep.BuiltinDesc != validateStep.BuiltinDesc {
		t.Errorf("validate-charts BuiltinDesc differs between build (%q) and validate (%q)",
			buildStep.BuiltinDesc, validateStep.BuiltinDesc)
	}
}

func stepByName(t *testing.T, cmd Command, taskName string) Step {
	t.Helper()
	for _, s := range cmd.Steps {
		if s.TaskName == taskName {
			return s
		}
	}
	t.Fatalf("%s command missing step %q", cmd.Name, taskName)
	return Step{}
}
