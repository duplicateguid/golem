package generators

import (
	"strings"
	"testing"
)

const releaseWorkflow = ".github/workflows/release.yaml"

// publishJob is a generated publish job gated on master.
const publishJob = "  publish:\n    if: " + masterRefTest + pushTest + "\n    runs-on: x\n    steps: []\n"

// assertLeft checks that the workflow was left as it was, for reason.
func assertLeft(t *testing.T, content, reason string) {
	t.Helper()
	file, got := planCI(t, t.TempDir(), releaseWorkflow, previous(content))
	if file.unmoved == nil || file.unmoved.Moved {
		t.Fatalf("unmoved = %+v, want the workflow left\n%s", file.unmoved, got)
	}
	if len(file.unmoved.Reasons) != 1 {
		t.Errorf("reasons = %q, want one", file.unmoved.Reasons)
	}
	assertContains(t, strings.Join(file.unmoved.Reasons, "\n"), reason)
	if strings.Contains(got, sharedRepo+"/.github") {
		t.Errorf("partly moved:\n%s", got)
	}
}

func TestMoveBranchGatesKeepsThePublishingBranch(t *testing.T) {
	content := previous(ejectedHead + oldVersionJob + publishJob)
	for _, tc := range []struct {
		name string
		root func(t *testing.T) string
	}{
		{"another default branch", func(t *testing.T) string { return gitRepoWithOriginHead(t, "main") }},
		{"an unknown default branch", func(t *testing.T) string { return t.TempDir() }},
		{"master only guessed", func(t *testing.T) string { return gitRepoWithRefs(t, originRefPrefix+"master") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			file, got := planCI(t, tc.root(t), releaseWorkflow, content)

			assertContains(t, got, "if: "+masterRefTest+pushTest+"\n")
			if file.unmoved == nil || !file.unmoved.Moved || len(file.unmoved.Reasons) != 1 {
				t.Fatalf("unmoved = %+v", file.unmoved)
			}
			assertContains(t, file.unmoved.Reasons[0], "job publish: ")
			assertContains(t, file.unmoved.Reasons[0], masterRefTest)
		})
	}
}

func TestMoveCILeavesNeedsItCannotWrap(t *testing.T) {
	with := "    with:\n      release-registry: ghcr.io/me\n"
	for _, needs := range []string{
		"    needs: \"build_projects\"\n",
		"    needs: 'build_projects'\n",
		"    needs: >-\n      build_projects\n",
	} {
		assertLeft(t, ejectedHead+oldVersionJob+dockerJob(needs, with), "set image-registry by hand")
	}
}

// A plain scalar on more than one line is not edited, so set_version is missing.
func TestMoveCILeavesNeedsTheEditMissed(t *testing.T) {
	assertLeft(t, ejectedHead+oldVersionJob+dockerJob("    needs: build\n      projects\n",
		"    with:\n      release-registry: ghcr.io/me\n"), "add set_version to its `needs:`")
}

func TestMoveCILeavesBlockScalarRefs(t *testing.T) {
	// A call golem can edit makes the workflow one to move.
	job := call(docsRef, "  b:\n    uses: >-\n      "+oldWorkflows+docsRef+"\n    with:\n      docs-path: d\n")
	assertLeft(t, job, "job b: its `uses:` is not written on one line")

	step := steps("      - uses: " + oldActions + "setup-{old}@v1\n      - uses: >-\n          " +
		oldActions + "setup-{old}@v1\n")
	assertLeft(t, step, "golem can edit")
}

// A workflow whose old references are all block scalars still says why it stays.
func TestMoveCIExplainsAWorkflowOfOnlyBlockScalarRefs(t *testing.T) {
	job := "# {old}:keep\njobs:\n  b:\n    uses: >-\n      " + oldWorkflows + docsRef + "\n"
	assertLeft(t, job, "job b: its `uses:` is not written on one line")

	step := steps("      - uses: >-\n          " + oldActions + "setup-{old}@v1\n")
	assertLeft(t, step, "golem can edit")
}

func TestMoveCILeavesAliases(t *testing.T) {
	const reason = "uses a YAML anchor or alias; move by hand"
	anchor := "# {old}:keep\nx-perms: &perms\n  contents: read\n"
	job := "jobs:\n  a:\n    uses: " + oldWorkflows + ciRef + "\n"
	for name, content := range map[string]string{
		"job permissions":      anchor + job + "    permissions: *perms\n",
		"workflow permissions": anchor + "permissions: *perms\n" + job,
		"a merged mapping":     anchor + job + "    <<: *perms\n",
		"inputs":               anchor + job + grants + "    with: *perms\n",
		"permissions another job reuses": anchor + job + strings.Replace(grants, "permissions:", "permissions: &perms", 1) +
			"  b:\n    permissions: *perms\n",
		"inputs another job reuses": anchor + job + grants + "    with: &inputs\n      publish: true\n" +
			"  b:\n    with: *inputs\n",
		"a job another job reuses": "# {old}:keep\njobs:\n  a: &call\n    uses: " + oldWorkflows + docsRef + "\n  b: *call\n",
		"an anchored set_version step": ejectedHead +
			strings.Replace(oldVersionJob, "- name: Get Version", "- &version\n        name: Get Version", 1),
		"an anchored setup step": steps("      - &setup\n        uses: " + oldActions + "setup-{old}@v1\n"),
	} {
		t.Run(name, func(t *testing.T) { assertLeft(t, content, reason) })
	}
}

func TestMoveVersionJobKeepsComments(t *testing.T) {
	const comments = "      # ours, about the version\n\n        # indented\n"
	job := strings.Replace(oldVersionJob, "      - name: Get Version\n", comments+"      - name: Get Version\n", 1)

	file, got := planCI(t, t.TempDir(), releaseWorkflow, previous(ejectedHead+job))

	if file.unmoved != nil {
		t.Fatalf("unmoved = %+v", file.unmoved)
	}
	assertStrictYAML(t, got)
	assertContains(t, got, comments+"      - name: Get Version\n")
	if strings.Contains(got, "safe.directory") {
		t.Errorf("the safe-directory step stays:\n%s", got)
	}
}

func TestReportOnlySaysWhatWouldBeMoved(t *testing.T) {
	root := t.TempDir()
	writeRepoFile(t, root, releaseWorkflow, previous(ejectedHead+oldVersionJob+publishJob))
	writeRepoFile(t, root, ".github/workflows/scan.yaml", previous(call("{old}-sonar-scan.yaml@v1", "")))
	var out strings.Builder

	if _, err := UpdateWorkspace(root, updateCLIVersion, UpdateWorkspaceOptions{IsCI: true, Out: &out}); err != nil {
		t.Fatalf("UpdateWorkspace: %v", err)
	}

	assertContains(t, out.String(), "release.yaml: would be moved")
	assertContains(t, out.String(), "none of its CI would be moved")
	if strings.Contains(out.String(), ": moved to") || strings.Contains(out.String(), "CI was moved") {
		t.Errorf("claims a move in a report-only run:\n%s", out.String())
	}
}
