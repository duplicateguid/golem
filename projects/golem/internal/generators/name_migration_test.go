package generators

import (
	"cmp"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// previous spells the previous name into s: {old} is PreviousName, {Old} its
// title case and {OLD} its upper case. The tests name it only through these placeholders.
func previous(s string) string {
	return strings.NewReplacer("{old}", PreviousName, "{Old}", previousTitleName,
		"{OLD}", strings.ToUpper(PreviousName)).Replace(s)
}

// fixtureUserFiles are the files of the previous-name fixture the user wrote.
var fixtureUserFiles = []string{"README.md", ".github/workflows/nightly.yaml"}

// migrate detects and applies the name migration under root.
func migrate(t *testing.T, root string) NameMigration {
	t.Helper()
	plan, err := DetectNameMigration(root, updateCLIVersion)
	if err != nil {
		t.Fatalf("DetectNameMigration: %v", err)
	}
	applied, err := plan.Apply(root)
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if len(applied) != len(plan.Files) {
		t.Fatalf("applied %d files, want %d", len(applied), len(plan.Files))
	}
	return plan
}

// changedFiles lists the paths that differ between two snapshots of a tree.
func changedFiles(before, after map[string]string) []string {
	var changed []string
	for _, rel := range unionSortedNames(before, after) {
		old, inBefore := before[rel]
		updated, inAfter := after[rel]
		if inBefore != inAfter || old != updated {
			changed = append(changed, filepath.ToSlash(rel))
		}
	}
	return changed
}

// reportedFiles lists every path a migration says it touches.
func reportedFiles(plan NameMigration) []string {
	var paths []string
	for _, f := range plan.Files {
		paths = append(paths, f.Path)
		if f.RenamedTo != "" {
			paths = append(paths, f.RenamedTo)
		}
	}
	slices.Sort(paths)
	return paths
}

func TestNameMigrationOverTheFixture(t *testing.T) {
	root := previousNameWorkspace(t)
	before := snapshotTree(t, root)

	plan, err := DetectNameMigration(root, updateCLIVersion)
	if err != nil {
		t.Fatalf("DetectNameMigration: %v", err)
	}
	assertSnapshotsEqual(t, before, snapshotTree(t, root))

	migrate(t, root)
	after := snapshotTree(t, root)

	if got, want := changedFiles(before, after), reportedFiles(plan); !slices.Equal(got, want) {
		t.Errorf("changed %v, reported %v", got, want)
	}
	// The fixture's nightly workflow is the user's: it is reported rather than
	// changed.
	want := []string{previous(".github/workflows/nightly.yaml: - run: {old} build projects")}
	if got := manualLines(plan.Manual); !slices.Equal(got, want) {
		t.Errorf("manual = %q, want %q", got, want)
	}
	for rel, content := range after {
		slash := filepath.ToSlash(rel)
		if slices.Contains(fixtureUserFiles, slash) {
			if content != before[rel] {
				t.Errorf("%s is the user's and was changed", slash)
			}
			continue
		}
		if strings.Contains(strings.ToLower(slash+"\n"+content), PreviousName) {
			t.Errorf("%s still carries the previous name:\n%s", slash, content)
		}
		if ext := filepath.Ext(slash); ext == ".yaml" || ext == ".yml" {
			if !strings.Contains(slash, "templates/") && content != dirMarker {
				assertStrictYAML(t, content)
			}
		}
	}
	second := migrate(t, root)
	if len(second.Files) != 0 || len(second.Kept) != 0 || !slices.Equal(manualLines(second.Manual), want) {
		t.Errorf("second run = %+v, want only the lines left", second)
	}
}

// manualLines renders each line left to the user as "path: text".
func manualLines(manual []NameMigrationManual) []string {
	var lines []string
	for _, m := range manual {
		lines = append(lines, m.Path+": "+m.Text)
	}
	return lines
}

func TestNameMigrationRestampsSections(t *testing.T) {
	root := previousNameWorkspace(t)
	before := ParseManagedSections(
		strings.ReplaceAll(readRepoFile(t, root, taskfileFile), PreviousName+":", "golem:"), MarkerStyleHash)

	migrate(t, root)

	after := ParseManagedSections(readRepoFile(t, root, taskfileFile), MarkerStyleHash)
	if len(after) == 0 || len(after) != len(before) {
		t.Fatalf("sections = %d, want %d", len(after), len(before))
	}
	for i, s := range after {
		if s.Version != ParseMajorVersion(updateCLIVersion) {
			t.Errorf("%s: major = %q", s.Name, s.Version)
		}
		if before[i].Hash == "" {
			if s.Hash != "" {
				t.Errorf("%s was unstamped and is now stamped %q", s.Name, s.Hash)
			}
			continue
		}
		if !s.Unedited() || s.Hash != contentStamp(s.Content, preReleaseStamp) {
			t.Errorf("%s: stamp %q does not certify the migrated body", s.Name, s.Hash)
		}
	}
}

// TestUpdateWorkspaceAfterNameMigration is the whole flow a consumer runs: the
// migration, then the ordinary update, which upgrades the unedited sections.
func TestUpdateWorkspaceAfterNameMigration(t *testing.T) {
	root := previousNameWorkspace(t)
	opts := UpdateWorkspaceOptions{AssumeYes: true, Out: &strings.Builder{}}

	res, err := UpdateWorkspace(root, updateCLIVersion, opts)
	if err != nil {
		t.Fatalf("UpdateWorkspace: %v", err)
	}
	if len(res.NameMigration.Files) == 0 {
		t.Fatal("no file was migrated")
	}
	assertUnreconciled(t, res.Review.Unreconciled, nil)
	thin, err := RenderThinCIWorkflow()
	if err != nil {
		t.Fatalf("RenderThinCIWorkflow: %v", err)
	}
	docs, err := renderHugoWorkflow()
	if err != nil {
		t.Fatalf("renderHugoWorkflow: %v", err)
	}
	for rel, want := range map[string]string{CIWorkflowPath: thin, DocsWorkflowPath: docs} {
		if got := readRepoFile(t, root, rel); got != want {
			t.Errorf("%s is not the current render:\n%s", rel, changedLines(got, want))
		}
	}

	settled := snapshotTree(t, root)
	again, err := UpdateWorkspace(root, updateCLIVersion, opts)
	if err != nil {
		t.Fatalf("second UpdateWorkspace: %v", err)
	}
	if len(again.NameMigration.Files) != 0 {
		t.Errorf("second run migrated %v", reportedFiles(again.NameMigration))
	}
	assertSnapshotsEqual(t, settled, snapshotTree(t, root))
}

func TestUpdateWorkspaceReportsMigratedFilesWhenALaterPhaseFails(t *testing.T) {
	boom := errors.New("drift boom")
	swapUpdateSeam(t, &updateDetectDriftFn, func(string, string) (*DriftReport, error) { return nil, boom })
	res, err := UpdateWorkspace(previousNameWorkspace(t), updateCLIVersion, UpdateWorkspaceOptions{})
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v, want %v", err, boom)
	}
	if len(res.NameMigration.Files) == 0 {
		t.Error("the files already migrated are not reported")
	}
}

