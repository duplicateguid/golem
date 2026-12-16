package build

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/eject"
	"github.com/duplicateguid/golem/projects/golem/internal/ejectcli"
	"github.com/duplicateguid/golem/projects/golem/internal/taskrunner"
)

// writeTaskfileRepo creates a minimal repo skeleton in a temp dir with the given
// root taskfile.yml content and returns the dir.
func writeTaskfileRepo(t *testing.T, taskfile string) string {
	t.Helper()
	dir := t.TempDir()
	if taskfile != "" {
		if err := os.WriteFile(filepath.Join(dir, "taskfile.yml"), []byte(taskfile), 0o644); err != nil {
			t.Fatalf("write taskfile: %v", err)
		}
	}
	return dir
}

func TestAddEjectFlags_RegistersOnBuildCmd(t *testing.T) {
	cmd := newTestCmd()
	for _, name := range []string{"plan", "dry-run"} {
		if cmd.Flags().Lookup(name) == nil {
			t.Errorf("build command missing flag --%s", name)
		}
	}
	for _, name := range []string{"eject", "force", "yes"} {
		if cmd.Flags().Lookup(name) != nil {
			t.Errorf("build command still registers removed flag --%s", name)
		}
	}
}

func TestAddEjectFlags_RegistersOnSubCommands(t *testing.T) {
	cmd := newTestCmd()
	for _, sub := range []string{"projects", "images", "charts", "sbom"} {
		subCmd := mustFindSubCmd(t, cmd, sub)
		for _, name := range []string{"plan", "dry-run"} {
			if subCmd.Flags().Lookup(name) == nil {
				t.Errorf("build %s missing flag --%s", sub, name)
			}
		}
		for _, name := range []string{"eject", "force", "yes"} {
			if subCmd.Flags().Lookup(name) != nil {
				t.Errorf("build %s still registers removed flag --%s", sub, name)
			}
		}
	}
}

func TestSelectors(t *testing.T) {
	tests := []struct {
		name string
		sel  stepSelector
		want map[string]bool // taskName -> in scope
	}{
		{
			name: "images",
			sel:  buildImagesSelector,
			want: map[string]bool{
				"build-images": true, "stage-artifacts": true, "stage-artifacts-api": true,
				"build-charts": false, "generate-sbom": false, "build-projects": false,
			},
		},
		{
			name: "charts",
			sel:  buildChartsSelector,
			want: map[string]bool{"build-charts": true, "build-images": false, "validate-charts": false},
		},
		{
			name: "sbom",
			sel:  buildSbomSelector,
			want: map[string]bool{"generate-sbom": true, "build-charts": false},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for taskName, want := range tt.want {
				got := tt.sel(eject.Step{TaskName: taskName})
				if got != want {
					t.Errorf("%s(%q) = %v, want %v", tt.name, taskName, got, want)
				}
			}
		})
	}
}

func TestBuildProjectsSelector(t *testing.T) {
	tests := []struct {
		name string
		step eject.Step
		want bool
	}{
		{"build-projects", eject.Step{TaskName: "build-projects", Delegated: true}, true},
		{"delegated project", eject.Step{TaskName: "build-svc", Delegated: true}, true},
		{"build-images not delegated", eject.Step{TaskName: "build-images"}, false},
		{"non-build delegated", eject.Step{TaskName: "stage-artifacts", Delegated: true}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := buildProjectsSelector(tt.step); got != tt.want {
				t.Errorf("buildProjectsSelector(%q) = %v, want %v", tt.step.TaskName, got, tt.want)
			}
		})
	}
}

func TestScopeFor(t *testing.T) {
	cmd := eject.Command{Steps: []eject.Step{
		{TaskName: "build-charts"},
		{TaskName: "build-images"},
		{TaskName: "stage-artifacts"},
	}}

	if got := scopeFor(cmd, nil); got != nil {
		t.Errorf("scopeFor(nil selector) = %v, want nil", got)
	}

	got := scopeFor(cmd, buildImagesSelector)
	want := []string{"build-images", "stage-artifacts"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("scopeFor(images) = %v, want %v", got, want)
	}
}

// TestEjectScope verifies that ejectScope resolves the build command and
// narrows it to a sub-command's in-scope task names. A nil selector yields the
// whole-command scope (nil).
func TestEjectScope(t *testing.T) {
	dir := writeTaskfileRepo(t, "version: \"3\"\ntasks: {}\n")

	if got := ejectScope(dir, buildChartsSelector); len(got) != 1 || got[0] != "build-charts" {
		t.Errorf("ejectScope(charts) = %v, want [build-charts]", got)
	}
	if got := ejectScope(dir, buildSbomSelector); len(got) != 1 || got[0] != "generate-sbom" {
		t.Errorf("ejectScope(sbom) = %v, want [generate-sbom]", got)
	}
	if got := ejectScope(dir, nil); got != nil {
		t.Errorf("ejectScope(nil) = %v, want nil", got)
	}
}

