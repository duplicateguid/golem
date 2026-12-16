//go:build golden && linux

package golden

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/tests/harness"
)

// sidebarLayout is the whole-file docs artifact the layout cases edit.
const sidebarLayout = "docs/layouts/partials/docs/sidebar.html"

// previousNameFiles returns the files of the previous-name fixture, a
// repository generated under the tool's previous name.
func previousNameFiles(t *testing.T) map[string]string {
	t.Helper()
	path := filepath.Join("..", "..", filepath.FromSlash(harness.PreviousNameFixture))
	files, err := harness.ReadWorkspaceArchive(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return files
}

// treeExpectation states what the working tree must look like once
// `gol update workspace` has run.
type treeExpectation int

const (
	// treeGolden compares the case's checkFiles against the golden tree and
	// leaves every other path unconstrained.
	treeGolden treeExpectation = iota
	// treeRestored requires the whole tree to be byte-identical to the
	// post-generate snapshot: update undid the hand edit exactly.
	treeRestored
	// treeUntouched requires the whole tree to be byte-identical to the
	// post-mutation snapshot: update wrote nothing at all.
	treeUntouched
)

// updateDriftCase is one end-to-end drift scenario: scaffold a repo, generate
// into it, hand-edit the result, then run `gol update workspace` and assert
// the reconciled tree.
type updateDriftCase struct {
	name string
	// fixture is the repo scaffolded before generation.
	fixture repoFixture
	// generateArgs defaults to {"generate", "all"}.
	generateArgs []string
	// mutate applies the hand edit that creates the drift. A nil mutate is the
	// no-drift case.
	mutate func(t *testing.T, dir string)
	// updateArgs defaults to {"update", "workspace", "--yes"}.
	updateArgs []string
	// env is appended to the update run's environment (last assignment wins).
	env []string
	// wantExit is the expected exit code of the update run.
	wantExit int
	// wantOutput lists substrings the update run must print.
	wantOutput []string
	// expectation selects the whole-tree assertion.
	expectation treeExpectation
	// goldenDir is the testdata directory for treeGolden cases.
	goldenDir string
	// checkFiles are the paths compared against goldenDir.
	checkFiles []string
	// wantIdempotent re-runs update and requires the second run to write nothing.
	wantIdempotent bool
}

const gitignoreBegin = "# golem:generated gitignore-entries"

// updateDriftCases enumerate the reconciliation contracts `update workspace`
// must honour. Each entry names the property it locks in; the assertions were
// derived by reading internal/generators/{drift,update_workspace,section_markers}.go
// and confirmed against the real binary, not assumed.
var updateDriftCases = []updateDriftCase{
	{
		// Contract: a freshly generated tree has no drift and update is a no-op.
		name:        "clean tree reports no drift",
		fixture:     goFixture(),
		wantOutput:  []string{"Workspace is up to date"},
		expectation: treeUntouched,
	},
	{
		// Contract: deleting one entry from inside a merge-managed block
		// restores the FULL union as a SINGLE block. Before the fix this
		// destroyed the four surviving entries and oscillated forever.
		//
		// The restored entry is appended to the end of the managed body rather
		// than reinserted at its original offset: the merge renderer keeps the
		// on-disk body verbatim and only adds what is missing, which is the
		// least destructive behaviour for a block a user may have added their
		// own lines to. The golden locks in that ordering.
		name:    "deleted merge-managed entry is restored as one block",
		fixture: goFixture(),
		mutate: func(t *testing.T, dir string) {
			dropLine(t, filepath.Join(dir, ".gitignore"), "logs/")
		},
		expectation:    treeGolden,
		goldenDir:      "update-gitignore-entry-restored",
		checkFiles:     []string{".gitignore"},
		wantIdempotent: true,
	},
	{
		// Contract: a file poisoned by the pre-fix delta-append — two
		// blocks sharing one section name — collapses back to a single block
		// holding the union, rather than one half overwriting the other.
		name:    "duplicated merge-managed block collapses to the union",
		fixture: goFixture(),
		mutate: func(t *testing.T, dir string) {
			poisonGitignore(t, filepath.Join(dir, ".gitignore"))
		},
		expectation:    treeGolden,
		goldenDir:      "update-gitignore-duplicate-collapsed",
		checkFiles:     []string{".gitignore"},
		wantIdempotent: true,
	},
	{
		// Contract: deleting the ENTIRE managed block — both markers and the
		// body — is recoverable; update re-emits the whole section rather than
		// treating the absent markers as "nothing is managed here" and doing
		// nothing. Distinct from the sibling "deleted merge-managed entry" case,
		// which removes only one line from inside a surviving block.
		//
		// This needs a golden rather than treeRestored because the recovered
		// file is NOT byte-identical to the post-generate one: re-emitting the
		// section leaves an extra leading blank line. Pinning that exactly is
		// the point — it is the kind of near-miss a whole-tree assertion would
		// either miss or over-constrain.
		name:    "fully deleted managed block is re-emitted",
		fixture: goFixture(),
		mutate: func(t *testing.T, dir string) {
			dropManagedBlock(t, filepath.Join(dir, ".gitignore"), "gitignore-entries")
		},
		expectation:    treeGolden,
		goldenDir:      "update-gitignore-block-restored",
		checkFiles:     []string{".gitignore"},
		wantIdempotent: true,
	},
	{
		// Contract: a merge-managed file deleted outright is recreated
		// byte-identically. The existing "deleted generated file is recreated"
		// case covers a whole-file artifact (sidebar.html); this covers the
		// merge-managed path, which reconstructs the file from a section
		// renderer rather than copying a template, and is therefore a different
		// code path with a different way to go wrong.
		name:    "deleted merge-managed file is recreated",
		fixture: goFixture(),
		mutate: func(t *testing.T, dir string) {
			removeFile(t, filepath.Join(dir, ".gitignore"))
		},
		expectation:    treeRestored,
		wantIdempotent: true,
	},
	{
		// Contract: text outside the markers is user-owned and survives an apply.
		name:    "user content outside the markers survives",
		fixture: goFixture(),
		mutate: func(t *testing.T, dir string) {
			path := filepath.Join(dir, ".gitignore")
			dropLine(t, path, "logs/")
			wrapWithUserContent(t, path)
		},
		expectation:    treeGolden,
		goldenDir:      "update-gitignore-user-content",
		checkFiles:     []string{".gitignore"},
		wantIdempotent: true,
	},
	{
		// Contract: a generated file the user deleted is recreated byte-identically.
		name:    "deleted generated file is recreated",
		fixture: goFixture(),
		mutate: func(t *testing.T, dir string) {
			removeFile(t, filepath.Join(dir, sidebarLayout))
		},
		expectation:    treeRestored,
		wantIdempotent: true,
	},
	{
		// Contract: a whole-file artifact (no markers) still carrying an
		// earlier unedited render is upgraded to the current one.
		name:    "stale whole-file render is upgraded verbatim",
		fixture: goFixture(),
		mutate: func(t *testing.T, dir string) {
			writeFile(t, filepath.Join(dir, sidebarLayout), previousNameFiles(t)[sidebarLayout])
		},
		expectation:    treeRestored,
		wantIdempotent: true,
	},
	{
		// Contract: a docs layout the repo has
		// customised matches no golem render, so it is the repo's and is
		// never rewritten — the update used to replace it with the generic
		// scaffold, dropping the repo's Mermaid loader and nested sidebar.
		name:    "customised docs layout is never touched",
		fixture: goFixture(),
		mutate: func(t *testing.T, dir string) {
			appendToFile(t, filepath.Join(dir, sidebarLayout), "<!-- hand edit -->\n")
		},
		expectation:    treeUntouched,
		wantIdempotent: true,
	},
	{
		// Contract: a deleted end marker is repaired to the canonical form,
		// because the taskfile renderer strips markers and re-wraps each unit.
		name:    "missing end marker is repaired",
		fixture: goFixture(),
		mutate: func(t *testing.T, dir string) {
			dropMatchingLine(t, filepath.Join(dir, "taskfile.yml"), "golem:generated-end build-api")
		},
		expectation:    treeRestored,
		wantIdempotent: true,
	},
	{
		// Contract: a deleted begin marker is likewise repaired.
		name:    "missing begin marker is repaired",
		fixture: goFixture(),
		mutate: func(t *testing.T, dir string) {
			dropMatchingLine(t, filepath.Join(dir, "taskfile.yml"), "golem:generated build-api ")
		},
		expectation:    treeRestored,
		wantIdempotent: true,
	},
	{
		// Contract: a begin marker duplicated by hand collapses back to one.
		name:    "duplicated begin marker is repaired",
		fixture: goFixture(),
		mutate: func(t *testing.T, dir string) {
			duplicateMatchingLine(t, filepath.Join(dir, "taskfile.yml"), "golem:generated build-api ")
		},
		expectation:    treeRestored,
		wantIdempotent: true,
	},
	{
		// Contract: a whole managed unit deleted from a multi-unit file is
		// re-added while its siblings and the user's trailing text stay put.
		// The re-added unit lands at the end of the file, not in its original
		// position — that is the renderer's actual behaviour, so assert it.
		name:    "deleted taskfile unit is re-added, siblings untouched",
		fixture: goFixture(),
		mutate: func(t *testing.T, dir string) {
			path := filepath.Join(dir, "taskfile.yml")
			dropTaskfileTask(t, path, "build-projects")
			appendToFile(t, path, "\n# user trailing content\n")
		},
		expectation:    treeGolden,
		goldenDir:      "update-taskfile-unit-readded",
		checkFiles:     []string{"taskfile.yml"},
		wantIdempotent: true,
	},
	{
		// Contract: a file carrying `golem:keep` is owned by the user and is
		// never rewritten, however far it has drifted.
		name:    "owned file is never touched",
		fixture: goFixture(),
		mutate: func(t *testing.T, dir string) {
			appendToFile(t, filepath.Join(dir, ".github/workflows/ci.yaml"), "\n# user owns this file\n")
		},
		expectation: treeUntouched,
	},
	{
		// Contract: under CI the command is report-only — it lists the drift and
		// writes nothing, even with --yes.
		name:    "CI run is report-only",
		fixture: goFixture(),
		mutate: func(t *testing.T, dir string) {
			dropLine(t, filepath.Join(dir, ".gitignore"), "logs/")
		},
		env:         []string{"CI=true", "GITHUB_ACTIONS=true"},
		wantOutput:  []string{"CI detected — report-only", ".gitignore"},
		expectation: treeUntouched,
	},
	{
		// Contract: without --yes on a non-TTY the command nags and writes nothing.
		name:    "non-interactive run without --yes writes nothing",
		fixture: goFixture(),
		mutate: func(t *testing.T, dir string) {
			dropLine(t, filepath.Join(dir, ".gitignore"), "logs/")
		},
		updateArgs:  []string{"update", "workspace"},
		wantOutput:  []string{"suggested workspace update(s) available"},
		expectation: treeUntouched,
	},
}

// TestUpdateWorkspaceDriftGolden is the end-to-end drift matrix for
// `gol update workspace`: generate, hand-edit, reconcile, assert. It is the
// coverage unit tests structurally cannot provide, because the property under
// test is "the re-render agrees with what generate wrote to disk".
func TestUpdateWorkspaceDriftGolden(t *testing.T) {
	t.Parallel()
	for _, tc := range updateDriftCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			runUpdateDriftCase(t, tc)
		})
	}
}

