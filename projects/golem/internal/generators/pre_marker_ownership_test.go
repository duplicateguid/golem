package generators

import (
	"strings"
	"testing"
)

// This file guards the upgrade path from a PRE-MARKER workspace — one generated
// by a golem that emitted no `golem:generated` markers, then edited by its
// owners — to the marker model.
//
// Before the marker model, a merge only ADDED missing tasks and entries: once a
// task or entry existed, it was the user's. The first `gol update workspace`
// must keep that promise. It once did not: the migration wrapped every task
// whose NAME matched a managed task in markers, whatever its body, so the next
// reconciliation appended template lines into customised YAML (a second build
// cmd, every chart installed twice, a `deps:` the user had removed) or reported
// bodies the user never touched as "modified inside the markers". Required
// .gitignore entries and sonar keys written outside a managed block were
// reported as a missing section no write could insert, so the drift nag never
// cleared.

// preMarkerWorkspace builds a generated workspace and strips every
// `golem:generated` marker from the merge-mode artifacts, reproducing what a
// pre-marker golem left on disk.
func preMarkerWorkspace(t *testing.T) (string, *WizardContext) {
	t.Helper()
	root, ctx := generatedWorkspace(t)
	for _, rel := range []string{taskfileFile, gitignoreFile, sonarPropertiesFile} {
		writeRepoFile(t, root, rel, stripSectionMarkerLines(readRepoFile(t, root, rel), MarkerStyleHash))
	}
	return root, ctx
}

// taskBodyOnDisk returns the body of a top-level task in the taskfile on disk,
// whether or not it carries markers.
func taskBodyOnDisk(t *testing.T, root, task string) string {
	t.Helper()
	clean := stripSectionMarkerLines(readRepoFile(t, root, taskfileFile), MarkerStyleHash)
	body, ok := taskBodies([]byte(clean), map[string]bool{task: true}, "5")[task]
	if !ok {
		t.Fatalf("task %q not found in %s", task, taskfileFile)
	}
	return body
}

// keptIn reports whether the migration recorded name as kept for rel.
func keptIn(kept []KeptFile, rel, name string) bool {
	for i := range kept {
		if kept[i].Path == rel && containsString(kept[i].Units, name) {
			return true
		}
	}
	return false
}

// TestPreMarkerTaskfileKeepsCustomisedTasks is the regression for the QA report:
// `update workspace --yes` on a pre-marker repo must leave a customised task
// byte-for-byte as the user wrote it, must not claim it with markers, must
// report nothing unreconciled, and must converge so the drift nag clears. A task
// still identical to the template is claimed, since golem wrote it.
func TestPreMarkerTaskfileKeepsCustomisedTasks(t *testing.T) {
	cases := []struct {
		name      string
		customise func(body string) string
		wantOwned bool
	}{
		{
			name:      "pristine task is claimed",
			customise: func(body string) string { return body },
			wantOwned: false,
		},
		{
			name: "customised cmd stays the user's",
			customise: func(body string) string {
				return strings.Replace(body, "gol build go api", "gol build go api --build-package ./cmd", 1)
			},
			wantOwned: true,
		},
		{
			name: "customised desc stays the user's",
			customise: func(body string) string {
				return strings.Replace(body, `desc: "Build api project"`, `desc: "Build the api service"`, 1)
			},
			wantOwned: true,
		},
		{
			name: "removed cmds stays the user's",
			customise: func(string) string {
				return reducedBody
			},
			wantOwned: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root, ctx := preMarkerWorkspace(t)
			original := taskBodyOnDisk(t, root, buildAPI)
			custom := tc.customise(original)
			content := readRepoFile(t, root, taskfileFile)
			writeRepoFile(t, root, taskfileFile, strings.Replace(content, original, custom, 1))

			res := updateWorkspaceYes(t, root, false)

			if len(res.Review.Unreconciled) != 0 {
				t.Fatalf("reported unreconciled sections on an untouched upgrade: %v", res.Review.Unreconciled)
			}
			if got := taskBodyOnDisk(t, root, buildAPI); got != custom {
				t.Fatalf("task body changed:\n--- got ---\n%s\n--- want ---\n%s", got, custom)
			}
			marked := sectionContentByName(ParseManagedSections(readRepoFile(t, root, taskfileFile), MarkerStyleHash))
			if _, isMarked := marked[buildAPI]; isMarked == tc.wantOwned {
				t.Fatalf("%s marked = %v, want %v", buildAPI, isMarked, !tc.wantOwned)
			}
			if got := keptIn(res.MarkersKept, taskfileFile, buildAPI); got != tc.wantOwned {
				t.Fatalf("migration reported %s kept = %v, want %v (kept=%v)", buildAPI, got, tc.wantOwned, res.MarkersKept)
			}
			assertStrictYAML(t, readRepoFile(t, root, taskfileFile))
			if fd := driftFor(t, ctx, taskfileFile); fd.Drifted() {
				t.Fatalf("taskfile still drifted after update workspace --yes (state %s, sections %+v)", fd.State, fd.Sections)
			}
		})
	}
}