// TestBuildPlan_PreviewViaHandle exercises the build command's wiring through
// the shared ejectcli handler: the "build" command name plus a build-charts
// scope must render a --plan preview (labelling the step) and write no files.
func TestBuildPlan_PreviewViaHandle(t *testing.T) {
	dir := writeTaskfileRepo(t, "version: \"3\"\ntasks: {}\n")

	var buf bytes.Buffer
	flags := ejectcli.Flags{Plan: true}
	handled, err := flags.Handle("build", dir, ejectScope(dir, buildChartsSelector), &buf)
	if !handled {
		t.Fatal("expected handled=true")
	}
	if err != nil {
		t.Fatalf("Handle: %v", err)
	}
	if !strings.Contains(buf.String(), "Build charts") {
		t.Errorf("plan preview missing Build charts step:\n%s", buf.String())
	}
	// A plan must not scaffold the sibling taskfile.
	if _, statErr := os.Stat(filepath.Join(dir, "golem-build-tasks.yaml")); statErr == nil {
		t.Error("plan wrote golem-build-tasks.yaml; want no filesystem changes")
	}
}

func TestRunStepOrBuiltin(t *testing.T) {
	origGetwd := getwdFn
	t.Cleanup(func() { getwdFn = origGetwd })

	t.Run("runs ejected task, skips built-in", func(t *testing.T) {
		dir := writeTaskfileRepo(t, "version: \"3\"\ntasks:\n  build-images:\n    cmds:\n      - echo x\n")
		getwdFn = func() (string, error) { return dir, nil }
		var ranTask string
		runner := taskrunner.NewTestTaskRunnerFromRunWithVars(func(_, task string, _ map[string]string) error {
			ranTask = task
			return nil
		})
		builtinCalled := false
		err := runStepOrBuiltin(runner, dir, "build-images", func() error {
			builtinCalled = true
			return nil
		})
		if err != nil {
			t.Fatalf("runStepOrBuiltin: %v", err)
		}
		if ranTask != "build-images" {
			t.Errorf("expected ejected task build-images to run, got %q", ranTask)
		}
		if builtinCalled {
			t.Error("built-in should not run when task overrides the step")
		}
	})

	t.Run("runs built-in when no override", func(t *testing.T) {
		dir := writeTaskfileRepo(t, "version: \"3\"\ntasks: {}\n")
		getwdFn = func() (string, error) { return dir, nil }
		runner := taskrunner.NewTestTaskRunnerFromRunWithVars(func(_, _ string, _ map[string]string) error {
			t.Error("task runner should not be invoked without an override")
			return nil
		})
		builtinCalled := false
		err := runStepOrBuiltin(runner, dir, "build-images", func() error {
			builtinCalled = true
			return nil
		})
		if err != nil {
			t.Fatalf("runStepOrBuiltin: %v", err)
		}
		if !builtinCalled {
			t.Error("built-in should run when no task overrides the step")
		}
	})

	t.Run("nil runner runs built-in", func(t *testing.T) {
		dir := writeTaskfileRepo(t, "version: \"3\"\ntasks:\n  build-images:\n    cmds:\n      - echo x\n")
		getwdFn = func() (string, error) { return dir, nil }
		builtinCalled := false
		err := runStepOrBuiltin(nil, dir, "build-images", func() error {
			builtinCalled = true
			return nil
		})
		if err != nil || !builtinCalled {
			t.Errorf("nil runner should fall back to built-in; called=%v err=%v", builtinCalled, err)
		}
	})
}