func runUpdateDriftCase(t *testing.T, tc updateDriftCase) {
	t.Helper()
	dir := tc.fixture.scaffold(t)
	generateArgs := tc.generateArgs
	if len(generateArgs) == 0 {
		generateArgs = []string{"generate", "all"}
	}
	if out, code := runGolemWithExit(t, dir, generateArgs...); code != 0 {
		t.Fatalf("gol %v exited with %d:\n%s", generateArgs, code, out)
	}
	generated := snapshotTree(t, dir)

	if tc.mutate != nil {
		tc.mutate(t, dir)
	}
	mutated := snapshotTree(t, dir)

	out, code := runGolemEnv(t, dir, nil, tc.env, updateArgsOf(tc)...)
	if code != tc.wantExit {
		t.Fatalf("gol update workspace exited with %d, want %d:\n%s", code, tc.wantExit, out)
	}
	assertOutputContains(t, out, tc.wantOutput)
	assertTree(t, dir, tc, generated, mutated)

	if tc.wantIdempotent {
		assertUpdateIdempotent(t, dir, tc)
	}
}

// updateArgsOf resolves the update invocation, defaulting to the non-interactive
// apply-everything form.
func updateArgsOf(tc updateDriftCase) []string {
	if len(tc.updateArgs) > 0 {
		return tc.updateArgs
	}
	return []string{"update", "workspace", "--yes"}
}

