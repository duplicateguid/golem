//go:build integration && linux

package integration

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// This file holds the real-binary end-to-end integration tests for the
// pipeline `--plan` preview and the run-time resolver dispatch.
//
// The inline `--eject`/`--force`/`--yes` flags were removed from
// build/validate/deploy/publish; taking ownership of a step now happens via the
// dedicated `gol eject` subcommands (covered by eject_subcommand_test.go).
// These tests therefore materialize an "ejected" state directly — a managed
// sibling taskfile plus a flattened include wired into the root taskfile, which
// is exactly the shape `gol eject task` produces — and assert that:
//   - `--plan` labels each step built-in vs task (with its exact
//     `task <name> VAR=…` invocation and defining taskfile) and honours skip
//     conditions, executing nothing (CI-safe).
//   - at run time an overriding task wins over the built-in default (needs the
//     real `task` binary; skipped where absent).

// requireTask skips the test when the real `task` binary is unavailable. The
// golem subprocess resolves `task` from the same PATH this lookup uses, so a
// hit here guarantees the overriding step can actually run.
func requireTask(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("task"); err != nil {
		t.Skip("`task` binary not found on PATH; skipping real-binary resolver run")
	}
}

// ---------- shared fixtures ----------

const golemVersionYAML = "major: 1\nminor: 0\npatch: 0\n"

// chartsOnlyFixture is a minimal golem repo with a single Helm chart and no
// projects/containers, so `gol build` activates only the chart-gated steps
// (validate-charts, build-charts).
func chartsOnlyFixture() repoFixture {
	return repoFixture{
		versionYAML: golemVersionYAML,
		dirs:        []string{"charts/demo"},
		files: map[string]string{
			"charts/demo/Chart.yaml": "apiVersion: v2\nname: demo\nversion: 1.0.0\n",
		},
	}
}

// containersOnlyFixture is a golem repo with a single container context and no
// projects/charts, so `gol build` activates only the build-images step.
func containersOnlyFixture() repoFixture {
	return repoFixture{
		versionYAML: golemVersionYAML,
		dirs:        []string{"containers/runner"},
		files: map[string]string{
			"containers/runner/Dockerfile": "FROM scratch\n",
		},
	}
}

// fullPipelineFixture is a golem repo in which every `gol build` step is
// runnable: charts, a project, and a container context. It is the positive
// control for plan skip conditions — in this repository nothing may be marked
// skipped, which is what stops "mark every step skipped" from passing.
func fullPipelineFixture() repoFixture {
	return repoFixture{
		versionYAML: golemVersionYAML,
		dirs:        []string{"charts/demo", "projects/api", "containers/runner"},
		files: map[string]string{
			"charts/demo/Chart.yaml":       "apiVersion: v2\nname: demo\nversion: 1.0.0\n",
			"projects/api/go.mod":          "module example.com/api\n\ngo 1.21\n",
			"containers/runner/Dockerfile": "FROM scratch\n",
		},
	}
}

// pkiRootTaskfile mirrors the pki-stack-operator shape: custom global vars, a
// rich-commented owned task with a task-local var, an internal fan-out helper it
// references, and a pre-existing namespaced include. The owned build-projects
// task lives directly in the root taskfile, so the resolver detects it there
// (root-task resolution). Sentinel tokens are embedded in the var VALUES so a
// real run can prove each layer of variable resolution.
const pkiRootTaskfile = `version: "3"

includes:
  frontend:
    taskfile: frontend/Taskfile.yml

vars:
  PSO_BUILD_IMAGE: registry.example.com/pso:SENTINEL_ROOTVAR_z9
  PSO_CACHE_MOUNTS: "--mount=cache-SENTINEL_CACHE_q7"

tasks:
  default:
    cmds:
      - task: build-projects

  # ─── Build Tasks ───
  # Builds every project with the custom PSO toolchain.
  build-projects: # fan out to all projects
    desc: Build all projects
    vars:
      LOCAL_FLAG: "--pso-SENTINEL_LOCALVAR_m5"
    cmds:
      - task: build-all-projects
      - cmd: echo "built with {{.PSO_BUILD_IMAGE}} {{.LOCAL_FLAG}}"

  build-all-projects:
    desc: Internal fan-out helper
    cmds:
      - echo "fanning out {{.PSO_CACHE_MOUNTS}}"
`

