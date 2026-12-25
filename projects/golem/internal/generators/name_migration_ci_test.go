package generators

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The old shared repositories, as another owner holds them.
const (
	oldWorkflows   = "someone/orion-workflows/.github/workflows/"
	oldActions     = "someone/orion-actions/actions/"
	oldRunnerImage = "ghcr.io/someone/{old}/{old}-runner:5-latest"
)

// thinTail is what the old thin ci.yaml passed its workflow.
const thinTail = `    with:
      # The runner image tag is the version contract: it carries the CLI together
      # with the aqua-pinned toolchain and the baked private version tool, all
      # version-matched.
      runner-image-tag: 5-latest
`

// oldThinCall is the oldest thin ci.yaml, which passed no inputs.
const oldThinCall = `# {old}:keep ci-schema=2 — {old} will not overwrite this file
name: ci ({old})
on:
  push:
    branches:
      - master
    paths-ignore:
      - 'docs/**'
      - '*.md'
  pull_request:
    paths-ignore:
      - 'docs/**'
      - '*.md'

jobs:
  ci:
    uses: ` + oldWorkflows + `{old}-ci.yaml@4-latest
    secrets: inherit
    permissions:
      actions: write
      contents: write
      pages: write
      id-token: write
`

const oldThinCI = oldThinCall + thinTail

// movedThinHead is the old thin ci.yaml above its jobs, moved: the name moves and
// the triggers it was generated with stay.
const movedThinHead = `# golem:keep ci-schema=3 — golem will not overwrite this file
name: ci (golem)
on:
  push:
    branches:
      - master
    paths-ignore:
      - 'docs/**'
      - '*.md'
  pull_request:
    paths-ignore:
      - 'docs/**'
      - '*.md'
`

// movedThin is what the move makes of an unedited old thin ci.yaml: the current
// render under the triggers the file had.
func movedThin(t *testing.T, root string) string {
	t.Helper()
	current, err := RenderThinCIWorkflowFor(root)
	if err != nil {
		t.Fatal(err)
	}
	_, jobs, ok := strings.Cut(current, thinJobsKey)
	if !ok {
		t.Fatalf("the thin render has no jobs:\n%s", current)
	}
	return movedThinHead + thinJobsKey + jobs
}

// masterRepo returns a repository whose default branch is master.
func masterRepo(t *testing.T) string {
	t.Helper()
	return gitRepoWithOriginHead(t, "master")
}

// planCI plans the migration of content at rel in the repository at root.
func planCI(t *testing.T, root, rel, content string) (NameMigrationFile, string) {
	t.Helper()
	writeRepoFile(t, root, rel, content)
	rewriter, err := newNameRewriter(root, updateCLIVersion)
	if err != nil {
		t.Fatalf("newNameRewriter: %v", err)
	}
	file, _, _, err := rewriter.plan(rel)
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	if file.content == nil {
		return file, content
	}
	return file, string(file.content)
}

func TestMoveThinCIToTheCurrentJobs(t *testing.T) {
	for _, tc := range []struct{ name, content string }{
		{"with the runner image tag", previous(oldThinCI)},
		{"without inputs", previous(oldThinCall)},
		{"of the golem name", strings.ReplaceAll(previous(oldThinCI), PreviousName, productName)},
		{"on a CRLF checkout", withLineEnding(previous(oldThinCI), lineEndingCRLF)},
		{"oldest, on a CRLF checkout", withLineEnding(previous(oldThinCall), lineEndingCRLF)},
		{"of an older series", strings.Replace(previous(oldThinCI), "4-latest", "v1", 1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := masterRepo(t)
			moved := movedThin(t, root)

			file, got := planCI(t, root, CIWorkflowPath, tc.content)

			want := withLineEnding(moved, dominantLineEnding([]byte(tc.content)))
			if got != want {
				t.Errorf("moved:\n%s", changedLines(got, want))
			}
			if file.unmoved != nil || len(file.missing) != 0 {
				t.Errorf("unmoved = %+v, missing = %v", file.unmoved, file.missing)
			}
		})
	}
}

