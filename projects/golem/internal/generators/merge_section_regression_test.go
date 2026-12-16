package generators

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Regression coverage for duplicated blocks: the merge-mode generators used to reconcile by
// APPENDING a second managed block that reused the name of the block already in
// the file. Each render is asserted to honour the SINGLE-BLOCK invariant, to
// hold the full union, and to converge on a second pass — the three properties
// whose absence let `gol update workspace` destroy managed content and
// oscillate forever.

// countSectionBegins counts `golem:generated <name> ` begin markers in content.
func countSectionBegins(content, name string) int {
	return strings.Count(content, "# golem:generated "+name+" ")
}

// writeMergeFixture creates a temp repo containing path with the given content
// and returns the repo root. Every write lands under t.TempDir().
func writeMergeFixture(t *testing.T, path, content string) string {
	t.Helper()
	root := t.TempDir()
	if content != "" {
		full := filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(full), 0o750); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
			t.Fatalf("write %s: %v", path, err)
		}
	}
	return root
}

// generatedGitignore is a .gitignore in the shape `gol generate` writes it.
func generatedGitignore(entries ...string) string {
	body := ""
	for _, e := range entries {
		body += e + "\n"
	}
	return "\n# golem:generated gitignore-entries 5.0.0\n" + body +
		"# golem:generated-end gitignore-entries\n"
}

func TestRenderGitignoreSingleManagedBlock(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		existing string
		// wantContains are entries the managed block must end up holding.
		wantContains []string
		// wantOutside is user text that must survive outside the markers.
		wantOutside []string
	}{
		{
			name:         "fresh file",
			existing:     "",
			wantContains: requiredGitignoreEntries,
		},
		{
			name:         "entry deleted from inside the managed block is restored",
			existing:     generatedGitignore("artifacts/", "docs/public/"),
			wantContains: requiredGitignoreEntries,
		},
		{
			name: "file poisoned by the pre-fix delta append collapses to one block",
			existing: generatedGitignore("artifacts/", "docs/public/") + "\n" +
				"# golem:generated gitignore-entries 5.0.0\nlogs/\n# golem:generated-end gitignore-entries\n",
			wantContains: requiredGitignoreEntries,
		},
		{
			name:         "user content outside the markers survives",
			existing:     "# header\nmine/\n" + generatedGitignore("artifacts/") + "# footer\n",
			wantContains: requiredGitignoreEntries,
			wantOutside:  []string{"# header", "mine/", "# footer"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, _ := renderGitignoreContent(tt.existing, "5.0.0")
			assertSingleUnionBlock(t, got, "gitignore-entries", tt.wantContains, tt.wantOutside)
			// Convergence: reconciling the result again must change nothing.
			if again, _ := renderGitignoreContent(got, "5.0.0"); again != got {
				t.Errorf("second render changed the file:\n got %q\nwant %q", again, got)
			}
		})
	}
}

// assertSingleUnionBlock asserts the SINGLE-BLOCK invariant plus the union and
// preservation properties that go with it.
func assertSingleUnionBlock(t *testing.T, got, section string, wantContains, wantOutside []string) {
	t.Helper()
	if n := countSectionBegins(got, section); n != 1 {
		t.Errorf("got %d %q blocks, want exactly 1:\n%s", n, section, got)
	}
	for _, want := range wantContains {
		if !containsLine(got, want) {
			t.Errorf("missing managed entry %q:\n%s", want, got)
		}
	}
	for _, want := range wantOutside {
		if !containsLine(got, want) {
			t.Errorf("user content %q was clobbered:\n%s", want, got)
		}
	}
}

