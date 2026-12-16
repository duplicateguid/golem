package eject

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/duplicateguid/golem/projects/golem/internal/ejectresolver"
	"github.com/duplicateguid/golem/projects/golem/internal/generators"
)

// This file is the regression guard: `golem:generated` markers must never
// travel with a unit into the user-owned sibling.
//
// `golem:generated` means "golem manages this; your edits will be
// overwritten". golem-tasks.yaml is the one artifact whose entire purpose is to
// be user-owned, so a marker there is a false ownership signal: a user who
// ejected a task precisely in order to customize it is told not to touch it.
//
// The defect only ever affected the MIGRATE path. Ejecting a task the root
// taskfile already manages moves the YAML node verbatim (so comments and
// task-local vars ride along), and the section markers are comments on that
// node. The SEED and --force RE-SEED paths build the body from the rendered
// seed, which never carried markers — which is why the eject-task-seeded golden
// disagreed with the two migrate goldens.

// markerSubstrings are the tokens that must not appear anywhere in the sibling.
var markerSubstrings = []string{"golem:generated", "golem:generated-end"}

// hasMarkerLine reports whether content has a whole comment line that is the
// managed-section marker with the given keyword and section name. Matching whole
// lines matters: a bare substring test for section "clean-project" also matches
// the sibling section "clean-projects".
func hasMarkerLine(content, keyword, section string) bool {
	want := "# " + keyword + " " + section
	for _, line := range strings.Split(content, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == want || strings.HasPrefix(trimmed, want+" ") {
			return true
		}
	}
	return false
}

// assertNoMarkers fails when content carries any managed-section marker.
func assertNoMarkers(t *testing.T, label, content string) {
	t.Helper()
	for _, marker := range markerSubstrings {
		if strings.Contains(content, marker) {
			t.Errorf("%s contains %q — the ejected sibling is user-owned and must carry no ownership markers:\n%s",
				label, marker, content)
		}
	}
}

// forceEjectTask ejects one taskfile unit with --force --yes, the destructive
// re-seed path, through the same render-plan seam `gol eject task` uses.
func forceEjectTask(t *testing.T, root, name string) *Result {
	t.Helper()
	ctx := generators.NewWizardContext(root)
	ctx.MajorVersion = generators.ParseMajorVersion(durabilityVersion)
	plan, err := generators.RenderPlan(ctx)
	if err != nil {
		t.Fatalf("RenderPlan: %v", err)
	}
	seed, ok := generators.SeedUnit(plan, generators.KindTaskfile, name)
	if !ok {
		t.Fatalf("unit %q not found in render plan", name)
	}
	res, err := EjectUnit(UnitOptions{
		RepoRoot:   root,
		Name:       name,
		Seed:       seed,
		SourceFile: "taskfile.yml",
		Force:      true,
		AssumeYes:  true,
	})
	if err != nil {
		t.Fatalf("EjectUnit(%s, force): %v", name, err)
	}
	return res
}

// TestEjectTaskStripsGeneratedMarkersFromSibling is the primary assertion:
// whichever path eject takes, the sibling it writes carries no marker.
func TestEjectTaskStripsGeneratedMarkersFromSibling(t *testing.T) {
	tests := []struct {
		name string
		// generate renders the root taskfile first, which is what makes the
		// eject a MIGRATE (node moved verbatim) rather than a SEED.
		generate bool
		task     string
	}{
		{name: "migrated build task", generate: true, task: "build-api"},
		{name: "migrated utility task", generate: true, task: "clean-project"},
		{name: "seeded build task", generate: false, task: "build-api"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := buildEjectRepo(t, "api")
			if tt.generate {
				generateTaskfile(t, root)
			}
			ejectTask(t, root, tt.task)

			assertNoMarkers(t, DefaultSiblingFile, readFile(t, root, DefaultSiblingFile))
		})
	}
}

