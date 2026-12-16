package generators

import (
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// This file guards the property that makes `golem:generated` markers mean
// anything at all on the MERGE-mode artifacts (taskfile.yml,
// sonar-project.properties, .gitignore): golem can tell whether a managed
// section still carries the lines its template requires.
//
// It exists because that mechanism was, for these three files, structurally
// incapable of firing. The expected content of a merge-mode file is
// computed FROM the file on disk — taskfile.yml by stripping the markers and
// re-wrapping the on-disk bodies verbatim, sonar/.gitignore via
// upsertManagedBlock's "keep the body verbatim" — so `expected = f(actual)` and a
// section diff could only surface what the merge would ADD. A section present
// with a gutted body compared equal to itself, the version stamp was the only
// byte that could differ, and `update workspace --yes` rewrote that stamp: it
// reported `Applied 1 suggested change(s).`, left the gutted body in place, and
// silenced the detector permanently by removing the last visible difference.
//
// THE RULES UNDER TEST
//
//  1. DRIFT IS A MISSING TEMPLATE LINE. Not "the body differs". upsertManagedBlock
//     appends what is absent and keeps everything else verbatim, so lines the
//     user adds inside the markers are a documented feature. Defining drift as
//     inequality would report every supported edit and nag forever.
//  2. RECONCILIATION IS ADDITIVE, AND SAFE EXACTLY WHEN IT CREATES NO CONFLICTING
//     DEFINITION — which is a property of the FILE FORMAT. .gitignore is an
//     unordered set, so appending never conflicts. taskfile.yml is YAML, so
//     appending `cmds:` beside `cmds: []` yields a duplicate mapping key and
//     `task` refuses to parse the whole file — and appending a changed step
//     extends the user's own `cmds:` list, which parses but runs an extra step,
//     so a task body is also compared structurally (taskUnionConflict).
//     sonar-project.properties is last-wins key/value, so appending a managed
//     key beside the user's silently changes the effective value.
//  3. WHAT CANNOT BE RECONCILED IS REPORTED, NEVER COUNTED AS APPLIED, AND NEVER
//     RESTAMPED. The version stamp is the only durable evidence a body predates
//     the current template; rewriting it is what destroyed the signal once before.
//
// Validity here is asserted with a STRICT yaml.Unmarshal into a map. The
// generator's own parseTaskfileYAMLBytes builds a raw node tree and accepts a
// duplicated mapping key silently, so a check written against it PASSES on the
// exact damage this file exists to catch — a validity check that cannot fail is
// the same defect shape as the bug being fixed.

// generatedWorkspace builds a detected repo and writes the full render plan into
// it, so every managed artifact exists on disk exactly as `gol generate all`
// would leave it. Everything is written under t.TempDir() via buildDetectedRepo.
func generatedWorkspace(t *testing.T) (string, *WizardContext) {
	t.Helper()
	root, ctx := buildDetectedRepo(t)
	plan, err := RenderPlan(ctx)
	if err != nil {
		t.Fatalf("RenderPlan: %v", err)
	}
	if _, err := WritePlan(root, plan, true); err != nil {
		t.Fatalf("WritePlan: %v", err)
	}
	return root, ctx
}

// sectionOnDisk returns the named managed section of a repo-relative file.
func sectionOnDisk(t *testing.T, root, rel, name string) ManagedSection {
	t.Helper()
	sections := ParseManagedSections(readRepoFile(t, root, rel), MarkerStyleForFilename(rel))
	for _, s := range coalesceSections(sections) {
		if s.Name == name {
			return s
		}
	}
	t.Fatalf("no managed section %q in %s", name, rel)
	return ManagedSection{}
}

// setSectionOnDisk rewrites the body and stamp of a managed section in place. It
// is how a test simulates a bad merge, a stale template or a botched hand-edit:
// the markers stay intact and only the content golem claims to own changes.
func setSectionOnDisk(t *testing.T, root, rel, name, version, body string) {
	t.Helper()
	style := MarkerStyleForFilename(rel)
	doc := ParseSectionDocument(readRepoFile(t, root, rel), style)
	if !doc.setSection(name, version, body) {
		t.Fatalf("no managed section %q to replace in %s", name, rel)
	}
	writeRepoFile(t, root, rel, doc.Render())
}

// driftFor runs a full drift scan and returns the verdict for one path.
func driftFor(t *testing.T, ctx *WizardContext, rel string) FileDrift {
	t.Helper()
	report, err := DetectDriftForContext(ctx)
	if err != nil {
		t.Fatalf("DetectDriftForContext: %v", err)
	}
	for i := range report.Files {
		if report.Files[i].Path == rel {
			return report.Files[i]
		}
	}
	t.Fatalf("no drift entry for %s — the file is not covered by drift detection at all", rel)
	return FileDrift{}
}

// sectionKind returns the reported drift kind for one managed section.
func sectionKind(t *testing.T, fd FileDrift, name string) SectionDriftKind {
	t.Helper()
	for i := range fd.Sections {
		if fd.Sections[i].Name == name {
			return fd.Sections[i].Kind
		}
	}
	t.Fatalf("%s: section %q not reported at all", fd.Path, name)
	return SectionUpToDate
}

// updateWorkspaceYes runs the full local orchestration with every suggested
// change accepted, discarding narration.
func updateWorkspaceYes(t *testing.T, root string, force bool) UpdateWorkspaceResult {
	t.Helper()
	res, err := UpdateWorkspace(root, "5.0.0", UpdateWorkspaceOptions{
		AssumeYes:            true,
		ForceManagedSections: force,
		Out:                  &strings.Builder{},
	})
	if err != nil {
		t.Fatalf("UpdateWorkspace: %v", err)
	}
	return res
}

// assertStrictYAML fails unless content parses as YAML with no duplicate mapping
// key. See the file comment for why the generator's own node parser is unfit.
func assertStrictYAML(t *testing.T, content string) {
	t.Helper()
	var doc map[string]interface{}
	if err := yaml.Unmarshal([]byte(content), &doc); err != nil {
		t.Fatalf("result is not a valid taskfile: %v\n%s", err, content)
	}
}

// removeTaskBlock deletes a whole top-level task — key line, markers and body —
// from an encoded taskfile.
func removeTaskBlock(content, task string) string {
	lines := splitKeepNewlines(content)
	var b strings.Builder
	for i := 0; i < len(lines); {
		if _, ok := managedTaskKeyLine(lines[i], map[string]bool{task: true}); ok {
			i++
			for i < len(lines) && isTaskBodyLine(lines[i]) {
				i++
			}
			continue
		}
		b.WriteString(lines[i])
		i++
	}
	return b.String()
}

const (
	buildAPI = "build-api"
	// guttedBody is the exact damage reported: the commands are REPLACED, not removed.
	guttedBody = "    desc: \"Build api project\"\n    cmds: []\n"
	// reducedBody is the other damage shape: the cmds block is deleted outright.
	reducedBody = "    # Managed by golem — builds with `gol build go`. Customize if needed.\n" +
		"    desc: \"Build api project\"\n"
)

// sectionCase is one damage scenario for a merge-mode managed artifact.
type sectionCase struct {
	name        string
	rel         string
	section     string
	damage      func(t *testing.T, root string)
	wantDrifted bool
	wantKind    SectionDriftKind
	// checkKind asserts the per-section verdict. It is false for damage that is
	// not section-shaped (corrupted markers), where only the file verdict is
	// meaningful.
	checkKind bool
}

// taskfileCases covers taskfile.yml, the first artifact affected.
func taskfileCases() []sectionCase {
	const rel = taskfileFile
	return []sectionCase{
		{
			name: "gutted task body is drift", rel: rel, section: buildAPI,
			damage: func(t *testing.T, root string) {
				setSectionOnDisk(t, root, rel, buildAPI, "3", guttedBody)
			},
			wantDrifted: true, wantKind: SectionModified, checkKind: true,
		},
		{
			name: "reduced task body is drift", rel: rel, section: buildAPI,
			damage: func(t *testing.T, root string) {
				setSectionOnDisk(t, root, rel, buildAPI, "5", reducedBody)
			},
			wantDrifted: true, wantKind: SectionModified, checkKind: true,
		},
		{
			name: "changed command line is drift", rel: rel, section: buildAPI,
			damage: func(t *testing.T, root string) {
				body := sectionOnDisk(t, root, rel, buildAPI).Content
				setSectionOnDisk(t, root, rel, buildAPI, "5",
					strings.Replace(body, "gol build go api", "echo nope", 1))
			},
			wantDrifted: true, wantKind: SectionModified, checkKind: true,
		},
		{
			name: "empty managed block is drift", rel: rel, section: buildAPI,
			damage: func(t *testing.T, root string) {
				setSectionOnDisk(t, root, rel, buildAPI, "5", "")
			},
			wantDrifted: true, wantKind: SectionModified, checkKind: true,
		},
		{
			name: "older stamp with an intact body is drift", rel: rel, section: buildAPI,
			damage: func(t *testing.T, root string) {
				setSectionOnDisk(t, root, rel, buildAPI, "3", sectionOnDisk(t, root, rel, buildAPI).Content)
			},
			wantDrifted: true, wantKind: SectionUpToDate, checkKind: true,
		},
		{
			name: "missing section is still detected", rel: rel, section: buildAPI,
			damage: func(t *testing.T, root string) {
				writeRepoFile(t, root, rel, removeTaskBlock(readRepoFile(t, root, rel), buildAPI))
			},
			wantDrifted: true, wantKind: SectionAdded, checkKind: true,
		},
		{
			name: "corrupted end marker is detected", rel: rel, section: buildAPI,
			damage: func(t *testing.T, root string) {
				writeRepoFile(t, root, rel, strings.Replace(readRepoFile(t, root, rel),
					SectionEndMarker(MarkerStyleHash, buildAPI), "# stray", 1))
			},
			wantDrifted: true,
		},
		{
			name: "intact body at the current stamp is clean", rel: rel, section: buildAPI,
			damage:      func(_ *testing.T, _ string) {},
			wantDrifted: false, wantKind: SectionUpToDate, checkKind: true,
		},
		{
			name: "a line the user added inside the markers is not drift", rel: rel, section: buildAPI,
			damage: func(t *testing.T, root string) {
				setSectionOnDisk(t, root, rel, buildAPI, "5",
					sectionOnDisk(t, root, rel, buildAPI).Content+"    silent: true\n")
			},
			wantDrifted: false, wantKind: SectionUpToDate, checkKind: true,
		},
		{
			name: "a task the user added outside the markers is not drift", rel: rel, section: buildAPI,
			damage: func(t *testing.T, root string) {
				writeRepoFile(t, root, rel, readRepoFile(t, root, rel)+
					"\n  my-own-task:\n    desc: \"mine\"\n    cmds:\n      - cmd: echo mine\n")
			},
			wantDrifted: false, wantKind: SectionUpToDate, checkKind: true,
		},
	}
}

// blockCases covers sonar-project.properties and .gitignore, the other artifacts affected.
func blockCases() []sectionCase {
	return []sectionCase{
		{
			name: "corrupted sonar value inside the managed block is drift",
			rel:  sonarPropertiesFile, section: sonarSectionName,
			damage: func(t *testing.T, root string) {
				body := sectionOnDisk(t, root, sonarPropertiesFile, sonarSectionName).Content
				setSectionOnDisk(t, root, sonarPropertiesFile, sonarSectionName, "5",
					strings.Replace(body, "sonar.sources=projects/api", "sonar.sources=WRONG", 1))
			},
			wantDrifted: true, wantKind: SectionModified, checkKind: true,
		},
		{
			name: "deleted sonar key inside the managed block is drift",
			rel:  sonarPropertiesFile, section: sonarSectionName,
			damage: func(t *testing.T, root string) {
				body := sectionOnDisk(t, root, sonarPropertiesFile, sonarSectionName).Content
				setSectionOnDisk(t, root, sonarPropertiesFile, sonarSectionName, "5",
					strings.Replace(body, "sonar.sources=projects/api\n", "", 1))
			},
			wantDrifted: true, wantKind: SectionModified, checkKind: true,
		},
		{
			name: "a sonar key the user added inside the block is not drift",
			rel:  sonarPropertiesFile, section: sonarSectionName,
			damage: func(t *testing.T, root string) {
				body := sectionOnDisk(t, root, sonarPropertiesFile, sonarSectionName).Content
				setSectionOnDisk(t, root, sonarPropertiesFile, sonarSectionName, "5",
					body+"sonar.qualitygate.wait=true\n")
			},
			wantDrifted: false, wantKind: SectionUpToDate, checkKind: true,
		},
		{
			name: "untouched sonar block is clean",
			rel:  sonarPropertiesFile, section: sonarSectionName,
			damage:      func(_ *testing.T, _ string) {},
			wantDrifted: false, wantKind: SectionUpToDate, checkKind: true,
		},
		{
			name: "corrupted gitignore entry inside the managed block is drift",
			rel:  gitignoreFile, section: gitignoreSectionName,
			damage: func(t *testing.T, root string) {
				body := sectionOnDisk(t, root, gitignoreFile, gitignoreSectionName).Content
				setSectionOnDisk(t, root, gitignoreFile, gitignoreSectionName, "5",
					strings.Replace(body, "artifacts/", "WRONGDIR/", 1))
			},
			wantDrifted: true, wantKind: SectionModified, checkKind: true,
		},
		{
			name: "an entry the user added inside the gitignore block is not drift",
			rel:  gitignoreFile, section: gitignoreSectionName,
			damage: func(t *testing.T, root string) {
				body := sectionOnDisk(t, root, gitignoreFile, gitignoreSectionName).Content
				setSectionOnDisk(t, root, gitignoreFile, gitignoreSectionName, "5", body+"my-scratch/\n")
			},
			wantDrifted: false, wantKind: SectionUpToDate, checkKind: true,
		},
		{
			name: "untouched gitignore block is clean",
			rel:  gitignoreFile, section: gitignoreSectionName,
			damage:      func(_ *testing.T, _ string) {},
			wantDrifted: false, wantKind: SectionUpToDate, checkKind: true,
		},
	}
}

// TestManagedSectionDriftIsDetected is the detection half: every way a managed
// body can lose a line the template requires must be reported, and every
// supported edit must not be.
func TestManagedSectionDriftIsDetected(t *testing.T) {
	for _, tc := range append(taskfileCases(), blockCases()...) {
		t.Run(tc.name, func(t *testing.T) {
			root, ctx := generatedWorkspace(t)
			tc.damage(t, root)

			fd := driftFor(t, ctx, tc.rel)
			if fd.Drifted() != tc.wantDrifted {
				t.Fatalf("%s: Drifted() = %v (state %s), want %v",
					tc.rel, fd.Drifted(), fd.State, tc.wantDrifted)
			}
			if !tc.checkKind {
				return
			}
			if got := sectionKind(t, fd, tc.section); got != tc.wantKind {
				t.Fatalf("%s: section %q kind = %s, want %s", tc.rel, tc.section, got, tc.wantKind)
			}
		})
	}
}

// TestSupportedEditsConvergeSilently is the anti-nag control. A user who ADDS
// lines inside the markers is exercising a documented feature, so the workspace
// must be silent, must stay silent after `update workspace`, and must keep the
// added line. A detection rule that reported inequality instead of absence would
// nag such a repo on every command forever.
func TestSupportedEditsConvergeSilently(t *testing.T) {
	cases := []struct {
		name string
		rel  string
		sec  string
		add  string
	}{
		{"taskfile", taskfileFile, buildAPI, "    silent: true\n"},
		{"sonar", sonarPropertiesFile, sonarSectionName, "sonar.qualitygate.wait=true\n"},
		{"gitignore", gitignoreFile, gitignoreSectionName, "my-scratch/\n"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root, ctx := generatedWorkspace(t)
			setSectionOnDisk(t, root, tc.rel, tc.sec, "5",
				sectionOnDisk(t, root, tc.rel, tc.sec).Content+tc.add)
			before := readRepoFile(t, root, tc.rel)

			if fd := driftFor(t, ctx, tc.rel); fd.Drifted() {
				t.Fatalf("%s: a line added inside the markers reported as drift (state %s)", tc.rel, fd.State)
			}
			res := updateWorkspaceYes(t, root, false)
			if res.HasDrift {
				t.Fatalf("%s: update workspace reports drift for a supported edit: %v", tc.rel, res.DriftedPaths)
			}
			if got := readRepoFile(t, root, tc.rel); got != before {
				t.Fatalf("%s: update workspace rewrote a file it reported as clean:\n%s", tc.rel, got)
			}
			if !strings.Contains(before, strings.TrimSpace(tc.add)) {
				t.Fatalf("%s: the added line did not survive", tc.rel)
			}
		})
	}
}