// TestGitignoreGenerateAloneNeverDoublesSection proves the doubled block was
// reachable through `generate` alone, with no `update workspace` involved: the
// generator is run twice over a file whose managed entry was deleted by hand.
func TestGitignoreGenerateAloneNeverDoublesSection(t *testing.T) {
	t.Parallel()
	root := writeMergeFixture(t, ".gitignore", generatedGitignore("artifacts/", "docs/public/"))
	ctx := NewWizardContext(root)
	gen := NewGitignoreGenerator(ctx)
	gen.SetConfirmed(true)
	for pass := 1; pass <= 2; pass++ {
		if err := gen.Generate(root); err != nil {
			t.Fatalf("pass %d: generate: %v", pass, err)
		}
		data, err := os.ReadFile(filepath.Join(root, ".gitignore")) //nolint:gosec // test-owned temp tree
		if err != nil {
			t.Fatalf("pass %d: read: %v", pass, err)
		}
		if n := countSectionBegins(string(data), "gitignore-entries"); n != 1 {
			t.Fatalf("pass %d: got %d gitignore-entries blocks, want 1:\n%s", pass, n, data)
		}
	}
}

func TestMergeSonarPropertiesSingleManagedBlock(t *testing.T) {
	t.Parallel()
	managed := []sonarKV{
		{key: "sonar.projectKey", value: "org_repo"},
		{key: "sonar.sources", value: "."},
		{key: "sonar.exclusions", value: "**/vendor/**"},
	}
	generated := func(lines ...string) string {
		body := ""
		for _, l := range lines {
			body += l + "\n"
		}
		return "# golem:generated sonar-managed-keys 5.0.0\n" + body +
			"# golem:generated-end sonar-managed-keys\n"
	}
	tests := []struct {
		name        string
		existing    string
		wantOutside []string
	}{
		{name: "fresh file", existing: ""},
		{
			name:     "key deleted from inside the managed block is restored",
			existing: generated("sonar.projectKey=org_repo", "sonar.sources=."),
		},
		{
			name: "file poisoned by the pre-fix delta append collapses to one block",
			existing: generated("sonar.projectKey=org_repo", "sonar.sources=.") + "\n" +
				generated("sonar.exclusions=**/vendor/**"),
		},
		{
			name:        "user keys outside the markers survive",
			existing:    "# mine\nsonar.host.url=https://sonar.example\n" + generated("sonar.projectKey=org_repo"),
			wantOutside: []string{"# mine", "sonar.host.url=https://sonar.example"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := mergeSonarProperties(tt.existing, managed, "5.0.0")
			want := []string{"sonar.projectKey=org_repo", "sonar.sources=.", "sonar.exclusions=**/vendor/**"}
			assertSingleUnionBlock(t, got, "sonar-managed-keys", want, tt.wantOutside)
			if again := mergeSonarProperties(got, managed, "5.0.0"); again != got {
				t.Errorf("second merge changed the file:\n got %q\nwant %q", again, got)
			}
		})
	}
}

// TestSonarMergePreservesUserValues locks in that a key the user has already set
// is never overwritten, even when the managed value differs.
func TestSonarMergePreservesUserValues(t *testing.T) {
	t.Parallel()
	managed := []sonarKV{{key: "sonar.sources", value: "."}}
	got := mergeSonarProperties("sonar.sources=src\n", managed, "5.0.0")
	if !containsLine(got, "sonar.sources=src") {
		t.Errorf("user value was overwritten:\n%s", got)
	}
	if containsLine(got, "sonar.sources=.") {
		t.Errorf("managed value was added on top of the user value:\n%s", got)
	}
}

func TestValidateSingleBlock(t *testing.T) {
	t.Parallel()
	dup := generatedGitignore("artifacts/") + "\n" +
		"# golem:generated gitignore-entries 5.0.0\nlogs/\n# golem:generated-end gitignore-entries\n"
	tests := []struct {
		name    string
		files   []RenderedFile
		wantErr bool
	}{
		{name: "no files", files: nil},
		{name: "no managed sections", files: []RenderedFile{{Path: ".gitignore", Content: []byte("a/\n")}}},
		{
			name:  "single block per name",
			files: []RenderedFile{{Path: ".gitignore", Content: []byte(generatedGitignore("artifacts/"))}},
		},
		{
			name:    "duplicated block is rejected",
			files:   []RenderedFile{{Path: ".gitignore", Content: []byte(dup)}},
			wantErr: true,
		},
		{
			name: "violation in a later file is still caught",
			files: []RenderedFile{
				{Path: ".gitignore", Content: []byte(generatedGitignore("artifacts/"))},
				{Path: "sonar-project.properties", Content: []byte(
					"# golem:generated k 5.0.0\na=1\n# golem:generated-end k\n" +
						"# golem:generated k 5.0.0\nb=2\n# golem:generated-end k\n")},
			},
			wantErr: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			err := validateSingleBlock(t.TempDir(), "gitignore", tt.files)
			if tt.wantErr {
				if err == nil {
					t.Fatal("validateSingleBlock accepted a duplicated managed section")
				}
				if !strings.Contains(err.Error(), "exactly one block") {
					t.Errorf("error %q does not explain the invariant", err.Error())
				}
				return
			}
			if err != nil {
				t.Errorf("validateSingleBlock: %v", err)
			}
		})
	}
}

