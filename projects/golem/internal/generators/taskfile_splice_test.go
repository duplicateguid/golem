package generators

import (
	"regexp"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// handTaskfile is a taskfile written by hand: aligned values, a flow sequence,
// double blank lines and no indented blank lines.
const handTaskfile = `version: "3"

vars:
  # my comment
  FOO:    "bar"   # aligned
  LIST: [a, b]

tasks:
  mine:
    desc: 'user task'
    cmds:
      - echo hi


  other:
    cmds: ["echo other"]
`

// mergeSource merges golem's tasks and vars into src, a taskfile of a Go
// project.
func mergeSource(t *testing.T, src string) (string, bool) {
	t.Helper()
	_, ctx := generatedWorkspace(t)
	g := NewTaskfileGenerator(ctx)
	g.detectAndCacheExternalSources()
	content, _, changed, err := g.renderTaskfileFromSource(nil, []byte(src), true)
	if err != nil {
		t.Fatalf("renderTaskfileFromSource: %v", err)
	}
	return string(content), changed
}

// assertLinesKept fails unless every line of src is in merged, in order and
// byte for byte.
func assertLinesKept(t *testing.T, src, merged string) {
	t.Helper()
	rest := strings.Split(merged, "\n")
	for _, line := range strings.Split(strings.TrimRight(src, "\n"), "\n") {
		found := false
		for i, got := range rest {
			if got == line {
				rest, found = rest[i+1:], true
				break
			}
		}
		if !found {
			t.Fatalf("line %q of the source was not kept as written:\n%s", line, merged)
		}
	}
}

// assertNoTrailingSpace fails on any line ending in a space or a tab.
func assertNoTrailingSpace(t *testing.T, content string) {
	t.Helper()
	for i, line := range strings.Split(content, "\n") {
		if strings.TrimRight(line, " \t\r") != strings.TrimRight(line, "\r") {
			t.Errorf("line %d has trailing space: %q", i+1, line)
		}
	}
}

// parsed decodes a taskfile's top-level mapping.
func parsed(t *testing.T, content string) map[string]map[string]any {
	t.Helper()
	var doc struct {
		Vars  map[string]any `yaml:"vars"`
		Tasks map[string]any `yaml:"tasks"`
	}
	if err := yaml.Unmarshal([]byte(content), &doc); err != nil {
		t.Fatalf("the merge result is not YAML: %v\n%s", err, content)
	}
	return map[string]map[string]any{"vars": doc.Vars, "tasks": doc.Tasks}
}

func TestMergeKeepsTheLayoutOfAHandWrittenTaskfile(t *testing.T) {
	tests := []struct {
		name string
		src  string
	}{
		{name: "vars and tasks", src: handTaskfile},
		{name: "no vars block", src: "version: \"3\"\n\ntasks:\n  mine:\n    cmds: [echo]\n"},
		{name: "no tasks block", src: "version: \"3\"\nvars:\n  FOO:    bar\n"},
		{name: "empty flow tasks", src: "version: \"3\"\nvars:\n  FOO:    bar\ntasks: {}\n"},
		{name: "trailing comment", src: handTaskfile + "\n# the end\n"},
		{name: "no final newline", src: strings.TrimRight(handTaskfile, "\n")},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			merged, changed := mergeSource(t, tc.src)
			if !changed {
				t.Fatal("changed = false")
			}
			kept := strings.Replace(tc.src, "tasks: {}", "tasks:", 1)
			assertLinesKept(t, kept, merged)
			assertNoTrailingSpace(t, merged)
			doc := parsed(t, merged)
			if doc["vars"]["SEMVER"] == nil || doc["tasks"]["build-projects"] == nil {
				t.Fatalf("golem's var or task is missing:\n%s", merged)
			}
			if !strings.Contains(merged, "# golem:generated build-projects ") {
				t.Fatalf("an added task is not marked:\n%s", merged)
			}
			again, changedAgain := mergeSource(t, merged)
			if changedAgain || again != merged {
				t.Fatalf("a second merge changed the file:\n%s", again)
			}
		})
	}
}