// What the user changed in a thin ci.yaml stays.
func TestMoveThinCIKeepsWhatTheUserChanged(t *testing.T) {
	content := previous(oldThinCall) + "    with:\n      # ours\n      runner-image-tag: \"1.2-latest\" # held\n" +
		"      release-files: dist/*\n"
	content = strings.NewReplacer("  pull_request:\n", "  workflow_dispatch:\n  pull_request:\n",
		"      contents: write\n", "      contents: write\n      packages: read\n",
		"    secrets: inherit\n", "").Replace(content)

	file, got := planCI(t, t.TempDir(), CIWorkflowPath, content)

	want := strings.NewReplacer(
		previous("# {old}:keep ci-schema=2 — {old} will not"), "# golem:keep ci-schema=3 — golem will not",
		previous("ci ({old})"), "ci (golem)",
		previous(oldWorkflows+"{old}-ci.yaml@4-latest"), reusableWorkflowRef(ciKind),
		"packages: read", "packages: write",
		"runner-image-tag:", "golem-version:",
	).Replace(content)
	if got != want {
		t.Errorf("moved:\n%s", changedLines(got, want))
	}
	if !slices.Equal(file.missing, []string{"`" + passToken + "` under `secrets:`"}) {
		t.Errorf("missing = %q", file.missing)
	}
}

// A moved documentation.yaml is the current render: the secrets an old one
// passed go, because the docs workflow declares none.
func TestMoveDocsToTheCurrentRender(t *testing.T) {
	root := masterRepo(t)
	current, err := renderHugoWorkflowFor(root)
	if err != nil {
		t.Fatal(err)
	}
	old := strings.Replace(current, reusableWorkflowRef(docsKind), oldWorkflows+"golem-docs.yaml@v1", 1)
	inherit := strings.Replace(old, "    permissions:\n", "    secrets: inherit # all\n    permissions:\n", 1)
	for _, tc := range []struct{ name, content, want string }{
		{"without secrets", old, current},
		{"with inherited secrets", strings.Replace(inherit, " # all", "", 1), current},
		{
			"with a comment on them", inherit,
			strings.Replace(current, "    permissions:\n", "    # all\n    permissions:\n", 1),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			file, got := planCI(t, root, DocsWorkflowPath, tc.content)

			if got != tc.want {
				t.Errorf("moved:\n%s", changedLines(got, tc.want))
			}
			if file.unmoved != nil || len(file.missing) != 0 {
				t.Errorf("unmoved = %+v, missing = %v", file.unmoved, file.missing)
			}
		})
	}
}

const ejectedHead = `# {old}:keep ci-schema=1 ci-ejected — mine
name: ci ({old})
on: push
permissions:
  contents: read
jobs:
`

const oldVersionJob = `  set_version:
    runs-on: ubuntu-latest
    container:
      image: ` + oldRunnerImage + `

    steps:
      - name: Checkout code
        uses: actions/checkout@de0fac2e4500dabe0009e67214ff5f5447ce83dd # v6
        with:
          fetch-depth: 0

      - name: Mark workspace as safe directory
        shell: bash
        run: git config --global --add safe.directory "$GITHUB_WORKSPACE"

      - name: Get Version
        uses: ` + oldActions + `{old}-version@v2
`

// dockerJob is a build_docker job with the needs and inputs given.
func dockerJob(needs, with string) string {
	return "  build_docker:\n" + needs + "    uses: " + oldWorkflows + "{old}-build-docker.yaml@4-latest\n" + with +
		"    secrets: inherit\n    permissions:\n      actions: write\n      contents: read\n"
}

const needsVersion = "    needs: set_version\n"

func TestMoveEjectedVersionJob(t *testing.T) {
	for _, tc := range []struct{ name, job string }{
		{"as generated", oldVersionJob},
		{
			"without the safe-directory step, short container and step",
			"  set_version:\n    runs-on: ubuntu-latest\n    container: " + oldRunnerImage + "\n    steps:\n" +
				"      - uses: actions/checkout@v6\n      - uses: " + oldActions + "{old}-version@v2\n",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			file, got := planCI(t, t.TempDir(), ".github/workflows/release.yaml", previous(ejectedHead+tc.job))

			if file.unmoved != nil {
				t.Fatalf("unmoved = %+v", file.unmoved)
			}
			assertStrictYAML(t, got)
			for _, want := range []string{
				"    outputs:\n      is_release: ${{ steps.version.outputs.is_release }}\n",
				"uses: " + compositeActionRef(setupAction),
				"version: " + GolemVersionLine,
				"id: version",
				compositeActionRef(versionAction),
			} {
				assertContains(t, got, want)
			}
			for _, gone := range []string{"container", "safe.directory", "-runner", "orion"} {
				if strings.Contains(got, gone) {
					t.Errorf("still has %q:\n%s", gone, got)
				}
			}
		})
	}
}