// TestReductiveDamageIsReconciledAdditively covers the damage additive
// reconciliation CAN repair: a body that merely lost lines. The template lines
// come back, the workspace converges, and the taskfile stays valid.
func TestReductiveDamageIsReconciledAdditively(t *testing.T) {
	cases := []struct {
		name   string
		rel    string
		sec    string
		damage func(t *testing.T, root string)
		want   string
	}{
		{
			name: "taskfile task body lost its cmds", rel: taskfileFile, sec: buildAPI,
			damage: func(t *testing.T, root string) {
				setSectionOnDisk(t, root, taskfileFile, buildAPI, "3", reducedBody)
			},
			want: "gol build go api",
		},
		{
			name: "taskfile task lost its final step but kept cmds", rel: taskfileFile, sec: buildAPI,
			damage: func(t *testing.T, root string) {
				body := sectionOnDisk(t, root, taskfileFile, buildAPI).Content
				lines := strings.SplitAfter(body, "\n")
				kept := make([]string, 0, len(lines))
				for _, l := range lines {
					if !strings.Contains(l, "gol build go api") {
						kept = append(kept, l)
					}
				}
				setSectionOnDisk(t, root, taskfileFile, buildAPI, "3", strings.Join(kept, ""))
			},
			want: "gol build go api",
		},
		{
			name: "gitignore block lost a required entry", rel: gitignoreFile, sec: gitignoreSectionName,
			damage: func(t *testing.T, root string) {
				body := sectionOnDisk(t, root, gitignoreFile, gitignoreSectionName).Content
				setSectionOnDisk(t, root, gitignoreFile, gitignoreSectionName, "5",
					strings.Replace(body, "artifacts/", "WRONGDIR/", 1))
			},
			want: "artifacts/",
		},
		{
			name: "sonar block lost a managed key", rel: sonarPropertiesFile, sec: sonarSectionName,
			damage: func(t *testing.T, root string) {
				body := sectionOnDisk(t, root, sonarPropertiesFile, sonarSectionName).Content
				setSectionOnDisk(t, root, sonarPropertiesFile, sonarSectionName, "5",
					strings.Replace(body, "sonar.sources=projects/api\n", "", 1))
			},
			want: "sonar.sources=projects/api",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root, ctx := generatedWorkspace(t)
			tc.damage(t, root)

			res := updateWorkspaceYes(t, root, false)
			if len(res.Review.Unreconciled) != 0 {
				t.Fatalf("%s: reported unreconcilable: %v", tc.rel, res.Review.Unreconciled)
			}
			if !containsString(res.Review.Applied, tc.rel) {
				t.Fatalf("%s: not reported as applied (applied=%v)", tc.rel, res.Review.Applied)
			}
			body := sectionOnDisk(t, root, tc.rel, tc.sec).Content
			if !strings.Contains(body, tc.want) {
				t.Fatalf("%s: section %q did not regain %q:\n%s", tc.rel, tc.sec, tc.want, body)
			}
			if tc.rel == taskfileFile {
				assertStrictYAML(t, readRepoFile(t, root, tc.rel))
			}
			if fd := driftFor(t, ctx, tc.rel); fd.Drifted() {
				t.Fatalf("%s: still drifted (state %s) after update workspace --yes", tc.rel, fd.State)
			}
		})
	}
}

