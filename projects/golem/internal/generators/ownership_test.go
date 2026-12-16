package generators

import (
	"os"
	"path/filepath"
	"testing"
)

// writeOwnershipFile writes rel (a repo-relative path) under root, creating
// parent directories. Every write lands inside the caller's t.TempDir().
func writeOwnershipFile(t *testing.T, root, rel, content string) {
	t.Helper()
	abs := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		t.Fatalf("mkdir for %s: %v", rel, err)
	}
	if err := os.WriteFile(abs, []byte(content), 0o644); err != nil {
		t.Fatalf("writing %s: %v", rel, err)
	}
}

// ejectedRepo builds a repo whose root taskfile defines build-worker and
// flatten-includes a managed sibling that owns build-api — the exact on-disk
// shape `gol eject task build-api` leaves behind.
func ejectedRepo(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	writeOwnershipFile(t, root, "taskfile.yml", `version: "3"

includes:
  golem-tasks: {taskfile: golem-tasks.yaml, flatten: true}

tasks:
  build-worker:
    # golem:generated build-worker 5
    cmds:
      - echo worker
    # golem:generated-end build-worker
`)
	writeOwnershipFile(t, root, "golem-tasks.yaml", `version: "3"

tasks:
  build-api:
    cmds:
      - echo api
`)
	return root
}

// TestIsOwnedWholeFile covers the file-level branch of the predicate: the
// golem:keep marker, which is what `eject workflow` writes.
func TestIsOwnedWholeFile(t *testing.T) {
	root := t.TempDir()
	writeOwnershipFile(t, root, "owned.yaml", GolemKeepLine+"\nname: x\n")
	writeOwnershipFile(t, root, "unowned.yaml", "name: x\n")

	cases := []struct {
		name string
		path string
		want bool
	}{
		{name: "keep marker present", path: "owned.yaml", want: true},
		{name: "no keep marker", path: "unowned.yaml", want: false},
		{name: "missing file", path: "nope.yaml", want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := IsOwned(OwnershipTarget{Root: root, Path: tc.path, Kind: KindWorkflow})
			if got != tc.want {
				t.Errorf("IsOwned(%s) = %v, want %v", tc.path, got, tc.want)
			}
		})
	}
}

// TestIsOwnedUnit covers the unit-level branch: a taskfile unit is owned when it
// is reachable through the root taskfile's include graph, which is how an
// ejected task is represented on disk.
func TestIsOwnedUnit(t *testing.T) {
	root := ejectedRepo(t)

	keptRoot := t.TempDir()
	writeOwnershipFile(t, keptRoot, "taskfile.yml", GolemKeepLine+"\nversion: \"3\"\n\ntasks:\n  build-api:\n    cmds:\n      - echo api\n")

	nonFlattenRoot := t.TempDir()
	writeOwnershipFile(t, nonFlattenRoot, "taskfile.yml", `version: "3"

includes:
  extras: {taskfile: extra-tasks.yaml}

tasks: {}
`)
	writeOwnershipFile(t, nonFlattenRoot, "extra-tasks.yaml", "version: \"3\"\n\ntasks:\n  build-api:\n    cmds:\n      - echo api\n")

	cases := []struct {
		name string
		root string
		kind string
		unit string
		want bool
	}{
		{name: "ejected task is owned by the flatten include", root: root, kind: KindTaskfile, unit: "build-api", want: true},
		{name: "task still in the root is not owned", root: root, kind: KindTaskfile, unit: "build-worker", want: false},
		{name: "unknown task is not owned", root: root, kind: KindTaskfile, unit: "build-ghost", want: false},
		{name: "kept file owns every unit inside it", root: keptRoot, kind: KindTaskfile, unit: "anything", want: true},
		{name: "namespaced include does not own the bare name", root: nonFlattenRoot, kind: KindTaskfile, unit: "build-api", want: false},
		{name: "kind without unit evidence is never unit-owned", root: root, kind: KindWorkflow, unit: "build-api", want: false},
		{name: "empty kind is never unit-owned", root: root, kind: "", unit: "build-api", want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := IsOwned(OwnershipTarget{Root: tc.root, Path: "taskfile.yml", Kind: tc.kind, Unit: tc.unit})
			if got != tc.want {
				t.Errorf("IsOwned(unit=%s, kind=%s) = %v, want %v", tc.unit, tc.kind, got, tc.want)
			}
		})
	}
}