// TestRenderPlanSelfHealsDuplicateBlocks proves the merge renderers now collapse
// a poisoned file rather than propagating the duplicate into the plan, so the
// validateSingleBlock guard never fires for them.
func TestRenderPlanSelfHealsDuplicateBlocks(t *testing.T) {
	t.Parallel()
	poisoned := generatedGitignore("artifacts/") + "\n" +
		"# golem:generated gitignore-entries 5.0.0\nlogs/\n# golem:generated-end gitignore-entries\n"
	root := writeMergeFixture(t, ".gitignore", poisoned)
	mustWriteFixture(t, filepath.Join(root, "version.yaml"), "major: 1\nminor: 0\npatch: 0\n")
	mustWriteFixture(t, filepath.Join(root, "projects", "api", "go.mod"), "module example.com/api\n\ngo 1.25.3\n")

	plan, err := RenderPlan(NewWizardContext(root))
	if err != nil {
		t.Fatalf("RenderPlan: %v", err)
	}
	for i := range plan {
		if plan[i].Path != ".gitignore" {
			continue
		}
		assertSingleUnionBlock(t, string(plan[i].Content), "gitignore-entries", requiredGitignoreEntries, nil)
		return
	}
	t.Fatal("RenderPlan produced no .gitignore")
}

// TestReconcileAcceptedContentRepairsDuplicateBlock proves the suggested-review
// apply path collapses a poisoned file rather than letting one half overwrite
// the other, which is what made the old flow oscillate.
func TestReconcileAcceptedContentRepairsDuplicateBlock(t *testing.T) {
	t.Parallel()
	expected := generatedGitignore("artifacts/", "logs/")
	actual := generatedGitignore("artifacts/") + "\n" +
		"# golem:generated gitignore-entries 5.0.0\nlogs/\n# golem:generated-end gitignore-entries\n"
	content, unreconciled := reconcileAcceptedContent(SuggestedChange{
		Path:     ".gitignore",
		Actual:   []byte(actual),
		Expected: []byte(expected),
	}, false)
	if len(unreconciled) != 0 {
		t.Fatalf("unexpected unreconciled sections: %v", unreconciled)
	}
	got := string(content)
	assertSingleUnionBlock(t, got, "gitignore-entries", []string{"artifacts/", "logs/"}, nil)
}

// TestApplyMandatorySectionCoalescesDuplicates covers the latent mandatory path:
// a repeated section name must resolve to the UNION, not to whichever fragment
// happened to come last. On the mandatory path there is no --yes confirmation,
// so getting this wrong is unprompted data loss.
func TestApplyMandatorySectionCoalescesDuplicates(t *testing.T) {
	t.Parallel()
	sections := []ManagedSection{
		{Name: "entries", Version: "5.0.0", Content: "artifacts/\n"},
		{Name: "entries", Version: "9.9.9", Content: "logs/\n"},
	}
	byName := sectionByName(sections)
	if len(byName) != 1 {
		t.Fatalf("got %d names, want 1", len(byName))
	}
	got := byName["entries"]
	if got.Content != "artifacts/\nlogs/\n" {
		t.Errorf("content = %q, want the union", got.Content)
	}
	if v := sectionVersionByName(sections)["entries"]; v != "5.0.0" {
		t.Errorf("version = %q, want the first occurrence 5.0.0", v)
	}
}

