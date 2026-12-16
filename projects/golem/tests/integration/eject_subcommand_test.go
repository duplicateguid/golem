//go:build integration && linux

package integration

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/generators"
)

// This file holds the real-binary end-to-end integration tests for the NATIVE
// eject SUBCOMMANDS `gol eject task [step]` and
// `gol eject workflow [name]` (matrix IT1–IT8).
// They drive the COMPILED golem binary (GOLEM_BIN) plus, where a step is
// actually executed, the REAL `task` binary — so they give confidence beyond
// the in-process unit tests in internal/eject and cmd/eject.
//
// These complement the flag-based `--eject` suite in eject_test.go (which shares
// this package's fixtures and helpers). The subcommand engine differs in two
// ways the tests below pin down end to end:
//   - `eject task <step>` ejects a single golem-managed task into the managed
//     override golem-tasks.yaml (internal/eject.DefaultSiblingFile), wired into
//     the root taskfile with `flatten: true`. Now that the taskfile template
//     emits per-section markers, each managed task (build-<project>,
//     build-projects, …) is its own ejectable step, so a test names the step it
//     exercises and only that task migrates/seeds.
//   - `eject workflow` ejects a whole-file workflow in place: it writes
//     .github/workflows/<name> and stamps the file-level `# golem:keep` marker
//     so generate/update stop managing it (IsOwned).
//
// The `gol <command>` pipeline resolver (internal/ejectcli) consults only the
// root taskfile and the per-command `golem-<cmd>-tasks.yaml`, NOT the shared
// golem-tasks.yaml the subcommand writes. So "the runner uses it" is proven the
// same way the flatten-include IT8 guard is: by invoking the REAL `task` binary
// directly against the eject-produced files (requireTask + t.Skip when `task` is
// unavailable, e.g. the hardened CI image).

// ---------- shared fixtures ----------

// goProjectFixture is a golem repo with a single Go project and no root
// taskfile, so the render plan seeds a fresh managed taskfile (build-api,
// build-projects, …) that `eject task` can own from scratch.
func goProjectFixture() repoFixture {
	return repoFixture{
		versionYAML: golemVersionYAML,
		dirs:        []string{"projects/api"},
		files: map[string]string{
			"projects/api/go.mod": "module example.com/api\n\ngo 1.25.3\n",
		},
	}
}

// subCollisionRoot and subCollisionSibling define build-projects in BOTH the
// root and the shared managed override, the abort-without-force collision the
// subcommand engine must refuse.
const subCollisionRoot = `version: "3"
includes:
  golem-tasks: {taskfile: golem-tasks.yaml, flatten: true}
tasks:
  build-projects:
    cmds:
      - echo root-copy
`

const subCollisionSibling = `version: "3"
tasks:
  build-projects:
    cmds:
      - echo sibling-copy
`

// subCollisionFixture is a Go-project repo where build-projects exists in both
// the root taskfile and the shared managed override golem-tasks.yaml.
func subCollisionFixture() repoFixture {
	return repoFixture{
		versionYAML: golemVersionYAML,
		dirs:        []string{"projects/api"},
		files: map[string]string{
			"projects/api/go.mod": "module example.com/api\n\ngo 1.25.3\n",
			"taskfile.yml":        subCollisionRoot,
			"golem-tasks.yaml":    subCollisionSibling,
		},
	}
}

// customSiblingRoot has no tasks, so nothing collides; the destructive content
// lives only in the override.
const customSiblingRoot = `version: "3"
includes:
  golem-tasks: {taskfile: golem-tasks.yaml, flatten: true}
tasks: {}
`

// customSiblingSibling pre-populates the shared override with a CUSTOMIZED
// build-api body that differs from the rendered seed, so a --force re-seed is
// destructive (it would discard this content) and must be confirmed.
const customSiblingSibling = `version: "3"
tasks:
  build-api:
    cmds:
      - echo CUSTOM_SIBLING_BUILD_API
`

