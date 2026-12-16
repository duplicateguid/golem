//go:build integration && linux

package integration

import (
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// a job gated on `if: always()` in a workflow with a
// `cancel-in-progress` concurrency group keeps running after its run is
// cancelled, and waits for a runner like any other job. The cancelled run
// therefore never completes; it keeps holding the group, and every later push
// to the same pull request sits in `pending` with zero jobs behind it. Only a
// new PR number — a new group — escapes.
//
// The guard is structural and covers every workflow in the repository, not a
// list: the wedge came back in ci.yaml's sonar_gate_guard after the first fix
// named only the two ruleset workflows. No job that can be cancelled may use
// always(); a job that must still report after a needed job fails uses
// !cancelled(), which is false once the run is cancelled.

// usesAlways matches the always() status function in a job condition, in
// either bare or ${{ }} form.
var usesAlways = regexp.MustCompile(`\balways\(\)`)

// cancellableWorkflow is the subset of a workflow that decides whether its
// jobs can be cancelled by a newer run. Concurrency is decoded loosely: it may
// be a bare group string or a mapping, and cancel-in-progress may be an
// expression such as ci.yaml's `${{ github.event_name == 'pull_request' }}`.
type cancellableWorkflow struct {
	On          any `yaml:"on"`
	Concurrency any `yaml:"concurrency"`
	Jobs        map[string]struct {
		If          string `yaml:"if"`
		Concurrency any    `yaml:"concurrency"`
	} `yaml:"jobs"`
}

// cancelsInProgress reports whether a concurrency value can cancel a run in
// progress. An expression counts: it is true for some event, and the wedge
// needs only one.
func cancelsInProgress(concurrency any) bool {
	m, ok := concurrency.(map[string]any)
	if !ok {
		return false
	}
	switch v := m["cancel-in-progress"].(type) {
	case bool:
		return v
	case string:
		return strings.TrimSpace(v) != ""
	default:
		return false
	}
}

// isReusable reports whether the workflow can be called by another. A called
// workflow is cancelled with its caller, so its jobs are cancellable whatever
// its own concurrency says.
func isReusable(on any) bool {
	switch v := on.(type) {
	case string:
		return v == "workflow_call"
	case []any:
		for _, e := range v {
			if e == "workflow_call" {
				return true
			}
		}
	case map[string]any:
		_, ok := v["workflow_call"]
		return ok
	}
	return false
}

// alwaysJobsThatCanBeCancelled returns the jobs of doc that use always() while
// some newer run can cancel them.
func alwaysJobsThatCanBeCancelled(doc cancellableWorkflow) []string {
	workflowCancellable := isReusable(doc.On) || cancelsInProgress(doc.Concurrency)
	var offenders []string
	for name, job := range doc.Jobs {
		if !usesAlways.MatchString(job.If) {
			continue
		}
		if workflowCancellable || cancelsInProgress(job.Concurrency) {
			offenders = append(offenders, name)
		}
	}
	return offenders
}

func parseCancellableWorkflow(t *testing.T, path string) cancellableWorkflow {
	t.Helper()
	var doc cancellableWorkflow
	if err := yaml.Unmarshal([]byte(readFile(t, path)), &doc); err != nil {
		t.Fatalf("parsing %s: %v", path, err)
	}
	return doc
}

func TestNoCancellableJobUsesAlways(t *testing.T) {
	cancellable := map[string]bool{}
	for _, path := range workflowFiles(t) {
		name := filepath.Base(path)
		doc := parseCancellableWorkflow(t, path)
		cancellable[name] = isReusable(doc.On) || cancelsInProgress(doc.Concurrency)
		for _, job := range alwaysJobsThatCanBeCancelled(doc) {
			t.Errorf("%s: job %q uses always() (%q) where a newer run can cancel it; use !cancelled() so a "+
				"cancelled run releases its concurrency group", name, job, strings.TrimSpace(doc.Jobs[job].If))
		}
	}

	// Sentinels: the sweep must see these as cancellable, or a clean verdict
	// could mean the classifier stopped recognising the shapes they use.
	for _, name := range []string{"ci.yaml", "reusable-static-checks.yml", "reusable-security-scanning.yml", "build_docker.yml"} {
		if !cancellable[name] {
			t.Errorf("%s is not classified as cancellable; revisit this guard's premise or its classifier", name)
		}
	}
}

// TestCancellableClassifier is the positive control for the sweep above, which
// reports "clean" both when no job offends and when the classifier has stopped
// recognising a cancellable workflow.
func TestCancellableClassifier(t *testing.T) {
	cases := []struct {
		name string
		yaml string
		want []string
	}{
		{name: "cancel-in-progress true", want: []string{"j"},
			yaml: "on: push\nconcurrency:\n  group: g\n  cancel-in-progress: true\njobs:\n  j:\n    if: always()\n"},
		{name: "cancel-in-progress expression", want: []string{"j"},
			yaml: "on: push\nconcurrency:\n  group: g\n  cancel-in-progress: ${{ github.event_name == 'pull_request' }}\njobs:\n  j:\n    if: >-\n      always() &&\n      github.ref != ''\n"},
		{name: "wrapped always", want: []string{"j"},
			yaml: "on: push\nconcurrency:\n  group: g\n  cancel-in-progress: true\njobs:\n  j:\n    if: ${{ always() }}\n"},
		{name: "reusable workflow", want: []string{"j"},
			yaml: "on:\n  workflow_call:\njobs:\n  j:\n    if: always()\n"},
		{name: "reusable in an event list", want: []string{"j"},
			yaml: "on: [push, workflow_call]\njobs:\n  j:\n    if: always()\n"},
		{name: "job-level cancel-in-progress", want: []string{"j"},
			yaml: "on: push\njobs:\n  j:\n    if: always()\n    concurrency:\n      group: g\n      cancel-in-progress: true\n"},
		{name: "not cancelled", yaml: "on: push\njobs:\n  j:\n    if: always()\n"},
		{name: "cancel-in-progress false", yaml: "on: push\nconcurrency:\n  group: g\n  cancel-in-progress: false\njobs:\n  j:\n    if: always()\n"},
		{name: "group only", yaml: "on: push\nconcurrency: g\njobs:\n  j:\n    if: always()\n"},
		{name: "not cancelled() is fine", yaml: "on:\n  workflow_call:\njobs:\n  j:\n    if: ${{ !cancelled() }}\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var doc cancellableWorkflow
			if err := yaml.Unmarshal([]byte(tc.yaml), &doc); err != nil {
				t.Fatal(err)
			}
			got := alwaysJobsThatCanBeCancelled(doc)
			if strings.Join(got, ",") != strings.Join(tc.want, ",") {
				t.Fatalf("offenders = %q, want %q", got, tc.want)
			}
		})
	}
}