func TestMoveEjectedRegistries(t *testing.T) {
	const (
		both = "    with:\n      prerelease-registry: \"ghcr.io/me/pre\"\n      release-registry: ghcr.io/me/rel\n"
		one  = "    with:\n      release-registry: ghcr.io/me/rel\n"
		expr = "image-registry: ${{ needs.set_version.outputs.is_release == 'true' && 'ghcr.io/me/rel' || "
	)
	for _, tc := range []struct{ name, needs, with, wantNeeds, wantRegistry string }{
		{"both", needsVersion, both, needsVersion, expr + "'ghcr.io/me/pre' }}"},
		{"release only", needsVersion, one, needsVersion, expr + "'' }}"},
		{"another single need", "    needs: build_projects\n", one, "needs: [set_version, build_projects]", expr},
		{"a flow list", "    needs: [build_projects]\n", one, "needs: [set_version, build_projects]", expr},
		{"a flow list naming it", "    needs: [set_version]\n", one, "needs: [set_version]", expr},
		{
			"a block list", "    needs:\n      - build_projects\n", one,
			"needs:\n      - set_version\n      - build_projects", expr,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			content := previous(ejectedHead + oldVersionJob + dockerJob(tc.needs, tc.with))

			file, got := planCI(t, t.TempDir(), ".github/workflows/release.yaml", content)

			if file.unmoved != nil {
				t.Fatalf("unmoved = %+v", file.unmoved)
			}
			assertStrictYAML(t, got)
			for _, want := range []string{tc.wantNeeds, tc.wantRegistry, "publish: true", "packages: write"} {
				assertContains(t, got, want)
			}
			if strings.Contains(got, "-registry: ghcr") || strings.Contains(got, "prerelease-registry") {
				t.Errorf("the old registry inputs stay:\n%s", got)
			}
		})
	}
}

// The inputs build-docker needs are added to the job that lacks them, and kept
// where the user set them.
func TestMoveDockerCallPublish(t *testing.T) {
	content := previous(ejectedHead + dockerJob(needsVersion, "    with:\n      publish: false\n"))

	file, got := planCI(t, t.TempDir(), ".github/workflows/release.yaml", content)

	if file.unmoved != nil || strings.Contains(got, "publish: true") {
		t.Errorf("unmoved = %+v\n%s", file.unmoved, got)
	}
}

func TestMoveSetupStep(t *testing.T) {
	content := previous(ejectedHead + "  lint:\n    runs-on: ubuntu-latest\n    steps:\n" +
		"      - uses: " + oldActions + "setup-{old}@v1\n        with:\n          github-token: x\n" +
		"          version: 5-latest\n      - uses: " + oldActions + "{old}-install@v2\n" +
		"        with:\n          version: 1.2.3\n")

	file, got := planCI(t, t.TempDir(), ".github/workflows/release.yaml", content)

	if file.unmoved != nil {
		t.Fatalf("unmoved = %+v", file.unmoved)
	}
	if n := strings.Count(got, "uses: "+compositeActionRef(setupAction)+"\n"); n != 2 {
		t.Errorf("setup-golem used %d times:\n%s", n, got)
	}
	assertContains(t, got, "version: "+GolemVersionLine+"\n")
	assertContains(t, got, "version: 1.2.3\n")
}

func TestMoveBranchGates(t *testing.T) {
	content := previous(ejectedHead + oldVersionJob +
		"  publish:\n    if: " + masterRefTest + pushTest + "\n    needs: set_version\n" +
		"    uses: " + oldWorkflows + "{old}-publish-helm.yaml@4-latest\n    secrets: inherit\n" +
		"    permissions:\n      actions: read\n      contents: read\n" +
		"  both:\n    if: (" + masterRefTest + " || github.ref == 'refs/heads/develop')" + pushTest + "\n" +
		"    runs-on: x\n    steps: []\n" +
		"  mine:\n    if: " + masterRefTest + "\n    runs-on: x\n    steps: []\n")

	file, got := planCI(t, masterRepo(t), ".github/workflows/release.yaml", content)

	assertContains(t, got, "if: "+defaultRefTest+pushTest+"\n")
	assertContains(t, got, "if: ("+defaultRefTest+" || github.ref == 'refs/heads/develop')"+pushTest+"\n")
	assertContains(t, got, "if: "+masterRefTest+"\n")
	if file.unmoved == nil || !file.unmoved.Moved || len(file.unmoved.Reasons) != 1 {
		t.Fatalf("unmoved = %+v, want the hand-written condition noted", file.unmoved)
	}
	assertContains(t, file.unmoved.Reasons[0], masterRefTest)
}