// pkiStackFixture builds the pki-shaped repo: the customized root taskfile, a
// project (so build-projects is dir-gated to run) and the frontend include
// target so go-task can load the graph.
func pkiStackFixture() repoFixture {
	return repoFixture{
		versionYAML: golemVersionYAML,
		dirs:        []string{"projects/api", "frontend"},
		files: map[string]string{
			"taskfile.yml":          pkiRootTaskfile,
			"projects/api/go.mod":   "module example.com/api\n\ngo 1.25.3\n",
			"frontend/Taskfile.yml": "version: \"3\"\ntasks: {}\n",
		},
	}
}

// ---------- shared helpers ----------

// writeSiblingTasks writes a managed sibling taskfile defining each
// name→echo-command entry, so a subsequent real `gol <cmd>` runs
// deterministic tasks with no docker/tooling needed.
func writeSiblingTasks(t *testing.T, dir, siblingFile string, cmds map[string]string) {
	t.Helper()
	names := make([]string, 0, len(cmds))
	for name := range cmds {
		names = append(names, name)
	}
	sort.Strings(names)

	var b strings.Builder
	b.WriteString("version: \"3\"\ntasks:\n")
	for _, name := range names {
		_, _ = fmt.Fprintf(&b, "  %s:\n    cmds:\n      - %s\n", name, cmds[name])
	}
	writeFile(t, filepath.Join(dir, siblingFile), b.String())
}

// materializeOverride writes the managed sibling taskfile with the given tasks
// and wires a flattened include into the root taskfile — exactly the on-disk
// shape `gol eject task` produces. The run-time resolver then detects the
// named tasks and runs them in place of the built-in defaults. includeKey is the
// namespaced include key (e.g. "golem-build").
func materializeOverride(t *testing.T, dir, siblingFile, includeKey string, cmds map[string]string) {
	t.Helper()
	writeSiblingTasks(t, dir, siblingFile, cmds)
	root := fmt.Sprintf("version: \"3\"\nincludes:\n  %s:\n    taskfile: %s\n    flatten: true\ntasks: {}\n",
		includeKey, siblingFile)
	writeFile(t, filepath.Join(dir, "taskfile.yml"), root)
}

// snapshotFile reads a file's bytes for later unchanged-comparison. A missing
// file yields nil (so "still absent" is representable). Shared with
// eject_subcommand_test.go.
func snapshotFile(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		t.Fatalf("read %s: %v", path, err)
	}
	return data
}

// assertFileUnchanged fails the test when the file's current bytes differ from
// the earlier snapshot. Shared with eject_subcommand_test.go.
func assertFileUnchanged(t *testing.T, path string, before []byte) {
	t.Helper()
	after := snapshotFile(t, path)
	if string(before) != string(after) {
		t.Errorf("%s changed unexpectedly:\n--- before ---\n%s\n--- after ---\n%s",
			filepath.Base(path), before, after)
	}
}

// ---------- --plan: built-in vs task, with the exact invocation ----------

