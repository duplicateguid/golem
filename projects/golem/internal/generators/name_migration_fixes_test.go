package generators

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// TestNameMigrationRewritesDuplicatedSectionsInPlace migrates a file carrying
// two sections of the same name, one of them under the current name: each body
// is rewritten by its position and none is lost.
func TestNameMigrationRewritesDuplicatedSectionsInPlace(t *testing.T) {
	first := "  - cmd: {old} build images\n"
	second := "  - cmd: {old} deploy images\n"
	current := "  - cmd: echo mine\n"
	content := inSection(first) + "between: 1\n" + inSection(second) +
		"# golem:generated x 5\n" + current + "# golem:generated-end x\n"
	root := writeRepo(t, map[string]string{"a.yaml": content})

	migrate(t, root)

	got := readRepoFile(t, root, "a.yaml")
	sections := ParseManagedSections(got, MarkerStyleHash)
	if len(sections) != 3 {
		t.Fatalf("sections = %d, want 3:\n%s", len(sections), got)
	}
	want := []string{
		strings.Replace(first, "{old}", "gol", 1),
		strings.Replace(second, "{old}", "gol", 1),
		current,
	}
	for i, s := range sections {
		if s.Content != want[i] {
			t.Errorf("section %d = %q, want %q", i, s.Content, want[i])
		}
	}
	if !strings.Contains(got, "between: 1\n") {
		t.Errorf("text between the sections was lost:\n%s", got)
	}
}

func TestPreviousSections(t *testing.T) {
	content := previous(inSection("a\n") + "x\n" + "# golem:generated x 5\nb\n# golem:generated-end x\n" +
		inSection("c\n"))
	got := previousSections("a.yaml", content)
	want := []sectionState{{previous: true}, {}, {previous: true}}
	if !slices.Equal(got, want) {
		t.Errorf("states = %+v, want %+v", got, want)
	}
}

func TestRewriteSectionsLeavesMisalignedSections(t *testing.T) {
	r := &nameRewriter{major: "5"}
	content := previous(inSection("- cmd: {old} build\n"))
	if got := r.rewriteSections("a.yaml", content, nil); got != content {
		t.Errorf("rewritten = %q", got)
	}
}

// TestNameMigrationChangesNothingWhenStagingALaterFileFails stages every
// rewrite before it changes anything, so a failure at a later file leaves the
// renamed override and its include as they were.
func TestNameMigrationChangesNothingWhenStagingALaterFileFails(t *testing.T) {
	files := map[string]string{
		"{old}-tasks.yaml": "tasks:\n  a:\n    cmds:\n      - cmd: {old} build\n",
		taskfileFile:       "includes:\n  {old}-tasks: {taskfile: {old}-tasks.yaml}\n",
		"z.yaml":           "# {old}:keep\n",
	}
	root := writeRepo(t, files)
	plan, err := DetectNameMigration(root, updateCLIVersion)
	if err != nil {
		t.Fatalf("DetectNameMigration: %v", err)
	}
	boom := errors.New("boom")
	calls := 0
	swapUpdateSeam(t, &nameMigrationCreateTempFn, func(dir, pattern string) (*os.File, error) {
		if calls++; calls == len(plan.Files) {
			return nil, boom
		}
		return os.CreateTemp(dir, pattern)
	})

	applied, err := plan.Apply(root)

	if !errors.Is(err, boom) || len(applied) != 0 {
		t.Fatalf("applied %v, err %v; want nothing applied and %v", applied, err, boom)
	}
	assertFiles(t, root, files)
	if FileExists(filepath.Join(root, "golem-tasks.yaml")) {
		t.Error("the override was renamed")
	}
	assertNoStagedFiles(t, root)
}

