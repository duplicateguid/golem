package generate

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/generators"

	"github.com/spf13/cobra"
)

// withWorkdir points getwdFn at dir for the duration of a test.
func withWorkdir(t *testing.T, dir string) {
	t.Helper()
	prev := getwdFn
	getwdFn = func() (string, error) { return dir, nil }
	t.Cleanup(func() { getwdFn = prev })
}

// testDeps returns Deps suitable for tests (fixed version, quiet).
func testDeps() Deps {
	return Deps{
		Version: func() string { return "1.2.3" },
		Verbose: func() bool { return false },
	}
}

// specBySub looks up a GeneratorSpec by its subcommand name.
func specBySub(t *testing.T, sub string) GeneratorSpec {
	t.Helper()
	for _, s := range GeneratorSpecs() {
		if s.Sub == sub {
			return s
		}
	}
	t.Fatalf("no GeneratorSpec for %q", sub)
	return GeneratorSpec{}
}

func TestGeneratorSpecs_Surface(t *testing.T) {
	specs := GeneratorSpecs()
	wantSubs := []string{"taskfile", "sonar", "gitignore", "docs", "ci", "docs-workflow"}
	if len(specs) != len(wantSubs) {
		t.Fatalf("got %d specs, want %d", len(specs), len(wantSubs))
	}
	for i, s := range specs {
		if s.Sub != wantSubs[i] {
			t.Errorf("spec[%d].Sub = %q, want %q", i, s.Sub, wantSubs[i])
		}
		if s.Name == "" {
			t.Errorf("spec %q has empty Name", s.Sub)
		}
		if s.New == nil {
			t.Errorf("spec %q has nil New", s.Sub)
		}
	}
}

func TestGeneratorSpecs_NameMatchesGenerator(t *testing.T) {
	ctx := generators.NewWizardContext(t.TempDir())
	for _, s := range GeneratorSpecs() {
		gen := s.New(ctx)
		if gen.Name() != s.Name {
			t.Errorf("spec %q: Name() = %q, want %q", s.Sub, gen.Name(), s.Name)
		}
	}
}

func TestNewGenerateCmd_Structure(t *testing.T) {
	cmd := NewGenerateCmd(testDeps())

	if cmd.PersistentFlags().Lookup("update") == nil {
		t.Error("missing persistent --update flag")
	}
	if cmd.PersistentFlags().Lookup("yes") != nil {
		t.Error("generate must not define a --yes flag")
	}
	// One subcommand per generator spec, plus the aggregate "all" batch.
	wantSubcommands := len(GeneratorSpecs()) + 1
	if len(cmd.Commands()) != wantSubcommands {
		t.Errorf("got %d subcommands, want %d", len(cmd.Commands()), wantSubcommands)
	}
	if findSubcommand(cmd.Commands(), "all") == nil {
		t.Error("missing 'all' subcommand")
	}
}

// findSubcommand returns the child command named use, or nil.
func findSubcommand(cmds []*cobra.Command, use string) *cobra.Command {
	for _, c := range cmds {
		if c.Name() == use {
			return c
		}
	}
	return nil
}

func TestRunGenerator_DetectSkip(t *testing.T) {
	// Empty repo: sonar/taskfile have no projects, so Detect is false and the
	// command exits 0 without writing anything.
	for _, sub := range []string{"sonar", "taskfile"} {
		t.Run(sub, func(t *testing.T) {
			dir := t.TempDir()
			withWorkdir(t, dir)
			if err := runGenerator(testDeps(), specBySub(t, sub), false); err != nil {
				t.Fatalf("runGenerator returned error: %v", err)
			}
			// Nothing should have been created at the repo root.
			entries, err := os.ReadDir(dir)
			if err != nil {
				t.Fatal(err)
			}
			if len(entries) != 0 {
				t.Errorf("expected empty dir, found %d entries", len(entries))
			}
		})
	}
}

func TestRunGenerator_FreshApply_Gitignore(t *testing.T) {
	dir := t.TempDir()
	withWorkdir(t, dir)

	if err := runGenerator(testDeps(), specBySub(t, "gitignore"), false); err != nil {
		t.Fatalf("runGenerator: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, ".gitignore")); err != nil {
		t.Errorf(".gitignore not created: %v", err)
	}
}

func TestRunGenerator_OverwriteGuard_CI(t *testing.T) {
	dir := t.TempDir()
	withWorkdir(t, dir)
	wfDir := filepath.Join(dir, ".github", "workflows")
	if err := os.MkdirAll(wfDir, 0o755); err != nil {
		t.Fatal(err)
	}
	ci := filepath.Join(wfDir, "ci.yaml")
	const sentinel = "# user-edited ci\n"
	if err := os.WriteFile(ci, []byte(sentinel), 0o644); err != nil {
		t.Fatal(err)
	}

	// No --update: existing file must be left untouched, exit 0.
	if err := runGenerator(testDeps(), specBySub(t, "ci"), false); err != nil {
		t.Fatalf("runGenerator (guard) returned error: %v", err)
	}
	got, err := os.ReadFile(ci)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != sentinel {
		t.Errorf("ci.yaml was modified without --update:\n%s", got)
	}

	// --update: file is overwritten from the template.
	if err := runGenerator(testDeps(), specBySub(t, "ci"), true); err != nil {
		t.Fatalf("runGenerator (--update) returned error: %v", err)
	}
	got, err = os.ReadFile(ci)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) == sentinel {
		t.Error("ci.yaml was not overwritten with --update")
	}
}