// TestPlanLabelsBuiltinThenTask covers the core `--plan` preview: before any
// override every runnable step is a built-in default; after materializing
// overriding tasks the same steps are labelled `task` with their exact
// `task <name>` invocation. Plan resolves statically (no real `task`), so this
// runs in CI, and it must never write to the filesystem.
//
// The fixture is charts-only, so three of the pipeline's steps cannot run in it.
// This test previously asserted only the two labels it cared about and never
// looked at those three rows — which is how it stayed green while `build --plan`
// advertised "Build projects", "Stage artifacts" and "Build images" as built-ins
// in a repository containing none of them. It now asserts the whole
// preview: what runs, and what does not and why.
func TestPlanLabelsBuiltinThenTask(t *testing.T) {
	t.Parallel()
	dir := chartsOnlyFixture().scaffold(t)

	// Before any override: runnable steps resolve to their built-in defaults,
	// and the steps this repository cannot run are marked skipped with a reason.
	out, exit := runGolemWithExit(t, dir, "build", "--plan")
	assertExitCode(t, exit, 0)
	assertOutputContains(t, out, []string{
		"Plan for: gol build",
		"Validate charts  built-in",
		"Build charts     built-in",
		"Build projects   skipped    (projects/ is empty or absent)",
		"Stage artifacts  skipped    (containers/ is empty or absent)",
		"Build images     skipped    (containers/ is empty or absent)",
		"Generate SBOM    skipped    (--generate-sbom not set)",
	})
	if strings.Contains(out, "task       → task ") {
		t.Errorf("plan before override should show no overriding tasks:\n%s", out)
	}

	// Materialize overriding tasks; --plan now labels them as tasks with their
	// exact invocation.
	materializeOverride(t, dir, "golem-build-tasks.yaml", "golem-build", map[string]string{
		"validate-charts": "echo x",
		"build-charts":    "echo x",
	})
	out, exit = runGolemWithExit(t, dir, "build", "--plan")
	assertExitCode(t, exit, 0)
	assertOutputContains(t, out, []string{
		"Validate charts", "→ task validate-charts",
		"Build charts", "→ task build-charts",
	})

	// --dry-run is an alias and must render the same preview.
	dry, dryExit := runGolemWithExit(t, dir, "build", "--dry-run")
	assertExitCode(t, dryExit, 0)
	assertOutputContains(t, dry, []string{"→ task build-charts"})
}

// TestBuildPlanSkipConditions is the end-to-end neighbourhood for plan skip conditions: across
// repository shapes, `gol build --plan` must mark every step the build would
// skip, and mark nothing else.
//
// The last case is the positive control. Without a shape in which every step is
// runnable, "mark everything skipped" would satisfy the rest of the table.
func TestBuildPlanSkipConditions(t *testing.T) {
	tests := []struct {
		name    string
		fixture repoFixture
		args    []string
		want    []string
		exclude []string
	}{
		{
			name:    "charts only: project and container steps cannot run",
			fixture: chartsOnlyFixture(),
			args:    []string{"build", "--plan"},
			want: []string{
				"Validate charts  built-in",
				"Build charts     built-in",
				"Build projects   skipped    (projects/ is empty or absent)",
				"Build images     skipped    (containers/ is empty or absent)",
			},
		},
		{
			name:    "containers only: chart and project steps cannot run",
			fixture: containersOnlyFixture(),
			args:    []string{"build", "--plan"},
			want: []string{
				"Build images     built-in",
				"Stage artifacts  built-in",
				"Validate charts  skipped    (charts/ is empty or absent)",
				"Build charts     skipped    (charts/ is empty or absent)",
				"Build projects   skipped    (projects/ is empty or absent)",
			},
		},
		{
			name: "an empty projects/ directory is still nothing to build",
			// The issue's first reproduction: projects/ exists and is empty, and
			// the run says so while the plan did not.
			fixture: repoFixture{
				versionYAML: golemVersionYAML,
				dirs:        []string{"projects", "charts/demo"},
				files: map[string]string{
					"charts/demo/Chart.yaml": "apiVersion: v2\nname: demo\nversion: 1.0.0\n",
				},
			},
			args: []string{"build", "--plan"},
			want: []string{"Build projects   skipped    (projects/ is empty or absent)"},
		},
		{
			name:    "--skip-validation retires the validation step",
			fixture: chartsOnlyFixture(),
			args:    []string{"build", "--plan", "--skip-validation"},
			want: []string{
				"Validate charts  skipped    (--skip-validation set)",
				"Build charts     built-in",
			},
		},
		{
			name:    "a sub-command preview honours the same conditions",
			fixture: chartsOnlyFixture(),
			args:    []string{"build", "images", "--plan"},
			want: []string{
				"Build images     skipped    (containers/ is empty or absent)",
				"Stage artifacts  skipped    (containers/ is empty or absent)",
			},
			exclude: []string{"Validate charts", "Build charts"},
		},
		{
			// Positive control: every gate open, nothing may be marked skipped.
			name:    "a repository that can run every step skips nothing",
			fixture: fullPipelineFixture(),
			args:    []string{"build", "--plan", "--generate-sbom"},
			want: []string{
				"Validate charts", "Build charts", "Build projects",
				"Stage artifacts", "Build images", "Generate SBOM",
			},
			// Scoped to the rendered skip column, not the bare word: the
			// preflight banner also says "skipped", and excluding that would
			// make this control fail for a reason that is not the property.
			exclude: []string{"skipped    ("},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := tt.fixture.scaffold(t)
			out, exit := runGolemWithExit(t, dir, tt.args...)
			assertExitCode(t, exit, 0)
			assertOutputContains(t, out, tt.want)
			for _, ex := range tt.exclude {
				if strings.Contains(out, ex) {
					t.Errorf("plan output should not contain %q:\n%s", ex, out)
				}
			}
		})
	}
}

