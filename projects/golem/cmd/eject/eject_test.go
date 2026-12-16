package eject

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/generators"

	"github.com/spf13/cobra"
)

// testDeps returns Deps suitable for tests (fixed version, quiet).
func testDeps() Deps {
	return Deps{
		Version: func() string { return "5.0.0" },
		Verbose: func() bool { return false },
	}
}

// withPlan points planFn at a fixed plan for the duration of a test, so the
// wiring is exercised without touching the filesystem.
func withPlan(t *testing.T, plan []generators.RenderedFile, err error) {
	t.Helper()
	prev := planFn
	planFn = func(Deps) ([]generators.RenderedFile, error) { return plan, err }
	t.Cleanup(func() { planFn = prev })
}

// specBySub looks up an ejectSpec by its subcommand name.
func specBySub(t *testing.T, sub string) ejectSpec {
	t.Helper()
	for _, s := range ejectSpecs() {
		if s.sub == sub {
			return s
		}
	}
	t.Fatalf("no ejectSpec for %q", sub)
	return ejectSpec{}
}

// samplePlan is a synthetic render plan covering a managed taskfile section and
// two workflow whole-file artifacts.
func samplePlan() []generators.RenderedFile {
	return []generators.RenderedFile{
		{
			Path: "taskfile.yml",
			Kind: generators.KindTaskfile,
			Mode: generators.WriteModeMerge,
			Units: []generators.RenderedUnit{
				{Name: "build-projects", Content: []byte("cmds: [echo build]\n"), Managed: true},
			},
		},
		{
			Path:    ".github/workflows/ci.yaml",
			Content: []byte("name: ci\n"),
			Kind:    generators.KindWorkflow,
			Mode:    generators.WriteModeOverwriteGuarded,
		},
		{
			Path:    ".github/workflows/documentation.yaml",
			Content: []byte("name: docs\n"),
			Kind:    generators.KindWorkflow,
			Mode:    generators.WriteModeOverwriteGuarded,
		},
	}
}

func TestEjectSpecs_Surface(t *testing.T) {
	specs := ejectSpecs()
	wantSubs := []string{"task", "workflow"}
	if len(specs) != len(wantSubs) {
		t.Fatalf("got %d specs, want %d", len(specs), len(wantSubs))
	}
	for i, s := range specs {
		if s.sub != wantSubs[i] {
			t.Errorf("spec[%d].sub = %q, want %q", i, s.sub, wantSubs[i])
		}
		if s.short == "" || s.long == "" || s.noun == "" {
			t.Errorf("spec %q has empty short/long/noun", s.sub)
		}
		if s.names == nil {
			t.Errorf("spec %q has nil names", s.sub)
		}
		if s.resolve == nil {
			t.Errorf("spec %q has nil resolve", s.sub)
		}
	}
}

func TestNewEjectCmd_Structure(t *testing.T) {
	cmd := NewEjectCmd(testDeps())

	if cmd.Use != "eject" {
		t.Errorf("parent Use = %q, want %q", cmd.Use, "eject")
	}
	// task + workflow (from ejectSpecs) plus the standalone `ci` expander.
	if want := len(ejectSpecs()) + 1; len(cmd.Commands()) != want {
		t.Fatalf("got %d subcommands, want %d", len(cmd.Commands()), want)
	}
	for _, sub := range []string{"task", "workflow"} {
		child, _, err := cmd.Find([]string{sub})
		if err != nil {
			t.Fatalf("subcommand %q not found: %v", sub, err)
		}
		if child.ValidArgsFunction == nil {
			t.Errorf("subcommand %q missing ValidArgsFunction (native completion)", sub)
		}
		if child.RunE == nil {
			t.Errorf("subcommand %q missing RunE", sub)
		}
		if child.Args == nil {
			t.Errorf("subcommand %q missing Args validator", sub)
		}
	}
	// eject is core wiring: it must not define plugin-style flags.
	if cmd.PersistentFlags().Lookup("update") != nil {
		t.Error("eject must not define an --update flag")
	}
	// Each subcommand exposes the conflict/re-seed flags.
	for _, sub := range []string{"task", "workflow"} {
		child, _, err := cmd.Find([]string{sub})
		if err != nil {
			t.Fatalf("subcommand %q not found: %v", sub, err)
		}
		for _, flag := range []string{"force", "yes"} {
			if child.Flags().Lookup(flag) == nil {
				t.Errorf("subcommand %q missing --%s flag", sub, flag)
			}
		}
	}
}

