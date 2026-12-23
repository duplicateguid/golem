package generators

import (
	"bytes"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// buildDetectedRepo creates a minimal but fully detectable repo skeleton under a
// fresh temp dir: one Go project, one chart, and one container. It returns the
// repo root and a WizardContext scanned from it. No generated artifacts are
// written, so every merge generator renders its "create" content.
func buildDetectedRepo(t *testing.T) (string, *WizardContext) {
	t.Helper()
	root := t.TempDir()

	writeRepoFile(t, root, filepath.Join("projects", "api", "go.mod"), "module api\n\ngo 1.23\n")
	writeRepoFile(t, root, filepath.Join("helm-charts", "my-chart", "Chart.yaml"), "apiVersion: v2\nname: my-chart\nversion: 0.1.0\n")
	writeRepoFile(t, root, filepath.Join("images", "svc", "Dockerfile"), "FROM scratch\n")

	ctx := NewWizardContext(root)
	ctx.MajorVersion = "5"
	return root, ctx
}

// writeRepoFile writes content to a repo-relative path, creating parents.
func writeRepoFile(t *testing.T, root, rel, content string) {
	t.Helper()
	path := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatalf("mkdir for %s: %v", rel, err)
	}
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatalf("write %s: %v", rel, err)
	}
}

// snapshotTree records every entry under root keyed by repo-relative path, so a
// later comparison can prove nothing was written.
//
// Directories are recorded too, mapped to dirMarker. That is not tidiness: a
// generator's Render contract is that it writes *nothing* to the tree, and a
// file-only snapshot cannot see a directory being created. With directories
// omitted, making Render prepare its own output directory left the whole
// package green — the assertion that Render "leaves the repo tree untouched"
// was structurally blind to a whole class of write.
func snapshotTree(t *testing.T, root string) map[string]string {
	t.Helper()
	snap := make(map[string]string)
	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, relErr := filepath.Rel(root, path)
		if relErr != nil {
			return relErr
		}
		if rel == "." {
			return nil
		}
		if info.IsDir() {
			snap[rel] = dirMarker
			return nil
		}
		data, readErr := os.ReadFile(path)
		if readErr != nil {
			return readErr
		}
		snap[rel] = string(data)
		return nil
	})
	if err != nil {
		t.Fatalf("snapshot walk: %v", err)
	}
	return snap
}

// dirMarker stands in for a directory's contents in a tree snapshot. It is not a
// legal file body, so a directory can never compare equal to a file at the same
// path.
const dirMarker = "\x00<dir>"

func TestWriteModeString(t *testing.T) {
	cases := []struct {
		mode WriteMode
		want string
	}{
		{WriteModeCreate, "create"},
		{WriteModeMerge, "merge"},
		{WriteModeOverwriteGuarded, "overwrite-guarded"},
		{WriteMode(99), "unknown"},
	}
	for _, tc := range cases {
		if got := tc.mode.String(); got != tc.want {
			t.Errorf("WriteMode(%d).String() = %q, want %q", int(tc.mode), got, tc.want)
		}
	}
}

// Ownership predicate coverage lives in ownership_test.go, alongside the model.

func TestUnitsFromContentParsesManagedSections(t *testing.T) {
	begin := SectionBeginMarker(MarkerStyleHash, "set-version", "5.0.0")
	end := SectionEndMarker(MarkerStyleHash, "set-version")
	content := []byte("name: ci\n" + begin + "\n  run: echo hi\n" + end + "\ntrailer: true\n")

	units := unitsFromContent(".github/workflows/ci.yaml", content)
	if len(units) != 1 {
		t.Fatalf("expected 1 unit, got %d", len(units))
	}
	if units[0].Name != "set-version" {
		t.Errorf("unit name = %q, want set-version", units[0].Name)
	}
	if !units[0].Managed {
		t.Error("unit should be Managed")
	}
	if string(units[0].Content) != "  run: echo hi\n" {
		t.Errorf("unit content = %q", string(units[0].Content))
	}
}