// assertTree applies the case's whole-tree expectation.
func assertTree(t *testing.T, dir string, tc updateDriftCase, generated, mutated map[string]string) {
	t.Helper()
	after := snapshotTree(t, dir)
	switch tc.expectation {
	case treeGolden:
		compareGoldenFiles(t, dir, tc.goldenDir, tc.checkFiles)
	case treeRestored:
		assertTreeEqual(t, "post-generate", generated, after)
	case treeUntouched:
		assertTreeEqual(t, "post-mutation", mutated, after)
	}
}

// assertUpdateIdempotent re-runs the same update and requires a byte-identical
// tree, which is the cheapest guard against a reconciler that never converges.
func assertUpdateIdempotent(t *testing.T, dir string, tc updateDriftCase) {
	t.Helper()
	before := snapshotTree(t, dir)
	out, code := runGolemEnv(t, dir, nil, tc.env, updateArgsOf(tc)...)
	if code != tc.wantExit {
		t.Fatalf("second update run exited with %d, want %d:\n%s", code, tc.wantExit, out)
	}
	assertTreeEqual(t, "first-run", before, snapshotTree(t, dir))
}

func assertOutputContains(t *testing.T, out string, want []string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(out, w) {
			t.Errorf("update output missing %q:\n%s", w, out)
		}
	}
}