func TestDiscardStaged(t *testing.T) {
	dir := t.TempDir()
	kept := filepath.Join(dir, "kept")
	if err := os.WriteFile(kept, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := discardStaged([]string{"", kept}); err != nil {
		t.Fatalf("discardStaged: %v", err)
	}
	if FileExists(kept) {
		t.Error("staged file left")
	}
	if err := discardStaged([]string{filepath.Join(dir, "absent")}); err == nil {
		t.Error("removing an absent file did not fail")
	}
}

func TestNameMigrationRenamesIncludeKeysInEveryForm(t *testing.T) {
	tests := []struct {
		name    string
		content string
		want    string
		manual  []string
	}{
		{
			name:    "flatten before taskfile",
			content: "includes:\n  {old}-tasks:\n    flatten: true\n    taskfile: {old}-tasks.yaml\n",
			want:    "includes:\n  golem-tasks:\n    flatten: true\n    taskfile: golem-tasks.yaml\n",
		},
		{
			name:    "short form keeps its namespace",
			content: "includes:\n  {old}-tasks: ./{old}-tasks.yaml\n",
			want:    "includes:\n  {old}-tasks: ./golem-tasks.yaml\n",
			manual:  []string{taskfileFile + ": {old}-tasks: ./golem-tasks.yaml"},
		},
		{
			name:    "flatten false keeps its namespace",
			content: "includes:\n  {old}-tasks: {taskfile: {old}-tasks.yaml, flatten: false}\n",
			want:    "includes:\n  {old}-tasks: {taskfile: golem-tasks.yaml, flatten: false}\n",
			manual:  []string{taskfileFile + ": {old}-tasks: {taskfile: golem-tasks.yaml, flatten: false}"},
		},
		{
			name:    "quoted key",
			content: "includes:\n  \"{old}-tasks\": {flatten: true, taskfile: {old}-tasks.yaml}\n",
			want:    "includes:\n  \"golem-tasks\": {flatten: true, taskfile: golem-tasks.yaml}\n",
		},
		{
			name:    "flow mapping",
			content: "includes: {{old}-tasks: {taskfile: {old}-tasks.yaml, flatten: true}}\n",
			want:    "includes: {golem-tasks: {taskfile: golem-tasks.yaml, flatten: true}}\n",
		},
		{
			name:    "the new key is taken",
			content: "includes:\n  golem-tasks: other.yaml\n  {old}-tasks: {taskfile: {old}-tasks.yaml, flatten: true}\n",
			want:    "includes:\n  golem-tasks: other.yaml\n  {old}-tasks: {taskfile: golem-tasks.yaml, flatten: true}\n",
			manual:  []string{taskfileFile + ": {old}-tasks: {taskfile: golem-tasks.yaml, flatten: true}"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			root := writeRepo(t, map[string]string{
				"{old}-tasks.yaml": "version: \"3\"\n", taskfileFile: tc.content, "other.yaml": "version: \"3\"\n",
			})

			plan := migrate(t, root)

			assertFiles(t, root, map[string]string{taskfileFile: tc.want})
			want := make([]string, 0, len(tc.manual))
			for _, m := range tc.manual {
				want = append(want, previous(m))
			}
			if got := manualLines(plan.Manual); !slices.Equal(got, want) {
				t.Errorf("manual = %q, want %q", got, want)
			}
		})
	}
}

func TestRenameKeyAt(t *testing.T) {
	r := &nameRewriter{overrides: overridePlan{moved: map[string]bool{previous("{old}-tasks.yaml"): true}}}
	content := previous("includes:\n  {old}-tasks: {taskfile: {old}-tasks.yaml, flatten: true}\n")
	keys := r.movedIncludeKeys(taskfileFile, content)
	if len(keys) != 1 {
		t.Fatalf("keys = %d, want 1", len(keys))
	}
	for _, tc := range []struct {
		name  string
		lines []string
	}{
		{"line out of range", []string{"includes:\n"}},
		{"column out of range", []string{"includes:\n", "  \n"}},
		{"another key there", []string{"includes:\n", "  mine: x\n"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			lines := slices.Clone(tc.lines)
			renameKeyAt(lines, keys[0])
			if !slices.Equal(lines, tc.lines) {
				t.Errorf("lines = %q, want them unchanged", lines)
			}
		})
	}
}

func TestIncludesMapping(t *testing.T) {
	for _, content := range []string{"", "a: [\n", "- a\n", "includes: x\n", "version: \"3\"\n"} {
		if includesMapping(content) != nil {
			t.Errorf("includesMapping(%q) is not nil", content)
		}
	}
}

func TestIncludedTaskfile(t *testing.T) {
	r := &nameRewriter{overrides: overridePlan{moved: map[string]bool{}}}
	content := "includes:\n  a: x.yaml\n  b: {taskfile: y.yaml}\n  c: [z]\n  d: {dir: q}\n"
	includes := includesMapping(content)
	var got []string
	for i := 1; i < len(includes.Content); i += 2 {
		got = append(got, includedTaskfile(includes.Content[i]))
	}
	if want := []string{"x.yaml", "y.yaml", "", ""}; !slices.Equal(got, want) {
		t.Errorf("taskfiles = %q, want %q", got, want)
	}
	if keys := r.movedIncludeKeys(taskfileFile, content); len(keys) != 0 {
		t.Errorf("keys = %v", keys)
	}
}

func TestUpdateWorkspaceKeepsManualLinesWhenApplyFails(t *testing.T) {
	manual := []NameMigrationManual{{Path: "a.yaml", Text: "x"}}
	swapUpdateSeam(t, &updateDetectNameMigrationFn, func(string, string) (NameMigration, error) {
		return NameMigration{
			Files:  []NameMigrationFile{{Path: "absent/file", content: []byte("x")}},
			Manual: manual,
		}, nil
	})

	res, err := UpdateWorkspace(t.TempDir(), updateCLIVersion, UpdateWorkspaceOptions{})

	if err == nil {
		t.Fatal("UpdateWorkspace did not fail")
	}
	if !slices.Equal(res.NameMigration.Manual, manual) {
		t.Errorf("manual = %v, want %v", res.NameMigration.Manual, manual)
	}
}

// TestNameMigrationKeepsAnOverrideItsIncludeCannotFollow keeps an override under
// its previous name when a file that includes it cannot be rewritten.
func TestNameMigrationKeepsAnOverrideItsIncludeCannotFollow(t *testing.T) {
	const include = "includes:\n  {old}-tasks: {taskfile: {old}-tasks.yaml}\n"
	tests := []struct {
		name  string
		setup func(t *testing.T, root string)
		want  string
	}{
		{
			name: "a symlinked root taskfile",
			setup: func(t *testing.T, root string) {
				writeRepoFile(t, root, "shared.yml", previous(include))
				if err := os.Symlink("shared.yml", filepath.Join(root, taskfileFile)); err != nil {
					t.Fatal(err)
				}
			},
			want: taskfileFile + " includes it and cannot be rewritten (it is a link or not a regular file)",
		},
		{
			name: "a root taskfile too large to migrate",
			setup: func(t *testing.T, root string) {
				writeRepoFile(t, root, taskfileFile, previous(include)+strings.Repeat("#\n", migrationMaxFileSize))
			},
			want: "(it is too large to migrate)",
		},
		{
			name: "a taskfile in a skipped directory",
			setup: func(t *testing.T, root string) {
				writeRepoFile(t, root, "vendor/Taskfile.yml", previous(strings.ReplaceAll(include, "{old}-tasks.yaml", "../{old}-tasks.yaml")))
			},
			want: "vendor/Taskfile.yml includes it and cannot be rewritten (it is in a directory the migration skips)",
		},
		{
			name: "a taskfile in a nested repository",
			setup: func(t *testing.T, root string) {
				writeRepoFile(t, root, "nested/.git/HEAD", "ref\n")
				writeRepoFile(t, root, "nested/Taskfile.yml", previous(strings.ReplaceAll(include, "{old}-tasks.yaml", "../{old}-tasks.yaml")))
			},
			want: "(it is in a directory the migration skips)",
		},
		{
			name: "a templated include path",
			setup: func(t *testing.T, root string) {
				writeRepoFile(t, root, "sub/Taskfile.yml", previous("includes:\n  r: \"{{.ROOT_DIR}}/{old}-tasks.yaml\"\n"))
			},
			want: "sub/Taskfile.yml includes it and cannot be rewritten (its include path is templated)",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			root := writeRepo(t, map[string]string{"{old}-tasks.yaml": "version: \"3\"\n"})
			tc.setup(t, root)

			plan := migrate(t, root)

			if len(plan.Kept) != 1 || plan.Kept[0].Path != previous("{old}-tasks.yaml") ||
				!strings.Contains(plan.Kept[0].Reason, tc.want) {
				t.Errorf("kept = %+v, want one whose reason has %q", plan.Kept, tc.want)
			}
			if !FileExists(filepath.Join(root, previous("{old}-tasks.yaml"))) {
				t.Error("the override was renamed")
			}
		})
	}
}