// TestBuildPlanMatchesTheRunThatFollows states the contradiction the
// issue reports: the preview and the build immediately after it, on one
// repository, must agree about the build-projects step.
//
// `--skip-validation` keeps the run away from Helm, and the fixture has no
// containers, so the run reaches its own skip message and stops there.
func TestBuildPlanMatchesTheRunThatFollows(t *testing.T) {
	t.Parallel()
	dir := repoFixture{
		versionYAML: golemVersionYAML,
		dirs:        []string{"projects", "charts/demo"},
		files: map[string]string{
			"charts/demo/Chart.yaml": "apiVersion: v2\nname: demo\nversion: 1.0.0\n",
		},
	}.scaffold(t)

	plan, planExit := runGolemWithExit(t, dir, "build", "--plan", "--skip-validation")
	assertExitCode(t, planExit, 0)

	planSkipsProjects := strings.Contains(plan, "Build projects   skipped")
	if !planSkipsProjects {
		t.Errorf("plan previews the project build as runnable:\n%s", plan)
	}

	// The run's own words for the same decision. The plan must not have
	// promised work the run is about to decline.
	run, _ := runGolemWithExit(t, dir, "build", "--skip-validation")
	runSkipsProjects := strings.Contains(run, "No projects to build")
	if planSkipsProjects != runSkipsProjects {
		t.Errorf("plan and run disagree about the project build: plan skipped = %v, run skipped = %v\n--- plan ---\n%s\n--- run ---\n%s",
			planSkipsProjects, runSkipsProjects, plan, run)
	}
}

// TestPlanSkipConditionsAndScope covers deploy's `--plan`: skip conditions (no
// charts/ directory) are surfaced with a reason, and a sub-command scopes the
// preview to its own step(s). Static resolution, CI-safe.
func TestPlanSkipConditionsAndScope(t *testing.T) {
	tests := []struct {
		name    string
		fixture repoFixture
		args    []string
		want    []string
		exclude []string
	}{
		{
			name:    "deploy plan skips chart steps without charts",
			fixture: repoFixture{versionYAML: golemVersionYAML},
			args:    []string{"deploy", "--plan"},
			want: []string{
				"Plan for: gol deploy",
				"Install charts  skipped    (no charts/ directory)",
				"Test charts     skipped    (no charts/ directory)",
			},
		},
		{
			name:    "deploy chart plan is scoped and skipped",
			fixture: repoFixture{versionYAML: golemVersionYAML},
			args:    []string{"deploy", "chart", "--plan"},
			want: []string{
				"Plan for: gol deploy (install-charts)",
				"Install charts  skipped    (no charts/ directory)",
			},
			exclude: []string{"Push images", "Test charts"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := tt.fixture.scaffold(t)
			out, exit := runGolemWithExit(t, dir, tt.args...)
			assertExitCode(t, exit, 0)
			assertOutputContains(t, out, tt.want)
			for _, ex := range tt.exclude {
				if strings.Contains(out, ex) {
					t.Errorf("plan output should not contain %q:\n%s", ex, out)
				}
			}
		})
	}
}