// assertTreeEqual diffs two tree snapshots and reports every added, removed and
// modified path.
func assertTreeEqual(t *testing.T, label string, want, got map[string]string) {
	t.Helper()
	for _, path := range sortedKeys(want) {
		gotContent, ok := got[path]
		if !ok {
			t.Errorf("%s: %s was removed", label, path)
			continue
		}
		if gotContent != want[path] {
			t.Errorf("%s: %s changed:\n%s", label, path, diffText([]byte(want[path]), []byte(gotContent)))
		}
	}
	for _, path := range sortedKeys(got) {
		if _, ok := want[path]; !ok {
			t.Errorf("%s: %s was created", label, path)
		}
	}
}

// compareGoldenFiles diffs the named files against testdata/<goldenDir>, honouring
// the -update flag and the shared normalisers.
func compareGoldenFiles(t *testing.T, dir, goldenDir string, files []string) {
	t.Helper()
	for _, file := range files {
		got := normalizeGolden(readFileBytes(t, filepath.Join(dir, file)))
		golden := filepath.Join("testdata", goldenDir, file)
		if *update {
			writeGolden(t, golden, got)
			continue
		}
		want := normalizeGolden(readFileBytes(t, golden))
		if !bytes.Equal(got, want) {
			t.Errorf("%s drifted from golden:\n%s", file, diffText(want, got))
		}
	}
}

// snapshotTree reads every entry under root into a map keyed by repo-relative
// path, skipping .git and the per-test HOME config dirs at the repo root.
//
// Directories are recorded under dirMarker. A file-only snapshot cannot see a
// directory being created or removed, and the assertions built on this helper —
// idempotence and "the tree was left as found" — are exactly the ones a stray
// directory violates. With directories omitted, a second `gol eject` that
// created a directory left the suite green.
func snapshotTree(t *testing.T, root string) map[string]string {
	t.Helper()
	tree := make(map[string]string)
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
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
		if d.IsDir() {
			if skipSnapshotDir(rel) {
				return filepath.SkipDir
			}
			tree[rel] = dirMarker
			return nil
		}
		data, readErr := os.ReadFile(path) //nolint:gosec // test-owned temp tree
		if readErr != nil {
			return readErr
		}
		tree[rel] = string(data)
		return nil
	})
	if err != nil {
		t.Fatalf("snapshot %s: %v", root, err)
	}
	return tree
}

// dirMarker stands in for a directory's contents in a tree snapshot. It is not a
// legal file body, so a directory can never compare equal to a file at the same
// path.
const dirMarker = "\x00<dir>"

// skipSnapshotDir reports whether a directory is suite scaffolding rather than
// repo content: the git database, and the XDG dirs the runner points at the
// per-test HOME.
//
// The match is anchored to the repo root. Matching on the basename at any depth
// would also prune a repo's own nested .config or .cache directory, making
// anything written there invisible to every comparison built on this helper.
func skipSnapshotDir(rel string) bool {
	switch rel {
	case ".git", ".config", ".cache", ".local":
		return true
	default:
		return false
	}
}

func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// goFixture is the shared Go-project fixture: enough for the taskfile, gitignore,
// sonar, docs and workflow generators to all fire.
func goFixture() repoFixture {
	return repoFixture{
		versionYAML: "major: 1\nminor: 0\npatch: 0\n",
		dirs:        []string{"projects/api"},
		files: map[string]string{
			"projects/api/go.mod": goGoMod,
		},
		remoteURL: "https://github.com/duplicateguid/example.git",
	}
}

// --- hand-edit helpers -------------------------------------------------------

func readText(t *testing.T, path string) string {
	t.Helper()
	return string(readFileBytes(t, path))
}

// dropLine removes the first line whose trimmed text equals want.
func dropLine(t *testing.T, path, want string) {
	t.Helper()
	lines := strings.Split(readText(t, path), "\n")
	for i, line := range lines {
		if strings.TrimSpace(line) == want {
			writeFile(t, path, strings.Join(append(lines[:i:i], lines[i+1:]...), "\n"))
			return
		}
	}
	t.Fatalf("%s: no line %q to drop", path, want)
}