// assertUnreconciled checks the sections update workspace reported, by name.
func assertUnreconciled(t *testing.T, got []UnreconciledSection, want []string) {
	t.Helper()
	names := make([]string, 0, len(got))
	for _, u := range got {
		names = append(names, u.Name)
	}
	slices.Sort(names)
	if !slices.Equal(names, want) && len(names)+len(want) > 0 {
		t.Fatalf("unreconciled = %v, want %v", names, want)
	}
}

func TestUpdateWorkspaceNameMigrationInCIOnlyReports(t *testing.T) {
	root := previousNameWorkspace(t)
	before := snapshotTree(t, root)

	res, err := UpdateWorkspace(root, updateCLIVersion, UpdateWorkspaceOptions{IsCI: true, Out: &strings.Builder{}})
	if err != nil {
		t.Fatalf("UpdateWorkspace: %v", err)
	}
	if !res.ReportOnly || len(res.NameMigration.Files) == 0 {
		t.Errorf("ReportOnly = %v with %d files, want a report naming files", res.ReportOnly, len(res.NameMigration.Files))
	}
	assertSnapshotsEqual(t, before, snapshotTree(t, root))
}

func TestUpdateWorkspaceNameMigrationErrors(t *testing.T) {
	boom := errors.New("boom")
	tests := []struct {
		name    string
		plan    NameMigration
		err     error
		wantErr string
	}{
		{name: "detection fails", err: boom, wantErr: "boom"},
		{
			name:    "applying fails",
			plan:    NameMigration{Files: []NameMigrationFile{{Path: "absent/file", content: []byte("x")}}},
			wantErr: "migrating absent/file",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			swapUpdateSeam(t, &updateDetectNameMigrationFn, func(string, string) (NameMigration, error) {
				return tc.plan, tc.err
			})
			res, err := UpdateWorkspace(t.TempDir(), updateCLIVersion, UpdateWorkspaceOptions{})
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("err = %v, want one containing %q", err, tc.wantErr)
			}
			if len(res.NameMigration.Files) != 0 {
				t.Errorf("reported %v as changed", reportedFiles(res.NameMigration))
			}
		})
	}
}

// inSection wraps body in a section of the previous name, and migratedSection
// is the same section once migrated.
func inSection(body string) string {
	return "# {old}:generated x 4\n" + body + "# {old}:generated-end x\n"
}

func migratedSection(body string) string {
	return "# golem:generated x 5\n" + body + "# golem:generated-end x\n"
}