// TestEntriesOutsideManagedBlock covers merge-mode files whose required content
// sits outside any managed block. The merge honours content written anywhere in
// the file, so drift must too: all present is up to date, and only genuinely
// missing content is drift — which a run then repairs.
func TestEntriesOutsideManagedBlock(t *testing.T) {
	cases := []struct {
		name        string
		rel         string
		content     func(t *testing.T, root string) string
		wantDrifted bool
	}{
		{
			name: "gitignore with every required entry outside a block",
			rel:  gitignoreFile,
			content: func(*testing.T, string) string {
				return "*.tmp\n" + joinBlockLines(requiredGitignoreEntries) + "# user entries\n.idea/\n"
			},
			wantDrifted: false,
		},
		{
			name: "gitignore missing a required entry",
			rel:  gitignoreFile,
			content: func(*testing.T, string) string {
				return "*.tmp\n" + joinBlockLines(requiredGitignoreEntries[1:])
			},
			wantDrifted: true,
		},
		{
			name: "sonar missing one key, others hand-tuned outside a block",
			rel:  sonarPropertiesFile,
			content: func(t *testing.T, root string) string {
				content := strings.Replace(readRepoFile(t, root, sonarPropertiesFile),
					"sonar.sources=projects/api", "sonar.sources=projects/api/src", 1)
				return strings.Replace(content, "sonar.tests=projects/api\n", "", 1)
			},
			wantDrifted: true,
		},
		{
			name: "sonar with every managed key hand-tuned outside a block",
			rel:  sonarPropertiesFile,
			content: func(t *testing.T, root string) string {
				return strings.Replace(readRepoFile(t, root, sonarPropertiesFile),
					"sonar.sources=projects/api", "sonar.sources=projects/api/src", 1)
			},
			wantDrifted: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root, ctx := preMarkerWorkspace(t)
			writeRepoFile(t, root, tc.rel, tc.content(t, root))

			if fd := driftFor(t, ctx, tc.rel); fd.Drifted() != tc.wantDrifted {
				t.Fatalf("drifted = %v, want %v (state %s, sections %+v)", fd.Drifted(), tc.wantDrifted, fd.State, fd.Sections)
			}
			before := readRepoFile(t, root, tc.rel)
			res := updateWorkspaceYes(t, root, false)
			if len(res.Review.Unreconciled) != 0 {
				t.Fatalf("reported unreconciled sections: %v", res.Review.Unreconciled)
			}
			if changed := readRepoFile(t, root, tc.rel) != before; changed != tc.wantDrifted {
				t.Fatalf("file changed = %v, want %v", changed, tc.wantDrifted)
			}
			if fd := driftFor(t, ctx, tc.rel); fd.Drifted() {
				t.Fatalf("still drifted after update workspace --yes (state %s)", fd.State)
			}
			assertNoDuplicateEntries(t, tc.rel, readRepoFile(t, root, tc.rel))
		})
	}
}

// assertNoDuplicateEntries fails when a repair copied an entry or key the user
// already provides outside the managed block into it.
func assertNoDuplicateEntries(t *testing.T, rel, content string) {
	t.Helper()
	seen := make(map[string]bool)
	for _, line := range strings.Split(content, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		id := trimmed
		if rel == sonarPropertiesFile {
			id = propertyKey(trimmed)
		}
		if seen[id] {
			t.Fatalf("%s defines %q twice:\n%s", rel, id, content)
		}
		seen[id] = true
	}
}