// dropMatchingLine removes the first line containing substr.
func dropMatchingLine(t *testing.T, path, substr string) {
	t.Helper()
	lines := strings.Split(readText(t, path), "\n")
	for i, line := range lines {
		if strings.Contains(line, substr) {
			writeFile(t, path, strings.Join(append(lines[:i:i], lines[i+1:]...), "\n"))
			return
		}
	}
	t.Fatalf("%s: no line containing %q to drop", path, substr)
}

// duplicateMatchingLine repeats the first line containing substr.
func duplicateMatchingLine(t *testing.T, path, substr string) {
	t.Helper()
	lines := strings.Split(readText(t, path), "\n")
	for i, line := range lines {
		if strings.Contains(line, substr) {
			out := append([]string{}, lines[:i+1]...)
			out = append(out, line)
			out = append(out, lines[i+1:]...)
			writeFile(t, path, strings.Join(out, "\n"))
			return
		}
	}
	t.Fatalf("%s: no line containing %q to duplicate", path, substr)
}

// dropTaskfileTask removes a whole taskfile task: its YAML key, its
// `golem:generated` markers and its body. Removing only the markers and body
// would leave the key behind, which the merge renderer treats as an existing
// task and deliberately leaves alone.
func dropTaskfileTask(t *testing.T, path, name string) {
	t.Helper()
	lines := strings.Split(readText(t, path), "\n")
	key, end := -1, -1
	for i, line := range lines {
		switch {
		case key < 0 && strings.TrimSpace(line) == name+":":
			key = i
		case key >= 0 && strings.Contains(line, "golem:generated-end "+name):
			end = i
		}
		if end >= 0 {
			break
		}
	}
	if key < 0 || end < 0 {
		t.Fatalf("%s: task %q not found (key=%d end=%d)", path, name, key, end)
	}
	writeFile(t, path, strings.Join(append(lines[:key:key], lines[end+1:]...), "\n"))
}

// dropManagedBlock removes an entire managed section: its begin marker, its
// body and its end marker, leaving no trace that the region was ever managed.
func dropManagedBlock(t *testing.T, path, name string) {
	t.Helper()
	lines := strings.Split(readText(t, path), "\n")
	begin, end := -1, -1
	for i, line := range lines {
		switch {
		case begin < 0 && strings.Contains(line, "golem:generated "+name+" "):
			begin = i
		case begin >= 0 && strings.Contains(line, "golem:generated-end "+name):
			end = i
		}
		if end >= 0 {
			break
		}
	}
	if begin < 0 || end < 0 {
		t.Fatalf("%s: managed block %q not found (begin=%d end=%d)", path, name, begin, end)
	}
	writeFile(t, path, strings.Join(append(lines[:begin:begin], lines[end+1:]...), "\n"))
}

func appendToFile(t *testing.T, path, extra string) {
	t.Helper()
	writeFile(t, path, readText(t, path)+extra)
}

func removeFile(t *testing.T, path string) {
	t.Helper()
	if err := os.Remove(path); err != nil {
		t.Fatalf("remove %s: %v", path, err)
	}
}

// wrapWithUserContent brackets the file with user-owned text on both sides of
// the managed region.
func wrapWithUserContent(t *testing.T, path string) {
	t.Helper()
	writeFile(t, path, "# user header\n"+readText(t, path)+"\n# user footer\n")
}

// poisonGitignore reproduces the older on-disk shape: two managed blocks
// sharing the `gitignore-entries` name, the second holding only a delta.
func poisonGitignore(t *testing.T, path string) {
	t.Helper()
	content := readText(t, path)
	if !strings.Contains(content, gitignoreBegin) {
		t.Fatalf("%s: expected a %s block:\n%s", path, gitignoreBegin, content)
	}
	version := markerVersionOf(t, content)
	poisoned := strings.Replace(content, "logs/\n", "", 1)
	poisoned += fmt.Sprintf("\n%s %s\nlogs/\n# golem:generated-end gitignore-entries\n", gitignoreBegin, version)
	writeFile(t, path, poisoned)
}

// markerVersionOf extracts the version stamped in the first gitignore begin marker.
func markerVersionOf(t *testing.T, content string) string {
	t.Helper()
	for _, line := range strings.Split(content, "\n") {
		if !strings.Contains(line, gitignoreBegin) {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 4 {
			t.Fatalf("malformed begin marker %q", line)
		}
		return fields[3]
	}
	t.Fatalf("no %s marker in:\n%s", gitignoreBegin, content)
	return ""
}
