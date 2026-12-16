//go:build golden && linux

package golden

import (
	"path/filepath"
	"strings"
	"testing"
)

// ejectGoldenCase is one `gol eject` scope/target pair. The cases are kept
// strictly eject-scoped — none of them runs `update workspace` afterwards —
// because eject and update do not yet agree on unit-level ownership.
type ejectGoldenCase struct {
	name string
	// fixture is the repo scaffolded before ejecting.
	fixture repoFixture
	// generateFirst runs `gol generate all` before the eject, which is what
	// distinguishes the "move an existing unit" path from the "seed" path.
	generateFirst bool
	// args is the eject invocation.
	args []string
	// wantOutput lists substrings the eject run must print.
	wantOutput []string
	// goldenDir is the testdata directory holding the expected files.
	goldenDir string
	// checkFiles are the paths compared against goldenDir.
	checkFiles []string
	// wantIdempotent re-runs the same eject and requires no further change.
	wantIdempotent bool
	// markerFreeFiles are files that must contain no `golem:generated` marker
	// after the eject, because they are user-owned.
	markerFreeFiles []string
}

var ejectGoldenCases = []ejectGoldenCase{
	{
		// Contract: ejecting a task that the root taskfile already manages MOVES
		// it verbatim — the unit leaves taskfile.yml, lands in golem-tasks.yaml
		// and the include is wired into the root taskfile. The node moves with
		// its comments and task-local vars, but its `golem:generated` ownership
		// markers are stripped on the way in: the sibling is user-owned, so a
		// marker there would tell the user their edits get overwritten, which is
		// the opposite of what eject just promised. The markers that stay
		// behind in taskfile.yml are unaffected.
		name:          "task moved out of a generated taskfile",
		fixture:       goFixture(),
		generateFirst: true,
		args:          []string{"eject", "task", "build-api", "--yes"},
		wantOutput: []string{
			"Ejected build-api → golem-tasks.yaml",
			"build-api  moved",
			`include "golem-tasks.yaml" wired into the root taskfile`,
		},
		goldenDir:       "eject-task-moved",
		checkFiles:      []string{"golem-tasks.yaml", "taskfile.yml"},
		wantIdempotent:  true,
		markerFreeFiles: []string{"golem-tasks.yaml"},
	},
	{
		// Contract: ejecting a task into a repo with no taskfile SEEDS it —
		// golem-tasks.yaml is created and a minimal root taskfile is written
		// that carries nothing but the include.
		name:    "task seeded into a repo with no taskfile",
		fixture: goFixture(),
		args:    []string{"eject", "task", "build-api", "--yes"},
		wantOutput: []string{
			"build-api  seeded",
		},
		goldenDir:       "eject-task-seeded",
		checkFiles:      []string{"golem-tasks.yaml", "taskfile.yml"},
		wantIdempotent:  true,
		markerFreeFiles: []string{"golem-tasks.yaml"},
	},
	{
		// Contract: ejecting a whole-file workflow writes it with a golem:keep
		// marker, which is what makes the ownership durable for file-scoped
		// artifacts.
		name:    "documentation workflow ejected with a keep marker",
		fixture: goFixture(),
		args:    []string{"eject", "workflow", "documentation.yaml", "--yes"},
		wantOutput: []string{
			`Ejected workflow "documentation.yaml"`,
			"golem:keep marker added",
		},
		goldenDir:      "eject-workflow-documentation",
		checkFiles:     []string{".github/workflows/documentation.yaml"},
		wantIdempotent: true,
	},
	{
		// Contract: the same holds for the thin CI workflow, which is the other
		// ejectable whole-file target.
		name:    "ci workflow ejected with a keep marker",
		fixture: goFixture(),
		args:    []string{"eject", "workflow", "ci.yaml", "--yes"},
		wantOutput: []string{
			`Ejected workflow "ci.yaml"`,
		},
		goldenDir:      "eject-workflow-ci",
		checkFiles:     []string{".github/workflows/ci.yaml"},
		wantIdempotent: true,
	},
	{
		// Contract: a utility task ejects the same way as a build task, and its
		// siblings stay in the root taskfile.
		name:          "utility task moved out of a generated taskfile",
		fixture:       goFixture(),
		generateFirst: true,
		args:          []string{"eject", "task", "clean-project", "--yes"},
		wantOutput: []string{
			"clean-project  moved",
		},
		goldenDir:       "eject-task-clean-project",
		checkFiles:      []string{"golem-tasks.yaml", "taskfile.yml"},
		wantIdempotent:  true,
		markerFreeFiles: []string{"golem-tasks.yaml"},
	},
}

// TestEjectScopesGolden covers every eject scope and target the command exposes
// beyond `eject ci`, which TestEjectCIGolden already locks in.
func TestEjectScopesGolden(t *testing.T) {
	t.Parallel()
	for _, tc := range ejectGoldenCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			runEjectGoldenCase(t, tc)
		})
	}
}