// TestRunFullBuild_EjectedTaskOverridesBuiltin verifies the run-path resolver:
// when a build-charts task has been ejected into the managed sibling, the full
// build pipeline runs that task instead of the built-in chart builder.
func TestRunFullBuild_EjectedTaskOverridesBuiltin(t *testing.T) {
	initTestDeps(t)

	workDir, err := getwdFn()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	// Eject build-charts into the managed sibling next to the stub taskfile,
	// and flatten it in via the root taskfile's includes so go-task (and thus
	// the resolver's presence probe) resolves build-charts.
	sibling := "version: \"3\"\ntasks:\n  build-charts:\n    cmds:\n      - echo ejected-charts\n"
	if werr := os.WriteFile(filepath.Join(workDir, "golem-build-tasks.yaml"), []byte(sibling), 0o644); werr != nil {
		t.Fatalf("write sibling: %v", werr)
	}
	root := "version: \"3\"\nincludes:\n  golem-build:\n    taskfile: golem-build-tasks.yaml\n    flatten: true\ntasks: {}\n"
	if werr := os.WriteFile(filepath.Join(workDir, "taskfile.yml"), []byte(root), 0o644); werr != nil {
		t.Fatalf("write root taskfile: %v", werr)
	}

	chartsBuiltin := false
	buildChartsFn = func(string, string, string, string) error {
		chartsBuiltin = true
		return nil
	}
	var ranTasks []string
	runner := taskrunner.NewTestTaskRunnerFromRunWithVars(func(_, task string, _ map[string]string) error {
		ranTasks = append(ranTasks, task)
		return nil
	})

	if _, err := RunFullBuild(runner, true, false); err != nil {
		t.Fatalf("RunFullBuild: %v", err)
	}
	if chartsBuiltin {
		t.Error("built-in buildChartsFn should not run when build-charts is ejected")
	}
	if !contains(ranTasks, "build-charts") {
		t.Errorf("expected ejected build-charts task to run, ran: %v", ranTasks)
	}
}

func contains(haystack []string, needle string) bool {
	for _, s := range haystack {
		if s == needle {
			return true
		}
	}
	return false
}

// TestSbomArgVars verifies that the --generate-sbom state is forwarded to an
// ejected build-images task only when SBOM generation is enabled.
func TestSbomArgVars(t *testing.T) {
	if got := sbomArgVars(false); got != nil {
		t.Errorf("expected nil vars when genSBOM=false, got %v", got)
	}
	got := sbomArgVars(true)
	if got["GENERATE_SBOM_ARG"] != "--generate-sbom" {
		t.Errorf("expected GENERATE_SBOM_ARG=--generate-sbom, got %v", got)
	}
}

// TestRunStepOrBuiltinVars verifies that extra vars (e.g. GENERATE_SBOM_ARG) are
// forwarded to the ejected task alongside SKIP_VALIDATION_ARG.
func TestRunStepOrBuiltinVars(t *testing.T) {
	origGetwd := getwdFn
	origSkip := skipBuildValidation
	t.Cleanup(func() { getwdFn = origGetwd; skipBuildValidation = origSkip })

	dir := writeTaskfileRepo(t, "version: \"3\"\ntasks:\n  build-images:\n    cmds:\n      - echo x\n")
	getwdFn = func() (string, error) { return dir, nil }
	skipBuildValidation = true

	var gotVars map[string]string
	runner := taskrunner.NewTestTaskRunnerFromRunWithVars(func(_, _ string, vars map[string]string) error {
		gotVars = vars
		return nil
	})

	err := runStepOrBuiltinVars(runner, dir, "build-images",
		map[string]string{"GENERATE_SBOM_ARG": "--generate-sbom"}, func() error {
			t.Error("built-in should not run when task overrides the step")
			return nil
		})
	if err != nil {
		t.Fatalf("runStepOrBuiltinVars: %v", err)
	}
	if gotVars["GENERATE_SBOM_ARG"] != "--generate-sbom" {
		t.Errorf("expected GENERATE_SBOM_ARG forwarded, got %v", gotVars)
	}
	if gotVars["SKIP_VALIDATION_ARG"] != "--skip-validation" {
		t.Errorf("expected SKIP_VALIDATION_ARG preserved, got %v", gotVars)
	}
}

// TestRemovedEjectFlags_ErrorCleanly asserts the inline --eject/--force/--yes
// removed flags are not silently accepted: invoking the command with any
// of them fails cleanly with an "unknown flag" error (and never runs the
// pipeline). The registration-level checks assert the flags are absent; this
// asserts the resulting behaviour on the actual command.
func TestRemovedEjectFlags_ErrorCleanly(t *testing.T) {
	for _, flag := range []string{"--eject", "--force", "--yes"} {
		t.Run(flag, func(t *testing.T) {
			cmd := newTestCmd()
			cmd.SetArgs([]string{flag})
			cmd.SilenceUsage = true
			cmd.SilenceErrors = true

			err := cmd.Execute()
			if err == nil {
				t.Fatalf("%s: expected an unknown-flag error, got nil", flag)
			}
			if !strings.Contains(err.Error(), "unknown flag") {
				t.Errorf("%s: error = %q, want it to mention \"unknown flag\"", flag, err.Error())
			}
		})
	}
}