func TestNameRewrite(t *testing.T) {
	thin, err := RenderThinCIWorkflow()
	if err != nil {
		t.Fatalf("RenderThinCIWorkflow: %v", err)
	}
	docs, err := renderHugoWorkflow()
	if err != nil {
		t.Fatalf("renderHugoWorkflow: %v", err)
	}
	toPrevious := func(render string) string {
		return strings.ReplaceAll(strings.ReplaceAll(render, productName, PreviousName),
			ThinCIRunnerImageTag, previousRunnerImageTag)
	}
	oldThin, _, _ := strings.Cut(toPrevious(thin), thinWithBlock)
	oldDocs := strings.Replace(toPrevious(docs), docsSecretsLine, "", 1)
	edited := func(s string) string { return strings.Replace(s, "- master", "- main", 1) }
	const (
		marker     = "# {old}:keep — mine\n"
		migrated   = "# golem:keep — mine\n"
		ejected    = "# {old}:keep ci-schema=1 ci-ejected — mine\n"
		newEjected = "# golem:keep ci-schema=1 ci-ejected — mine\n"
		workflows  = "uses: duplicateguid/orion-workflows/.github/workflows/"
		actions    = "uses: duplicateguid/orion-actions/actions/"
		runner     = "image: ghcr.io/duplicateguid/{old}/{old}-runner"
		ejectedCI  = ".github/workflows/release.yaml"
	)
	pinnedRefs := actions + "{old}-version@de0fac2e4500dabe0009e67214ff5f5447ce83dd # v2\n" +
		actions + "{old}-version@v2.1.0\n" +
		workflows + "{old}-build-docker.yaml@4.0.1\n" +
		workflows + "{old}-build-helm.yaml@main\n" +
		workflows + "{old}-publish-helm.yaml@v1.2\n" +
		workflows + "{old}-ci.yaml@v1\n" +
		runner + ":5.0.2\n" +
		runner + ":5-latest@sha256:0123456789abcdef\n" +
		runner + ":latest\n" +
		runner + "\n"
	pinnedThin := strings.Replace(toPrevious(thin), previousRunnerImageTag, "5.0.2", 1)
	olderSeries := workflows + "{old}-publish-helm.yaml@v1\n" + actions + "{old}-version@v1\n" +
		workflows + "{old}-build-helm.yaml@2-latest\n" + runner + ":4-latest\n"
	atSeries := func(render, series string) string {
		return strings.Replace(render, ReusableWorkflowsVersion, series, 1)
	}
	keepLine := strings.NewReplacer(PreviousName+":keep", "golem:keep", PreviousName+" will not", "golem will not")
	secondTagPinned := toPrevious(thin) + "      runner-image-tag: 5.0.2\n"

	tests := []struct {
		name    string
		rel     string
		content string
		// files are other files of the repository.
		files []string
		// want is the migrated content; empty means the file is left alone.
		want string
		// manual lists the numbers of the lines left to the user.
		manual []int
	}{
		{
			name: "user file that only mentions the previous name", rel: "ci/build.yaml",
			content: "run: {old} build\nlabel: {old}.depends-on\n",
		},
		{
			name: "user workflow is reported but not changed", rel: ".github/workflows/mine.yaml",
			content: "- run: {old} build\n", manual: []int{1},
		},
		{
			name: "keep marker too far down to count", rel: "a.yaml",
			content: "\n\n\n\n\n# {old}:keep\n",
		},
		{
			name: "a hand-written command in a marked file", rel: "a.yaml",
			content: "# {old}:keep — {old} will not overwrite this file\nrun: {old} deploy chart x\n",
			want:    "# golem:keep — golem will not overwrite this file\nrun: {old} deploy chart x\n",
			manual:  []int{2},
		},
		{
			name: "user tasks and prose outside the sections", rel: taskfileFile,
			content: "# Required by {old} for versioning.\ntasks:\n  a:\n    desc: {old} test suite\n    cmds:\n" +
				"      - docker build -t {old} -f Dockerfile .\n" +
				"      - kubectl -n {old} --context dev get pods\n" +
				"      - {old} build && echo mine\n",
			want: "# Required by golem for versioning.\ntasks:\n  a:\n    desc: {old} test suite\n    cmds:\n" +
				"      - docker build -t {old} -f Dockerfile .\n" +
				"      - kubectl -n {old} --context dev get pods\n" +
				"      - {old} build && echo mine\n",
			manual: []int{4, 8},
		},
		{
			name: "commands a section runs", rel: "a.yml",
			content: inSection("- cmd: {old} build go x\nsh: {old} repo-version\na && {old} eject ci; {old} test chart\n" +
				"run `{old} update` or $({old} version)\ncmds: [{old} build]\n- '{old} report'\n"),
			want: migratedSection("- cmd: gol build go x\nsh: gol repo-version\na && gol eject ci; gol test chart\n" +
				"run `gol update` or $(gol version)\ncmds: [gol build]\n- 'gol report'\n"),
		},
		{
			name: "arguments and prose in a section", rel: "a.yml",
			content: inSection("docker build -t {old} -f x\nkubectl -n {old} --context y\ndesc: {old} test suite\n" +
				"path: projects/{old}/x\necho {old} is nice\nname: my-{old} build\n- {old} test-suite\n"),
			want: migratedSection("docker build -t {old} -f x\nkubectl -n {old} --context y\ndesc: {old} test suite\n" +
				"path: projects/{old}/x\necho {old} is nice\nname: my-{old} build\n- {old} test-suite\n"),
			manual: []int{4},
		},
		{
			name: "a section already under the current name", rel: "a.yml",
			content: marker + "# golem:generated y 4 sha256:000000000000@4.0.0\nrun: {old} build\n# golem:generated-end y\n",
			want:    migrated + "# golem:generated y 4 sha256:000000000000@4.0.0\nrun: {old} build\n# golem:generated-end y\n",
			manual:  []int{3},
		},
		{
			name: "references ejected CI writes", rel: ejectedCI,
			content: ejected + workflows + "{old}-publish-helm.yaml@" + ReusableWorkflowsVersion + "\n" +
				actions + "{old}-version@" + ReusableActionsVersion + "\n" +
				runner + ":" + previousRunnerImageTag + "\n",
			want: newEjected + workflows + "golem-publish-helm.yaml@" + ReusableWorkflowsVersion + "\n" +
				actions + "golem-version@" + ReusableActionsVersion + "\n" +
				"image: ghcr.io/duplicateguid/golem/golem-runner:" + ThinCIRunnerImageTag + "\n",
		},
		{
			name: "ejected CI from releases without the token", rel: CIWorkflowPath,
			content: marker + "name: ci ({old})\n" + workflows + "{old}-publish-release.yaml@" +
				ReusableWorkflowsVersion + "\n",
			want: migrated + "name: ci (golem)\n" +
				workflows + "golem-publish-release.yaml@" + ReusableWorkflowsVersion + "\n",
		},
		{
			name: "pinned and unexpected references stay", rel: ejectedCI,
			content: ejected + pinnedRefs, want: newEjected + pinnedRefs,
			manual: []int{2, 3, 4, 5, 6, 7, 8, 9, 10, 11},
		},
		{
			name: "a reference in a file the generator does not write it to", rel: "a.yaml",
			content: marker + workflows + "{old}-publish-helm.yaml@v1\n",
			want:    migrated + workflows + "{old}-publish-helm.yaml@v1\n",
			manual:  []int{2},
		},
		{
			name: "a pinned runner tag holds the thin workflow", rel: CIWorkflowPath,
			content: pinnedThin,
			want:    strings.NewReplacer(ThinCIRunnerImageTag, "5.0.2", "golem-ci.yaml", "{old}-ci.yaml").Replace(thin),
			manual:  []int{17},
		},
		{
			name: "a pinned thin workflow reference stays", rel: CIWorkflowPath,
			content: strings.Replace(oldThin, ReusableWorkflowsVersion, "1.1.1", 1),
			want: strings.NewReplacer("golem-ci.yaml@"+ReusableWorkflowsVersion, "{old}-ci.yaml@1.1.1").Replace(
				strings.Split(thin, thinWithBlock)[0]),
			manual: []int{17},
		},
		{
			name: "markers in a markdown file", rel: "SKILL.md",
			content: "<!-- {old}:generated intro 5 -->\ntext\n<!-- {old}:generated-end intro -->\n",
			want:    "<!-- golem:generated intro 5 -->\ntext\n<!-- golem:generated-end intro -->\n",
		},
		{
			name: "an edited section keeps its hash, not the previous version", rel: "a.yaml",
			content: "# {old}:generated x 4 sha256:000000000000@5.8.1\na: 1\n# {old}:generated-end x\n",
			want:    "# golem:generated x 5 sha256:000000000000@0.0.0\na: 1\n# golem:generated-end x\n",
		},
		{
			name: "dockerfile labels", rel: "containers/api/api.dockerfile",
			content: "FROM scratch\nLABEL {old}.depends-on=\"a\"\nLABEL {old}.required-secrets=\"b\"\n",
			want:    "FROM scratch\nLABEL golem.depends-on=\"a\"\nLABEL golem.required-secrets=\"b\"\n",
		},
		{
			name: "label text outside a Dockerfile", rel: "a.yaml",
			content: marker + "key: {old}.depends-on\n", want: migrated + "key: {old}.depends-on\n",
		},
		{
			name: "sonar properties", rel: sonarPropertiesFile,
			content: "# Generated by {old}.\n" +
				"# {Old} adds any missing managed keys on re-run but never overwrites edits you make.\n",
			want: "# Generated by golem.\n" +
				"# Golem adds any missing managed keys on re-run but never overwrites edits you make.\n",
		},
		{
			name: "seeded chart override", rel: chartOverridesDir + "dev/default/a-overrides.yaml",
			content: "# Applied automatically by `{old} deploy chart` when targeting the dev cluster.\n",
			want:    "# Applied automatically by `gol deploy chart` when targeting the dev cluster.\n",
		},
		{
			name: "unmarked generated taskfile comments", rel: "Taskfile.yml",
			content: "# ─── {Old} Init Merge ───\n" +
				"# TODO({old}): Replace the echo commands below with your actual build steps.\n" +
				"# TODO({old}): my own note\n",
			want: "# ─── Golem Generate Merge ───\n" +
				"# TODO(golem): Replace the echo commands below with your actual build steps.\n" +
				"# TODO({old}): my own note\n",
		},
		{
			name: "include keys in block style", rel: taskfileFile, files: []string{"{old}-tasks.yaml"},
			content: "includes:\n  {old}-tasks:\n    taskfile: ./{old}-tasks.yaml\n    flatten: true\n" +
				"  {old}-build:\n    image: x\n",
			want: "includes:\n  golem-tasks:\n    taskfile: ./golem-tasks.yaml\n    flatten: true\n" +
				"  {old}-build:\n    image: x\n",
			manual: []int{5},
		},
		{
			name: "an include of an override already renamed", rel: taskfileFile, files: []string{"golem-tasks.yaml"},
			content: "includes:\n  {old}-tasks: {taskfile: {old}-tasks.yaml, flatten: true}\n",
			want:    "includes:\n  golem-tasks: {taskfile: golem-tasks.yaml, flatten: true}\n",
		},
		{
			name: "an include of a missing override", rel: taskfileFile,
			content: "includes:\n  {old}-tasks: {taskfile: {old}-tasks.yaml}\n", manual: []int{2},
		},
		{
			name: "a call through the old include namespace", rel: "taskfile.yml",
			content: "tasks:\n  a:\n    cmds:\n      - task: {old}-build:images\n", manual: []int{4},
		},
		{name: "oldest thin ci.yaml gains the runner image input", rel: CIWorkflowPath, content: oldThin, want: thin},
		{
			name: "the same on a CRLF checkout", rel: CIWorkflowPath,
			content: withLineEnding(oldThin, lineEndingCRLF), want: withLineEnding(thin, lineEndingCRLF),
		},
		{
			name: "an edited thin ci.yaml is only renamed", rel: CIWorkflowPath,
			content: edited(oldThin), want: edited(strings.ReplaceAll(oldThin, PreviousName, productName)),
		},
		{name: "documentation.yaml gains secrets inherit", rel: DocsWorkflowPath, content: oldDocs, want: docs},
		{
			name: "an old docs render of an older series is upgraded whole", rel: DocsWorkflowPath,
			content: atSeries(oldDocs, "v1"), want: docs,
		},
		{
			name: "an old thin render of an older series is upgraded whole", rel: CIWorkflowPath,
			content: atSeries(oldThin, "2-latest"), want: thin,
		},
		{
			name: "an edited docs workflow of an older series keeps its reference", rel: DocsWorkflowPath,
			content: edited(atSeries(oldDocs, "v1")),
			want:    edited(keepLine.Replace(atSeries(oldDocs, "v1"))),
			manual:  []int{14},
		},
		{
			name: "references of an older series stay", rel: ejectedCI,
			content: ejected + olderSeries, want: newEjected + olderSeries,
			manual: []int{2, 3, 4, 5},
		},
		{
			name: "a second pinned runner tag holds the thin workflow", rel: CIWorkflowPath,
			content: secondTagPinned,
			want:    strings.Replace(keepLine.Replace(secondTagPinned), "ci ("+PreviousName+")", "ci (golem)", 1),
			manual:  []int{17},
		},
		{
			name: "environment variables are reported", rel: "a.yaml",
			content: marker + "env:\n  {OLD}_BIN: x\nrun: echo ${OLD}_CONFIG_DIR2\nMY_{OLD}_X: y\n",
			want:    migrated + "env:\n  {OLD}_BIN: x\nrun: echo ${OLD}_CONFIG_DIR2\nMY_{OLD}_X: y\n",
			manual:  []int{3, 4},
		},
		{
			name: "a step name is not a command", rel: ".github/workflows/mine.yaml",
			content: "- name: Update {old} config\n  name: a && {old} build\n", manual: []int{2},
		},
		{
			name: "a runner image tag follows the CI workflow", rel: CIWorkflowPath,
			content: strings.Replace(toPrevious(thin), previousRunnerImageTag, "4-latest", 1), want: thin,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			content, want := previous(tc.content), previous(tc.want)
			writeRepoFile(t, root, tc.rel, content)
			for _, rel := range tc.files {
				writeRepoFile(t, root, previous(rel), "")
			}
			rewriter, err := newNameRewriter(root, updateCLIVersion)
			if err != nil {
				t.Fatalf("newNameRewriter: %v", err)
			}
			file, changed, manual, err := rewriter.plan(tc.rel)
			if err != nil {
				t.Fatalf("plan: %v", err)
			}
			if changed != (tc.want != "" && want != content) {
				t.Fatalf("changed = %v\n%s", changed, file.content)
			}
			if changed && string(file.content) != want {
				t.Errorf("migrated:\n%s", changedLines(string(file.content), want))
			}
			lines := manualLineNumbers(cmp.Or(string(file.content), content), manual)
			if !slices.Equal(lines, tc.manual) {
				t.Errorf("manual = %+v, want lines %v", manual, tc.manual)
			}
		})
	}
}