func TestNameMigrationSearchesNoDependencyDirectory(t *testing.T) {
	root := writeRepo(t, map[string]string{
		"{old}-tasks.yaml":              "version: \"3\"\n",
		"node_modules/pkg/Taskfile.yml": "includes:\n  a: \"{{.X}}/{old}-tasks.yaml\"\n",
	})

	plan := migrate(t, root)

	if len(plan.Kept) != 0 || !FileExists(filepath.Join(root, "golem-tasks.yaml")) {
		t.Errorf("kept = %+v, want the override renamed", plan.Kept)
	}
}

func TestUnrewritableReasonOfAFileGoneMidWalk(t *testing.T) {
	root := t.TempDir()
	writeRepoFile(t, root, "a.yaml", "x\n")
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(root, "a.yaml")); err != nil {
		t.Fatal(err)
	}
	if got := unrewritableReason(root, "a.yaml", entries[0]); got != "it cannot be read" {
		t.Errorf("reason = %q", got)
	}
}

func TestNewNameRewriterErrors(t *testing.T) {
	boom := errors.New("boom")
	fail := func() (string, error) { return "", boom }
	tests := []struct {
		name  string
		setup func(t *testing.T) string
	}{
		{
			name: "the root is a file",
			setup: func(t *testing.T) string {
				file := filepath.Join(t.TempDir(), "file")
				if err := os.WriteFile(file, nil, 0o600); err != nil {
					t.Fatal(err)
				}
				return file
			},
		},
		{
			name: "the thin workflow does not render",
			setup: func(t *testing.T) string {
				swapUpdateSeam(t, &nameMigrationRenderThinFn, fail)
				return t.TempDir()
			},
		},
		{
			name: "the docs workflow does not render",
			setup: func(t *testing.T) string {
				swapUpdateSeam(t, &nameMigrationRenderDocsFn, fail)
				return t.TempDir()
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := newNameRewriter(tc.setup(t), updateCLIVersion); err == nil {
				t.Error("newNameRewriter did not fail")
			}
		})
	}
}