// TestUnmarkedTaskStaysEjectable guards `gol eject task` on a customised task
// the user defined without markers. Units is parsed from the markers, so a task
// that claimedTaskSet leaves unwrapped must still be offered as a unit, or eject
// could no longer move a customised root task into the managed sibling.
func TestUnmarkedTaskStaysEjectable(t *testing.T) {
	root, ctx := preMarkerWorkspace(t)
	original := taskBodyOnDisk(t, root, buildAPI)
	content := readRepoFile(t, root, taskfileFile)
	writeRepoFile(t, root, taskfileFile, strings.Replace(content, original, reducedBody, 1))

	plan, err := RenderPlan(ctx)
	if err != nil {
		t.Fatalf("RenderPlan: %v", err)
	}
	for i := range plan {
		if plan[i].Path != taskfileFile {
			continue
		}
		if _, marked := sectionContentByName(ParseManagedSections(string(plan[i].Content), MarkerStyleHash))[buildAPI]; marked {
			t.Fatalf("customised %s was claimed with markers in the render", buildAPI)
		}
		for _, u := range plan[i].Units {
			if u.Name == buildAPI {
				if !u.Managed || u.Owned || string(u.Content) != original {
					t.Fatalf("%s unit = %+v, want managed, not owned, seeded from the template", buildAPI, u)
				}
				return
			}
		}
		t.Fatalf("customised %s missing from the taskfile's units; eject cannot resolve it", buildAPI)
	}
	t.Fatalf("%s missing from the render plan", taskfileFile)
}

// TestPreMarkerTaskfileEveryTaskCustomised covers the upgrade where no task
// matches the template, so the migration wraps nothing. Every task must still be
// reported as kept, left byte-for-byte, and the workspace must converge.
func TestPreMarkerTaskfileEveryTaskCustomised(t *testing.T) {
	root, ctx := generatedWorkspace(t)
	names := ParseManagedSections(readRepoFile(t, root, taskfileFile), MarkerStyleHash)
	writeRepoFile(t, root, taskfileFile, stripSectionMarkerLines(readRepoFile(t, root, taskfileFile), MarkerStyleHash))
	for _, s := range names {
		body := taskBodyOnDisk(t, root, s.Name)
		content := readRepoFile(t, root, taskfileFile)
		writeRepoFile(t, root, taskfileFile, strings.Replace(content, body, "    # customised by the team\n"+body, 1))
	}
	before := readRepoFile(t, root, taskfileFile)

	res := updateWorkspaceYes(t, root, false)

	if res.MarkersMigrated != 0 {
		t.Fatalf("migrated %d markers into a taskfile with no pristine task", res.MarkersMigrated)
	}
	for _, s := range names {
		if !keptIn(res.MarkersKept, taskfileFile, s.Name) {
			t.Errorf("%s not reported as kept (kept=%v)", s.Name, res.MarkersKept)
		}
	}
	if got := readRepoFile(t, root, taskfileFile); got != before {
		t.Fatalf("taskfile changed:\n%s", got)
	}
	if len(res.Review.Unreconciled) != 0 {
		t.Fatalf("reported unreconciled sections: %v", res.Review.Unreconciled)
	}
	if fd := driftFor(t, ctx, taskfileFile); fd.Drifted() {
		t.Fatalf("taskfile still drifted (state %s)", fd.State)
	}

	// The note is a reminder on every run while nothing in the file is marked,
	// and the file is still never touched.
	again := updateWorkspaceYes(t, root, false)
	if !keptIn(again.MarkersKept, taskfileFile, names[0].Name) {
		t.Errorf("second run no longer names the kept tasks (kept=%v)", again.MarkersKept)
	}
	if again.HasDrift || readRepoFile(t, root, taskfileFile) != before {
		t.Fatalf("second run reported drift or changed the taskfile")
	}
}

