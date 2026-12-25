package generators

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// filteredThinCI is the thin ci.yaml golem 1.13.0 generated for a repository
// whose default branch is main.
const filteredThinCI = `# golem:keep ci-schema=3 — golem will not overwrite this file
name: ci (golem)
on:
  push:
    branches:
      - main
    paths-ignore:
      - 'docs/**'
      - '*.md'
  pull_request:
    paths-ignore:
      - 'docs/**'
      - '*.md'

jobs:
  ci:
    uses: duplicateguid/golem/.github/workflows/golem-ci.yaml@v1
    secrets:
      GOLEM_TOKEN: ${{ secrets.GOLEM_TOKEN }}
    permissions:
      actions: write
      contents: write
      packages: write
      pages: write
      id-token: write
    with:
      # The release line of gol every job installs: 1-latest, 1.2-latest or an
      # exact version.
      golem-version: 1-latest
`

const (
	pushFilterText = "`on.push.paths-ignore`"
	pullFilterText = "`on.pull_request.paths-ignore`"
	lastPullEntry  = "      - '*.md'\n\njobs:"
	lastThinLine   = "      golem-version: 1-latest\n"
	extraJob       = "  deploy:\n    needs: ci\n    runs-on: ubuntu-latest\n"
)

// currentThin is the thin ci.yaml golem writes now.
func currentThin(t *testing.T) string {
	t.Helper()
	current, err := RenderThinCIWorkflow()
	if err != nil {
		t.Fatal(err)
	}
	return current
}

// triggerComment is the comment golem writes above the triggers.
func triggerComment(t *testing.T) []string {
	t.Helper()
	comment := commentAbove(currentThin(t), onKey+":")
	if len(comment) == 0 {
		t.Fatal("the thin render has no comment above its triggers")
	}
	return comment
}

// edited returns filteredThinCI with the first old replaced.
func edited(t *testing.T, old, updated string) string {
	t.Helper()
	if !strings.Contains(filteredThinCI, old) {
		t.Fatalf("the fixture has no %q", old)
	}
	return strings.Replace(filteredThinCI, old, updated, 1)
}

func TestPlanCITriggersRewritesWhatGolemGenerated(t *testing.T) {
	current := currentThin(t)
	master := func(s string) string { return strings.Replace(s, "- main\n", "- master\n", 1) }
	quoted := func(s string) string { return strings.Replace(s, "- main\n", "- '1.x'\n", 1) }
	crlf := func(s string) string { return withLineEnding(s, lineEndingCRLF) }
	custom := func(s string) string {
		return strings.Replace(s, "      contents: write\n", "      contents: write\n      issues: write\n", 1)
	}
	for _, tc := range []struct{ name, content, want string }{
		{"the 1.13.0 render", filteredThinCI, current},
		{"another default branch", master(filteredThinCI), master(current)},
		{"a quoted branch", quoted(filteredThinCI), quoted(current)},
		{"a CRLF checkout", crlf(filteredThinCI), crlf(current)},
		{"edited jobs stay", custom(filteredThinCI), custom(current)},
		{"a moved runner-image stamp", edited(t, "ci-schema=3", "ci-schema=2"), current},
	} {
		t.Run(tc.name, func(t *testing.T) {
			plan := planCITriggers([]byte(tc.content), triggerComment(t))
			if plan.updated != tc.want {
				t.Errorf("updated:\n%s", changedLines(plan.updated, tc.want))
			}
			if plan.byHand != "" {
				t.Errorf("byHand = %q", plan.byHand)
			}
		})
	}
}

