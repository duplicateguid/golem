package generators

// Tests for the WriteModeCreate scaffold-seed contract.
//
// `write_plan.go:19` states that create-mode seeds are "written once and never
// touched again". Two commands consumed one render plan and disagreed about
// that, in OPPOSITE directions:
//
//   - `gol update workspace --yes` classified every authored seed as
//     DriftModified and wrote the template back over it, destroying user
//     content in all 11 create-mode artifacts with no backup and no file named.
//   - `gol generate all` (with and without --update) decided purely on
//     EXISTENCE, so a seed truncated to zero bytes was "preserved" forever and
//     no CLI path could repair it.
//
// The tests below pin BOTH directions, so a fix for either one cannot silently
// invert the other.

import (
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"udit.ca/golem/internal/chartprofile"
)

// seedSentinel is the marker appended to a create-mode seed to stand in for
// user-authored content. Its disappearance is the destruction being guarded against.
const seedSentinel = "SENTINEL_USER_CONTENT_MARKER"

// createModeBlastRadius is the exact set of WriteModeCreate artifacts a fully
// generated repo carries: the docs scaffold files (docs_generator.go). Chart
// overrides are not among them: their paths are cluster-scoped and golem seeds
// none.
//
// It is written out rather than derived so the test states the blast radius as
// a fact to be met; a generator that adds or drops a create-mode seed must
// update this list deliberately. The starter content pages (getting-started,
// configuration, contributing) are absent: once a docs site exists they are
// never planned again (DocsGenerator.Render), and neither is the mise.toml of a
// new site.
var createModeBlastRadius = []string{
	"docs/content/docs/_index.md",
	"docs/content/docs/adrs/_index.md",
	"docs/go.mod",
	"docs/hugo.toml",
}

// generateRepo renders the plan for ctx and writes it to disk exactly as
// `gol generate all` does, leaving a fully generated repo.
func generateRepo(t *testing.T, root string, ctx *WizardContext) {
	t.Helper()
	plan, err := RenderPlan(ctx)
	if err != nil {
		t.Fatalf("RenderPlan: %v", err)
	}
	if _, err := WritePlan(root, plan, false); err != nil {
		t.Fatalf("WritePlan: %v", err)
	}
}

// createModePaths returns the repo-relative paths of every WriteModeCreate
// artifact in the plan for ctx, sorted.
func createModePaths(t *testing.T, ctx *WizardContext) []string {
	t.Helper()
	plan, err := RenderPlan(ctx)
	if err != nil {
		t.Fatalf("RenderPlan: %v", err)
	}
	var paths []string
	for i := range plan {
		if plan[i].Mode == WriteModeCreate {
			paths = append(paths, plan[i].Path)
		}
	}
	sort.Strings(paths)
	return paths
}

// expectedSeedContent returns the byte-exact reference content of the
// create-mode artifact at rel for the repo described by ctx.
func expectedSeedContent(t *testing.T, ctx *WizardContext, rel string) string {
	t.Helper()
	files, err := ExpectedOutputForContext(ctx)
	if err != nil {
		t.Fatalf("ExpectedOutputForContext: %v", err)
	}
	for i := range files {
		if files[i].Path == rel {
			return string(files[i].Content)
		}
	}
	t.Fatalf("path %q absent from expected output", rel)
	return ""
}

// appendRepoFile appends extra to a repo-relative file, standing in for a user
// editing a seed golem handed them.
func appendRepoFile(t *testing.T, root, rel, extra string) {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(rel))
	existing, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", rel, err)
	}
	if err := os.WriteFile(path, append(existing, []byte(extra)...), 0644); err != nil {
		t.Fatalf("append %s: %v", rel, err)
	}
}

// ---------- the bug: `update workspace --yes` destroys authored seeds ----------

// TestUpdateWorkspaceYes_PreservesAuthoredCreateModeSeeds is the regression test
// for that. It generates a repo, authors content into EVERY create-mode seed,
// runs the exact non-interactive path the drift nag steers users to, and
// requires all of it to survive. Before the fix this destroyed 11 of 11.
func TestUpdateWorkspaceYes_PreservesAuthoredCreateModeSeeds(t *testing.T) {
	root, ctx := buildDetectedRepo(t)
	generateRepo(t, root, ctx)

	seeds := createModePaths(t, ctx)
	assertSameStrings(t, "create-mode blast radius", seeds, createModeBlastRadius)

	for _, rel := range seeds {
		appendRepoFile(t, root, rel, "\n"+seedSentinel+"\n")
	}

	if _, err := UpdateWorkspace(root, "5.0.0", UpdateWorkspaceOptions{
		AssumeYes: true,
		Out:       io.Discard,
	}); err != nil {
		t.Fatalf("UpdateWorkspace: %v", err)
	}

	var destroyed []string
	for _, rel := range seeds {
		if !strings.Contains(readRepoFile(t, root, rel), seedSentinel) {
			destroyed = append(destroyed, rel)
		}
	}
	if len(destroyed) > 0 {
		t.Errorf("update workspace --yes destroyed user content in %d of %d create-mode seed(s): %v",
			len(destroyed), len(seeds), destroyed)
	}
}