// TestMutativeDamageIsReportedNotOverwritten covers the damage additive
// reconciliation CANNOT repair, and is the heart of the matter. Appending the template
// lines beside the user's changed ones would create a conflicting definition —
// a duplicate YAML mapping key that makes `task` refuse the whole file, or a
// duplicate properties key that silently changes the effective value. So nothing
// is written; the section is named; and — critically — the stamp is NOT rewritten,
// because that is what erased the evidence and silenced the detector.
//
// A taskfile task body whose cmd was customised is reported too, even though
// appending the template's cmd still parses — it would silently run the build
// twice (taskUnionConflict).
func TestMutativeDamageIsReportedNotOverwritten(t *testing.T) {
	cases := []struct {
		name   string
		rel    string
		sec    string
		damage func(pristine string) string
	}{
		{"taskfile gutted", taskfileFile, buildAPI, constBody(guttedBody)},
		{"taskfile cmd customised", taskfileFile, buildAPI, func(pristine string) string {
			return strings.Replace(pristine, "gol build go api", "gol build go api --build-package ./cmd", 1)
		}},
		{"sonar", sonarPropertiesFile, sonarSectionName, constBody("sonar.sources=WRONG\n")},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root, ctx := generatedWorkspace(t)
			pristine := sectionOnDisk(t, root, tc.rel, tc.sec).Content
			setSectionOnDisk(t, root, tc.rel, tc.sec, "3", tc.damage(pristine))
			before := readRepoFile(t, root, tc.rel)

			res := updateWorkspaceYes(t, root, false)

			if containsString(res.Review.Applied, tc.rel) {
				t.Fatalf("%s: counted as applied when nothing could be applied", tc.rel)
			}
			if !namesUnreconciled(res.Review.Unreconciled, tc.rel, tc.sec) {
				t.Fatalf("%s: section %q not reported as unreconcilable (got %v)",
					tc.rel, tc.sec, res.Review.Unreconciled)
			}
			if got := readRepoFile(t, root, tc.rel); got != before {
				t.Fatalf("%s: file was modified despite nothing being reconcilable:\n%s", tc.rel, got)
			}
			if got := sectionOnDisk(t, root, tc.rel, tc.sec).Version; got != "3" {
				t.Fatalf("%s: section %q was restamped to %q — an unreconciled body must keep the "+
					"version it was generated at, or the evidence it is stale is destroyed",
					tc.rel, tc.sec, got)
			}
			if tc.rel == taskfileFile {
				assertStrictYAML(t, readRepoFile(t, root, tc.rel))
			}
			// The finding persists rather than being silenced.
			if fd := driftFor(t, ctx, tc.rel); !fd.Drifted() {
				t.Fatalf("%s: drift was silenced without being fixed", tc.rel)
			}
		})
	}
}