// TestEjectTask_ForceFlags exercises the --force/--yes wiring end-to-end through
// the command tree against a throwaway repo whose root and override both define
// the same task (a collision).
func TestEjectTask_ForceFlags(t *testing.T) {
	const root = `version: "3"

tasks:
  build-projects:
    desc: root customized
    cmds:
      - echo root
`
	const sibling = `version: "3"

tasks:
  build-projects:
    desc: sibling customized
    cmds:
      - echo sibling
`
	setup := func(t *testing.T) string {
		t.Helper()
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "taskfile.yml"), []byte(root), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "golem-tasks.yaml"), []byte(sibling), 0o644); err != nil {
			t.Fatal(err)
		}
		prev := getwdFn
		getwdFn = func() (string, error) { return dir, nil }
		t.Cleanup(func() { getwdFn = prev })
		return dir
	}

	t.Run("collision without force aborts", func(t *testing.T) {
		withPlan(t, samplePlan(), nil)
		dir := setup(t)
		cmd := NewEjectCmd(testDeps())
		cmd.SetOut(&bytes.Buffer{})
		cmd.SetErr(&bytes.Buffer{})
		cmd.SetArgs([]string{"task", "build-projects"})
		err := cmd.Execute()
		if err == nil {
			t.Fatal("expected a collision error without --force")
		}
		if !strings.Contains(err.Error(), "--force") {
			t.Errorf("error = %q, want it to mention --force", err)
		}
		if got := readSibling(t, dir); !strings.Contains(got, "sibling customized") {
			t.Errorf("override was modified on abort:\n%s", got)
		}
	})

	t.Run("force with yes re-seeds", func(t *testing.T) {
		withPlan(t, samplePlan(), nil)
		dir := setup(t)
		cmd := NewEjectCmd(testDeps())
		cmd.SetOut(&bytes.Buffer{})
		cmd.SetErr(&bytes.Buffer{})
		cmd.SetArgs([]string{"task", "build-projects", "--force", "--yes"})
		if err := cmd.Execute(); err != nil {
			t.Fatalf("force re-seed: %v", err)
		}
		sib := readSibling(t, dir)
		if !strings.Contains(sib, "echo build") || strings.Contains(sib, "sibling customized") {
			t.Errorf("override not re-seeded to the fresh default:\n%s", sib)
		}
		if rootOut := readRoot(t, dir); strings.Contains(rootOut, "build-projects:") {
			t.Errorf("re-seeded task still present in root:\n%s", rootOut)
		}
	})
}

// readSibling / readRoot read the managed override and root taskfiles from dir.
func readSibling(t *testing.T, dir string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, "golem-tasks.yaml"))
	if err != nil {
		t.Fatalf("reading override: %v", err)
	}
	return string(data)
}

func readRoot(t *testing.T, dir string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, "taskfile.yml"))
	if err != nil {
		t.Fatalf("reading root: %v", err)
	}
	return string(data)
}

func TestNewEjectCmd_TooManyArgs(t *testing.T) {
	withPlan(t, samplePlan(), nil)
	cmd := NewEjectCmd(testDeps())
	cmd.SetOut(&bytes.Buffer{})
	cmd.SetErr(&bytes.Buffer{})
	cmd.SetArgs([]string{"task", "a", "b"})
	if err := cmd.Execute(); err == nil {
		t.Fatal("expected error for more than one positional arg")
	}
}

func TestRunEject(t *testing.T) {
	tests := []struct {
		name       string
		sub        string
		args       []string
		wantErr    bool
		wantOutHas string
		wantErrHas string
	}{
		{name: "task list", sub: "task", args: nil, wantOutHas: "build-projects"},
		{name: "task known", sub: "task", args: []string{"build-projects"}, wantOutHas: "golem-tasks.yaml"},
		{name: "task unknown", sub: "task", args: []string{"nope"}, wantErr: true, wantErrHas: "unknown task step"},
		{name: "workflow list", sub: "workflow", args: nil, wantOutHas: "ci.yaml"},
		{name: "workflow known", sub: "workflow", args: []string{"ci.yaml"}, wantOutHas: ".github/workflows/ci.yaml"},
		{name: "workflow unknown", sub: "workflow", args: []string{"nope.yaml"}, wantErr: true, wantErrHas: "unknown workflow"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			withPlan(t, samplePlan(), nil)
			// The real `eject task` engine writes into the working directory;
			// point it at a throwaway repo so the wiring test never touches the
			// source tree. List/unknown/workflow cases perform no writes.
			prevWd := getwdFn
			getwdFn = func() (string, error) { return t.TempDir(), nil }
			t.Cleanup(func() { getwdFn = prevWd })
			var out bytes.Buffer
			cmd := &cobra.Command{}
			cmd.SetOut(&out)

			err := runEject(cmd, testDeps(), specBySub(t, tt.sub), tt.args)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("expected error, got nil (out=%q)", out.String())
				}
				if !strings.Contains(err.Error(), tt.wantErrHas) {
					t.Errorf("error = %q, want it to contain %q", err, tt.wantErrHas)
				}
				return
			}
			if err != nil {
				t.Fatalf("runEject returned error: %v", err)
			}
			if !strings.Contains(out.String(), tt.wantOutHas) {
				t.Errorf("output = %q, want it to contain %q", out.String(), tt.wantOutHas)
			}
		})
	}
}