// ---------- cluster override trees belong to the user ----------

// existingOverrideTree is the override tree of a repo generated by a release
// that seeded per-cluster files: authored, comment-only and blank files under
// two cluster directories.
var existingOverrideTree = map[string]string{
	"chart-overrides/dev/default/my-chart-overrides.yaml": "replicaCount: 3\n",
	"chart-overrides/hub/default/my-chart-overrides.yaml": "# nothing set yet\n",
	"chart-overrides/hub/qa/my-chart-overrides.yaml":      "",
}

// TestExistingClusterOverridesLeftUntouched drives every path that writes a
// repo and requires the user's override tree to come out exactly as it went in:
// nothing rewritten, repaired, removed or added.
func TestExistingClusterOverridesLeftUntouched(t *testing.T) {
	cases := []struct {
		name  string
		write func(t *testing.T, root string, ctx *WizardContext)
	}{
		{name: "generate all", write: generateRepo},
		{name: "taskfile generator", write: func(t *testing.T, root string, ctx *WizardContext) {
			ctx.Charts = []string{"my-chart"}
			if err := NewTaskfileGenerator(ctx).Generate(root); err != nil {
				t.Fatalf("Generate: %v", err)
			}
		}},
		{name: "update workspace", write: func(t *testing.T, root string, _ *WizardContext) {
			opts := UpdateWorkspaceOptions{AssumeYes: true, Out: io.Discard}
			if _, err := UpdateWorkspace(root, "5.0.0", opts); err != nil {
				t.Fatalf("UpdateWorkspace: %v", err)
			}
		}},
		{name: "mandatory apply", write: func(t *testing.T, _ string, ctx *WizardContext) {
			manifest, err := DefaultSeverityManifest()
			if err != nil {
				t.Fatalf("DefaultSeverityManifest: %v", err)
			}
			if _, err := ApplyMandatoryForContext(ctx, mandatoryEverything(manifest)); err != nil {
				t.Fatalf("ApplyMandatoryForContext: %v", err)
			}
		}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root, ctx := buildDetectedRepo(t)
			for rel, content := range existingOverrideTree {
				writeRepoFile(t, root, rel, content)
			}
			overrides := filepath.Join(root, chartprofile.RootDir)
			before := snapshotTree(t, overrides)

			tc.write(t, root, ctx)

			assertSnapshotsEqual(t, before, snapshotTree(t, overrides))
		})
	}
}

// ---------- the neighbourhood: classification of a create-mode seed ----------

// TestClassifyCreateModeSeed drives a create-mode scaffold seed through every
// on-disk shape it can take. The zero-byte and never-authored rows are the trap
// to avoid: a fix that simply skips WriteModeCreate would leave a
// truncated seed unrepairable forever, so "blank is repaired" is asserted here
// alongside "authored is preserved".
func TestClassifyCreateModeSeed(t *testing.T) {
	const seed = "docs/hugo.toml"

	cases := []struct {
		name      string
		content   func(template string) string
		absent    bool
		wantState DriftState
		drifted   bool
	}{
		{
			name:      "absent seed is not drift",
			absent:    true,
			wantState: DriftNotGenerated,
		},
		{
			name:      "zero-byte seed is repaired",
			content:   func(string) string { return "" },
			wantState: DriftModified,
			drifted:   true,
		},
		{
			name:      "whitespace-only seed is repaired",
			content:   func(string) string { return "\n\n \t\n" },
			wantState: DriftModified,
			drifted:   true,
		},
		{
			name:      "seed untouched since generation is up to date",
			content:   func(template string) string { return template },
			wantState: DriftUpToDate,
			drifted:   false,
		},
		{
			name:      "seed authored into is preserved",
			content:   func(template string) string { return template + "\n" + seedSentinel + "\n" },
			wantState: DriftSeeded,
			drifted:   false,
		},
		{
			name:      "seed replaced wholesale is preserved",
			content:   func(string) string { return "baseURL = 'https://docs.widget.example.com/'\n" },
			wantState: DriftSeeded,
			drifted:   false,
		},
		{
			name:      "seed authored then reverted to the template is up to date",
			content:   func(template string) string { return template },
			wantState: DriftUpToDate,
			drifted:   false,
		},
		{
			name:      "seed carrying golem:keep is owned",
			content:   func(string) string { return GolemKeepLine + "\ntampered\n" },
			wantState: DriftOwned,
			drifted:   false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root, ctx := buildDetectedRepo(t)
			template := expectedSeedContent(t, ctx, seed)
			if !tc.absent {
				writeRepoFile(t, root, seed, tc.content(template))
			}
			assertDriftState(t, ctx, seed, tc.wantState, tc.drifted)
		})
	}
}