// TestOwnedUnits asserts the set-shaped form of the predicate agrees with
// IsOwned and yields nothing for kinds with no unit-level evidence.
func TestOwnedUnits(t *testing.T) {
	root := ejectedRepo(t)

	cases := []struct {
		name      string
		kind      string
		wantUnits []string
		wantEmpty bool
	}{
		{name: "taskfile resolves included tasks", kind: KindTaskfile, wantUnits: []string{"build-api"}},
		{name: "workflow has no unit evidence", kind: KindWorkflow, wantEmpty: true},
		{name: "unknown kind has no unit evidence", kind: "made-up", wantEmpty: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := OwnedUnits(root, "taskfile.yml", tc.kind)
			if tc.wantEmpty {
				if len(got) != 0 {
					t.Fatalf("OwnedUnits(%s) = %v, want empty", tc.kind, got)
				}
				return
			}
			for _, unit := range tc.wantUnits {
				if !got[unit] {
					t.Errorf("OwnedUnits(%s) missing %q (got %v)", tc.kind, unit, got)
				}
				if !IsOwned(OwnershipTarget{Root: root, Path: "taskfile.yml", Kind: tc.kind, Unit: unit}) {
					t.Errorf("IsOwned disagrees with OwnedUnits for %q", unit)
				}
			}
			if got["build-worker"] {
				t.Errorf("OwnedUnits(%s) wrongly claims a root-defined task", tc.kind)
			}
		})
	}
}

// TestRenderPlanResolvesUnitOwnership proves the render plan separates the two
// questions: the ejected task is absent from the rendered Content (so it can
// never be re-seeded) yet still present in Units flagged Owned (so eject can
// resolve it and report a clean no-op).
func TestRenderPlanResolvesUnitOwnership(t *testing.T) {
	root := ejectedRepo(t)
	for _, p := range []string{"api", "worker"} {
		writeOwnershipFile(t, root, filepath.ToSlash(filepath.Join("projects", p, "go.mod")), "module "+p+"\n\ngo 1.24\n")
	}

	ctx := NewWizardContext(root)
	ctx.MajorVersion = "5"
	plan, err := RenderPlan(ctx)
	if err != nil {
		t.Fatalf("RenderPlan: %v", err)
	}

	var taskfile *RenderedFile
	for i := range plan {
		if plan[i].Path == "taskfile.yml" {
			taskfile = &plan[i]
			break
		}
	}
	if taskfile == nil {
		t.Fatal("taskfile.yml missing from render plan")
	}

	if taskfile.Owned {
		t.Error("taskfile.yml is whole-file owned; only the ejected unit should be owned")
	}
	inContent := sectionContentByName(ParseManagedSections(string(taskfile.Content), MarkerStyleHash))
	if _, ok := inContent["build-api"]; ok {
		t.Error("ejected task build-api was re-rendered into taskfile.yml content")
	}
	if _, ok := inContent["build-worker"]; !ok {
		t.Error("build-worker missing from the rendered taskfile content")
	}

	units := make(map[string]RenderedUnit, len(taskfile.Units))
	for _, u := range taskfile.Units {
		units[u.Name] = u
	}
	ejected, ok := units["build-api"]
	if !ok {
		t.Fatal("ejected task build-api missing from the plan's unit set; eject could not resolve it")
	}
	if !ejected.Owned {
		t.Error("ejected task build-api is not flagged Owned")
	}
	if len(ejected.Content) == 0 {
		t.Error("ejected task build-api has no seed body")
	}
	if kept, ok := units["build-worker"]; !ok || kept.Owned {
		t.Errorf("build-worker unit = %+v, want present and not owned", kept)
	}
}