// A filter golem did not write exactly is the repository's: nothing is changed
// and the user is told what to delete.
func TestPlanCITriggersLeavesACustomisedFileToTheUser(t *testing.T) {
	both := []string{pushFilterText, pullFilterText}
	for _, tc := range []struct {
		name, content string
		want          []string
	}{
		{"an added path", edited(t, lastPullEntry, "      - '*.md'\n      - 'examples/**'\n\njobs:"), both},
		{"a removed path", edited(t, "      - 'docs/**'\n", ""), both},
		{"other quotes", edited(t, "'docs/**'", `"docs/**"`), both},
		{"a commented entry", edited(t, lastPullEntry, "      - '*.md'\n      # - 'x/**'\n\njobs:"), both},
		{"a comment in the list", edited(t, "      - 'docs/**'\n", "      - 'docs/**' # ours\n"), both},
		{"a second branch", edited(t, "      - main\n", "      - main\n      - develop\n"), both},
		{"another trigger", edited(t, lastPullEntry, "      - '*.md'\n\n  workflow_dispatch:\n\njobs:"), both},
		{
			"a paths filter",
			edited(t, "  pull_request:\n    paths-ignore:", "  pull_request:\n    paths:"),
			[]string{pushFilterText, "`on.pull_request.paths`"},
		},
		{
			"a filter on pull_request only",
			edited(t, "    paths-ignore:\n      - 'docs/**'\n      - '*.md'\n  pull_request:", "  pull_request:"),
			[]string{pullFilterText},
		},
		{
			"a filter on push only",
			edited(t, "  pull_request:\n    paths-ignore:\n      - 'docs/**'\n      - '*.md'\n", "  pull_request:\n"),
			[]string{pushFilterText},
		},
		{"a quoted on key", edited(t, "on:\n", "\"on\":\n"), both},
		{"a pinned call", edited(t, "golem-ci.yaml@v1", "golem-ci.yaml@v1.13.0"), both},
		{"jobs of its own", edited(t, "uses: duplicateguid/golem/.github/workflows/golem-ci.yaml@v1",
			"runs-on: ubuntu-latest"), both},
		{"an extra job", edited(t, lastThinLine, lastThinLine+extraJob), both},
	} {
		t.Run(tc.name, func(t *testing.T) {
			plan := planCITriggers([]byte(tc.content), triggerComment(t))
			if plan.updated != "" {
				t.Errorf("updated:\n%s", plan.updated)
			}
			want := "delete by hand: " + strings.Join(tc.want, ", ") + "\n"
			if !strings.HasSuffix(plan.byHand, want) || !strings.Contains(plan.byHand, CIWorkflowPath) {
				t.Errorf("byHand = %q, want it to name %s and end %q", plan.byHand, CIWorkflowPath, want)
			}
			if got := strings.Contains(plan.byHand, otherJobsNote); got != strings.Contains(tc.content, extraJob) {
				t.Errorf("byHand = %q, note about other jobs = %t", plan.byHand, got)
			}
		})
	}
}

func TestPlanCITriggersHasNothingToDo(t *testing.T) {
	current := currentThin(t)
	unfiltered := strings.NewReplacer("    paths-ignore:\n", "", "      - 'docs/**'\n", "",
		"      - '*.md'\n", "").Replace(filteredThinCI)
	for _, tc := range []struct{ name, content string }{
		{"the current render", current},
		{"a filter removed by hand", unfiltered},
		{"a filter added to a current file", edited(t, "ci-schema=3", "ci-schema=4")},
		{"an unstamped file", edited(t, " ci-schema=3", "")},
		{"a full file that was not ejected", edited(t, "ci-schema=3", "ci-schema=1")},
		{"a file still calling the old shared CI", edited(t,
			"duplicateguid/golem/.github/workflows/golem-ci.yaml@v1", oldWorkflows+"golem-ci.yaml@4-latest")},
		{"a file that is not YAML", edited(t, "jobs:", "jobs: [")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if plan := planCITriggers([]byte(tc.content), triggerComment(t)); plan != (ciTriggerPlan{}) {
				t.Errorf("plan = %+v, want none", plan)
			}
		})
	}
}

// ejectedCI is an ejected ci.yaml with the given triggers and jobs.
func ejectedCI(triggers, jobs string) string {
	return CIEjectedMarkerLine() + "\nname: ci (golem)\n" + triggers + "jobs:\n" + jobs
}

func TestPlanCITriggersReportsAnEjectedFile(t *testing.T) {
	const (
		filtered   = "on:\n  push:\n    paths-ignore:\n      - 'docs/**'\n  pull_request:\n"
		unfiltered = "on:\n  push:\n  pull_request:\n"
		build      = "  build:\n    runs-on: ubuntu-latest\n"
		gated      = build + "  ci_result:\n    runs-on: ubuntu-latest\n"
	)
	filterStep := "delete " + pushFilterText
	for _, tc := range []struct {
		name, content string
		want, absent  []string
	}{
		{"filtered, without the result job", ejectedCI(filtered, build), []string{filterStep, ejectedGateStep}, nil},
		{"filtered, with the result job", ejectedCI(filtered, gated), []string{filterStep}, []string{ejectedGateStep}},
		{"unfiltered, without the result job", ejectedCI(unfiltered, build), []string{ejectedGateStep}, []string{"delete "}},
		{"already moved", ejectedCI(unfiltered, gated), nil, nil},
		{"not YAML", ejectedCI("on: [\n", build), nil, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			plan := planCITriggers([]byte(tc.content), triggerComment(t))
			if plan.updated != "" {
				t.Errorf("an ejected file is changed:\n%s", plan.updated)
			}
			assertByHand(t, plan.byHand, tc.want, tc.absent)
		})
	}
}