// TestClassifyFileByWriteMode proves the seed rule is scoped to
// WriteModeCreate. It drives classifyFile directly so the verdict depends only
// on the write mode and the on-disk bytes — deliberately NOT through the render
// plan, because merge-mode expected content is derived from the file on disk
// (a separate defect) and would make a merge row vacuous rather than
// meaningful.
func TestClassifyFileByWriteMode(t *testing.T) {
	const rel = "artifact.txt"
	const template = "managed line\n"
	marked := section(t, "block", "1", "edited\n")
	lone, _, _ := strings.Cut(marked, "edited")

	cases := []struct {
		name      string
		mode      WriteMode
		content   string
		absent    bool
		wantState DriftState
	}{
		{name: "merge with markers edited drifts", mode: WriteModeMerge, content: marked, wantState: DriftModified},
		{name: "merge with a lone marker drifts", mode: WriteModeMerge, content: lone, wantState: DriftModified},
		{name: "merge with a predecessor's marker drifts", mode: WriteModeMerge, content: predecessorMarked, wantState: DriftModified},
		{name: "merge without markers is the user's", mode: WriteModeMerge, content: "edited\n", wantState: DriftOwned},
		{name: "merge blank is the user's", mode: WriteModeMerge, content: "", wantState: DriftOwned},
		{name: "merge matching is up to date", mode: WriteModeMerge, content: template, wantState: DriftUpToDate},
		{name: "merge absent", mode: WriteModeMerge, absent: true, wantState: DriftNotGenerated},
		{name: "guarded with markers drifts", mode: WriteModeOverwriteGuarded, content: marked, wantState: DriftModified},
		{
			name:      "guarded without markers is the user's",
			mode:      WriteModeOverwriteGuarded,
			content:   "edited\n",
			wantState: DriftOwned,
		},
		{name: "guarded absent", mode: WriteModeOverwriteGuarded, absent: true, wantState: DriftNotGenerated},
		{name: "create edited is preserved", mode: WriteModeCreate, content: "edited\n", wantState: DriftSeeded},
		{name: "create blank is repaired", mode: WriteModeCreate, content: "", wantState: DriftModified},
		{
			name:      "create whitespace-only is repaired",
			mode:      WriteModeCreate,
			content:   " \n\t\n",
			wantState: DriftModified,
		},
		{
			name:      "create matching is up to date",
			mode:      WriteModeCreate,
			content:   template,
			wantState: DriftUpToDate,
		},
		{name: "create absent", mode: WriteModeCreate, absent: true, wantState: DriftNotGenerated},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			if !tc.absent {
				writeRepoFile(t, root, rel, tc.content)
			}
			fd, err := classifyFile(root, ExpectedFile{
				Path:    rel,
				Content: []byte(template),
				Mode:    tc.mode,
			})
			if err != nil {
				t.Fatalf("classifyFile: %v", err)
			}
			if fd.State != tc.wantState {
				t.Errorf("State = %v, want %v", fd.State, tc.wantState)
			}
		})
	}
}

// TestClassifyGuardedArtifactStillDrifts is the end-to-end counterpart: a real
// overwrite-guarded artifact left at an earlier release's render must still be
// reported as drift, or the fix would freeze the workspace it exists to
// reconcile.
func TestClassifyGuardedArtifactStillDrifts(t *testing.T) {
	const guarded = CIWorkflowPath

	root, ctx := buildDetectedRepo(t)
	generateRepo(t, root, ctx)
	writeRepoFile(t, root, guarded, previousNameFiles(t)[guarded])

	assertRenderedMode(t, ctx, guarded, WriteModeOverwriteGuarded)
	assertDriftState(t, ctx, guarded, DriftModified, true)
}