// TestPlanDoesNotWrite asserts a `--plan` run never scaffolds a managed sibling
// taskfile or mutates the root — it is a read-only preview.
func TestPlanDoesNotWrite(t *testing.T) {
	t.Parallel()
	dir := chartsOnlyFixture().scaffold(t)

	out, exit := runGolemWithExit(t, dir, "build", "--plan")
	assertExitCode(t, exit, 0)
	assertNoPanic(t, out)

	if _, err := os.Stat(filepath.Join(dir, "golem-build-tasks.yaml")); err == nil {
		t.Error("--plan wrote golem-build-tasks.yaml; want no filesystem changes")
	}
	if _, err := os.Stat(filepath.Join(dir, "taskfile.yml")); err == nil {
		t.Error("--plan created taskfile.yml; want no filesystem changes")
	}
}

// ---------- run-time resolver: an overriding task wins over the built-in ----------

// TestOverrideWinsOverBuiltin proves the resolver dispatch: build-images is a
// built-in step, but with an overriding build-images task materialized, `golem
// build` runs the TASK, not the built-in image build. The built-in path stages
// artifacts and shells out to docker; asserting the sentinel is present AND the
// built-in staging log is absent proves the override took over.
func TestOverrideWinsOverBuiltin(t *testing.T) {
	requireTask(t)
	dir := containersOnlyFixture().scaffold(t)

	materializeOverride(t, dir, "golem-build-tasks.yaml", "golem-build", map[string]string{
		"build-images": "echo SENTINEL_OVERRIDE_IMAGES",
	})

	out, exit := runGolemWithExit(t, dir, "build")
	assertExitCode(t, exit, 0)
	assertNoPanic(t, out)
	assertOutputContains(t, out, []string{
		"Running ejected task",
		"SENTINEL_OVERRIDE_IMAGES",
		"Build complete",
	})
	// The built-in image path logs this before staging; it must NOT appear when
	// the overriding task owns the step.
	if strings.Contains(out, "Staging artifacts into container build contexts") {
		t.Errorf("built-in build-images path ran despite an overriding task:\n%s", out)
	}
}

// TestRootTaskOverrideRunsUnderRealTask exercises the ACTUAL files a resolved
// pipeline reads: a build-projects task defined directly in the root taskfile
// (with global vars, a task-local var and a cross-file helper reference) is both
// detected by `--plan` as a task and executed by the real `task` binary,
// resolving every variable layer.
func TestRootTaskOverrideRunsUnderRealTask(t *testing.T) {
	requireTask(t)
	dir := pkiStackFixture().scaffold(t)

	// --plan labels the root-defined build-projects step as a task.
	planOut, planExit := runGolemWithExit(t, dir, "build", "--plan")
	assertExitCode(t, planExit, 0)
	assertOutputContains(t, planOut, []string{"Build projects", "→ task build-projects"})

	// The real `task` binary resolves the root task and its variable layers.
	taskBin, err := exec.LookPath("task")
	if err != nil {
		t.Fatalf("task disappeared from PATH: %v", err)
	}
	cmd := exec.Command(taskBin, "build-projects")
	cmd.Dir = dir
	// Keep task's cache inside the temp dir (CI runs read-only outside it).
	cmd.Env = append(os.Environ(), "TASK_TEMP_DIR="+filepath.Join(dir, ".task"))
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("raw `task build-projects` failed: %v\n%s", err, out)
	}
	assertOutputContains(t, string(out), []string{
		"fanning out --mount=cache-SENTINEL_CACHE_q7",
		"built with registry.example.com/pso:SENTINEL_ROOTVAR_z9 --pso-SENTINEL_LOCALVAR_m5",
	})
}

// ---------- VAR= forwarding: the plan's invocation is the one that runs ----------