// assertByHand checks that byHand holds every want and no absent, and is empty
// when nothing is wanted.
func assertByHand(t *testing.T, byHand string, want, absent []string) {
	t.Helper()
	if len(want) == 0 && byHand != "" {
		t.Errorf("byHand = %q, want none", byHand)
	}
	for _, s := range want {
		if !strings.Contains(byHand, s) {
			t.Errorf("byHand = %q, want %q", byHand, s)
		}
	}
	for _, s := range absent {
		if strings.Contains(byHand, s) {
			t.Errorf("byHand = %q, want no %q", byHand, s)
		}
	}
}

// What gol eject ci writes now needs nothing.
func TestPlanCITriggersAcceptsTheCurrentEject(t *testing.T) {
	root := t.TempDir()
	files, err := NewCIOrchestratorGenerator(NewWizardContext(root)).RenderEject(root)
	if err != nil {
		t.Fatal(err)
	}
	if plan := planCITriggers(files[0].Content, triggerComment(t)); plan != (ciTriggerPlan{}) {
		t.Errorf("plan = %+v, want none", plan)
	}
}

func TestAppendCITriggerChange(t *testing.T) {
	custom := edited(t, "'docs/**'", "'site/**'")
	listed := []SuggestedChange{{Path: CIWorkflowPath}}
	for _, tc := range []struct {
		name, content string
		changes       []SuggestedChange
		wantChanges   int
		wantByHand    bool
	}{
		{name: "no ci.yaml"},
		{name: "generated filter", content: filteredThinCI, wantChanges: 1},
		{name: "customised filter", content: custom, wantByHand: true},
		{name: "ci.yaml already listed", content: custom, changes: listed, wantChanges: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			if tc.content != "" {
				writeRepoFile(t, root, CIWorkflowPath, tc.content)
			}
			var out strings.Builder

			changes, byHand, err := appendCITriggerChange(root, tc.changes, &out)

			if err != nil {
				t.Fatal(err)
			}
			if len(changes) != tc.wantChanges || byHand != tc.wantByHand || (out.Len() > 0) != tc.wantByHand {
				t.Errorf("changes = %d, byHand = %t, out = %q", len(changes), byHand, out.String())
			}
			if tc.content != "" && readRepoFile(t, root, CIWorkflowPath) != tc.content {
				t.Error("ci.yaml was written before the change was accepted")
			}
		})
	}
}

func TestAppendCITriggerChangeReportsAReadError(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, CIWorkflowPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, _, err := appendCITriggerChange(root, nil, nil); err == nil {
		t.Error("a ci.yaml that cannot be read is not reported")
	}
}

func TestUpdateWorkspaceMovesTheCITriggers(t *testing.T) {
	current := currentThin(t)
	custom := edited(t, "'docs/**'", "'site/**'")
	ejected := ejectedCI("on:\n  pull_request:\n    paths-ignore:\n      - 'docs/**'\n", "  b:\n    uses: x\n")
	accept := UpdateWorkspaceOptions{AssumeYes: true}
	for _, tc := range []struct {
		name, content, want string
		opts                UpdateWorkspaceOptions
		applied, byHand     bool
	}{
		{name: "accepted", content: filteredThinCI, want: current, opts: accept, applied: true},
		{name: "not accepted", content: filteredThinCI, want: filteredThinCI},
		{name: "in CI", content: filteredThinCI, want: filteredThinCI, opts: UpdateWorkspaceOptions{IsCI: true}},
		{name: "customised", content: custom, want: custom, opts: accept, byHand: true},
		{name: "ejected", content: ejected, want: ejected, opts: accept, byHand: true},
		{name: "already moved", content: current, want: current, opts: accept},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			writeRepoFile(t, root, CIWorkflowPath, tc.content)
			var out strings.Builder
			tc.opts.Out = &out

			res, err := UpdateWorkspace(root, updateCLIVersion, tc.opts)

			if err != nil {
				t.Fatal(err)
			}
			if got := readRepoFile(t, root, CIWorkflowPath); got != tc.want {
				t.Errorf("ci.yaml:\n%s", changedLines(got, tc.want))
			}
			if got := slices.Contains(res.Review.Applied, CIWorkflowPath); got != tc.applied {
				t.Errorf("applied = %t, want %t", got, tc.applied)
			}
			if res.CIByHand != tc.byHand || strings.Contains(out.String(), "by hand") != tc.byHand {
				t.Errorf("CIByHand = %t, output:\n%s", res.CIByHand, out.String())
			}
		})
	}
}