func runEjectGoldenCase(t *testing.T, tc ejectGoldenCase) {
	t.Helper()
	dir := tc.fixture.scaffold(t)
	if tc.generateFirst {
		if out, code := runGolemWithExit(t, dir, "generate", "all"); code != 0 {
			t.Fatalf("gol generate all exited with %d:\n%s", code, out)
		}
	}
	out, code := runGolemWithExit(t, dir, tc.args...)
	if code != 0 {
		t.Fatalf("gol %v exited with %d:\n%s", tc.args, code, out)
	}
	assertOutputContains(t, out, tc.wantOutput)
	compareGoldenFiles(t, dir, tc.goldenDir, tc.checkFiles)
	assertNoGeneratedMarkers(t, dir, tc.markerFreeFiles)

	if tc.wantIdempotent {
		assertEjectIdempotent(t, dir, tc)
	}
}

// assertNoGeneratedMarkers fails when any of the named files carries a
// `golem:generated` marker. It backs the goldens rather than replacing them:
// the goldens pin the exact bytes, and this pins the *reason* those bytes are
// right, so a future re-baseline cannot quietly reintroduce a marker into a
// user-owned file.
func assertNoGeneratedMarkers(t *testing.T, dir string, files []string) {
	t.Helper()
	for _, file := range files {
		content := string(readFileBytes(t, filepath.Join(dir, file)))
		if strings.Contains(content, "golem:generated") {
			t.Errorf("%s carries a golem:generated marker; it is user-owned and must not "+
				"claim golem manages it:\n%s", file, content)
		}
	}
}

// assertEjectIdempotent re-runs the same eject and requires a byte-identical
// tree: a second eject must never duplicate a unit or re-seed a file.
func assertEjectIdempotent(t *testing.T, dir string, tc ejectGoldenCase) {
	t.Helper()
	before := snapshotTree(t, dir)
	out, code := runGolemWithExit(t, dir, tc.args...)
	if code != 0 {
		t.Fatalf("second gol %v exited with %d:\n%s", tc.args, code, out)
	}
	assertTreeEqual(t, "first-eject", before, snapshotTree(t, dir))
}

// ejectListingCases assert the discovery half of the command: invoked without a
// target, each scope prints the targets it can eject.
var ejectListingCases = []struct {
	name       string
	args       []string
	wantOutput []string
}{
	{
		name: "task scope lists ejectable steps",
		args: []string{"eject", "task"},
		wantOutput: []string{
			"Ejectable task steps:",
			"build-api",
			"clean-projects",
		},
	},
	{
		name: "workflow scope lists ejectable workflows",
		args: []string{"eject", "workflow"},
		wantOutput: []string{
			"Ejectable workflows:",
			"ci.yaml",
			"documentation.yaml",
		},
	},
}

// TestEjectListsTargets locks in the "what can I eject?" affordance for both
// unit-scoped and file-scoped targets.
func TestEjectListsTargets(t *testing.T) {
	t.Parallel()
	for _, tc := range ejectListingCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := goFixture().scaffold(t)
			out, code := runGolemWithExit(t, dir, tc.args...)
			if code != 0 {
				t.Fatalf("gol %v exited with %d:\n%s", tc.args, code, out)
			}
			assertOutputContains(t, out, tc.wantOutput)
		})
	}
}

// ejectUnknownTargetCases assert that an unrecognised target fails loudly and
// tells the user what is available, rather than silently writing nothing.
var ejectUnknownTargetCases = []struct {
	name       string
	args       []string
	wantOutput []string
}{
	{
		name: "unknown task step",
		args: []string{"eject", "task", "no-such-step", "--yes"},
		// Lowercase: that is what the code emits. The capitalised form this
		// previously expected existed only because the error renderer
		// title-cased the first word of every message.
		wantOutput: []string{`unknown task step "no-such-step"`, "available:"},
	},
	{
		name:       "unknown workflow",
		args:       []string{"eject", "workflow", "no-such.yaml", "--yes"},
		wantOutput: []string{`no-such.yaml`, "available:"},
	},
}

func TestEjectUnknownTargetFails(t *testing.T) {
	t.Parallel()
	for _, tc := range ejectUnknownTargetCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := goFixture().scaffold(t)
			before := snapshotTree(t, dir)
			out, code := runGolemWithExit(t, dir, tc.args...)
			if code == 0 {
				t.Fatalf("gol %v unexpectedly succeeded:\n%s", tc.args, out)
			}
			assertOutputContains(t, normalizeWrapped(out), tc.wantOutput)
			assertTreeEqual(t, "pre-eject", before, snapshotTree(t, dir))
		})
	}
}

// normalizeWrapped collapses the boxed error renderer's hard-wrapped output onto
// a single whitespace-normalised line so substring assertions survive the box's
// line breaks and padding.
func normalizeWrapped(out string) string {
	return strings.Join(strings.Fields(out), " ")
}
