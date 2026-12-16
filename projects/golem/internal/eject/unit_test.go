package eject

import (
	"strings"
	"testing"
)

// ejectUnitSection ejects a single managed-section unit (Name != SourceFile)
// into the default override taskfile under repoRoot.
func ejectUnitSection(t *testing.T, repoRoot, name, seed string) *Result {
	t.Helper()
	res, err := EjectUnit(UnitOptions{
		RepoRoot:   repoRoot,
		Name:       name,
		Seed:       []byte(seed),
		SourceFile: "taskfile.yml",
	})
	if err != nil {
		t.Fatalf("EjectUnit(%s): %v", name, err)
	}
	return res
}

func TestEjectUnit_SectionStates(t *testing.T) {
	const rootWithTask = `version: "3"

vars:
  IMAGE: registry.example.com/app:latest

tasks:
  # Builds every project.
  build-projects: # fan out
    desc: Build all projects
    vars:
      LOCAL_FLAG: "--local"
    cmds:
      - cmd: echo "{{.IMAGE}} {{.LOCAL_FLAG}}"
`
	const overrideWithTask = `version: "3"

tasks:
  build-projects:
    desc: already owned
    cmds:
      - echo owned
`
	cases := []struct {
		name       string
		root       string
		sibling    string
		unitName   string
		seed       string
		wantAction Action
		sibHas     []string
		sibNot     []string
		rootNot    []string
	}{
		{
			name:       "absent seeds default",
			unitName:   "build-images",
			seed:       "desc: Build images\ncmds:\n  - cmd: echo build",
			wantAction: ActionSeeded,
			sibHas:     []string{"build-images:", "gol eject task", "echo build"},
		},
		{
			name:       "root-only migrates verbatim",
			root:       rootWithTask,
			unitName:   "build-projects",
			seed:       "desc: seeded default\ncmds: []",
			wantAction: ActionMigrated,
			sibHas:     []string{"build-projects:", "Builds every project.", "fan out", `LOCAL_FLAG: "--local"`, "{{.IMAGE}}"},
			sibNot:     []string{"seeded default"},
			rootNot:    []string{"build-projects:"},
		},
		{
			name:       "sibling-only is idempotent skip",
			sibling:    overrideWithTask,
			unitName:   "build-projects",
			seed:       "desc: seeded default\ncmds: []",
			wantAction: ActionSkipped,
			sibHas:     []string{"already owned"},
			sibNot:     []string{"seeded default"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if tc.root != "" {
				writeFile(t, dir, "taskfile.yml", tc.root)
			}
			if tc.sibling != "" {
				writeFile(t, dir, DefaultSiblingFile, tc.sibling)
			}

			res := ejectUnitSection(t, dir, tc.unitName, tc.seed)
			if got := res.Tasks[0].Action; got != tc.wantAction {
				t.Fatalf("action = %v, want %v", got, tc.wantAction)
			}

			sibling := readFile(t, dir, DefaultSiblingFile)
			for _, want := range tc.sibHas {
				if !strings.Contains(sibling, want) {
					t.Errorf("override missing %q\n---\n%s", want, sibling)
				}
			}
			for _, notWant := range tc.sibNot {
				if strings.Contains(sibling, notWant) {
					t.Errorf("override should not contain %q\n---\n%s", notWant, sibling)
				}
			}

			root := readFile(t, dir, "taskfile.yml")
			for _, notWant := range tc.rootNot {
				if strings.Contains(root, notWant) {
					t.Errorf("root should not contain %q\n---\n%s", notWant, root)
				}
			}
			// The managed include is always wired with flatten: true.
			if !strings.Contains(root, DefaultIncludeKey+":") ||
				!strings.Contains(root, DefaultSiblingFile) ||
				!strings.Contains(root, "flatten: true") {
				t.Errorf("managed include not wired:\n%s", root)
			}
		})
	}
}

func TestEjectUnit_MigratePreservesGlobalsAndIncludes(t *testing.T) {
	const root = `version: "3"

includes:
  frontend:
    taskfile: frontend/Taskfile.yml

vars:
  IMAGE: registry.example.com/app:latest

tasks:
  default:
    cmds:
      - task: build-projects

  build-projects:
    desc: Build all projects
    cmds:
      - cmd: echo "{{.IMAGE}}"
`
	dir := t.TempDir()
	writeFile(t, dir, "taskfile.yml", root)

	ejectUnitSection(t, dir, "build-projects", "desc: seed\ncmds: []")

	got := readFile(t, dir, "taskfile.yml")
	// Global vars, the pre-existing include, and the user helper stay in root so
	// flattened override tasks still resolve them; the pre-existing include is
	// never disturbed.
	for _, want := range []string{"IMAGE:", "frontend:", "frontend/Taskfile.yml", "default:"} {
		if !strings.Contains(got, want) {
			t.Errorf("root missing %q after migration\n---\n%s", want, got)
		}
	}
	if strings.Contains(got, "build-projects:") {
		t.Errorf("migrated task still in root:\n%s", got)
	}
}

