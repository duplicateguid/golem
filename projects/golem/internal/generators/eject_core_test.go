package generators

import (
	"path/filepath"
	"reflect"
	"testing"
)

// unitFile builds a RenderedFile carrying one managed section so tests exercise
// the multi-unit projection path without depending on templates shipping
// markers yet. name/version/body are wrapped in a hash-style section.
func unitFile(path, kind string, mode WriteMode, name, version, body string) RenderedFile {
	style := MarkerStyleForFilename(path)
	content := "prefix\n" + RenderSection(style, ManagedSection{Name: name, Version: version, Content: body}) + "suffix\n"
	return newRenderedFile(path, []byte(content), mode, kind)
}

// wholeFile builds a marker-less RenderedFile (Units == nil), the current state
// of every template, so tests cover the whole-file fallback.
func wholeFile(path, kind string, mode WriteMode, content string) RenderedFile {
	return newRenderedFile(path, []byte(content), mode, kind)
}

func TestUnitsOfFileWholeFileFallback(t *testing.T) {
	f := wholeFile("taskfile.yml", KindTaskfile, WriteModeMerge, "version: \"3\"\n")
	if f.Units != nil {
		t.Fatalf("precondition: marker-less file should have nil Units, got %v", f.Units)
	}

	units := unitsOfFile(f)
	if len(units) != 1 {
		t.Fatalf("whole-file projection should yield 1 unit, got %d", len(units))
	}
	u := units[0]
	if u.Name != "taskfile.yml" || u.File != "taskfile.yml" {
		t.Errorf("whole-file unit Name/File = %q/%q, want taskfile.yml", u.Name, u.File)
	}
	if u.Managed {
		t.Error("whole-file unit must not be Managed")
	}
	if u.Kind != KindTaskfile || u.Mode != WriteModeMerge {
		t.Errorf("whole-file unit Kind/Mode = %q/%v, want taskfile/merge", u.Kind, u.Mode)
	}
	if string(u.Content) != "version: \"3\"\n" {
		t.Errorf("whole-file unit Content = %q", string(u.Content))
	}
}

func TestUnitsOfFileMultiSection(t *testing.T) {
	f := unitFile(".github/workflows/ci.yaml", KindWorkflow, WriteModeOverwriteGuarded,
		"set-version", "5.0.0", "  run: echo hi\n")
	if len(f.Units) != 1 {
		t.Fatalf("precondition: sectioned file should have 1 Unit, got %d", len(f.Units))
	}

	units := unitsOfFile(f)
	if len(units) != 1 {
		t.Fatalf("section projection should yield 1 unit, got %d", len(units))
	}
	u := units[0]
	if u.Name != "set-version" {
		t.Errorf("unit Name = %q, want set-version", u.Name)
	}
	if !u.Managed {
		t.Error("section unit must be Managed")
	}
	if u.File != ".github/workflows/ci.yaml" || u.Kind != KindWorkflow {
		t.Errorf("unit File/Kind = %q/%q", u.File, u.Kind)
	}
	if string(u.Content) != "  run: echo hi\n" {
		t.Errorf("unit Content = %q", string(u.Content))
	}
}

func TestEjectableUnitsFlattensPlan(t *testing.T) {
	plan := []RenderedFile{
		wholeFile("taskfile.yml", KindTaskfile, WriteModeMerge, "version: \"3\"\n"),
		unitFile(".github/workflows/ci.yaml", KindWorkflow, WriteModeOverwriteGuarded, "a", "1", "x\n"),
		unitFile(".github/workflows/ci.yaml", KindWorkflow, WriteModeOverwriteGuarded, "b", "1", "y\n"),
	}
	units := EjectableUnits(plan)
	gotNames := make([]string, 0, len(units))
	for _, u := range units {
		gotNames = append(gotNames, u.Name)
	}
	want := []string{"taskfile.yml", "a", "b"}
	if !reflect.DeepEqual(gotNames, want) {
		t.Errorf("EjectableUnits names = %v, want %v", gotNames, want)
	}
}

func TestUnitsForKind(t *testing.T) {
	plan := []RenderedFile{
		wholeFile("taskfile.yml", KindTaskfile, WriteModeMerge, "t\n"),
		wholeFile(".github/workflows/ci.yaml", KindWorkflow, WriteModeOverwriteGuarded, "w\n"),
		wholeFile(".github/workflows/documentation.yaml", KindWorkflow, WriteModeOverwriteGuarded, "d\n"),
	}
	cases := []struct {
		kind      string
		wantFiles []string
	}{
		{KindTaskfile, []string{"taskfile.yml"}},
		{KindWorkflow, []string{".github/workflows/ci.yaml", ".github/workflows/documentation.yaml"}},
		{KindSonar, []string{}},
	}
	for _, tc := range cases {
		t.Run(tc.kind, func(t *testing.T) {
			units := UnitsForKind(plan, tc.kind)
			got := make([]string, 0, len(units))
			for _, u := range units {
				got = append(got, u.File)
			}
			if !reflect.DeepEqual(got, tc.wantFiles) {
				t.Errorf("UnitsForKind(%q) files = %v, want %v", tc.kind, got, tc.wantFiles)
			}
		})
	}
}