// assertDriftState runs drift detection and asserts the verdict for one path.
func assertDriftState(t *testing.T, ctx *WizardContext, rel string, want DriftState, drifted bool) {
	t.Helper()
	report, err := DetectDriftForContext(ctx)
	if err != nil {
		t.Fatalf("DetectDriftForContext: %v", err)
	}
	fd, ok := findDrift(report, rel)
	if !ok {
		t.Fatalf("path %q absent from drift report", rel)
	}
	if fd.State != want {
		t.Errorf("State = %v, want %v", fd.State, want)
	}
	if fd.Drifted() != drifted {
		t.Errorf("Drifted() = %v, want %v", fd.Drifted(), drifted)
	}
}

// assertRenderedMode asserts the write mode the render plan assigns to a path,
// so a table row cannot silently stop testing the mode it names.
func assertRenderedMode(t *testing.T, ctx *WizardContext, rel string, want WriteMode) {
	t.Helper()
	plan, err := RenderPlan(ctx)
	if err != nil {
		t.Fatalf("RenderPlan: %v", err)
	}
	for i := range plan {
		if plan[i].Path == rel {
			if plan[i].Mode != want {
				t.Fatalf("%s rendered as %v, want %v", rel, plan[i].Mode, want)
			}
			return
		}
	}
	t.Fatalf("path %q absent from render plan", rel)
}

// ---------- the trap: `generate` must repair a blank seed ----------

// TestWritePlanCreateMode drives the write half over the same shapes. A seed
// truncated to zero bytes must be restored — deciding on bare existence is what
// made an empty docs/go.mod unrepairable by any CLI path — while a seed holding
// user content must be left alone.
func TestWritePlanCreateMode(t *testing.T) {
	const seed = "docs/hugo.toml"

	cases := []struct {
		name        string
		content     func(template string) string
		absent      bool
		wantWritten bool
	}{
		{name: "missing seed is created", absent: true, wantWritten: true},
		{name: "zero-byte seed is repaired", content: func(string) string { return "" }, wantWritten: true},
		{
			name:        "whitespace-only seed is repaired",
			content:     func(string) string { return "\n\n \t\n" },
			wantWritten: true,
		},
		{
			name:        "untouched seed is left in place",
			content:     func(template string) string { return template },
			wantWritten: false,
		},
		{
			name:        "authored seed is left in place",
			content:     func(template string) string { return template + "\n" + seedSentinel + "\n" },
			wantWritten: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root, ctx := buildDetectedRepo(t)
			template := expectedSeedContent(t, ctx, seed)
			if !tc.absent {
				writeRepoFile(t, root, seed, tc.content(template))
			}
			plan, err := RenderPlan(ctx)
			if err != nil {
				t.Fatalf("RenderPlan: %v", err)
			}
			res, err := WritePlan(root, plan, false)
			if err != nil {
				t.Fatalf("WritePlan: %v", err)
			}
			assertWritten(t, res, seed, tc.wantWritten)
			if tc.wantWritten && readRepoFile(t, root, seed) != template {
				t.Errorf("%s was not restored to the template content", seed)
			}
		})
	}
}

// assertWritten asserts whether WritePlan reported rel as written or skipped.
func assertWritten(t *testing.T, res WritePlanResult, rel string, want bool) {
	t.Helper()
	if got := containsString(res.Created, rel); got != want {
		t.Errorf("written = %v, want %v (created=%v skipped=%v)", got, want, res.Created, res.Skipped)
	}
	if got := containsString(res.Skipped, rel); got == want {
		t.Errorf("skipped = %v, want %v", got, !want)
	}
}

// ---------- the seam: ExpectedFile must carry the write contract ----------

// TestExpectedOutputCarriesWriteMode pins the seam repair itself. The root
// cause is ExpectedOutputForContext projecting RenderPlan while DROPPING Mode,
// which left classifyFile unable to tell "must match the template" from "is a
// seed the user owns". Every path's mode must survive the projection.
func TestExpectedOutputCarriesWriteMode(t *testing.T) {
	root, ctx := buildDetectedRepo(t)
	generateRepo(t, root, ctx)

	plan, err := RenderPlan(ctx)
	if err != nil {
		t.Fatalf("RenderPlan: %v", err)
	}
	files, err := ExpectedOutputForContext(ctx)
	if err != nil {
		t.Fatalf("ExpectedOutputForContext: %v", err)
	}

	want := make(map[string]WriteMode, len(plan))
	for i := range plan {
		want[plan[i].Path] = plan[i].Mode
	}
	for i := range files {
		if got := files[i].Mode; got != want[files[i].Path] {
			t.Errorf("%s: Mode = %v, want %v", files[i].Path, got, want[files[i].Path])
		}
	}
	if !containsMode(files, WriteModeCreate) || !containsMode(files, WriteModeOverwriteGuarded) {
		t.Fatal("expected output must exercise more than one write mode")
	}
}