func TestUnitsFromContentNoSections(t *testing.T) {
	if units := unitsFromContent("taskfile.yml", []byte("version: \"3\"\ntasks: {}\n")); units != nil {
		t.Errorf("expected nil units, got %v", units)
	}
}

// TestRenderPlanIsReadOnly renders the full plan against a repo whose entire
// tree has been made read-only, proving RenderPlan performs zero writes, and
// asserts the tree is byte-for-byte unchanged afterwards.
//
// The load-bearing check is the snapshot comparison: the set of files and their
// contents before versus after. The read-only chmod is defence in depth only.
// It is inert under uid 0, where CI runs, and locally it can even mask a
// regression: an injected write fails on the read-only tree, a discarded `_ =`
// error hides that failure, and the snapshot still matches. Keep both, and never
// delete the snapshot in favour of the chmod.
func TestRenderPlanIsReadOnly(t *testing.T) {
	root, ctx := buildDetectedRepo(t)

	// Seed a kept workflow so we can assert Owned is surfaced from disk.
	writeRepoFile(t, root, filepath.Join(".github", "workflows", "ci.yaml"),
		GolemKeepLine+"\nname: ci\n")

	before := snapshotTree(t, root)

	restore := makeTreeReadOnly(t, root)
	defer restore()

	plan, err := RenderPlan(ctx)
	if err != nil {
		t.Fatalf("RenderPlan: %v", err)
	}
	if len(plan) == 0 {
		t.Fatal("RenderPlan returned no files")
	}

	restore()
	after := snapshotTree(t, root)
	assertSnapshotsEqual(t, before, after)

	assertPlanContainsKinds(t, plan, "taskfile", "sonar", "gitignore", "workflow", "docs")
	assertCIOwned(t, plan)
}

// makeTreeReadOnly strips write bits from every dir and file under root and
// returns a restore func (also safe to call before the deferred cleanup).
//
// Permission bits do not constrain uid 0. A test that relies on this
// helper to make an operation fail must skip under root; a test that uses it
// to prove "no writes" must rest on a before/after snapshot, not on the chmod.
func makeTreeReadOnly(t *testing.T, root string) func() {
	t.Helper()
	var dirs, files []string
	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			dirs = append(dirs, path)
		} else {
			files = append(files, path)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk for chmod: %v", err)
	}
	for _, f := range files {
		_ = os.Chmod(f, 0444)
	}
	// Chmod directories deepest-first so traversal stays possible meanwhile.
	sort.Sort(sort.Reverse(sort.StringSlice(dirs)))
	for _, d := range dirs {
		_ = os.Chmod(d, 0555)
	}
	return func() {
		for _, d := range dirs {
			_ = os.Chmod(d, 0755)
		}
		for _, f := range files {
			_ = os.Chmod(f, 0644)
		}
	}
}

// assertSnapshotsEqual fails when the tree differs from an earlier snapshot,
// naming every path that appeared, vanished or changed. It reports the specific
// path rather than a count, so a regression names the entry it touched.
func assertSnapshotsEqual(t *testing.T, before, after map[string]string) {
	t.Helper()
	for path, content := range before {
		got, ok := after[path]
		if !ok {
			t.Errorf("%s disappeared; the tree should have been left as found", path)
			continue
		}
		if got != content {
			t.Errorf("%s changed: got %q, want %q", path, got, content)
		}
	}
	for path := range after {
		if _, ok := before[path]; !ok {
			t.Errorf("%s was created; the tree should have been left as found", path)
		}
	}
}

func assertPlanContainsKinds(t *testing.T, plan []RenderedFile, kinds ...string) {
	t.Helper()
	seen := make(map[string]bool)
	for _, f := range plan {
		seen[f.Kind] = true
	}
	for _, k := range kinds {
		if !seen[k] {
			t.Errorf("plan missing kind %q", k)
		}
	}
}

func assertCIOwned(t *testing.T, plan []RenderedFile) {
	t.Helper()
	for _, f := range plan {
		if f.Path == filepath.Join(".github", "workflows", "ci.yaml") {
			if !f.Owned {
				t.Error("ci.yaml should be Owned (on-disk keep marker present)")
			}
			return
		}
	}
	t.Error("ci.yaml not found in plan")
}