// manualLineNumbers numbers, from 1, the lines of content the manual entries
// name, each matched once in order.
func manualLineNumbers(content string, manual []NameMigrationManual) []int {
	var numbers []int
	from := 0
	lines := splitKeepNewlines(content)
	for _, m := range manual {
		for i := from; i < len(lines); i++ {
			if strings.TrimSpace(lines[i]) == m.Text {
				numbers = append(numbers, i+1)
				from = i + 1
				break
			}
		}
	}
	return numbers
}

func TestGeneratedLineRe(t *testing.T) {
	tests := []struct {
		line string
		want bool
	}{
		{"      - cmd: {old} build go api {{.SKIP_VALIDATION_ARG}} {{.VERBOSE_ARG}}", true},
		{"      - {old} deploy chart my-app {{.CLUSTER_ARG}}", true},
		{"      - cmd: {old} build images {{.GENERATE_SBOM_ARG | default \"\"}} {{.VERBOSE_ARG}}", true},
		{"    sh: {old} repo-version", true},
		{"# {old}:keep ci-schema=2 — {old} will not overwrite this file", true},
		{"      - cmd: {old} build go api --race {{.VERBOSE_ARG}}", false},
		{"      - cmd: {old} build && ./deploy.sh", false},
		{"      - docker build -t {old} -f Dockerfile .", false},
		{"# Required by {old} for the nightly job.", false},
	}
	for _, tc := range tests {
		if got := generatedLineRe.MatchString(previous(tc.line)); got != tc.want {
			t.Errorf("%q matches = %v, want %v", tc.line, got, tc.want)
		}
	}
}