// customSiblingFixture is a Go-project repo whose shared override already
// carries a customized build-api the fresh seed differs from.
func customSiblingFixture() repoFixture {
	return repoFixture{
		versionYAML: golemVersionYAML,
		dirs:        []string{"projects/api"},
		files: map[string]string{
			"projects/api/go.mod": "module example.com/api\n\ngo 1.25.3\n",
			"taskfile.yml":        customSiblingRoot,
			"golem-tasks.yaml":    customSiblingSibling,
		},
	}
}

// ---------- shared helpers ----------

// ejectStep runs `gol eject task <step>` (plus any extra flags) in dir and
// returns the combined output and exit code. Per-section markers in the taskfile
// template make each managed task an independently ejectable step, so tests name
// the specific step they exercise (build-api, build-projects, …).
func ejectStep(t *testing.T, dir, step string, extraArgs ...string) (string, int) {
	t.Helper()
	args := append([]string{"eject", "task", step}, extraArgs...)
	return runGolemWithExit(t, dir, args...)
}

// runRealTask invokes the REAL `task` binary directly against dir, keeping its
// cache inside the temp dir (CI runs read-only outside it), and fails the test
// on a non-zero exit. It proves the eject-produced flatten include resolves.
func runRealTask(t *testing.T, dir, taskName string) string {
	t.Helper()
	taskBin, err := exec.LookPath("task")
	if err != nil {
		t.Fatalf("task disappeared from PATH: %v", err)
	}
	cmd := exec.Command(taskBin, taskName)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "TASK_TEMP_DIR="+filepath.Join(dir, ".task"))
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("real `task %s` failed against eject output: %v\n%s", taskName, err, out)
	}
	return string(out)
}

// ---------- IT7 (subcommand): listing, unknown targets, and scoping ----------

// TestEjectSubcommandListsTargets covers the discovery surface of both
// subcommands: with no argument each lists the targets golem manages for the
// repository (or reports none), and an unknown/absent target fails. No real
// `task` is needed, so this runs in CI.
func TestEjectSubcommandListsTargets(t *testing.T) {
	tests := []struct {
		name     string
		fixture  repoFixture
		args     []string
		wantExit int
		want     []string
	}{
		{
			name:    "task list names the managed task steps",
			fixture: goProjectFixture(),
			args:    []string{"eject", "task"},
			want:    []string{"Ejectable task steps", "build-api", "build-projects"},
		},
		{
			name:    "task list is empty without a buildable project",
			fixture: repoFixture{versionYAML: golemVersionYAML},
			args:    []string{"eject", "task"},
			want:    []string{"No ejectable task steps detected"},
		},
		{
			name:     "task with an unknown target fails",
			fixture:  goProjectFixture(),
			args:     []string{"eject", "task", "does-not-exist"},
			wantExit: 1,
			want:     []string{"task step", "does-not-exist", "available"},
		},
		{
			name:    "workflow list names the managed workflows",
			fixture: repoFixture{versionYAML: golemVersionYAML},
			args:    []string{"eject", "workflow"},
			want:    []string{"Ejectable workflows", "ci.yaml", "documentation.yaml"},
		},
		{
			name:     "workflow with an unknown target fails",
			fixture:  repoFixture{versionYAML: golemVersionYAML},
			args:     []string{"eject", "workflow", "nope.yaml"},
			wantExit: 1,
			want:     []string{"workflow", "nope.yaml", "available"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := tt.fixture.scaffold(t)
			out, exit := runGolemWithExit(t, dir, tt.args...)
			assertExitCode(t, exit, tt.wantExit)
			assertNoPanic(t, out)
			assertOutputContains(t, out, tt.want)
		})
	}
}