// TestMarkedTaskWithLostMarkerStaysManaged guards against a damaged marker
// handing a claimed task to the user. A marked task whose end marker was lost is
// still golem's: it is re-wrapped, its customised body is kept and reported,
// and it is never silently stripped of its remaining marker.
func TestMarkedTaskWithLostMarkerStaysManaged(t *testing.T) {
	root, _ := generatedWorkspace(t)
	pristine := sectionOnDisk(t, root, taskfileFile, buildAPI).Content
	custom := strings.Replace(pristine, "gol build go api", "gol build go api --build-package ./cmd", 1)
	setSectionOnDisk(t, root, taskfileFile, buildAPI, "3", custom)
	endMarker := taskBodyIndent + SectionEndMarker(MarkerStyleHash, buildAPI) + "\n"
	content := readRepoFile(t, root, taskfileFile)
	if !strings.Contains(content, endMarker) {
		t.Fatalf("fixture has no end marker %q", endMarker)
	}
	writeRepoFile(t, root, taskfileFile, strings.Replace(content, endMarker, "", 1))

	res := updateWorkspaceYes(t, root, false)

	if !namesUnreconciled(res.Review.Unreconciled, taskfileFile, buildAPI) {
		t.Fatalf("%s not reported as unreconciled (got %v)", buildAPI, res.Review.Unreconciled)
	}
	got := sectionOnDisk(t, root, taskfileFile, buildAPI)
	if got.Content != custom {
		t.Fatalf("customised body not kept:\n--- got ---\n%s\n--- want ---\n%s", got.Content, custom)
	}
	if got.Version != "3" {
		t.Fatalf("diverged body restamped to %q; it must keep the version it was generated at", got.Version)
	}
	assertStrictYAML(t, readRepoFile(t, root, taskfileFile))
}

// TestMarkerLineHelpers covers the marker-line scanners that must see a marker
// whether or not it pairs into a section.
func TestMarkerLineHelpers(t *testing.T) {
	begin := func(name, v string) string { return "    " + SectionBeginMarker(MarkerStyleHash, name, v) + "\n" }
	end := func(name string) string { return "    " + SectionEndMarker(MarkerStyleHash, name) + "\n" }
	cases := []struct {
		name         string
		content      string
		wantNames    string
		wantVersions map[string]string
	}{
		{name: "no markers", content: "tasks:\n  a:\n    cmds: []\n", wantNames: "", wantVersions: map[string]string{}},
		{name: "paired", content: begin("a", "5") + "x\n" + end("a"), wantNames: "a", wantVersions: map[string]string{"a": "5"}},
		{name: "begin only", content: begin("a", "3") + "x\n", wantNames: "a", wantVersions: map[string]string{"a": "3"}},
		{name: "end only", content: "x\n" + end("b"), wantNames: "b", wantVersions: map[string]string{}},
		{name: "first stamp wins", content: begin("a", "3") + end("a") + begin("a", "5") + end("a"), wantNames: "a", wantVersions: map[string]string{"a": "3"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var names []string
			for n := range markerNames([]byte(tc.content), MarkerStyleHash) {
				names = append(names, n)
			}
			if got := strings.Join(names, ","); got != tc.wantNames {
				t.Errorf("markerNames = %q, want %q", got, tc.wantNames)
			}
			got := beginMarkerVersions([]byte(tc.content), MarkerStyleHash)
			if len(got) != len(tc.wantVersions) {
				t.Fatalf("beginMarkerVersions = %v, want %v", got, tc.wantVersions)
			}
			for k, v := range tc.wantVersions {
				if got[k] != v {
					t.Errorf("beginMarkerVersions[%q] = %q, want %q", k, got[k], v)
				}
			}
		})
	}
}

// TestCoveredOutside checks that only content outside the managed sections
// covers a reference line, judged by entry for .gitignore and by key for sonar.
func TestCoveredOutside(t *testing.T) {
	block := func(body string) string {
		return SectionBeginMarker(MarkerStyleHash, "s", "5") + "\n" + body + SectionEndMarker(MarkerStyleHash, "s") + "\n"
	}
	sonar := "sonar.exclusions=\\\n  sonar.sources=continuation,\\\n  x\nsonar.tests=mine\n" + block("sonar.sources=inblock\n")
	cases := []struct {
		name string
		path string
		doc  string
		line string
		want bool
	}{
		{"gitignore entry outside", gitignoreFile, "logs/\n" + block("x/\n"), "logs/", true},
		{"gitignore entry only in block", gitignoreFile, "logs/\n" + block("x/\n"), "x/", false},
		{"sonar key outside, other value", sonarPropertiesFile, sonar, "sonar.tests=projects/api", true},
		{"sonar key only in block", sonarPropertiesFile, sonar, "sonar.sources=projects/api", false},
		{"sonar continuation is not a key", sonarPropertiesFile, sonar, "sonar.sources=x", false},
		{"taskfile covers nothing", taskfileFile, "build-api:\n", "build-api:", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := coveredOutside(tc.path, []byte(tc.doc))(tc.line); got != tc.want {
				t.Errorf("covered(%q) = %v, want %v", tc.line, got, tc.want)
			}
		})
	}
}