// TestRunEject_WorkflowWritesAndOwns exercises the full workflow eject wiring:
// runEject resolves ci.yaml and the workflow engine writes it and stamps the
// keep marker so it becomes owned, idempotently.
func TestRunEject_WorkflowWritesAndOwns(t *testing.T) {
	withPlan(t, samplePlan(), nil)
	root := t.TempDir()
	prevWd := getwdFn
	getwdFn = func() (string, error) { return root, nil }
	t.Cleanup(func() { getwdFn = prevWd })

	var out bytes.Buffer
	cmd := &cobra.Command{}
	cmd.SetOut(&out)

	if err := runEject(cmd, testDeps(), specBySub(t, "workflow"), []string{"ci.yaml"}); err != nil {
		t.Fatalf("runEject returned error: %v", err)
	}

	if !generators.IsOwned(generators.OwnershipTarget{Root: root, Path: ".github/workflows/ci.yaml", Kind: generators.KindWorkflow}) {
		t.Fatalf("ejected workflow is not owned")
	}
	if !strings.Contains(out.String(), "Ejected workflow") {
		t.Errorf("output = %q, want an eject summary", out.String())
	}

	// A second run is an idempotent no-op reporting the workflow is owned.
	out.Reset()
	if err := runEject(cmd, testDeps(), specBySub(t, "workflow"), []string{"ci.yaml"}); err != nil {
		t.Fatalf("second runEject returned error: %v", err)
	}
	if !strings.Contains(out.String(), "already ejected") {
		t.Errorf("second run output = %q, want an already-ejected notice", out.String())
	}
}

func TestRunEject_EmptyPlan(t *testing.T) {
	tests := []struct {
		name    string
		sub     string
		args    []string
		wantErr bool
		wantHas string
	}{
		{name: "task list empty", sub: "task", args: nil, wantHas: "No ejectable task steps"},
		{name: "task arg empty", sub: "task", args: []string{"x"}, wantErr: true, wantHas: "no ejectable task steps"},
		{name: "workflow list empty", sub: "workflow", args: nil, wantHas: "No ejectable workflows"},
		{name: "workflow arg empty", sub: "workflow", args: []string{"x"}, wantErr: true, wantHas: "no ejectable workflows"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			withPlan(t, nil, nil)
			var out bytes.Buffer
			cmd := &cobra.Command{}
			cmd.SetOut(&out)

			err := runEject(cmd, testDeps(), specBySub(t, tt.sub), tt.args)
			if tt.wantErr {
				if err == nil {
					t.Fatal("expected error for arg against empty plan")
				}
				if !strings.Contains(err.Error(), tt.wantHas) {
					t.Errorf("error = %q, want %q", err, tt.wantHas)
				}
				return
			}
			if err != nil {
				t.Fatalf("runEject returned error: %v", err)
			}
			if !strings.Contains(out.String(), tt.wantHas) {
				t.Errorf("output = %q, want %q", out.String(), tt.wantHas)
			}
		})
	}
}

func TestRunEject_PlanError(t *testing.T) {
	withPlan(t, nil, os.ErrPermission)
	cmd := &cobra.Command{}
	cmd.SetOut(&bytes.Buffer{})
	err := runEject(cmd, testDeps(), specBySub(t, "task"), nil)
	if err == nil {
		t.Fatal("expected error when the plan fails to render")
	}
	if !strings.Contains(err.Error(), "render plan") {
		t.Errorf("error = %q, want it to mention render plan", err)
	}
}

func TestCompleteNames(t *testing.T) {
	withPlan(t, samplePlan(), nil)
	fn := completeNames(testDeps(), specBySub(t, "workflow"))

	got, directive := fn(nil, nil, "")
	if directive != cobra.ShellCompDirectiveNoFileComp {
		t.Errorf("directive = %v, want NoFileComp", directive)
	}
	want := []string{"ci.yaml", "documentation.yaml"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("completions = %v, want %v", got, want)
	}

	// A second positional argument yields no completions.
	if names, _ := fn(nil, []string{"ci.yaml"}, ""); names != nil {
		t.Errorf("expected no completions for a second arg, got %v", names)
	}
}