// TestEjectTaskLeavesRootMarkersIntact is the regression that would actually
// matter: stripping markers from the ejected unit must not disturb the managed
// sections that stay behind in the root taskfile.
func TestEjectTaskLeavesRootMarkersIntact(t *testing.T) {
	root := buildEjectRepo(t, "api")
	generateTaskfile(t, root)

	before := readFile(t, root, "taskfile.yml")
	remaining := []string{"default", "build-projects", "clean-projects"}
	for _, name := range remaining {
		if !hasMarkerLine(before, "golem:generated", name) {
			t.Fatalf("precondition: generated taskfile has no begin marker for %q:\n%s", name, before)
		}
	}

	ejectTask(t, root, "clean-project")

	after := readFile(t, root, "taskfile.yml")
	for _, name := range remaining {
		if !hasMarkerLine(after, "golem:generated", name) {
			t.Errorf("root taskfile lost the begin marker for %q after eject:\n%s", name, after)
		}
		if !hasMarkerLine(after, "golem:generated-end", name) {
			t.Errorf("root taskfile lost the end marker for %q after eject:\n%s", name, after)
		}
	}
	if hasMarkerLine(after, "golem:generated", "clean-project") {
		t.Errorf("root taskfile still carries the ejected task's begin marker:\n%s", after)
	}
	if hasMarkerLine(after, "golem:generated-end", "clean-project") {
		t.Errorf("root taskfile still carries the ejected task's end marker:\n%s", after)
	}
}

// TestEjectTaskResolvesThroughIncludeGraph proves stripping the marker comments
// did not damage the moved node: the task must still parse and still resolve
// through the root taskfile's flatten `includes:` graph, which is what a real
// `task <name>` invocation walks.
func TestEjectTaskResolvesThroughIncludeGraph(t *testing.T) {
	tests := []struct {
		name     string
		generate bool
		task     string
	}{
		{name: "migrated task", generate: true, task: "build-api"},
		{name: "seeded task", generate: false, task: "build-api"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := buildEjectRepo(t, "api")
			if tt.generate {
				generateTaskfile(t, root)
			}
			ejectTask(t, root, tt.task)

			if !ejectresolver.IncludedTaskNames(root)[tt.task] {
				t.Fatalf("%q does not resolve through the includes graph after eject; sibling:\n%s\nroot:\n%s",
					tt.task, readFile(t, root, DefaultSiblingFile), readFile(t, root, "taskfile.yml"))
			}
		})
	}
}

// TestEjectTaskPreservesNonMarkerComments pins AC1's "byte-identical apart from
// the removed marker comments": the descriptive banner golem renders alongside
// the marker is ordinary documentation and must survive.
func TestEjectTaskPreservesNonMarkerComments(t *testing.T) {
	root := buildEjectRepo(t, "api")
	generateTaskfile(t, root)

	rootBefore := readFile(t, root, "taskfile.yml")
	const banner = "# Managed by golem — builds with `gol build go`. Customize if needed."
	if !strings.Contains(rootBefore, banner) {
		t.Fatalf("precondition: generated taskfile does not carry the build banner:\n%s", rootBefore)
	}

	ejectTask(t, root, "build-api")

	sibling := readFile(t, root, DefaultSiblingFile)
	if !strings.Contains(sibling, banner) {
		t.Errorf("eject dropped a non-marker comment from the migrated task:\n%s", sibling)
	}
}

// taskBlock returns the lines of the named task's block from a taskfile: the
// lines from `  <name>:` up to (not including) the next equally-indented key.
// Blank lines are dropped so the two files' entry spacing does not confuse the
// comparison.
func taskBlock(t *testing.T, content, name string) []string {
	t.Helper()
	var block []string
	inBlock := false
	for _, line := range strings.Split(content, "\n") {
		switch {
		case line == "  "+name+":":
			inBlock = true
		case inBlock && line != "" && !strings.HasPrefix(line, "   ") && !strings.HasPrefix(line, "    "):
			inBlock = false
		}
		if inBlock && strings.TrimSpace(line) != "" {
			block = append(block, line)
		}
	}
	return block
}