// TestEjectSubcommandScoping covers IT7 for the native subcommands: each
// subcommand touches only its own class of artifact. `eject task` writes the
// shared override taskfile and never a workflow; `eject workflow` writes under
// .github/workflows and never the override taskfile. No real `task` is needed.
func TestEjectSubcommandScoping(t *testing.T) {
	t.Run("task ejects only the taskfile override", func(t *testing.T) {
		t.Parallel()
		dir := goProjectFixture().scaffold(t)
		out, exit := ejectStep(t, dir, "build-api")
		assertExitCode(t, exit, 0)
		assertNoPanic(t, out)
		assertFilesExist(t, dir, []string{"golem-tasks.yaml"})
		assertFilesAbsent(t, dir, []string{".github/workflows/ci.yaml", ".github"})
	})

	t.Run("workflow ejects only the workflow file", func(t *testing.T) {
		t.Parallel()
		dir := repoFixture{versionYAML: golemVersionYAML}.scaffold(t)
		out, exit := runGolemWithExit(t, dir, "eject", "workflow", "ci.yaml")
		assertExitCode(t, exit, 0)
		assertNoPanic(t, out)
		assertFilesExist(t, dir, []string{".github/workflows/ci.yaml"})
		assertFilesAbsent(t, dir, []string{"golem-tasks.yaml"})
	})
}

// ---------- IT1: eject task seeds from scratch, then a seeded task runs ----------

// TestEjectTaskSeedsAndRuns covers IT1 for the subcommand: a repo with no owned
// tasks. `eject task build-api` seeds that rendered task into the shared
// override, wires the flatten include, and stamps the managed banner. Editing
// the seeded task to emit a sentinel and running the real `task` binary proves
// the flatten include resolves the seeded task.
func TestEjectTaskSeedsAndRuns(t *testing.T) {
	dir := goProjectFixture().scaffold(t)

	out, exit := ejectStep(t, dir, "build-api")
	assertExitCode(t, exit, 0)
	assertNoPanic(t, out)
	assertOutputContains(t, out, []string{
		"Ejected build-api",
		"build-api",
		"seeded",
		"include \"golem-tasks.yaml\" wired into the root taskfile",
	})
	assertFilesExist(t, dir, []string{"golem-tasks.yaml", "taskfile.yml"})
	assertFileContains(t, dir, map[string][]string{
		"golem-tasks.yaml": {"Managed by golem", "build-api:"},
		// flatten include wired into the (freshly created) root taskfile.
		"taskfile.yml": {"golem-tasks:", "golem-tasks.yaml", "flatten: true"},
	})

	// Edit a seeded task + run the real binary: the flatten include resolves it.
	requireTask(t)
	writeSiblingTasks(t, dir, "golem-tasks.yaml", map[string]string{
		"build-api": "echo SENTINEL_SEED_RUN",
	})
	runOut := runRealTask(t, dir, "build-api")
	assertOutputContains(t, runOut, []string{"SENTINEL_SEED_RUN"})
}

// ---------- IT2: eject task migrates customized tasks verbatim, then runs ----------

// TestEjectTaskMigratesCustomizedAndRuns covers IT2 for the subcommand: a
// pki-shaped repo with a customized root build-projects task (plus its helper
// and global vars). `eject task build-projects` MOVES that customized task
// verbatim into the shared override (comments + task-local vars preserved,
// removed from root), and a real `task build-projects` then resolves the
// migrated task's root global vars, task-local var and cross-file helper
// reference. The non-managed helper task (build-all-projects) is not a golem
// step, so it stays in the root taskfile and is reached through the flatten
// include.
func TestEjectTaskMigratesCustomizedAndRuns(t *testing.T) {
	dir := pkiStackFixture().scaffold(t)

	out, exit := ejectStep(t, dir, "build-projects")
	assertExitCode(t, exit, 0)
	assertNoPanic(t, out)
	assertOutputContains(t, out, []string{"build-projects", "moved"})

	// The customized build-projects body lands in the shared override verbatim,
	// comments and task-local vars preserved.
	assertFileContains(t, dir, map[string][]string{
		"golem-tasks.yaml": {
			"build-projects:",
			"# Builds every project with the custom PSO toolchain.",
			"fan out to all projects",
			"LOCAL_FLAG: \"--pso-SENTINEL_LOCALVAR_m5\"",
			"{{.PSO_BUILD_IMAGE}}",
		},
	})

	// Root loses the migrated build-projects but keeps its vars, the non-managed
	// helper it references, its pre-existing include and the newly wired flatten
	// include.
	assertFileExcludes(t, dir, map[string][]string{
		"taskfile.yml": {"build-projects:"},
	})
	assertFileContains(t, dir, map[string][]string{
		"taskfile.yml": {"PSO_BUILD_IMAGE", "frontend:", "build-all-projects:", "golem-tasks:"},
	})

	// Run the real binary: the migrated task resolves every variable layer.
	requireTask(t)
	runOut := runRealTask(t, dir, "build-projects")
	assertOutputContains(t, runOut, []string{
		"fanning out --mount=cache-SENTINEL_CACHE_q7",                                        // root var via sibling→sibling helper
		"built with registry.example.com/pso:SENTINEL_ROOTVAR_z9 --pso-SENTINEL_LOCALVAR_m5", // root var + task-local var
	})
}