// writeRepo writes files, whose names and contents use the placeholders of
// previous, into a new repository.
func writeRepo(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for rel, content := range files {
		writeRepoFile(t, root, previous(rel), previous(content))
	}
	return root
}

// assertFiles checks the contents of files under root.
func assertFiles(t *testing.T, root string, want map[string]string) {
	t.Helper()
	for rel, content := range want {
		if got := readRepoFile(t, root, previous(rel)); got != previous(content) {
			t.Errorf("%s = %q, want %q", previous(rel), got, previous(content))
		}
	}
}

func TestNameMigrationKeepsAnExistingOverride(t *testing.T) {
	const (
		generated = "version: \"3\"\ntasks:\n  a:\n    cmds:\n      - cmd: {old} build\n"
		flow      = "  b:\n    cmds: [{old} build]\n"
	)
	root := writeRepo(t, map[string]string{
		"{old}-tasks.yaml":       generated + flow,
		"golem-tasks.yaml":       "version: \"3\"\n",
		"{old}-build-tasks.yaml": "version: \"3\"\n",
		taskfileFile: "includes:\n  {old}-tasks: {taskfile: {old}-tasks.yaml, flatten: true}\n" +
			"  {old}-build: {taskfile: {old}-build-tasks.yaml, flatten: true}\n",
	})

	plan := migrate(t, root)

	want := []NameMigrationKept{{
		Path: previous("{old}-tasks.yaml"), Reason: "golem-tasks.yaml already exists; merge the two by hand",
	}}
	if !slices.Equal(plan.Kept, want) {
		t.Errorf("kept = %v, want %v", plan.Kept, want)
	}
	assertFiles(t, root, map[string]string{
		"golem-tasks.yaml": "version: \"3\"\n",
		// The kept file's generated commands are still migrated.
		"{old}-tasks.yaml":       strings.Replace(generated, "cmd: {old}", "cmd: gol", 1) + flow,
		"golem-build-tasks.yaml": "version: \"3\"\n",
		taskfileFile: "includes:\n  {old}-tasks: {taskfile: {old}-tasks.yaml, flatten: true}\n" +
			"  golem-build: {taskfile: golem-build-tasks.yaml, flatten: true}\n",
	})
	manual := []string{previous("{old}-tasks.yaml: cmds: [{old} build]")}
	if got := manualLines(plan.Manual); !slices.Equal(got, manual) {
		t.Errorf("manual = %q, want %q", got, manual)
	}
	again := migrate(t, root)
	if len(again.Files) != 0 || !slices.Equal(again.Kept, want) {
		t.Errorf("second run = %+v, want only what stays", again)
	}
}