func TestRunGenerator_DocsGuard(t *testing.T) {
	dir := t.TempDir()
	withWorkdir(t, dir)
	docsDir := filepath.Join(dir, "docs")
	if err := os.MkdirAll(docsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(docsDir, "marker.txt")
	if err := os.WriteFile(marker, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	// No --update on an existing docs/ tree: refuse, exit 0, no managed files.
	if err := runGenerator(testDeps(), specBySub(t, "docs"), false); err != nil {
		t.Fatalf("runGenerator (docs guard) returned error: %v", err)
	}
	if _, err := os.Stat(filepath.Join(docsDir, "layouts")); err == nil {
		t.Error("docs were refreshed without --update")
	}
}

func TestPrepareUpdate_ResetsAutoOverwrite(t *testing.T) {
	ctx := generators.NewWizardContext(t.TempDir())
	spec := specBySub(t, "ci")
	gen := spec.New(ctx)

	prev := generators.AutoOverwrite
	t.Cleanup(func() { generators.AutoOverwrite = prev })

	reset := prepareUpdate(spec, gen, true)
	if !generators.AutoOverwrite {
		t.Error("AutoOverwrite not set during update")
	}
	if reset == nil {
		t.Fatal("expected non-nil reset func")
	}
	reset()
	if generators.AutoOverwrite != prev {
		t.Error("AutoOverwrite not restored after reset")
	}

	// Merge-only specs never toggle global state.
	if got := prepareUpdate(specBySub(t, "gitignore"), gen, true); got != nil {
		t.Error("merge-only spec should return nil reset func")
	}
}

func TestGuardMessage_KeepMarkerAware(t *testing.T) {
	dir := t.TempDir()
	wfDir := filepath.Join(dir, ".github", "workflows")
	if err := os.MkdirAll(wfDir, 0o755); err != nil {
		t.Fatal(err)
	}
	ci := filepath.Join(wfDir, "ci.yaml")
	spec := specBySub(t, "ci")

	// Unmarked file → "re-run with --update".
	if err := os.WriteFile(ci, []byte("name: ci\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if msg := guardMessage(spec, dir); !strings.Contains(msg, "--update") {
		t.Errorf("unmarked guard message should mention --update: %q", msg)
	}

	// Keep-marked file → points at the marker, not --update.
	if err := os.WriteFile(ci, []byte(generators.GolemKeepMarker+" — keep\nname: ci\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	msg := guardMessage(spec, dir)
	if !strings.Contains(msg, "golem:keep") {
		t.Errorf("keep-marked guard message should mention the marker: %q", msg)
	}
}

func TestRunGenerator_GetwdError(t *testing.T) {
	prev := getwdFn
	getwdFn = func() (string, error) { return "", os.ErrPermission }
	t.Cleanup(func() { getwdFn = prev })

	err := runGenerator(testDeps(), specBySub(t, "gitignore"), false)
	if err == nil {
		t.Fatal("expected error when working directory cannot be determined")
	}
	if !strings.Contains(err.Error(), "working directory") {
		t.Errorf("error = %q, want it to mention the working directory", err)
	}
}

func TestVersion(t *testing.T) {
	if got := version(Deps{}); got != "dev" {
		t.Errorf("version(nil) = %q, want %q", got, "dev")
	}
	if got := version(Deps{Version: func() string { return "  v9.9.9  " }}); got != "v9.9.9" {
		t.Errorf("version() = %q, want trimmed %q", got, "v9.9.9")
	}
}

func TestReason(t *testing.T) {
	if got := reason(GeneratorSpec{skipReason: "no projects"}); got != "no projects" {
		t.Errorf("reason() = %q, want the spec reason", got)
	}
	if got := reason(GeneratorSpec{}); got != "not applicable to this repository" {
		t.Errorf("reason() default = %q", got)
	}
}

func TestGuardRefuses(t *testing.T) {
	dir := t.TempDir()
	tests := []struct {
		name   string
		spec   GeneratorSpec
		update bool
		want   bool
	}{
		{"update bypasses guard", GeneratorSpec{guardTarget: func(string) string { return dir }}, true, false},
		{"no guard target", GeneratorSpec{}, false, false},
		{"empty guard target", GeneratorSpec{guardTarget: func(string) string { return "" }}, false, false},
		{"missing target", GeneratorSpec{guardTarget: func(string) string { return filepath.Join(dir, "nope") }}, false, false},
		{"existing target", GeneratorSpec{guardTarget: func(string) string { return dir }}, false, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := guardRefuses(tt.spec, dir, tt.update); got != tt.want {
				t.Errorf("guardRefuses = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestNoticeIfNoOp(t *testing.T) {
	// Exercises both the default-hint and custom-hint branches; the function
	// only prints, so we assert it runs without panicking for each path.
	noticeIfNoOp(GeneratorSpec{Sub: "a", Mode: updateMergeOnly}, true)
	noticeIfNoOp(GeneratorSpec{Sub: "b", Mode: updateMergeOnly, noOpHint: "already merged"}, true)
	noticeIfNoOp(GeneratorSpec{Sub: "c", Mode: updateOverwriteGuarded}, true)
	noticeIfNoOp(GeneratorSpec{Sub: "d", Mode: updateMergeOnly}, false)
}