// constBody returns a damage function that replaces a body with body outright.
func constBody(body string) func(string) string {
	return func(string) string { return body }
}

// TestCustomizedTaskIsNotExtendedByAppendedTemplateLines covers the mutative
// damage that parses cleanly. Appending a changed template line to a YAML task
// creates no duplicate key — it lands in the user's own `cmds:` list as an EXTRA
// step, or adds `deps:` beside the user's `cmds:` so the task runs both. Each
// case is a customization found in the field: a build step with an extra flag,
// an aggregate build that delegates elsewhere, an ordered chart install with
// flags the template does not carry, and a curated chart test script.
func TestCustomizedTaskIsNotExtendedByAppendedTemplateLines(t *testing.T) {
	cases := []struct {
		name string
		sec  string
		body string
	}{
		{
			name: "build step with a flag the template lacks",
			sec:  buildAPI,
			body: "    desc: \"Build api project\"\n    cmds:\n" +
				"      - task: clean-project\n        vars:\n          PROJECT_NAME: api\n" +
				"      - cmd: gol build go api --build-package ./cmd {{.SKIP_VALIDATION_ARG}} {{.VERBOSE_ARG}}\n",
		},
		{
			name: "aggregate build that runs its own cmds instead of deps",
			sec:  "build-projects",
			body: "    desc: Build all projects\n    cmds:\n" +
				"      - task: frontend:preflight\n      - task: build-all-projects\n",
		},
		{
			name: "ordered chart install with a namespace",
			sec:  "install-charts",
			body: "    desc: Install Helm charts to the target cluster\n    cmds:\n" +
				"      - gol deploy chart my-chart --namespace pki-infra {{.CLUSTER_ARG}}\n",
		},
		{
			name: "curated chart test script",
			sec:  "test-charts",
			body: "    desc: Run Helm tests for charts on the target cluster\n    cmds:\n" +
				"      - cmd: ./scripts/test-charts.sh\n",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root, ctx := generatedWorkspace(t)
			setSectionOnDisk(t, root, taskfileFile, tc.sec, "3", tc.body)
			before := readRepoFile(t, root, taskfileFile)

			res := updateWorkspaceYes(t, root, false)

			if containsString(res.Review.Applied, taskfileFile) {
				t.Fatalf("counted as applied; the customized task was extended:\n%s",
					readRepoFile(t, root, taskfileFile))
			}
			if !namesUnreconciled(res.Review.Unreconciled, taskfileFile, tc.sec) {
				t.Fatalf("section %q not reported as unreconcilable (got %v)", tc.sec, res.Review.Unreconciled)
			}
			if got := readRepoFile(t, root, taskfileFile); got != before {
				t.Fatalf("taskfile was modified despite nothing being reconcilable:\n%s", got)
			}
			if got := sectionOnDisk(t, root, taskfileFile, tc.sec).Version; got != "3" {
				t.Fatalf("section %q was restamped to %q", tc.sec, got)
			}
			if fd := driftFor(t, ctx, taskfileFile); !fd.Drifted() {
				t.Fatalf("drift was silenced without being fixed")
			}
		})
	}
}