// TestUpdateWorkspaceTwiceWithAKeptOverride runs the whole flow twice over a
// repository that keeps an include under the previous name: the second run must
// not restamp the sections the first one brought up to date.
func TestUpdateWorkspaceTwiceWithAKeptOverride(t *testing.T) {
	root := previousNameWorkspace(t)
	writeRepoFile(t, root, "golem-tasks.yaml", "version: \"3\"\ntasks: {}\n")
	opts := UpdateWorkspaceOptions{AssumeYes: true, Out: &strings.Builder{}}

	first, err := UpdateWorkspace(root, updateCLIVersion, opts)
	if err != nil {
		t.Fatalf("UpdateWorkspace: %v", err)
	}
	if len(first.NameMigration.Kept) != 1 {
		t.Fatalf("kept = %v, want the override", first.NameMigration.Kept)
	}
	settled := snapshotTree(t, root)
	stamped := "@" + updateCLIVersion
	if !strings.Contains(readRepoFile(t, root, taskfileFile), stamped) {
		t.Fatalf("no section carries %s, so the second run proves nothing", stamped)
	}

	again, err := UpdateWorkspace(root, updateCLIVersion, opts)
	if err != nil {
		t.Fatalf("second UpdateWorkspace: %v", err)
	}
	if len(again.NameMigration.Files) != 0 {
		t.Errorf("second run migrated %v", reportedFiles(again.NameMigration))
	}
	assertSnapshotsEqual(t, settled, snapshotTree(t, root))
}