// Inherited secrets become the golem token only; what still works but is not
// written plainly stays.
func TestMoveNarrowsInheritedSecrets(t *testing.T) {
	const token = "      " + passToken + "\n"
	for _, tc := range []struct{ name, secrets, want string }{
		{"inherit", "    secrets: inherit\n", "    secrets:\n" + token},
		{"with a comment", "    secrets: inherit # ours\n", "    secrets: # ours\n" + token},
		{"quoted", "    secrets: 'inherit'\n", "    secrets: 'inherit'\n"},
		{"the token already", "    secrets:\n" + token, "    secrets:\n" + token},
	} {
		t.Run(tc.name, func(t *testing.T) {
			file, got := planCI(t, t.TempDir(), ".github/workflows/release.yaml",
				previous(call(helmRef, tc.secrets+grants)))

			if file.unmoved != nil || len(file.missing) != 0 {
				t.Fatalf("unmoved = %+v, missing = %v", file.unmoved, file.missing)
			}
			assertStrictYAML(t, got)
			assertContains(t, got, reusableWorkflowRef("build-helm")+"\n"+tc.want+"    permissions:\n")
		})
	}
}

// call is a workflow whose one job calls an old shared workflow with the lines
// given.
func call(file, rest string) string {
	return "# {old}:keep\njobs:\n  a:\n    uses: " + oldWorkflows + file + "\n" + rest
}

// steps is a workflow whose one job runs the steps given.
func steps(lines string) string {
	return "# {old}:keep\njobs:\n  a:\n    runs-on: x\n    steps:\n" + lines
}

const (
	grants  = "    permissions:\n      actions: write\n      contents: write\n      pages: write\n      id-token: write\n"
	docsRef = "{old}-docs.yaml@v1"
	ciRef   = "{old}-ci.yaml@4-latest"
	helmRef = "{old}-build-helm.yaml@4-latest"
)