func TestOverridePlanAddFailsOnTheNewName(t *testing.T) {
	root := t.TempDir()
	writeRepoFile(t, root, "old.yaml", "x\n")
	writeRepoFile(t, root, "file", "x\n")
	plan := overridePlan{renames: map[string]string{}, moved: map[string]bool{}}
	if err := plan.add(root, "old.yaml", "file/new.yaml"); err == nil {
		t.Error("add did not fail")
	}
}

func TestNameMigrationListsWhatAMovedWorkflowLacks(t *testing.T) {
	docs := "jobs:\n  hugo:\n    uses: duplicateguid/orion-workflows/.github/workflows/{old}-docs.yaml@" +
		ReusableWorkflowsVersion + "\n"
	thin := "jobs:\n  ci:\n    uses: duplicateguid/orion-workflows/.github/workflows/{old}-ci.yaml@" +
		ReusableWorkflowsVersion + "\n"
	const secrets = "    secrets: inherit\n"
	tests := []struct {
		name, rel, content string
		want               []string
	}{
		{"docs without secrets", DocsWorkflowPath, docs, []string{"secrets: inherit"}},
		{"docs with secrets", DocsWorkflowPath, docs + secrets, nil},
		{"thin without either", CIWorkflowPath, thin, []string{"secrets: inherit", "runner-image-tag"}},
		{"thin with both", CIWorkflowPath, thin + secrets + "    with:\n      runner-image-tag: " + ThinCIRunnerImageTag + "\n", nil},
		{"a held reference is not moved", DocsWorkflowPath, strings.Replace(docs, ReusableWorkflowsVersion, "v1", 1), nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			root := writeRepo(t, map[string]string{tc.rel: "# {old}:keep\n" + tc.content})

			plan := migrate(t, root)

			var got []string
			for _, w := range plan.Incomplete {
				got = append(got, w.Missing...)
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("missing = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestNameMigrationSaysToRunAgainAfterAPartialRename fails the second of two
// renames: the include of the first names a file that is gone until the
// migration is run again.
func TestNameMigrationSaysToRunAgainAfterAPartialRename(t *testing.T) {
	const include = "includes:\n  {old}-tasks: {taskfile: {old}-tasks.yaml, flatten: true}\n" +
		"  {old}-build: {taskfile: {old}-build-tasks.yaml, flatten: true}\n"
	root := writeRepo(t, map[string]string{
		"{old}-tasks.yaml": "version: \"3\"\n", "{old}-build-tasks.yaml": "version: \"3\"\n", taskfileFile: include,
	})
	boom := errors.New("boom")
	swapRename(t, "golem-tasks.yaml", boom)
	plan, err := DetectNameMigration(root, updateCLIVersion)
	if err != nil {
		t.Fatalf("DetectNameMigration: %v", err)
	}

	_, err = plan.Apply(root)

	if !errors.Is(err, boom) || !strings.Contains(err.Error(), rerunToFinish) {
		t.Fatalf("err = %v, want %v saying to run again", err, boom)
	}
	nameMigrationRenameFn = os.Rename

	migrate(t, root)

	assertFiles(t, root, map[string]string{
		taskfileFile: strings.NewReplacer("{old}", "golem").Replace(include),
	})
}

// The previous tool's releases were numbered above golem's first ones. A stamp
// that kept their version would mark a section as written by a newer CLI as
// soon as its body matched the hash again, and it would never be upgraded.
func TestNameMigrationDropsThePreviousVersionFromStamps(t *testing.T) {
	const written = "run: build\n"
	const stampFormat = "# %s:generated y 5 %s\n%s# %s:generated-end y\n"
	stamp := contentStamp(written, "5.8.1")
	root := writeRepo(t, map[string]string{
		"a.yml": fmt.Sprintf(stampFormat, PreviousName, stamp, "run: mine\n", PreviousName),
	})

	if _, err := migrate(t, root).Apply(root); err != nil {
		t.Fatalf("Apply: %v", err)
	}

	sections := ParseManagedSections(readFileStr(t, filepath.Join(root, "a.yml")), MarkerStyleHash)
	if len(sections) != 1 {
		t.Fatalf("sections = %d, want 1", len(sections))
	}
	got := sections[0]
	if want := stampHash(stamp) + stampVersionSep + preReleaseStamp; got.Hash != want || got.Unedited() {
		t.Errorf("edited section stamp = %q (unedited %t), want %q and edited", got.Hash, got.Unedited(), want)
	}
	// Reverting the edit must not leave the section owned by a newer CLI.
	got.Content = written
	reference := ManagedSection{Name: got.Name, Content: written, Hash: contentStamp(written, "1.0.0")}
	if !got.Upgradable(reference) || got.WrittenByNewer(reference) {
		t.Errorf("reverted section %q: upgradable %t, newer %t", got.Hash, got.Upgradable(reference), got.WrittenByNewer(reference))
	}
}

func TestNameMigrationMovesThePreviousRunnerSeries(t *testing.T) {
	const eject = "# %s:keep — %s will not overwrite this file\nname: ci (%s)\n"
	const image = "image: ghcr.io/duplicateguid/%s/%s-runner:%s\n"
	for _, tc := range []struct {
		name, tag, want string
	}{
		{"the previous current series", previousRunnerImageTag, fmt.Sprintf(image, productName, productName, ThinCIRunnerImageTag)},
		{"an older series", "4-latest", fmt.Sprintf(image, PreviousName, PreviousName, "4-latest")},
		{"an exact release", "5.0.2", fmt.Sprintf(image, PreviousName, PreviousName, "5.0.2")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const rel = ".github/workflows/release.yaml"
			root := writeRepo(t, map[string]string{
				rel: fmt.Sprintf(eject, PreviousName, PreviousName, PreviousName) +
					fmt.Sprintf(image, PreviousName, PreviousName, tc.tag),
			})

			if _, err := migrate(t, root).Apply(root); err != nil {
				t.Fatalf("Apply: %v", err)
			}

			if got := readFileStr(t, filepath.Join(root, rel)); !strings.HasSuffix(got, tc.want) {
				t.Errorf("content = %q, want suffix %q", got, tc.want)
			}
		})
	}
}