// TestForceManagedSectionsReplacesModifiedBody covers the documented opt-in
// resolution: with --force-managed-sections the template body wins, the file
// stays valid, and the workspace converges.
func TestForceManagedSectionsReplacesModifiedBody(t *testing.T) {
	root, ctx := generatedWorkspace(t)
	reference, _ := generatedWorkspace(t)
	want := sectionOnDisk(t, reference, taskfileFile, buildAPI).Content
	setSectionOnDisk(t, root, taskfileFile, buildAPI, "3", guttedBody)

	res := updateWorkspaceYes(t, root, true)

	if !containsString(res.Review.Applied, taskfileFile) {
		t.Fatalf("forced run did not apply the taskfile (applied=%v)", res.Review.Applied)
	}
	if got := sectionOnDisk(t, root, taskfileFile, buildAPI).Content; got != want {
		t.Fatalf("forced body not restored to the template:\n--- got ---\n%s\n--- want ---\n%s", got, want)
	}
	// The forced body must be certified as written by the CLI that forced it.
	// Left unstamped, no later template change could ever upgrade it.
	got := sectionOnDisk(t, root, taskfileFile, buildAPI)
	if wantStamp := contentStamp(want, "5.0.0"); got.Hash != wantStamp {
		t.Fatalf("forced body stamp = %q, want %q", got.Hash, wantStamp)
	}
	if next := (ManagedSection{Hash: contentStamp("    cmds: []\n", "5.1.0")}); !got.Upgradable(next) {
		t.Fatalf("a later release could not upgrade the forced body (stamp %q)", got.Hash)
	}
	assertStrictYAML(t, readRepoFile(t, root, taskfileFile))
	if fd := driftFor(t, ctx, taskfileFile); fd.Drifted() {
		t.Fatalf("forced run did not converge (state %s)", fd.State)
	}
}