// Whatever cannot be converted leaves the whole workflow calling what it did.
func TestMoveCILeavesWhatItCannotConvert(t *testing.T) {
	with := func(lines string) string { return call(ciRef, grants+"    with:\n"+lines) }
	install := func(ref, lines string) string { return steps("      - uses: " + oldActions + ref + "\n" + lines) }
	edited := func(old, updated string) string {
		return ejectedHead + strings.Replace(oldVersionJob, old, updated, 1)
	}
	for _, tc := range []struct{ name, content, reason string }{
		{"an older runner tag", with("      runner-image-tag: 4-latest\n"), "not a golem release line"},
		{"an exact old runner tag", with("      runner-image-tag: 5.0.2\n"), "not a golem release line"},
		{"a runner tag expression", with("      runner-image-tag: ${{ vars.TAG }}\n"), "not a golem release line"},
		{
			"both inputs", with("      runner-image-tag: 1-latest\n      golem-version: 1-latest\n"),
			"passes both",
		},
		{"an undeclared input", with("      sonar-project-key: k\n"), "sonar-project-key, which golem-ci.yaml"},
		{"a runner tag nothing takes", call(docsRef, "    with:\n      runner-image-tag: 1-latest\n"), "cannot be turned"},
		{"flow inputs", call(docsRef, "    with: {docs-path: d}\n"), "not a block mapping"},
		{"an undeclared secret", call(docsRef, "    secrets:\n      SONAR_TOKEN: x\n"), "passes secret SONAR_TOKEN"},
		{"a token the docs do not take", call(docsRef, "    secrets:\n      GOLEM_TOKEN: x\n"), "passes secret GOLEM_TOKEN"},
		{"a missing scope", call(ciRef, "    permissions:\n      actions: write\n"), "grant `contents: write`"},
		{"a lower scope", call(helmRef, "    permissions:\n      actions: read\n      contents: read\n"), "grant `actions: write`"},
		{"no permissions", call(ciRef, ""), "grant `actions: write`"},
		{"workflow permissions", "permissions:\n  contents: read\n  actions: write\n" +
			call("{old}-build-docker.yaml@v4", ""), "grant `packages: write`"},
		{"a pinned commit", call("{old}-ci.yaml@de0fac2e4500dabe0009e67214ff5f5447ce83dd", grants), "is pinned"},
		{"a stage golem lacks", call("{old}-sonar-scan.yaml@v1", ""), "no Golem workflow replaces"},
		{"a stage without the prefix", call("build-docker-ghcr.yaml@v1", ""), "no Golem workflow replaces"},
		{
			"an organisation action", steps("      - uses: someone/org-actions/actions/sonar@v1\n"),
			"no Golem action replaces",
		},
		{"a pinned install", install("setup-{old}@v1.2.3", ""), "no Golem action replaces"},
		{
			"an unknown install input", install("setup-{old}@v1", "        with:\n          tools: x\n"),
			"input tools, which setup-golem",
		},
		{
			"an old tool version", install("setup-{old}@v1", "        with:\n          version: 4.0.0\n"),
			"not a golem release",
		},
		{"a changed version job", edited("    steps:\n", "    timeout-minutes: 5\n    steps:\n"), "not as generated"},
		{"an added step", edited("      - name: Get Version\n", "      - run: x\n\n      - name: Get Version\n"), "not as generated"},
		{"a changed safe step", edited("safe.directory", "user.name"), "not as generated"},
		{"another container", edited(oldRunnerImage, "node:22"), "not as generated"},
		{"container options", edited("      image:", "      options: -u 0\n      image:"), "not as generated"},
		{"no container", edited("    container:\n      image: "+oldRunnerImage+"\n", ""), "not as generated"},
		{"a registry elsewhere", ejectedHead + oldVersionJob + dockerJob(needsVersion, "    with:\n      release-registry: quay.io/me\n"), "not a ghcr.io path"},
		{"a registry without set_version", ejectedHead + dockerJob(needsVersion, "    with:\n      release-registry: ghcr.io/me\n"), "set image-registry by hand"},
		{"a registry without needs", ejectedHead + oldVersionJob + dockerJob("", "    with:\n      release-registry: ghcr.io/me\n"), "set image-registry by hand"},
		{"a flow job", "# {old}:keep\njobs:\n  a: {uses: " + oldWorkflows + docsRef + "}\n", "not a block mapping"},
		{
			"a flow version step", edited("      - name: Get Version\n        uses: "+oldActions+"{old}-version@v2\n",
				"      - {uses: "+oldActions+"{old}-version@v2}\n"), "not as generated",
		},
		{
			"a registry written over two lines", ejectedHead + oldVersionJob +
				dockerJob(needsVersion, "    with:\n      release-registry: >-\n        ghcr.io/me\n"),
			"not be valid YAML",
		},
		{"an alias", "# {old}:keep\nx: &u\n  uses: " + oldWorkflows + docsRef + "\njobs:\n  a: *u\n", "golem can edit"},
		{"broken YAML", "# {old}:keep\njobs:\n\t- uses: " + oldWorkflows + docsRef + "\n", "cannot be read"},
		{"an empty document", "# {old}:keep\n---\n# uses\nuses: " + oldWorkflows + docsRef + "\n", "golem can edit"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			content := previous(tc.content)

			file, got := planCI(t, t.TempDir(), ".github/workflows/release.yaml", content)

			if file.unmoved == nil || file.unmoved.Moved {
				t.Fatalf("unmoved = %+v, want the workflow left\n%s", file.unmoved, got)
			}
			assertContains(t, strings.Join(file.unmoved.Reasons, "\n"), previous(tc.reason))
			if strings.Contains(got, sharedRepo+"/.github") {
				t.Errorf("partly moved:\n%s", got)
			}
			if a, b := strings.Count(got, "uses: "), strings.Count(content, "uses: "); a != b {
				t.Errorf("calls = %d, want %d", a, b)
			}
		})
	}
}

func TestWarnUnmovedCI(t *testing.T) {
	var out strings.Builder

	warnUnmovedCI(&out, []NameMigrationUnmoved{
		{Path: "a.yaml", Reasons: []string{"one"}},
		{Path: "b.yaml", Moved: true, Reasons: []string{"two"}},
	}, false)
	warnUnmovedCI(nil, []NameMigrationUnmoved{{Path: "a.yaml"}}, false)

	for _, want := range []string{"a.yaml: still calls", "• one", "b.yaml: moved", "• two"} {
		assertContains(t, out.String(), want)
	}
}