// The two ruleset workflows are resolved from master by an org ruleset (static
// checks) or run natively on every Golem PR (security scanning), so a
// regression there wedges pull requests across the org rather than failing a
// build. Their summary jobs must still report after a needed job fails, so
// they keep an explicit status function.
func TestRulesetWorkflowsDoNotHoldTheirConcurrencyGroupWhenCancelled(t *testing.T) {
	tests := []struct {
		workflow string
		job      string
	}{
		{workflow: "reusable-security-scanning.yml", job: "summary"},
		{workflow: "reusable-static-checks.yml", job: "summary"},
	}

	for _, tt := range tests {
		t.Run(tt.workflow, func(t *testing.T) {
			doc := parseCancellableWorkflow(t, filepath.Join(repoRootForGuards(t), ".github", "workflows", tt.workflow))
			if !cancelsInProgress(doc.Concurrency) {
				t.Fatalf("%s no longer sets cancel-in-progress; revisit this guard's premise", tt.workflow)
			}
			job, ok := doc.Jobs[tt.job]
			if !ok {
				t.Fatalf("%s has no %q job", tt.workflow, tt.job)
			}
			if !strings.Contains(job.If, "!cancelled()") {
				t.Errorf("%s: job %q condition is %q, want !cancelled() so it still reports when a needed job fails", tt.workflow, tt.job, strings.TrimSpace(job.If))
			}
		})
	}
}

// ci.yaml's sonar_gate_guard exists to report when sonar was skipped, so it
// needs a status function; it must be !cancelled(), for the reason above.
func TestSonarGateGuardReportsWithoutWedging(t *testing.T) {
	doc := parseCancellableWorkflow(t, filepath.Join(repoRootForGuards(t), ".github", "workflows", "ci.yaml"))
	job, ok := doc.Jobs["sonar_gate_guard"]
	if !ok {
		t.Fatal("ci.yaml has no sonar_gate_guard job")
	}
	if !strings.Contains(job.If, "!cancelled()") {
		t.Errorf("sonar_gate_guard condition is %q, want !cancelled() so it runs when sonar is skipped", strings.TrimSpace(job.If))
	}
}