// TestUpdateWorkspaceNeverAnnouncesWorkItDidNotDo is the headline symptom as
// an assertion: a claim of having applied a path must be backed by a change to
// that path on disk, and a run that changes nothing must claim nothing.
func TestUpdateWorkspaceNeverAnnouncesWorkItDidNotDo(t *testing.T) {
	cases := []struct {
		name        string
		rel         string
		damage      func(t *testing.T, root string)
		wantApplied bool
	}{
		{
			name: "gutted task body cannot be applied",
			rel:  taskfileFile,
			damage: func(t *testing.T, root string) {
				setSectionOnDisk(t, root, taskfileFile, buildAPI, "3", guttedBody)
			},
			wantApplied: false,
		},
		{
			name: "reduced task body can be applied",
			rel:  taskfileFile,
			damage: func(t *testing.T, root string) {
				setSectionOnDisk(t, root, taskfileFile, buildAPI, "3", reducedBody)
			},
			wantApplied: true,
		},
		{
			name: "reduced gitignore block can be applied",
			rel:  gitignoreFile,
			damage: func(t *testing.T, root string) {
				body := sectionOnDisk(t, root, gitignoreFile, gitignoreSectionName).Content
				setSectionOnDisk(t, root, gitignoreFile, gitignoreSectionName, "3",
					strings.Replace(body, "artifacts/\n", "", 1))
			},
			wantApplied: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root, _ := generatedWorkspace(t)
			tc.damage(t, root)
			before := readRepoFile(t, root, tc.rel)

			res := updateWorkspaceYes(t, root, false)

			claimed := containsString(res.Review.Applied, tc.rel)
			changed := readRepoFile(t, root, tc.rel) != before
			if claimed != changed {
				t.Fatalf("claimed applied = %v but the file changed = %v", claimed, changed)
			}
			if claimed != tc.wantApplied {
				t.Fatalf("applied = %v, want %v", claimed, tc.wantApplied)
			}
		})
	}
}

// TestManagedSectionReferenceIsIndependentOfDisk is the structural guard. The
// defect behind both reports was not a weak comparison but a vacuous one: the
// expected body was a function of the actual body, so the two sides of the diff
// were never independent quantities. This asserts independence directly, on the
// reference DRIFT DETECTION ACTUALLY USED (FileDrift.Reference, as recorded by
// classifyFile) rather than on the field the generator published — a reference
// that exists but is not consulted would satisfy the weaker assertion while
// leaving the detector exactly as blind as before.
func TestManagedSectionReferenceIsIndependentOfDisk(t *testing.T) {
	cases := []struct {
		name    string
		rel     string
		sec     string
		damaged string
	}{
		{"taskfile", taskfileFile, buildAPI, guttedBody},
		{"sonar", sonarPropertiesFile, sonarSectionName, "sonar.sources=WRONG\n"},
		{"gitignore", gitignoreFile, gitignoreSectionName, "WRONGDIR/\n"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, cleanCtx := generatedWorkspace(t)
			pristine := comparedReferenceBody(t, cleanCtx, tc.rel, tc.sec)

			damagedRoot, damagedCtx := generatedWorkspace(t)
			setSectionOnDisk(t, damagedRoot, tc.rel, tc.sec, "5", tc.damaged)
			afterDamage := comparedReferenceBody(t, damagedCtx, tc.rel, tc.sec)

			if afterDamage != pristine {
				t.Fatalf("%s: the reference body of section %q moved with the on-disk body — "+
					"expected is a function of actual, so drift detection is vacuous.\n"+
					"--- pristine disk ---\n%s\n--- damaged disk ---\n%s",
					tc.rel, tc.sec, pristine, afterDamage)
			}
		})
	}
}