// TestRenderPlanFileModesAndOwnership asserts RenderPlan reports the correct
// WriteMode per managed artifact and that, against a fresh repo with no
// generated files on disk, no file is reported as Owned. It is the per-file
// plan-contents complement to TestRenderPlanIsReadOnly (which proves zero
// writes and the expected kinds).
func TestRenderPlanFileModesAndOwnership(t *testing.T) {
	_, ctx := buildDetectedRepo(t)

	plan, err := RenderPlan(ctx)
	if err != nil {
		t.Fatalf("RenderPlan: %v", err)
	}
	if len(plan) == 0 {
		t.Fatal("RenderPlan returned no files")
	}

	byPath := make(map[string]RenderedFile, len(plan))
	for _, f := range plan {
		byPath[f.Path] = f
		// Nothing was generated on disk, so nothing is user-owned.
		if f.Owned {
			t.Errorf("file %s reported Owned in a repo with no generated files", f.Path)
		}
	}

	wantModes := []struct {
		path string
		mode WriteMode
	}{
		{"taskfile.yml", WriteModeCreate}, // no taskfile on disk → create
		{".gitignore", WriteModeMerge},
		{"sonar-project.properties", WriteModeMerge},
		{filepath.Join(".github", "workflows", "ci.yaml"), WriteModeOverwriteGuarded},
	}
	for _, w := range wantModes {
		f, ok := byPath[w.path]
		if !ok {
			t.Errorf("plan missing expected file %s", w.path)
			continue
		}
		if f.Mode != w.mode {
			t.Errorf("%s mode = %s, want %s", w.path, f.Mode, w.mode)
		}
	}
}

// TestRenderPlanOwnedSurfacedPerFile asserts Owned is populated per file from
// the on-disk keep marker: a kept artifact is Owned, its unkept siblings are
// not.
func TestRenderPlanOwnedSurfacedPerFile(t *testing.T) {
	root, ctx := buildDetectedRepo(t)
	// Seed a kept ci.yaml; leave every other artifact unwritten.
	writeRepoFile(t, root, filepath.Join(".github", "workflows", "ci.yaml"),
		GolemKeepLine+"\nname: ci\n")

	plan, err := RenderPlan(ctx)
	if err != nil {
		t.Fatalf("RenderPlan: %v", err)
	}

	ciPath := filepath.Join(".github", "workflows", "ci.yaml")
	sawCI := false
	for _, f := range plan {
		switch f.Path {
		case ciPath:
			sawCI = true
			if !f.Owned {
				t.Error("kept ci.yaml should be Owned")
			}
		default:
			if f.Owned {
				t.Errorf("unkept file %s should not be Owned", f.Path)
			}
		}
	}
	if !sawCI {
		t.Fatal("ci.yaml missing from plan")
	}
}

// renderableGenerator pairs a generator with a label for the byte-identity
// table test.
type renderableGenerator struct {
	name string
	new  func(ctx *WizardContext) Generator
}

// TestRenderMatchesGenerateBytes proves each generator's pure Render path is
// byte-identical to what Generate writes to disk. For each generator Render is
// captured first (fresh repo, no artifacts written), then Generate runs against
// the same repo and every rendered file is compared to its on-disk counterpart.
func TestRenderMatchesGenerateBytes(t *testing.T) {
	gens := []renderableGenerator{
		{"ci", func(ctx *WizardContext) Generator { return NewCIOrchestratorGenerator(ctx) }},
		{"docs-workflow", func(ctx *WizardContext) Generator { return NewGHPagesWorkflowGenerator(ctx) }},
		{"sonar", func(ctx *WizardContext) Generator { return NewSonarGenerator(ctx) }},
		{"gitignore", func(_ *WizardContext) Generator { return NewGitignoreGenerator(nil) }},
		{"taskfile", func(ctx *WizardContext) Generator { return NewTaskfileGenerator(ctx) }},
		{"docs", func(_ *WizardContext) Generator { return NewDocsGenerator() }},
	}

	for _, g := range gens {
		t.Run(g.name, func(t *testing.T) {
			root, ctx := buildDetectedRepo(t)

			renderGen := g.new(ctx)
			renderGen.SetConfirmed(true)
			renderer, ok := renderGen.(Renderer)
			if !ok {
				t.Fatalf("generator %s does not implement Renderer", renderGen.Name())
			}
			rendered, err := renderer.Render(root)
			if err != nil {
				t.Fatalf("%s: Render: %v", g.name, err)
			}
			if len(rendered) == 0 {
				t.Fatalf("%s: Render produced no files", g.name)
			}

			writeGen := g.new(ctx)
			writeGen.SetConfirmed(true)
			if err := writeGen.Generate(root); err != nil {
				t.Fatalf("%s: Generate: %v", g.name, err)
			}
			assertRenderedFilesOnDisk(t, root, rendered)
		})
	}
}