// ---------- IT6: idempotency ----------

// TestEjectTaskIdempotent covers the IT6 idempotency slice for the subcommand: a
// second `eject task` reports every task skipped and leaves both managed files
// byte-for-byte unchanged.
func TestEjectTaskIdempotent(t *testing.T) {
	t.Parallel()
	dir := goProjectFixture().scaffold(t)

	if _, exit := ejectStep(t, dir, "build-api"); exit != 0 {
		t.Fatalf("first eject task exited %d", exit)
	}
	rootBefore := snapshotFile(t, filepath.Join(dir, "taskfile.yml"))
	sibBefore := snapshotFile(t, filepath.Join(dir, "golem-tasks.yaml"))

	out, exit := ejectStep(t, dir, "build-api")
	assertExitCode(t, exit, 0)
	assertOutputContains(t, out, []string{"skipped"})
	if strings.Contains(out, "seeded") || strings.Contains(out, "moved") || strings.Contains(out, "re-seeded") {
		t.Errorf("re-eject should be a pure no-op, got:\n%s", out)
	}

	assertFileUnchanged(t, filepath.Join(dir, "taskfile.yml"), rootBefore)
	assertFileUnchanged(t, filepath.Join(dir, "golem-tasks.yaml"), sibBefore)
}

// ---------- IT6: collision safety ----------

// TestEjectTaskCollisionAbortsWithoutForce covers the IT6 collision slice for
// the subcommand: a task present in BOTH the root and the shared override aborts
// with a non-zero exit and writes nothing.
func TestEjectTaskCollisionAbortsWithoutForce(t *testing.T) {
	t.Parallel()
	dir := subCollisionFixture().scaffold(t)
	rootBefore := snapshotFile(t, filepath.Join(dir, "taskfile.yml"))
	sibBefore := snapshotFile(t, filepath.Join(dir, "golem-tasks.yaml"))

	out, exit := ejectStep(t, dir, "build-projects")
	if exit == 0 {
		t.Fatalf("expected a non-zero exit for a collision without --force:\n%s", out)
	}
	assertOutputContains(t, out, []string{"present in both", "build-projects"})

	assertFileUnchanged(t, filepath.Join(dir, "taskfile.yml"), rootBefore)
	assertFileUnchanged(t, filepath.Join(dir, "golem-tasks.yaml"), sibBefore)
}

// ---------- IT6: --force re-seed and confirmation gating ----------