// comparedReferenceBody returns the body drift detection actually compared one
// managed section against, taken from the drift report rather than re-derived.
func comparedReferenceBody(t *testing.T, ctx *WizardContext, rel, name string) string {
	t.Helper()
	fd := driftFor(t, ctx, rel)
	for _, s := range fd.Reference {
		if s.Name == name {
			return s.Content
		}
	}
	t.Fatalf("%s: drift detection compared no reference for section %q", rel, name)
	return ""
}

// TestExpectedOutputPublishesTheReference pins the projection: whatever a
// generator declares must reach the drift consumer, or classifyFile silently
// falls back to deriving expected from actual.
func TestExpectedOutputPublishesTheReference(t *testing.T) {
	_, ctx := generatedWorkspace(t)
	files, err := ExpectedOutputForContext(ctx)
	if err != nil {
		t.Fatalf("ExpectedOutputForContext: %v", err)
	}
	want := map[string]string{
		taskfileFile:        buildAPI,
		sonarPropertiesFile: sonarSectionName,
		gitignoreFile:       gitignoreSectionName,
	}
	for i := range files {
		section, ok := want[files[i].Path]
		if !ok {
			continue
		}
		delete(want, files[i].Path)
		if !declaresSection(files[i].Reference, section) {
			t.Errorf("%s publishes no reference for section %q", files[i].Path, section)
		}
	}
	for path := range want {
		t.Errorf("%s is absent from the expected output entirely", path)
	}
}

// declaresSection reports whether sections names the given section.
func declaresSection(sections []ManagedSection, name string) bool {
	for _, s := range sections {
		if s.Name == name {
			return true
		}
	}
	return false
}

// TestCRLFCheckoutIsNotFalseDrift covers the failure mode the reference
// introduces if left unhandled. The reference renders LF from an in-memory
// template; a CRLF checkout differs from it on EVERY line of EVERY managed
// section. Reporting that would be a false positive on every file — strictly
// worse than the blindness being fixed — so the reference is adapted to the
// file's dominant line ending before it is compared or written.
func TestCRLFCheckoutIsNotFalseDrift(t *testing.T) {
	for _, rel := range []string{taskfileFile, sonarPropertiesFile, gitignoreFile} {
		t.Run(rel, func(t *testing.T) {
			root, ctx := generatedWorkspace(t)
			writeRepoFile(t, root, rel, toCRLF(readRepoFile(t, root, rel)))

			fd := driftFor(t, ctx, rel)
			for i := range fd.Sections {
				if fd.Sections[i].Drifted() {
					t.Fatalf("%s: section %q reported as drift on a CRLF checkout (kind %s)",
						rel, fd.Sections[i].Name, fd.Sections[i].Kind)
				}
			}
		})
	}
}

// TestCRLFReconciliationDoesNotMixLineEndings covers the write half: a section
// reconciled in a CRLF file must not acquire LF terminators.
func TestCRLFReconciliationDoesNotMixLineEndings(t *testing.T) {
	root, _ := generatedWorkspace(t)
	body := sectionOnDisk(t, root, gitignoreFile, gitignoreSectionName).Content
	setSectionOnDisk(t, root, gitignoreFile, gitignoreSectionName, "5",
		strings.Replace(body, "artifacts/", "WRONGDIR/", 1))
	writeRepoFile(t, root, gitignoreFile, toCRLF(readRepoFile(t, root, gitignoreFile)))

	updateWorkspaceYes(t, root, false)

	got := readRepoFile(t, root, gitignoreFile)
	if !strings.Contains(got, "artifacts/") {
		t.Fatalf("required entry not restored on a CRLF checkout:\n%q", got)
	}
	if strings.Contains(strings.ReplaceAll(got, "\r\n", ""), "\n") {
		t.Fatalf("reconciliation left mixed line endings:\n%q", got)
	}
}