// TestEjectTaskBodyIsIdenticalApartFromMarkers is the exact AC1 assertion: the
// migrated task's block in the sibling equals its block in the generated root
// taskfile once the marker lines are removed from the latter. Nothing else about
// the node — values, comments, task-local vars, indentation — may differ.
func TestEjectTaskBodyIsIdenticalApartFromMarkers(t *testing.T) {
	tests := []struct{ name, task string }{
		{name: "build task", task: "build-api"},
		{name: "utility task", task: "clean-project"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := buildEjectRepo(t, "api")
			generateTaskfile(t, root)

			var want []string
			for _, line := range taskBlock(t, readFile(t, root, "taskfile.yml"), tt.task) {
				if strings.Contains(line, markerKeyword) {
					continue
				}
				want = append(want, line)
			}
			if len(want) == 0 {
				t.Fatalf("precondition: %q has no block in the generated taskfile", tt.task)
			}

			ejectTask(t, root, tt.task)
			got := taskBlock(t, readFile(t, root, DefaultSiblingFile), tt.task)

			if strings.Join(got, "\n") != strings.Join(want, "\n") {
				t.Errorf("ejected %q body differs beyond the removed markers:\nwant:\n%s\ngot:\n%s",
					tt.task, strings.Join(want, "\n"), strings.Join(got, "\n"))
			}
		})
	}
}

// TestEjectTaskMarkerStrippingIsIdempotent pins AC5: with markers stripped, a
// re-eject and a --force re-eject both stay clean, and neither reintroduces a
// marker into the sibling.
func TestEjectTaskMarkerStrippingIsIdempotent(t *testing.T) {
	tests := []struct {
		name  string
		force bool
	}{
		{name: "plain re-eject", force: false},
		{name: "force re-eject", force: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := buildEjectRepo(t, "api")
			generateTaskfile(t, root)
			ejectTask(t, root, "build-api")

			first := readFile(t, root, DefaultSiblingFile)
			assertNoMarkers(t, "first eject", first)

			if tt.force {
				forceEjectTask(t, root, "build-api")
			} else {
				ejectTask(t, root, "build-api")
			}

			second := readFile(t, root, DefaultSiblingFile)
			assertNoMarkers(t, "second eject", second)
			if !tt.force && first != second {
				t.Errorf("re-eject was not a no-op:\nfirst:\n%s\nsecond:\n%s", first, second)
			}
		})
	}
}

// siblingPathFor is a small readability helper for tests that need the absolute
// sibling path rather than its contents.
func siblingPathFor(root string) string {
	return filepath.Join(root, DefaultSiblingFile)
}

// TestEjectedSiblingIsReadable guards the trivial-but-load-bearing property that
// the sibling exists on disk after an eject, so the marker assertions above are
// never vacuously true against a missing file.
func TestEjectedSiblingIsReadable(t *testing.T) {
	root := buildEjectRepo(t, "api")
	generateTaskfile(t, root)
	ejectTask(t, root, "build-api")

	if _, err := os.Stat(siblingPathFor(root)); err != nil {
		t.Fatalf("sibling missing after eject: %v", err)
	}
}

// TestDropMarkerLines pins the line-level surgery: marker lines go, every other
// line stays, in order.
func TestDropMarkerLines(t *testing.T) {
	tests := []struct {
		name    string
		comment string
		want    string
	}{
		{name: "empty", comment: "", want: ""},
		{name: "no markers", comment: "# just a note", want: "# just a note"},
		{
			name:    "marker only",
			comment: "# golem:generated build-api 5",
			want:    "",
		},
		{
			name:    "end marker only",
			comment: "# golem:generated-end build-api",
			want:    "",
		},
		{
			name:    "marker above a banner",
			comment: "# golem:generated build-api 5\n# Managed by golem — customize if needed.",
			want:    "# Managed by golem — customize if needed.",
		},
		{
			name:    "marker below a banner",
			comment: "# Managed by golem — customize if needed.\n# golem:generated-end build-api",
			want:    "# Managed by golem — customize if needed.",
		},
		{
			name:    "marker between comments",
			comment: "# above\n# golem:generated build-api 5\n# below",
			want:    "# above\n# below",
		},
		{
			name:    "leading blank line is preserved",
			comment: "\n# golem:generated build-api 5\n# banner",
			want:    "\n# banner",
		},
		{
			name:    "indented marker",
			comment: "    # golem:generated build-api 5\n    # banner",
			want:    "    # banner",
		},
		{
			name:    "prose mentioning the keyword survives",
			comment: "# the golem:generated markers live in taskfile.yml",
			want:    "# the golem:generated markers live in taskfile.yml",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := dropMarkerLines(tt.comment); got != tt.want {
				t.Errorf("dropMarkerLines(%q) = %q, want %q", tt.comment, got, tt.want)
			}
		})
	}
}