// varsSentinelCmd echoes the two build variables so a run shows which values
// actually reached the flattened task. Missing variables render empty.
const varsSentinelCmd = `echo "SENTINEL_VARS sbom={{.GENERATE_SBOM_ARG}} skip={{.SKIP_VALIDATION_ARG}}"`

// wantVarsSentinel is what varsSentinelCmd prints when both variables arrive.
const wantVarsSentinel = "SENTINEL_VARS sbom=--generate-sbom skip=--skip-validation"

// TestPlanInvocationRunsUnderRealTask closes a gap seen from
// opposite ends. The plan prints a `task <name> VAR=…` line for an overriding
// task in a flattened include. The test checks three things:
//   - the plan line carries the VAR= arguments the flags imply, and names the
//     sibling file that defines the task;
//   - running that exact line with the real `task` binary delivers the VAR=
//     values into the flattened task (the go-task flatten guarantee);
//   - `gol build` with the same flags produces the same output, so the
//     preview and the run pass the same variables.
func TestPlanInvocationRunsUnderRealTask(t *testing.T) {
	requireTask(t)
	dir := containersOnlyFixture().scaffold(t)
	materializeOverride(t, dir, "golem-tasks.yaml", "golem-tasks", map[string]string{
		"build-images":  varsSentinelCmd,
		"generate-sbom": "echo SENTINEL_SBOM",
	})
	flags := []string{"--generate-sbom", "--skip-validation"}

	plan, exit := runGolemWithExit(t, dir, append([]string{"build", "--plan"}, flags...)...)
	assertExitCode(t, exit, 0)
	invocation := planInvocation(t, plan, "Build images")
	wantInvocation := "task build-images GENERATE_SBOM_ARG=--generate-sbom SKIP_VALIDATION_ARG=--skip-validation"
	if invocation != wantInvocation {
		t.Fatalf("plan invocation = %q, want %q\n%s", invocation, wantInvocation, plan)
	}
	assertOutputContains(t, plan, []string{wantInvocation + "  (from golem-tasks.yaml)"})

	raw := runTaskLine(t, dir, invocation)
	assertOutputContains(t, raw, []string{wantVarsSentinel})

	run, exit := runGolemWithExit(t, dir, append([]string{"build"}, flags...)...)
	assertExitCode(t, exit, 0)
	assertOutputContains(t, run, []string{wantVarsSentinel})
}

// planInvocation returns the `task …` command line on the plan row labelled
// label, without the trailing "(from …)" source.
func planInvocation(t *testing.T, plan, label string) string {
	t.Helper()
	for _, line := range strings.Split(plan, "\n") {
		if !strings.Contains(line, label) {
			continue
		}
		_, after, ok := strings.Cut(line, "→ ")
		if !ok {
			continue
		}
		invocation, _, _ := strings.Cut(after, "  (from ")
		return strings.TrimSpace(invocation)
	}
	t.Fatalf("no task row labelled %q in plan:\n%s", label, plan)
	return ""
}

// runTaskLine runs a plan's `task …` line with the real task binary in dir. The
// line must be quote-free, so splitting on whitespace yields the argv a shell
// would.
func runTaskLine(t *testing.T, dir, line string) string {
	t.Helper()
	if strings.ContainsAny(line, `'"`) {
		t.Fatalf("runTaskLine only handles quote-free lines, got %q", line)
	}
	argv := strings.Fields(line)
	if len(argv) < 2 || argv[0] != "task" {
		t.Fatalf("not a task invocation: %q", line)
	}
	taskBin, err := exec.LookPath("task")
	if err != nil {
		t.Fatalf("task disappeared from PATH: %v", err)
	}
	cmd := exec.Command(taskBin, argv[1:]...)
	cmd.Dir = dir
	// Keep task's cache inside the temp dir (CI runs read-only outside it).
	cmd.Env = append(os.Environ(), "TASK_TEMP_DIR="+filepath.Join(dir, ".task"))
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("`%s` failed: %v\n%s", line, err, out)
	}
	return string(out)
}