func TestNameMigrationKeepsAnOverrideItCannotRead(t *testing.T) {
	const include = "includes:\n  {old}-tasks: {taskfile: {old}-tasks.yaml}\n"
	tests := []struct {
		name  string
		write func(t *testing.T, root, path string)
		want  string
	}{
		{
			name: "a symlink",
			write: func(t *testing.T, root, path string) {
				writeRepoFile(t, root, "shared/tasks.yaml", "version: \"3\"\n")
				if err := os.Symlink(filepath.Join("shared", "tasks.yaml"), path); err != nil {
					t.Fatal(err)
				}
			},
			want: "a link or not a regular file",
		},
		{
			name: "larger than the migration reads",
			write: func(t *testing.T, _, path string) {
				if err := os.WriteFile(path, []byte(strings.Repeat("#\n", migrationMaxFileSize)), 0o644); err != nil {
					t.Fatal(err)
				}
			},
			want: "too large",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			root := writeRepo(t, map[string]string{taskfileFile: include})
			tc.write(t, root, filepath.Join(root, previous("{old}-tasks.yaml")))

			plan := migrate(t, root)

			if len(plan.Kept) != 1 || !strings.Contains(plan.Kept[0].Reason, tc.want) {
				t.Errorf("kept = %v, want one that is %s", plan.Kept, tc.want)
			}
			if len(plan.Files) != 0 || len(plan.Manual) != 0 {
				t.Errorf("plan = %+v, want the include left", plan)
			}
			assertFiles(t, root, map[string]string{taskfileFile: include})
		})
	}
}

func TestNameMigrationFollowsOverridesInOtherTaskfiles(t *testing.T) {
	const (
		nested = "version: \"3\"\nincludes:\n  {old}-tasks:\n    taskfile: ../{old}-tasks.yaml\n" +
			"  own: ./{old}-build-tasks.yaml\n" +
			"tasks:\n  a:\n    cmds:\n      - task -t ../{old}-tasks.yaml lint\n"
		other = "includes: {a: ../../{old}-tasks.yaml}\n"
	)
	root := writeRepo(t, map[string]string{
		"{old}-tasks.yaml":           "version: \"3\"\n",
		"sub/{old}-build-tasks.yaml": "version: \"3\"\n",
		"sub/Taskfile.yml":           nested,
		"sub/deep/more.yaml":         other,
	})

	plan := migrate(t, root)

	assertFiles(t, root, map[string]string{
		"sub/Taskfile.yml":   strings.Replace(nested, "../{old}-tasks.yaml\n", "../golem-tasks.yaml\n", 1),
		"sub/deep/more.yaml": "includes: {a: ../../golem-tasks.yaml}\n",
	})
	want := []string{
		previous("sub/Taskfile.yml: - task -t ../{old}-tasks.yaml lint"),
	}
	if got := manualLines(plan.Manual); !slices.Equal(got, want) {
		t.Errorf("manual = %q, want %q", got, want)
	}
}

// swapRename makes renames onto a path ending in suffix fail with err.
func swapRename(t *testing.T, suffix string, err error) {
	t.Helper()
	swapUpdateSeam(t, &nameMigrationRenameFn, func(from, to string) error {
		if strings.HasSuffix(to, suffix) {
			return err
		}
		return os.Rename(from, to)
	})
}

// assertNoStagedFiles checks no staged rewrite was left in root.
func assertNoStagedFiles(t *testing.T, root string) {
	t.Helper()
	left, err := filepath.Glob(filepath.Join(root, migrationTempPattern))
	if err != nil || len(left) != 0 {
		t.Errorf("staged files left: %v (%v)", left, err)
	}
}

func TestNameMigrationReportsARewriteWhoseRenameFailed(t *testing.T) {
	const (
		override = "tasks:\n  a:\n    cmds:\n      - cmd: {old} build\n"
		include  = "includes:\n  {old}-tasks: {taskfile: {old}-tasks.yaml}\n"
	)
	// Taskfile.yml sorts before the override, which must be renamed first all
	// the same.
	root := writeRepo(t, map[string]string{"{old}-tasks.yaml": override, "Taskfile.yml": include})
	boom := errors.New("boom")
	swapRename(t, "golem-tasks.yaml", boom)
	plan, err := DetectNameMigration(root, updateCLIVersion)
	if err != nil {
		t.Fatalf("DetectNameMigration: %v", err)
	}

	applied, err := plan.Apply(root)

	if !errors.Is(err, boom) {
		t.Fatalf("err = %v, want %v", err, boom)
	}
	if got, want := reportedFiles(NameMigration{Files: applied}), []string{previous("{old}-tasks.yaml")}; !slices.Equal(got, want) {
		t.Errorf("reported %v, want %v", got, want)
	}
	assertFiles(t, root, map[string]string{
		"{old}-tasks.yaml": strings.Replace(override, "{old}", "gol", 1), "Taskfile.yml": include,
	})
	assertNoStagedFiles(t, root)
}