func TestCompleteNames_PlanError(t *testing.T) {
	withPlan(t, nil, os.ErrPermission)
	fn := completeNames(testDeps(), specBySub(t, "task"))
	if names, directive := fn(nil, nil, ""); names != nil || directive != cobra.ShellCompDirectiveNoFileComp {
		t.Errorf("plan error should yield (nil, NoFileComp), got (%v, %v)", names, directive)
	}
}

func TestResolveKindUnit(t *testing.T) {
	plan := samplePlan()
	seed, file, ok := resolveKindUnit(generators.KindTaskfile)(plan, "build-projects")
	if !ok {
		t.Fatal("expected build-projects to resolve")
	}
	if file != "taskfile.yml" {
		t.Errorf("file = %q, want taskfile.yml", file)
	}
	if len(seed) == 0 {
		t.Error("expected non-empty seed content")
	}
	if _, _, ok := resolveKindUnit(generators.KindTaskfile)(plan, "absent"); ok {
		t.Error("absent name should not resolve")
	}
}

func TestResolveWorkflow(t *testing.T) {
	plan := samplePlan()
	seed, file, ok := resolveWorkflow(plan, "documentation.yaml")
	if !ok {
		t.Fatal("expected documentation.yaml to resolve")
	}
	if file != ".github/workflows/documentation.yaml" {
		t.Errorf("file = %q, want the workflow path", file)
	}
	if !bytes.Equal(seed, []byte("name: docs\n")) {
		t.Errorf("seed = %q, want the whole-file content", seed)
	}
	if _, _, ok := resolveWorkflow(plan, "missing.yaml"); ok {
		t.Error("missing workflow should not resolve")
	}
}

func TestPlanFn_GetwdError(t *testing.T) {
	prev := getwdFn
	getwdFn = func() (string, error) { return "", os.ErrPermission }
	t.Cleanup(func() { getwdFn = prev })

	if _, err := planFn(testDeps()); err == nil {
		t.Fatal("expected error when the working directory cannot be determined")
	}
}

func TestPlanFn_RendersFromDisk(t *testing.T) {
	// planFn renders the applicable generators to memory against the working
	// directory without writing anything. Exercise it end-to-end against a
	// throwaway repo and assert a well-formed plan (never asserting the repo
	// contents change — this wiring performs no filesystem writes).
	dir := t.TempDir()
	prev := getwdFn
	getwdFn = func() (string, error) { return dir, nil }
	t.Cleanup(func() { getwdFn = prev })

	plan, err := planFn(testDeps())
	if err != nil {
		t.Fatalf("planFn returned error: %v", err)
	}
	for i := range plan {
		if plan[i].Path == "" {
			t.Errorf("rendered file %d has an empty Path", i)
		}
	}
	// The dir must be untouched: rendering is read-only.
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Errorf("planFn wrote to the working directory: found %d entries", len(entries))
	}
}

func TestPlanFn_SuppressesRenderNoise(t *testing.T) {
	// A repo with a project and an existing taskfile makes the taskfile
	// generator emit "already exists, skipping" merge notices through the shared
	// printer while rendering. planFn must swallow them so they never reach
	// stdout — otherwise they corrupt shell-completion output.
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "projects", "foo"), 0o755); err != nil {
		t.Fatal(err)
	}
	taskfile := "version: '3'\ntasks:\n  build-projects:\n    cmds:\n      - echo hi\n"
	if err := os.WriteFile(filepath.Join(dir, "taskfile.yml"), []byte(taskfile), 0o644); err != nil {
		t.Fatal(err)
	}
	prev := getwdFn
	getwdFn = func() (string, error) { return dir, nil }
	t.Cleanup(func() { getwdFn = prev })

	// Redirect os.Stdout and re-point the printer sink at it, so anything the
	// render prints would land in the pipe if it were not suppressed.
	origStdout := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = w
	generators.ResetOutput()
	t.Cleanup(func() { os.Stdout = origStdout; generators.ResetOutput() })

	_, planErr := planFn(testDeps())
	_ = w.Close()
	os.Stdout = origStdout
	if planErr != nil {
		t.Fatalf("planFn: %v", planErr)
	}
	var buf bytes.Buffer
	if _, err := io.Copy(&buf, r); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(buf.String(), "already exists, skipping") {
		t.Errorf("planFn leaked render notices to stdout:\n%s", buf.String())
	}
}

func TestVersion(t *testing.T) {
	if got := version(Deps{}); got != "dev" {
		t.Errorf("version(nil) = %q, want %q", got, "dev")
	}
	if got := version(Deps{Version: func() string { return "  5.0.0  " }}); got != "5.0.0" {
		t.Errorf("version() = %q, want trimmed %q", got, "5.0.0")
	}
}