func TestMergeKeepsCRLFAndLayout(t *testing.T) {
	src := strings.ReplaceAll(handTaskfile, "\n", "\r\n")
	merged, _ := mergeSource(t, src)
	assertLinesKept(t, src, merged)
	if strings.Count(merged, "\n") != strings.Count(merged, "\r\n") {
		t.Fatalf("mixed line endings:\n%q", merged)
	}
}

func TestMergeRemovesResetPermissionsAndKeepsTheRest(t *testing.T) {
	const removed = "  resetPermissions:\n    cmds:\n      - chmod -R 777 .\n"
	merged, _ := mergeSource(t, handTaskfile+removed)
	assertLinesKept(t, handTaskfile, merged)
	if strings.Contains(merged, "resetPermissions") || strings.Contains(merged, "chmod") {
		t.Fatalf("resetPermissions stayed:\n%s", merged)
	}
}

// markerCount is the number of begin markers in content.
func markerCount(content string) int {
	return strings.Count(content, "# golem:generated ")
}

// stampRe matches the version and content hash of a begin marker.
var stampRe = regexp.MustCompile(`(?m)(# golem:generated \S+) .*$`)

// encodedMerge is what merging src gives when the whole document is encoded
// again, without stamps.
func encodedMerge(t *testing.T, src string) string {
	t.Helper()
	_, ctx := generatedWorkspace(t)
	g := NewTaskfileGenerator(ctx)
	g.detectAndCacheExternalSources()
	content, _, _, err := g.renderTaskfileFromSource(nil, []byte(src), false)
	if err != nil {
		t.Fatalf("renderTaskfileFromSource: %v", err)
	}
	return stampRe.ReplaceAllString(string(content), "$1")
}

// freshTaskfile returns the taskfile golem generates, and the names of the tasks
// it marks in it.
func freshTaskfile(t *testing.T) (string, int) {
	t.Helper()
	root, _ := generatedWorkspace(t)
	fresh := readRepoFile(t, root, taskfileFile)
	if markerCount(fresh) == 0 {
		t.Fatalf("no marked task in:\n%s", fresh)
	}
	return fresh, markerCount(fresh)
}

// assertEncoded fails unless merging src gives the encoded document, with the
// given number of tasks marked.
func assertEncoded(t *testing.T, src string, markers int) {
	t.Helper()
	merged, changed := mergeSource(t, src)
	if !changed {
		t.Fatal("changed = false")
	}
	if got := markerCount(merged); got != markers {
		t.Errorf("markers = %d, want %d", got, markers)
	}
	if got, want := stampRe.ReplaceAllString(merged, "$1"), encodedMerge(t, src); got != want {
		t.Errorf("merged:\n%s\nwant the encoded document:\n%s", got, want)
	}
}

// The taskfiles below cannot be edited by line without changing what they say,
// so the merge re-encodes them and still adds everything.
func TestMergeReencodesWhatItCannotEditByLine(t *testing.T) {
	const vars = "version: \"3\"\nvars:\n  FOO:    bar\n"
	_, all := freshTaskfile(t)
	tests := []struct {
		name string
		src  string
		// unmarked is set where even the encoded document takes no markers.
		unmarked bool
	}{
		{name: "flow vars", src: "version: \"3\"\nvars: {FOO: bar}\ntasks:\n  mine:\n    cmds: [echo]\n"},
		{name: "four space indent", src: "version: \"3\"\ntasks:\n    mine:\n        cmds: [echo]\n"},
		{name: "blank line inside a marked task", src: "version: \"3\"\ntasks:\n  default:\n" +
			"    # golem:generated default 1\n    cmds:\n\n      - task: build-projects\n" +
			"    # golem:generated-end default\n"},
		{name: "flow root", src: "{version: \"3\", tasks: {mine: {cmds: [echo]}}}\n", unmarked: true},
		// No marker is written below a `tasks:` line that carries anything else.
		{name: "space after tasks", src: vars + "tasks: \n  mine:\n    cmds: [echo]\n"},
		{name: "tab after tasks", src: vars + "tasks:\t\n  mine:\n    cmds: [echo]\n"},
		{name: "commented empty tasks", src: vars + "tasks: {} # mine\n"},
		{name: "tagged tasks", src: vars + "tasks: !!map\n  mine:\n    cmds: [echo]\n"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			want := all
			if tc.unmarked {
				want = 0
			}
			assertEncoded(t, tc.src, want)
		})
	}
}