func TestOwnershipSetDeduplicatesInOrder(t *testing.T) {
	plan := []RenderedFile{
		unitFile("taskfile.yml", KindTaskfile, WriteModeMerge, "build-projects", "1", "a\n"),
		unitFile("taskfile.yml", KindTaskfile, WriteModeMerge, "install-charts", "1", "b\n"),
		// Duplicate name in a second (hypothetical) file must collapse.
		unitFile("taskfile.yml", KindTaskfile, WriteModeMerge, "build-projects", "2", "c\n"),
	}
	got := OwnershipSet(plan, KindTaskfile)
	want := []string{"build-projects", "install-charts"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("OwnershipSet = %v, want %v", got, want)
	}
	if names := OwnershipSet(plan, KindWorkflow); names != nil {
		t.Errorf("OwnershipSet(workflow) = %v, want nil", names)
	}
}

func TestOwnershipSetWholeFileFallback(t *testing.T) {
	plan := []RenderedFile{wholeFile("taskfile.yml", KindTaskfile, WriteModeMerge, "t\n")}
	got := OwnershipSet(plan, KindTaskfile)
	want := []string{"taskfile.yml"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("whole-file OwnershipSet = %v, want %v", got, want)
	}
}

func TestSeedUnit(t *testing.T) {
	plan := []RenderedFile{
		unitFile("taskfile.yml", KindTaskfile, WriteModeMerge, "build-projects", "1", "cmd: build\n"),
		wholeFile(".github/workflows/ci.yaml", KindWorkflow, WriteModeOverwriteGuarded, "name: ci\n"),
	}
	cases := []struct {
		name        string
		kind        string
		unit        string
		wantContent string
		wantOK      bool
	}{
		{"managed section body", KindTaskfile, "build-projects", "cmd: build\n", true},
		{"whole-file body", KindWorkflow, ".github/workflows/ci.yaml", "name: ci\n", true},
		{"missing name", KindTaskfile, "nope", "", false},
		{"wrong kind", KindWorkflow, "build-projects", "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := SeedUnit(plan, tc.kind, tc.unit)
			if ok != tc.wantOK {
				t.Fatalf("SeedUnit ok = %v, want %v", ok, tc.wantOK)
			}
			if string(got) != tc.wantContent {
				t.Errorf("SeedUnit content = %q, want %q", string(got), tc.wantContent)
			}
		})
	}
}

func TestWorkflowRegistryAndNames(t *testing.T) {
	ci := wholeFile(".github/workflows/ci.yaml", KindWorkflow, WriteModeOverwriteGuarded, "name: ci\n")
	docs := wholeFile(".github/workflows/documentation.yaml", KindWorkflow, WriteModeOverwriteGuarded, "name: docs\n")
	plan := []RenderedFile{
		wholeFile("taskfile.yml", KindTaskfile, WriteModeMerge, "t\n"),
		ci,
		docs,
	}

	reg := WorkflowRegistry(plan)
	if len(reg) != 2 {
		t.Fatalf("registry size = %d, want 2", len(reg))
	}
	if string(reg["ci.yaml"].Content) != "name: ci\n" {
		t.Errorf("ci.yaml content = %q", string(reg["ci.yaml"].Content))
	}
	if reg["ci.yaml"].Path != ".github/workflows/ci.yaml" {
		t.Errorf("ci.yaml path = %q", reg["ci.yaml"].Path)
	}
	if _, ok := reg["taskfile.yml"]; ok {
		t.Error("registry must not include non-workflow artifacts")
	}

	got := WorkflowNames(plan)
	want := []string{"ci.yaml", "documentation.yaml"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("WorkflowNames = %v, want %v", got, want)
	}
}

// TestEjectCoreOverRenderPlan wires the ownership API to a real RenderPlan on a
// detected repo, proving the taskfile now surfaces per-section ownership (the
// task-name units emitted by the template markers) and that Owned is surfaced
// per unit from an on-disk keep marker.
func TestEjectCoreOverRenderPlan(t *testing.T) {
	root, ctx := buildDetectedRepo(t)
	writeRepoFile(t, root, filepath.Join(".github", "workflows", "ci.yaml"),
		GolemKeepLine+"\nname: ci\n")

	plan, err := RenderPlan(ctx)
	if err != nil {
		t.Fatalf("RenderPlan: %v", err)
	}

	set := OwnershipSet(plan, KindTaskfile)
	if contains(set, "taskfile.yml") {
		t.Errorf("taskfile ownership set = %v, must not include the whole-file path once markers land", set)
	}
	for _, want := range []string{"build-projects", "default"} {
		if !contains(set, want) {
			t.Errorf("taskfile ownership set = %v, want it to contain per-step %q", set, want)
		}
	}

	reg := WorkflowRegistry(plan)
	ci, ok := reg["ci.yaml"]
	if !ok {
		t.Fatal("ci.yaml missing from workflow registry")
	}
	if !ci.Owned {
		t.Error("ci.yaml should be Owned (on-disk keep marker present)")
	}

	units := UnitsForKind(plan, KindWorkflow)
	if len(units) == 0 {
		t.Fatal("no workflow units in plan")
	}
	for _, u := range units {
		if u.File == ".github/workflows/ci.yaml" && !u.Owned {
			t.Error("ci.yaml unit should carry Owned from the on-disk keep marker")
		}
	}
}

func contains(s []string, v string) bool {
	for _, x := range s {
		if x == v {
			return true
		}
	}
	return false
}