func TestNameMigrationLeavesAFileItCannotReplace(t *testing.T) {
	const content = "# {old}:keep\n"
	boom := errors.New("boom")
	tests := []struct {
		name     string
		sabotage func(t *testing.T, root string)
		want     error
	}{
		{"the staged file cannot take its place", func(t *testing.T, _ string) { swapRename(t, "a.yaml", boom) }, boom},
		{
			"nothing can be staged beside it",
			func(t *testing.T, _ string) {
				swapUpdateSeam(t, &nameMigrationCreateTempFn, func(string, string) (*os.File, error) {
					return nil, boom
				})
			},
			boom,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			root := writeRepo(t, map[string]string{"a.yaml": content})
			plan, err := DetectNameMigration(root, updateCLIVersion)
			if err != nil {
				t.Fatalf("DetectNameMigration: %v", err)
			}
			tc.sabotage(t, root)

			applied, err := plan.Apply(root)

			if !errors.Is(err, tc.want) || len(applied) != 0 {
				t.Fatalf("applied %v, err %v; want %v", applied, err, tc.want)
			}
			assertFiles(t, root, map[string]string{"a.yaml": content})
			assertNoStagedFiles(t, root)
		})
	}
}

func TestNameMigrationStaysOutOfFilesItDoesNotOwn(t *testing.T) {
	root := t.TempDir()
	marked := previous("# {old}:keep\n")
	for _, rel := range []string{
		"node_modules/a.yaml", "vendor/a.yaml", "artifacts/a.yaml", "nested/.git/config",
		"nested/a.yaml", "a.go",
	} {
		writeRepoFile(t, root, rel, marked)
	}
	writeRepoFile(t, root, "big.yaml", marked+strings.Repeat("#\n", migrationMaxFileSize))
	outside := filepath.Join(t.TempDir(), "outside.yaml")
	if err := os.WriteFile(outside, []byte(marked), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "link.yaml")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(root, previous("{old}-tasks.yaml")), 0o755); err != nil {
		t.Fatal(err)
	}

	if plan := migrate(t, root); len(plan.Files) != 0 {
		t.Errorf("migrated %v", reportedFiles(plan))
	}
}

func TestNameMigrationKeepsFileModes(t *testing.T) {
	root := t.TempDir()
	writeRepoFile(t, root, "a.yaml", previous("# {old}:keep\n"))
	path := filepath.Join(root, "a.yaml")
	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatal(err)
	}

	migrate(t, root)

	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v, want 0600", info.Mode().Perm())
	}
}

func TestNameMigrationNeverRenamesOverAFile(t *testing.T) {
	root := t.TempDir()
	writeRepoFile(t, root, previous("{old}-tasks.yaml"), "version: \"3\"\n")
	plan, err := DetectNameMigration(root, updateCLIVersion)
	if err != nil {
		t.Fatalf("DetectNameMigration: %v", err)
	}
	writeRepoFile(t, root, "golem-tasks.yaml", "mine\n")

	applied, err := plan.Apply(root)

	if err == nil || !strings.Contains(err.Error(), "already exists") || len(applied) != 0 {
		t.Fatalf("applied %v, err %v; want a refusal", applied, err)
	}
	if got := readRepoFile(t, root, "golem-tasks.yaml"); got != "mine\n" {
		t.Errorf("golem-tasks.yaml = %q", got)
	}
}

func TestSkipUnreadable(t *testing.T) {
	root := t.TempDir()
	writeRepoFile(t, root, "a", "")
	entries, err := os.ReadDir(filepath.Dir(root))
	if err != nil || len(entries) == 0 {
		t.Fatalf("ReadDir: %v", err)
	}
	dir := entries[0]
	tests := []struct {
		name string
		d    fs.DirEntry
		err  error
		want error
	}{
		{"unreadable directory is passed over", dir, fs.ErrPermission, fs.SkipDir},
		{"other errors stop the walk", dir, fs.ErrInvalid, fs.ErrInvalid},
		{"a missing root stops the walk", nil, fs.ErrPermission, fs.ErrPermission},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := skipUnreadable(tc.d, tc.err); !errors.Is(got, tc.want) {
				t.Errorf("skipUnreadable = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestDetectNameMigrationMissingRoot(t *testing.T) {
	if _, err := DetectNameMigration(filepath.Join(t.TempDir(), "absent"), updateCLIVersion); err == nil {
		t.Fatal("DetectNameMigration accepted a missing root")
	}
}