// assertRenderedFilesOnDisk checks each create/merge/overwrite rendered file is
// byte-identical to the file Generate wrote under root.
func assertRenderedFilesOnDisk(t *testing.T, root string, rendered []RenderedFile) {
	t.Helper()
	for _, f := range rendered {
		disk, err := os.ReadFile(filepath.Join(root, f.Path))
		if err != nil {
			t.Errorf("rendered file %s not written by Generate: %v", f.Path, err)
			continue
		}
		if string(disk) != string(f.Content) {
			t.Errorf("rendered content for %s differs from Generate output:\n--- rendered ---\n%s\n--- disk ---\n%s",
				f.Path, string(f.Content), string(disk))
		}
	}
}

// TestRenderNoWritesPerGenerator asserts each generator's Render leaves the repo
// tree untouched, table-driven across every Renderer.
func TestRenderNoWritesPerGenerator(t *testing.T) {
	gens := []renderableGenerator{
		{"ci", func(ctx *WizardContext) Generator { return NewCIOrchestratorGenerator(ctx) }},
		{"docs-workflow", func(ctx *WizardContext) Generator { return NewGHPagesWorkflowGenerator(ctx) }},
		{"sonar", func(ctx *WizardContext) Generator { return NewSonarGenerator(ctx) }},
		{"gitignore", func(_ *WizardContext) Generator { return NewGitignoreGenerator(nil) }},
		{"taskfile", func(ctx *WizardContext) Generator { return NewTaskfileGenerator(ctx) }},
		{"docs", func(_ *WizardContext) Generator { return NewDocsGenerator() }},
	}
	for _, g := range gens {
		t.Run(g.name, func(t *testing.T) {
			root, ctx := buildDetectedRepo(t)
			before := snapshotTree(t, root)

			gen := g.new(ctx)
			gen.SetConfirmed(true)
			renderer, ok := gen.(Renderer)
			if !ok {
				t.Fatalf("generator %s does not implement Renderer", gen.Name())
			}
			if _, err := renderer.Render(root); err != nil {
				t.Fatalf("Render: %v", err)
			}

			after := snapshotTree(t, root)
			assertSnapshotsEqual(t, before, after)
		})
	}
}

// TestRenderTaskfileMergeRepresentsResult asserts a merge generator renders the
// full would-be merge result (not just an overwrite blob) for an existing file.
func TestRenderTaskfileMergeRepresentsResult(t *testing.T) {
	root, ctx := buildDetectedRepo(t)
	writeRepoFile(t, root, "taskfile.yml", "version: \"3\"\n\ntasks:\n  my-custom:\n    cmds:\n      - echo hi\n")

	gen := NewTaskfileGenerator(ctx)
	gen.SetConfirmed(true)
	files, err := gen.Render(root)
	if err != nil {
		t.Fatalf("Render: %v", err)
	}

	var taskfile *RenderedFile
	for i := range files {
		if files[i].Path == "taskfile.yml" {
			taskfile = &files[i]
		}
	}
	if taskfile == nil {
		t.Fatal("taskfile.yml missing from render")
	}
	if taskfile.Mode != WriteModeMerge {
		t.Errorf("taskfile mode = %v, want merge", taskfile.Mode)
	}
	content := string(taskfile.Content)
	assertContains(t, content, "my-custom")      // user's task preserved
	assertContains(t, content, "build-projects") // managed task merged in
}