// TestStripGeneratedMarkersRecursesAndTolleratesNil asserts the walk reaches
// every comment slot in a subtree and that a nil node is a no-op rather than a
// panic.
func TestStripGeneratedMarkersRecursesAndToleratesNil(t *testing.T) {
	stripGeneratedMarkers(nil)

	doc, err := parseTaskfileBytes([]byte(`tasks:
  build-api:
    # golem:generated build-api 5
    # banner
    desc: build # golem:generated-end build-api
    cmds:
      - cmd: echo hi
        # golem:generated-end build-api
`), "golem-tasks.yaml")
	if err != nil {
		t.Fatalf("parsing fixture: %v", err)
	}

	stripGeneratedMarkers(doc.root)

	out, err := doc.encode()
	if err != nil {
		t.Fatalf("encoding: %v", err)
	}
	if strings.Contains(string(out), markerKeyword) {
		t.Errorf("stripGeneratedMarkers left a marker behind:\n%s", out)
	}
	if !strings.Contains(string(out), "# banner") {
		t.Errorf("stripGeneratedMarkers dropped a non-marker comment:\n%s", out)
	}
}

// TestStripEjectedTaskMarkersMissingKey asserts the entry-scoped helper is a
// no-op for a task the mapping does not define, so an eject that wrote nothing
// cannot panic on the way out.
func TestStripEjectedTaskMarkersMissingKey(t *testing.T) {
	doc, err := parseTaskfileBytes([]byte("tasks:\n  build-api:\n    desc: build\n"), "golem-tasks.yaml")
	if err != nil {
		t.Fatalf("parsing fixture: %v", err)
	}
	tasks := doc.tasksNode()

	stripEjectedTaskMarkers(tasks, "no-such-task")
	stripEjectedTaskMarkers(nil, "build-api")
}

// TestMappingEntry pins the key+value lookup the marker strip depends on.
func TestMappingEntry(t *testing.T) {
	doc, err := parseTaskfileBytes([]byte("tasks:\n  build-api:\n    desc: build\n"), "golem-tasks.yaml")
	if err != nil {
		t.Fatalf("parsing fixture: %v", err)
	}
	tasks := doc.tasksNode()

	tests := []struct {
		name    string
		mapping *yaml.Node
		key     string
		wantHit bool
	}{
		{name: "present", mapping: tasks, key: "build-api", wantHit: true},
		{name: "absent", mapping: tasks, key: "build-worker", wantHit: false},
		{name: "nil mapping", mapping: nil, key: "build-api", wantHit: false},
		{name: "not a mapping", mapping: &yaml.Node{Kind: yaml.ScalarNode}, key: "build-api", wantHit: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			keyNode, valNode := mappingEntry(tt.mapping, tt.key)
			if gotHit := keyNode != nil && valNode != nil; gotHit != tt.wantHit {
				t.Fatalf("mappingEntry(%q) hit = %v, want %v", tt.key, gotHit, tt.wantHit)
			}
			if tt.wantHit && keyNode.Value != tt.key {
				t.Errorf("mappingEntry returned key %q, want %q", keyNode.Value, tt.key)
			}
		})
	}
}