// TestGitignoreGeneratorCollapsesDuplicateBlock covers the repair-only path: the
// file already holds every required entry, but split across two same-named
// blocks, so the generator writes purely to restore the invariant.
func TestGitignoreGeneratorCollapsesDuplicateBlock(t *testing.T) {
	t.Parallel()
	head := requiredGitignoreEntries[0]
	tail := requiredGitignoreEntries[1:]
	poisoned := generatedGitignore(head) + "\n" +
		"# golem:generated gitignore-entries 5.0.0\n"
	for _, e := range tail {
		poisoned += e + "\n"
	}
	poisoned += "# golem:generated-end gitignore-entries\n"

	root := writeMergeFixture(t, ".gitignore", poisoned)
	gen := NewGitignoreGenerator(NewWizardContext(root))
	gen.SetConfirmed(true)
	if err := gen.Generate(root); err != nil {
		t.Fatalf("generate: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(root, ".gitignore")) //nolint:gosec // test-owned temp tree
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	assertSingleUnionBlock(t, string(data), "gitignore-entries", requiredGitignoreEntries, nil)
}

// TestGitignoreRenderAlwaysYieldsTheArtifact locks in a deliberate behaviour
// change. Render used to return NO file when the merge would leave the on-disk
// bytes untouched, so whether .gitignore appeared in the render plan at all
// depended on the state of the file on disk — the same expected-derived-from-
// actual coupling that made managed-section drift undetectable.
// Drift, eject and the severity classifier all reason over the plan, so an
// artifact that drops out of it when it happens to be clean cannot be reported
// as clean either; it is simply invisible, and its Reference is never published.
//
// The artifact is therefore always rendered, and a no-op merge is expressed the
// way every other generator expresses it: Content byte-identical to what is on
// disk, which WritePlan writes back unchanged and drift classifies as
// up-to-date.
func TestGitignoreRenderAlwaysYieldsTheArtifact(t *testing.T) {
	t.Parallel()
	// The block is stamped at the version the renderer itself would emit, so
	// the "already complete" case is a true no-op rather than a version restamp.
	current := markerVersion(NewWizardContext(t.TempDir()))
	complete := "\n# golem:generated gitignore-entries " + current + "\n" +
		strings.Join(requiredGitignoreEntries, "\n") + "\n" +
		"# golem:generated-end gitignore-entries\n"
	tests := []struct {
		name     string
		existing string
		// wantNoOp asserts the rendered Content equals the on-disk bytes.
		wantNoOp bool
	}{
		{name: "already complete", existing: complete, wantNoOp: true},
		{name: "entry missing", existing: generatedGitignore(requiredGitignoreEntries[0])},
		{name: "no file at all", existing: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root := writeMergeFixture(t, ".gitignore", tt.existing)
			files, err := NewGitignoreGenerator(NewWizardContext(root)).Render(root)
			if err != nil {
				t.Fatalf("render: %v", err)
			}
			if len(files) != 1 {
				t.Fatalf("got %d rendered files, want exactly 1", len(files))
			}
			if len(files[0].Reference) == 0 {
				t.Error("rendered .gitignore declares no pristine Reference")
			}
			if got := string(files[0].Content) == tt.existing; got != tt.wantNoOp {
				t.Errorf("content unchanged = %v, want %v", got, tt.wantNoOp)
			}
		})
	}
}

// TestGitignoreRenderRestampsSectionVersion locks in a deliberate behaviour
// change: because the managed block is now rewritten rather than delta-appended,
// a block stamped at an older version is restamped, so a version bump surfaces
// as ordinary drift. This matches the taskfile renderer, which has always
// re-wrapped its sections at the current version.
func TestGitignoreRenderRestampsSectionVersion(t *testing.T) {
	t.Parallel()
	root := writeMergeFixture(t, ".gitignore", generatedGitignore(requiredGitignoreEntries...))
	files, err := NewGitignoreGenerator(NewWizardContext(root)).Render(root)
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	if len(files) != 1 {
		t.Fatalf("got %d rendered files, want 1", len(files))
	}
	current := markerVersion(NewWizardContext(root))
	if !strings.Contains(string(files[0].Content), "gitignore-entries "+current) {
		t.Errorf("block was not restamped at %q:\n%s", current, files[0].Content)
	}
	assertSingleUnionBlock(t, string(files[0].Content), "gitignore-entries", requiredGitignoreEntries, nil)
}