// TestRenderPlanIsSilent proves the read-only render emits nothing through the
// shared printer. The merge generators (taskfile, sonar, gitignore) narrate
// their reconciliation with PrintSkip/PrintStatus, whose sink is os.Stdout by
// default, so a chatty render corrupts the stdout of any command that merely
// triggers a plan — the report-only drift check runs one on every invocation,
// which is what broke the `gol repo-version --json` passthrough CI pipes
// into jq.
func TestRenderPlanIsSilent(t *testing.T) {
	tests := []struct {
		name string
		// seed installs the on-disk state that decides which narration the
		// merge generators would emit while rendering.
		seed func(t *testing.T, root string)
	}{
		{
			name: "greenfield repo renders create content",
			seed: func(*testing.T, string) {},
		},
		{
			name: "existing taskfile triggers merge notices",
			seed: func(t *testing.T, root string) {
				t.Helper()
				writeRepoFile(t, root, "taskfile.yml",
					"version: '3'\ntasks:\n  build-projects:\n    cmds:\n      - echo hi\n")
			},
		},
		{
			name: "existing gitignore and sonar trigger merge notices",
			seed: func(t *testing.T, root string) {
				t.Helper()
				writeRepoFile(t, root, ".gitignore", "artifacts/\n")
				writeRepoFile(t, root, "sonar-project.properties", "sonar.projectKey=demo\n")
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root, ctx := buildDetectedRepo(t)
			tt.seed(t, root)

			var sink bytes.Buffer
			SetOutput(&sink)
			t.Cleanup(ResetOutput)

			plan, err := RenderPlan(ctx)
			if err != nil {
				t.Fatalf("RenderPlan: %v", err)
			}
			if len(plan) == 0 {
				t.Fatal("RenderPlan returned no files")
			}
			if sink.Len() != 0 {
				t.Errorf("RenderPlan wrote %d byte(s) to the printer sink:\n%s",
					sink.Len(), sink.String())
			}
		})
	}
}

// TestRenderPlanRestoresPreviousSink proves the silencing is nesting-safe: it
// hands back the sink that was installed when RenderPlan was entered, rather
// than resetting to os.Stdout. Callers that redirect the printer (the progress
// spinner, the wizard's capture buffer, `gol preflight`'s cmd stdout) would
// otherwise have their sink silently replaced by stdout mid-command.
func TestRenderPlanRestoresPreviousSink(t *testing.T) {
	_, ctx := buildDetectedRepo(t)

	var outer bytes.Buffer
	SetOutput(&outer)
	t.Cleanup(ResetOutput)

	if _, err := RenderPlan(ctx); err != nil {
		t.Fatalf("RenderPlan: %v", err)
	}

	const marker = "sink survived the render"
	PrintSkip(marker)
	if !strings.Contains(outer.String(), marker) {
		t.Errorf("printer sink was not restored to the caller's writer; got %q", outer.String())
	}
}

// TestSilenceOutputRestoresPreviousSink covers the helper directly, including
// the nested case that motivates saving the previous sink instead of resetting
// to os.Stdout.
func TestSilenceOutputRestoresPreviousSink(t *testing.T) {
	var outer, inner bytes.Buffer
	t.Cleanup(ResetOutput)

	SetOutput(&outer)
	restoreOuter := SilenceOutput()
	PrintSkip("discarded at depth 1")

	SetOutput(&inner)
	restoreInner := SilenceOutput()
	PrintSkip("discarded at depth 2")
	restoreInner()

	PrintSkip("inner")
	restoreOuter()
	PrintSkip("outer")

	if !strings.Contains(inner.String(), "inner") {
		t.Errorf("inner sink not restored; got %q", inner.String())
	}
	if strings.Contains(inner.String(), "discarded") {
		t.Errorf("inner sink received silenced output: %q", inner.String())
	}
	if !strings.Contains(outer.String(), "outer") {
		t.Errorf("outer sink not restored; got %q", outer.String())
	}
	if strings.Contains(outer.String(), "discarded") {
		t.Errorf("outer sink received silenced output: %q", outer.String())
	}
}