// TestUnreconciledRemedyNamesOnlyWorkingCommands guards the report against the
// failure it exists to prevent: telling the user to run something that cannot
// work.
//
// Per-unit eject is registered for taskfile.yml alone (externalUnitOwners), so
// `gol eject task sonar-managed-keys` fails with `Unknown task step`. A
// remedy line is a promise; one that costs the user a round trip to discover is
// wrong is worse than offering no remedy at all.
func TestUnreconciledRemedyNamesOnlyWorkingCommands(t *testing.T) {
	cases := []struct {
		name       string
		section    UnreconciledSection
		wantEject  bool
		wantSubstr []string
	}{
		{
			name:      "taskfile offers per-unit eject",
			section:   UnreconciledSection{Path: taskfileFile, Name: buildAPI, Reason: "duplicate key"},
			wantEject: true,
			wantSubstr: []string{
				taskfileFile, buildAPI, "gol eject task " + buildAPI, "--force-managed-sections",
			},
		},
		{
			name:      "sonar offers whole-file ownership instead",
			section:   UnreconciledSection{Path: sonarPropertiesFile, Name: sonarSectionName, Reason: "twice"},
			wantEject: false,
			wantSubstr: []string{
				sonarPropertiesFile, sonarSectionName, GolemKeepMarker, "--force-managed-sections",
			},
		},
		{
			name:       "gitignore offers whole-file ownership instead",
			section:    UnreconciledSection{Path: gitignoreFile, Name: gitignoreSectionName, Reason: "x"},
			wantEject:  false,
			wantSubstr: []string{gitignoreFile, GolemKeepMarker, "--force-managed-sections"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := tc.section.Remedy()
			if strings.Contains(got, "gol eject task") != tc.wantEject {
				t.Fatalf("names `gol eject task` = %v, want %v: %s",
					!tc.wantEject, tc.wantEject, got)
			}
			for _, want := range tc.wantSubstr {
				if !strings.Contains(got, want) {
					t.Errorf("remedy is missing %q: %s", want, got)
				}
			}
		})
	}
}

// TestUnreconciledRemedyIsOneLine keeps a multi-line parser error from breaking
// the bulleted report it is embedded in.
func TestUnreconciledRemedyIsOneLine(t *testing.T) {
	u := UnreconciledSection{
		Path:   taskfileFile,
		Name:   buildAPI,
		Reason: "yaml: unmarshal errors:\n  line 28: mapping key \"cmds\" already defined at line 26",
	}
	got := u.Remedy()
	if strings.Contains(got, "\n") {
		t.Fatalf("remedy spans multiple lines: %q", got)
	}
	if !strings.Contains(got, "mapping key \"cmds\" already defined") {
		t.Fatalf("remedy lost the cause: %s", got)
	}
}

// TestCorruptedMarkersAreRepairedWithoutLaunderingADivergedBody covers the
// interaction between the two repair paths. A stray marker line belongs to no
// section, so reconciling section bodies cannot fix it; the merge result is used
// as the base because every merge-mode renderer strips the on-disk markers and
// re-emits them around the bodies it found, which restores the structure without
// touching content.
//
// The second half is the trap: the merge result restamps every section it
// re-wraps, so re-basing onto it could silently certify a diverged body as
// current — the same failure, reached by a different route. The per-section
// pass must still refuse.
func TestCorruptedMarkersAreRepairedWithoutLaunderingADivergedBody(t *testing.T) {
	t.Run("markers alone are repaired", func(t *testing.T) {
		root, ctx := generatedWorkspace(t)
		content := readRepoFile(t, root, taskfileFile)
		begin := "    " + SectionBeginMarker(MarkerStyleHash, buildAPI, "5") + "\n"
		writeRepoFile(t, root, taskfileFile, strings.Replace(content, begin, begin+begin, 1))

		updateWorkspaceYes(t, root, false)

		assertStrictYAML(t, readRepoFile(t, root, taskfileFile))
		if fd := driftFor(t, ctx, taskfileFile); fd.Drifted() {
			t.Fatalf("duplicated begin marker not repaired (state %s)", fd.State)
		}
	})

	t.Run("a diverged body is not restamped by a marker repair", func(t *testing.T) {
		root, _ := generatedWorkspace(t)
		setSectionOnDisk(t, root, taskfileFile, buildAPI, "3", guttedBody)
		content := readRepoFile(t, root, taskfileFile)
		strayEnd := "    " + SectionEndMarker(MarkerStyleHash, "clean-project") + "\n"
		writeRepoFile(t, root, taskfileFile, content+strayEnd)

		res := updateWorkspaceYes(t, root, false)

		if !namesUnreconciled(res.Review.Unreconciled, taskfileFile, buildAPI) {
			t.Fatalf("diverged body not reported while repairing markers (got %v)", res.Review.Unreconciled)
		}
		if got := sectionOnDisk(t, root, taskfileFile, buildAPI); got.Version != "3" {
			t.Fatalf("diverged section restamped to %q by a marker repair", got.Version)
		}
		if !strings.Contains(sectionOnDisk(t, root, taskfileFile, buildAPI).Content, "cmds: []") {
			t.Fatal("the user's body was replaced during a marker repair")
		}
	})
}

// toCRLF normalises content to CRLF terminators.
func toCRLF(content string) string {
	return strings.ReplaceAll(strings.ReplaceAll(content, "\r\n", "\n"), "\n", "\r\n")
}

// namesUnreconciled reports whether sections names the given path/section pair.
func namesUnreconciled(sections []UnreconciledSection, path, name string) bool {
	for _, s := range sections {
		if s.Path == path && s.Name == name {
			return true
		}
	}
	return false
}