// Markers are only written around tasks indented by two spaces, so adding a var
// to a marked file indented otherwise must not leave its tasks unmarked.
func TestMergeKeepsMarkersWhenAVarIsAddedToAFourSpaceFile(t *testing.T) {
	fresh, markers := freshTaskfile(t)
	head, tasks, _ := strings.Cut(fresh, "\ntasks:\n")
	_, ctx := generatedWorkspace(t)
	without := removeLineContaining(t, head, "VERBOSE_ARG:")
	indented := regexp.MustCompile(`(?m)^ `).ReplaceAllString(tasks, "   ")
	src := without + "\ntasks:\n" + indented
	g := NewTaskfileGenerator(ctx)
	g.detectAndCacheExternalSources()

	content, added, changed, err := g.renderTaskfileFromSource(nil, []byte(src), true)
	if err != nil || !changed || len(added) != 0 {
		t.Fatalf("added = %v, changed = %v, err = %v", added, changed, err)
	}

	if got := markerCount(string(content)); got != markers {
		t.Errorf("markers = %d, want %d:\n%s", got, markers, content)
	}
}

// removeLineContaining returns content without the one line holding text.
func removeLineContaining(t *testing.T, content, text string) string {
	t.Helper()
	lines := strings.Split(content, "\n")
	kept := slices.DeleteFunc(slices.Clone(lines), func(l string) bool { return strings.Contains(l, text) })
	if len(kept) != len(lines)-1 {
		t.Fatalf("%q is not on one line of:\n%s", text, content)
	}
	return strings.Join(kept, "\n")
}

// The comment written above a removed task goes with it, and does not become
// the next task's.
func TestMergeRemovesTheHeadCommentOfResetPermissions(t *testing.T) {
	const src = "version: \"3\"\n\ntasks:\n  mine:\n    cmds: [echo]\n    # mine ends\n" +
		"  # hand ownership back\n  # after a docker build\n  resetPermissions:\n    cmds: [chmod]\n" +
		"  other:\n    cmds: [echo]\n"

	merged, _ := mergeSource(t, src)

	assertContains(t, merged, "    cmds: [echo]\n    # mine ends\n  other:\n")
	assertNotContains(t, merged, "hand ownership back")
	assertNotContains(t, merged, "docker build")
}

// A taskfile golem laid out keeps the result re-encoding gives, which differs
// from a line edit only in the indentation of blank lines.
func TestMergeKeepsGolemLayout(t *testing.T) {
	root, ctx := generatedWorkspace(t)
	g := NewTaskfileGenerator(ctx)
	g.detectAndCacheExternalSources()
	fresh := readRepoFile(t, root, taskfileFile)
	start := strings.Index(fresh, "  build-projects:")
	endMarker := "# golem:generated-end build-projects\n"
	end := strings.Index(fresh, endMarker) + len(endMarker)
	if start < 0 || end < len(endMarker) {
		t.Fatalf("no build-projects task in:\n%s", fresh)
	}
	merged, _, changed, err := g.renderTaskfileFromSource(nil, []byte(fresh[:start]+fresh[end:]), true)
	if err != nil || !changed {
		t.Fatalf("changed = %v, err = %v", changed, err)
	}
	// The separator before the appended task is indented like the file's others.
	if !strings.Contains(string(merged), "\n  \n  # ADDED by golem — review and customize as needed\n  build-projects:\n") {
		t.Fatalf("unexpected layout:\n%s", merged)
	}
}