// TestEjectTaskForceReseedBehavior covers the IT6 force slice for the
// subcommand: a --force that would discard a customized override task is
// destructive, so without --yes and with no TTY (the go-test stdin) it fails
// closed and writes nothing, while --force --yes re-seeds the fresh default and
// discards the customized content non-interactively.
func TestEjectTaskForceReseedBehavior(t *testing.T) {
	tests := []struct {
		name         string
		extraArgs    []string
		wantExit     int
		wantOut      []string
		wantSibling  []string // substrings the override must contain afterwards
		wantExcluded []string // substrings the override must NOT contain afterwards
	}{
		{
			// The source message is lowercase: internal/eject/model.go renders
			// "refusing to overwrite customized task(s) ...". This case
			// previously expected "Refusing", which only ever appeared because
			// the error renderer title-cased the first word of every message.
			// With that rewriting removed, the assertion pins what the
			// code actually emits.
			name:         "force without yes fails closed with no TTY",
			extraArgs:    []string{"--force"},
			wantExit:     1,
			wantOut:      []string{"refusing to overwrite", "build-api"},
			wantSibling:  []string{"CUSTOM_SIBLING_BUILD_API"}, // untouched
			wantExcluded: nil,
		},
		{
			name:         "force with yes re-seeds non-interactively",
			extraArgs:    []string{"--force", "--yes"},
			wantExit:     0,
			wantOut:      []string{"build-api", "re-seeded"},
			wantSibling:  []string{"build-api:", "Managed by golem"},
			wantExcluded: []string{"CUSTOM_SIBLING_BUILD_API"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := customSiblingFixture().scaffold(t)
			out, exit := ejectStep(t, dir, "build-api", tt.extraArgs...)
			assertExitCode(t, exit, tt.wantExit)
			assertNoPanic(t, out)
			assertOutputContains(t, out, tt.wantOut)
			if len(tt.wantSibling) > 0 {
				assertFileContains(t, dir, map[string][]string{"golem-tasks.yaml": tt.wantSibling})
			}
			if len(tt.wantExcluded) > 0 {
				assertFileExcludes(t, dir, map[string][]string{"golem-tasks.yaml": tt.wantExcluded})
			}
		})
	}
}

// ---------- IT5: eject workflow writes, owns, is idempotent, and is skipped ----------

// TestEjectWorkflowWritesAndOwns covers IT5 for the subcommand: `eject workflow`
// writes the rendered workflow to .github/workflows/<name> and stamps the
// file-level golem:keep marker so it becomes IsOwned. No real `task` is needed.
func TestEjectWorkflowWritesAndOwns(t *testing.T) {
	for _, name := range []string{"ci.yaml", "documentation.yaml"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := repoFixture{versionYAML: golemVersionYAML}.scaffold(t)
			rel := filepath.Join(".github", "workflows", name)

			out, exit := runGolemWithExit(t, dir, "eject", "workflow", name)
			assertExitCode(t, exit, 0)
			assertNoPanic(t, out)
			assertOutputContains(t, out, []string{
				"Ejected workflow", name, "golem:keep marker added",
			})
			assertFilesExist(t, dir, []string{rel})
			assertFileContains(t, dir, map[string][]string{rel: {"# golem:keep"}})
			if !generators.IsOwned(generators.OwnershipTarget{Root: dir, Path: rel, Kind: generators.KindWorkflow}) {
				t.Fatalf("ejected workflow %s is not IsOwned", name)
			}
		})
	}
}

// TestEjectWorkflowIdempotentAndSkippedByGenerate covers the rest of IT5: a
// second `eject workflow` is an idempotent no-op that reports the workflow is
// already owned and leaves it byte-for-byte unchanged, and `generate` then skips
// the owned file (the marker protects it). No real `task` is needed.
func TestEjectWorkflowIdempotentAndSkippedByGenerate(t *testing.T) {
	t.Parallel()
	dir := repoFixture{versionYAML: golemVersionYAML}.scaffold(t)
	rel := filepath.Join(".github", "workflows", "ci.yaml")
	abs := filepath.Join(dir, rel)

	if _, exit := runGolemWithExit(t, dir, "eject", "workflow", "ci.yaml"); exit != 0 {
		t.Fatalf("first eject workflow exited %d", exit)
	}
	before := snapshotFile(t, abs)

	// A second eject is an idempotent no-op.
	out, exit := runGolemWithExit(t, dir, "eject", "workflow", "ci.yaml")
	assertExitCode(t, exit, 0)
	assertOutputContains(t, out, []string{"already ejected", "ci.yaml"})
	assertFileUnchanged(t, abs, before)

	// generate must skip the owned file rather than overwrite it.
	genOut, genExit := runGolemWithExit(t, dir, "generate", "ci")
	assertExitCode(t, genExit, 0)
	assertNoPanic(t, genOut)
	assertOutputContains(t, genOut, []string{"golem:keep"})
	assertFileUnchanged(t, abs, before)
}