func TestEjectUnit_Idempotent(t *testing.T) {
	const root = `version: "3"

tasks:
  build-projects:
    desc: Build all projects
    cmds:
      - echo build
`
	dir := t.TempDir()
	writeFile(t, dir, "taskfile.yml", root)

	first := ejectUnitSection(t, dir, "build-projects", "desc: seed\ncmds: []")
	if !first.IncludeAdded {
		t.Fatal("first eject should wire the include")
	}
	rootA := readFile(t, dir, "taskfile.yml")
	sibA := readFile(t, dir, DefaultSiblingFile)

	second := ejectUnitSection(t, dir, "build-projects", "desc: seed\ncmds: []")
	if second.IncludeAdded {
		t.Error("second eject must not re-wire the include")
	}
	if got := second.Tasks[0].Action; got != ActionSkipped {
		t.Errorf("second action = %v, want skipped", got)
	}
	if rootB := readFile(t, dir, "taskfile.yml"); rootB != rootA {
		t.Errorf("root changed on re-eject:\n--- first ---\n%s\n--- second ---\n%s", rootA, rootB)
	}
	if sibB := readFile(t, dir, DefaultSiblingFile); sibB != sibA {
		t.Errorf("override changed on re-eject:\n--- first ---\n%s\n--- second ---\n%s", sibA, sibB)
	}
}

func TestEjectUnit_WholeFileFansOut(t *testing.T) {
	// A whole-file unit (Name == SourceFile) ejects every task in the rendered
	// taskfile: tasks already in root migrate verbatim, absent ones are seeded.
	const root = `version: "3"

tasks:
  build-projects: # customized
    desc: Build all projects
    cmds:
      - echo custom
`
	const rendered = `version: "3"

tasks:
  build-projects:
    desc: Build all projects
    cmds:
      - echo default
  generate-sbom:
    desc: Generate SBOM
    cmds:
      - echo sbom
`
	dir := t.TempDir()
	writeFile(t, dir, "taskfile.yml", root)

	res, err := EjectUnit(UnitOptions{
		RepoRoot:   dir,
		Name:       "taskfile.yml",
		Seed:       []byte(rendered),
		SourceFile: "taskfile.yml",
	})
	if err != nil {
		t.Fatalf("EjectUnit whole-file: %v", err)
	}
	if len(res.Tasks) != 2 {
		t.Fatalf("got %d tasks, want 2", len(res.Tasks))
	}
	actions := map[string]Action{}
	for _, tr := range res.Tasks {
		actions[tr.TaskName] = tr.Action
	}
	if actions["build-projects"] != ActionMigrated {
		t.Errorf("build-projects action = %v, want migrated", actions["build-projects"])
	}
	if actions["generate-sbom"] != ActionSeeded {
		t.Errorf("generate-sbom action = %v, want seeded", actions["generate-sbom"])
	}

	sibling := readFile(t, dir, DefaultSiblingFile)
	for _, want := range []string{"build-projects:", "customized", "echo custom", "generate-sbom:", "echo sbom"} {
		if !strings.Contains(sibling, want) {
			t.Errorf("override missing %q\n---\n%s", want, sibling)
		}
	}
	if strings.Contains(sibling, "echo default") {
		t.Error("migrated build-projects must keep its customized body, not the rendered default")
	}
	rootOut := readFile(t, dir, "taskfile.yml")
	if strings.Contains(rootOut, "build-projects:") {
		t.Errorf("migrated task still in root:\n%s", rootOut)
	}
}

func TestEjectUnit_SeedsSkeletonRootWhenAbsent(t *testing.T) {
	dir := t.TempDir() // no taskfile at all

	res := ejectUnitSection(t, dir, "build-images", "desc: Build images\ncmds:\n  - cmd: echo build")
	if res.Tasks[0].Action != ActionSeeded {
		t.Fatalf("action = %v, want seeded", res.Tasks[0].Action)
	}
	if !fileExists(t, dir, "taskfile.yml") {
		t.Fatal("root taskfile.yml was not created")
	}
	root := readFile(t, dir, "taskfile.yml")
	if !strings.Contains(root, DefaultIncludeKey+":") {
		t.Errorf("skeleton root missing managed include:\n%s", root)
	}
}