// containsMode reports whether any expected file carries mode.
func containsMode(files []ExpectedFile, mode WriteMode) bool {
	for i := range files {
		if files[i].Mode == mode {
			return true
		}
	}
	return false
}

// ---------- guardrail: the mandatory path must keep overwriting ----------

// TestApplyMandatoryStillOverwrites guards the zero-value trap in the seam fix.
// WriteModeCreate is the zero value of WriteMode, so any ExpectedFile built by
// hand without an explicit Mode claims to be a scaffold seed. applyMandatoryFile
// builds one directly; if it omits the mode, every mandatory workflow file
// classifies as a preserved seed and the one correct disclosure path in
// `update workspace` silently stops applying.
//
// That path is explicitly exempt: "It names the file, states plainly that
// local edits were overwritten... That behaviour is correct and I am not
// reporting it." This test keeps it correct.
func TestApplyMandatoryStillOverwrites(t *testing.T) {
	root, ctx := buildDetectedRepo(t)
	generateRepo(t, root, ctx)

	const wf = ".github/workflows/documentation.yaml"
	reference := readRepoFile(t, root, wf)
	writeRepoFile(t, root, wf, predecessorMarked+"locally edited\n")

	manifest, err := DefaultSeverityManifest()
	if err != nil {
		t.Fatalf("DefaultSeverityManifest: %v", err)
	}
	res, err := ApplyMandatoryForContext(ctx, mandatoryEverything(manifest))
	if err != nil {
		t.Fatalf("ApplyMandatoryForContext: %v", err)
	}

	if !res.Changed() {
		t.Fatal("mandatory apply reported no change; the workflow overwrite was skipped")
	}
	if got := readRepoFile(t, root, wf); got != reference {
		t.Errorf("%s was not replaced with the reference template", wf)
	}
}

// mandatoryEverything returns a manifest whose default severity is mandatory, so
// the test drives the mandatory whole-file path without depending on which kinds
// the shipped manifest currently classifies that way.
func mandatoryEverything(m *Manifest) *Manifest {
	clone := *m
	clone.DefaultSeverity = SeverityMandatory
	return &clone
}

// TestApplyMandatoryPreservesAuthoredSeeds is the other half of the guardrail
// above, and it is the one that proves DriftSeeded is REACHABLE from the
// mandatory path rather than merely declared there.
//
// applyMandatoryFile switches on the drift state before it consults severity, so
// a create-mode scaffold seed reaches that switch on every run. This test forces
// the strongest possible manifest — everything mandatory, so the docs kind
// classifies mandatory rather than suggested — and requires the
// authored seeds to survive anyway. Golem does not own their content, so no
// severity can license overwriting them.
//
// Without the seed contract these files classify DriftModified and this manifest
// overwrites every one of them.
func TestApplyMandatoryPreservesAuthoredSeeds(t *testing.T) {
	root, ctx := buildDetectedRepo(t)
	generateRepo(t, root, ctx)

	seeds := createModePaths(t, ctx)
	for _, rel := range seeds {
		appendRepoFile(t, root, rel, "\n"+seedSentinel+"\n")
	}

	manifest, err := DefaultSeverityManifest()
	if err != nil {
		t.Fatalf("DefaultSeverityManifest: %v", err)
	}
	if _, err := ApplyMandatoryForContext(ctx, mandatoryEverything(manifest)); err != nil {
		t.Fatalf("ApplyMandatoryForContext: %v", err)
	}

	var destroyed []string
	for _, rel := range seeds {
		if !strings.Contains(readRepoFile(t, root, rel), seedSentinel) {
			destroyed = append(destroyed, rel)
		}
	}
	if len(destroyed) > 0 {
		t.Errorf("mandatory apply destroyed user content in %d of %d create-mode seed(s): %v",
			len(destroyed), len(seeds), destroyed)
	}
}

// containsString reports whether values contains want.
func containsString(values []string, want string) bool {
	for _, v := range values {
		if v == want {
			return true
		}
	}
	return false
}

// assertSameStrings asserts two string slices hold the same elements, reporting
// the difference in both directions.
func assertSameStrings(t *testing.T, label string, got, want []string) {
	t.Helper()
	gotSet := make(map[string]bool, len(got))
	for _, v := range got {
		gotSet[v] = true
	}
	wantSet := make(map[string]bool, len(want))
	for _, v := range want {
		wantSet[v] = true
	}
	for _, v := range want {
		if !gotSet[v] {
			t.Errorf("%s: missing %q", label, v)
		}
	}
	for _, v := range got {
		if !wantSet[v] {
			t.Errorf("%s: unexpected %q", label, v)
		}
	}
}