func TestUpdateWorkspaceListsWhatItCannotMove(t *testing.T) {
	root := t.TempDir()
	writeRepoFile(t, root, ".github/workflows/release.yaml", previous(call("{old}-sonar-scan.yaml@v1", "")))
	var out strings.Builder

	res, err := UpdateWorkspace(root, updateCLIVersion, UpdateWorkspaceOptions{IsCI: true, Out: &out})
	if err != nil {
		t.Fatalf("UpdateWorkspace: %v", err)
	}

	if len(res.NameMigration.Unmoved) != 1 || res.NameMigration.Empty() {
		t.Errorf("unmoved = %+v", res.NameMigration.Unmoved)
	}
	assertContains(t, out.String(), "no Golem workflow replaces")
}

// A workflow of the user's is never edited.
func TestMoveCILeavesUserWorkflows(t *testing.T) {
	content := "jobs:\n  a:\n    uses: " + oldWorkflows + "golem-docs.yaml@v1\n"

	file, got := planCI(t, t.TempDir(), DocsWorkflowPath, content)

	if got != content || file.unmoved != nil {
		t.Errorf("unmoved = %+v\n%s", file.unmoved, got)
	}
}

func TestPreviousRunnerImageFollowsOutsideTheVersionJob(t *testing.T) {
	const image = "# %s:keep\nimage: ghcr.io/someone/{old}/{old}-runner:%s\n"
	for _, tc := range []struct{ name, tag, want string }{
		{"the previous current series", previousRunnerImageTag, "# golem:keep\nimage: " + golemRunnerRef + "\n"},
		{"an older series", "4-latest", ""},
		{"an exact release", "5.0.2", ""},
		{"a digest", previousRunnerImageTag + "@sha256:0123456789abcdef", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			content := previous(strings.NewReplacer("%s:keep", "{old}:keep", "%s", tc.tag).Replace(image))
			want := tc.want
			if want == "" {
				want = strings.Replace(content, PreviousName+":keep", "golem:keep", 1)
			}

			if _, got := planCI(t, t.TempDir(), ".github/workflows/release.yaml", content); got != want {
				t.Errorf("content = %q, want %q", got, want)
			}
		})
	}
}

func TestLineFileAppendsAfterAnUnterminatedLine(t *testing.T) {
	file := newLineFile("a\nb")
	file.insert(2, "c")

	if got := file.render(); got != "a\nb\nc\n" {
		t.Errorf("render = %q", got)
	}
}

func TestBlockEndSkipsBlankLinesAndOuterComments(t *testing.T) {
	file := newLineFile("a:\n  b: 1\n\n# c\n  d: 2\n\ne: 3\n")

	if got := file.blockEnd(0, 0); got != 5 {
		t.Errorf("blockEnd = %d, want 5", got)
	}
}

// repoRootRel is the repository root, relative to this package.
const repoRootRel = "../../../.."

// readWorkflow reads the reusable workflow of kind from this repository.
func readWorkflow(t *testing.T, kind string) string {
	t.Helper()
	_, path, _ := strings.Cut(strings.Split(reusableWorkflowRef(kind), "@")[0], sharedRepo+"/")
	content, err := os.ReadFile(filepath.Join(repoRootRel, filepath.FromSlash(path)))
	if err != nil {
		t.Fatalf("reading the %s workflow: %v", kind, err)
	}
	return string(content)
}

// completeThin looks at the jobs alone, so the triggers, which are the user's,
// do not decide whether the oldest render gains its inputs block.
func TestCompleteThin(t *testing.T) {
	current, err := RenderThinCIWorkflow()
	if err != nil {
		t.Fatal(err)
	}
	head, inputs, ok := strings.Cut(current, thinWithBlock)
	if !ok {
		t.Fatalf("the thin render has no inputs:\n%s", current)
	}
	_, jobs, _ := strings.Cut(head, thinJobsKey)
	oldest := movedThinHead + thinJobsKey + jobs
	completed := oldest + thinWithBlock + inputs
	rewriter := &nameRewriter{thin: current}

	for _, tc := range []struct{ name, moved, want string }{
		{"unedited jobs", oldest, completed},
		{
			"on a CRLF checkout",
			withLineEnding(oldest, lineEndingCRLF), withLineEnding(completed, lineEndingCRLF),
		},
		{"edited jobs", oldest + "      packages: read\n", oldest + "      packages: read\n"},
		{"already has inputs", current, current},
		{"no jobs", movedThinHead, movedThinHead},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := rewriter.completeThin(tc.moved); got != tc.want {
				t.Errorf("completeThin:\n%s", changedLines(got, tc.want))
			}
		})
	}
}
