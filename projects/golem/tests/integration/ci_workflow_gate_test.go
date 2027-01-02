//go:build integration && linux

package integration

import (
	"maps"
	"slices"
	"strings"
	"testing"
)

// ci.yaml, this repository's own pipeline, is gated like golem-ci.yaml: its gate
// job plans the jobs and `CI result`, the check to require, holds the run to the
// plan.

const (
	ciGateJob               = "gate"
	ciAssertGAShapeJob      = "assert_main_pr_is_ga_shaped"
	ciBuildGolemJob         = "build_golem"
	ciIntegrationTestsJob   = "integration_tests"
	ciBuildPluginManagerJob = "build_plugin_manager"
	ciPublishReleaseJob     = "publish_release"
	ciPruneVersionsJob      = "prune_versions"
	ciStatsJob              = "stats"
	ciDocsLinkCheckJob      = "docs_link_check"

	ciMainPullRequestIf = "github.event_name == 'pull_request' && github.base_ref == 'main'"
)

// ciPlannedJobs are the jobs the plan step of ci.yaml decides on.
var ciPlannedJobs = []string{
	ciAssertGAShapeJob, ciBuildGolemJob, ciIntegrationTestsJob, ciBuildPluginManagerJob, buildDockerJob,
	validateDockerJob, publishChartJob, ciPublishReleaseJob, ciPruneVersionsJob, ciStatsJob, ciDocsLinkCheckJob,
}

func TestCIWorkflowPlan(t *testing.T) {
	step := findJobStep(t, readWorkflowJob(t, ciWorkflow, ciGateJob), "the plan", stepWithID(golemCIPlanStep))
	requireUnconditional(t, ciWorkflow, step)

	mainPullRequest := map[string]string{"LINK_CHECK": gateTrue, "MAIN_PULL_REQUEST": gateTrue}
	otherPullRequest := map[string]string{"LINK_CHECK": gateTrue}
	manual := map[string]string{"LINK_CHECK": gateTrue}
	publish := map[string]string{"PUBLISH": gateTrue}
	docsOnly := map[string]string{"DOCS_ONLY": gateTrue}
	build := []string{ciBuildGolemJob, ciIntegrationTestsJob, ciBuildPluginManagerJob}
	validate := slices.Concat(build, []string{validateDockerJob})
	checked := slices.Concat(validate, []string{ciDocsLinkCheckJob})
	published := slices.Concat(build, []string{buildDockerJob, publishChartJob, ciPublishReleaseJob, ciPruneVersionsJob, ciStatsJob})

	tests := []struct {
		name    string
		env     []map[string]string
		want    []string
		wantErr bool
	}{
		{name: "pull request into main", env: []map[string]string{mainPullRequest},
			want: slices.Concat(checked, []string{ciAssertGAShapeJob})},
		{name: "docs-only pull request", env: []map[string]string{mainPullRequest, docsOnly},
			want: []string{ciAssertGAShapeJob, ciDocsLinkCheckJob}},
		{name: "pull request into another branch", env: []map[string]string{otherPullRequest}, want: checked},
		{name: "push to main", env: []map[string]string{publish}, want: published},
		{name: "docs-only push to main", env: []map[string]string{publish, docsOnly}},
		{name: "manual run off main", env: []map[string]string{manual}, want: checked},
		{name: "manual run on main", env: []map[string]string{manual, publish},
			want: slices.Concat(published, []string{ciDocsLinkCheckJob})},
		{name: "classifier crashed", env: []map[string]string{otherPullRequest, {"DOCS_ONLY": ""}}, want: checked},
		{name: "publish gate missing", env: []map[string]string{{"PUBLISH": ""}}, wantErr: true},
		{name: "event missing", env: []map[string]string{{"LINK_CHECK": ""}}, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := map[string]string{
				"DOCS_ONLY": gateFalse, "PUBLISH": gateFalse,
				"LINK_CHECK": gateFalse, "MAIN_PULL_REQUEST": gateFalse,
			}
			for _, extra := range tt.env {
				maps.Copy(env, extra)
			}
			outputs, log, err := runGateScript(t, step.step, t.TempDir(), env)
			if (err != nil) != tt.wantErr {
				t.Fatalf("error = %v, want error %v\n%s", err, tt.wantErr, log)
			}
			if !tt.wantErr {
				requirePlan(t, outputs, ciPlannedJobs, tt.want)
			}
		})
	}
}

// TestCIWorkflowJobsFollowThePlan pins each job's condition to what the plan
// says about it. A job with no plan output of its own in `if` has to be reached
// through needs from build_golem, or a docs-only change would not skip it and
// `CI result` would fail.
func TestCIWorkflowJobsFollowThePlan(t *testing.T) {
	named := func(job string) string { return plannedOutput(ciGateJob, job) + " == 'true'" }
	conditions := map[string]string{
		ciAssertGAShapeJob:      ciMainPullRequestIf,
		ciBuildGolemJob:         named(ciBuildGolemJob),
		ciIntegrationTestsJob:   "",
		ciBuildPluginManagerJob: "",
		buildDockerJob:          publishGateIf,
		validateDockerJob:       strings.Replace(publishGateIf, "==", "!=", 1),
		publishChartJob:         publishGateIf,
		ciPublishReleaseJob:     publishGateIf,
		ciPruneVersionsJob:      publishGateIf,
		ciStatsJob:              "${{ !cancelled() && " + named(ciStatsJob) + " }}",
		ciDocsLinkCheckJob:      named(ciDocsLinkCheckJob),
	}
	jobs := readGatedJobs(t, ciWorkflow)
	for _, name := range ciPlannedJobs {
		t.Run(name, func(t *testing.T) {
			if got := normalizeSpace(jobs[name].If); got != conditions[name] {
				t.Errorf("if = %q, want %q", got, conditions[name])
			}
			selfPlanned := name == ciAssertGAShapeJob || strings.Contains(jobs[name].If, named(name))
			if !selfPlanned && !waitsFor(jobs, name, ciBuildGolemJob) {
				t.Errorf("a docs-only change does not skip %s: it does not need %s", name, ciBuildGolemJob)
			}
		})
	}
}

// waitsFor reports whether job needs wanted, directly or through another job.
func waitsFor(jobs map[string]gatedJob, job, wanted string) bool {
	for _, need := range releasePluginNeeds(jobs[job].Needs) {
		if need == wanted || waitsFor(jobs, need, wanted) {
			return true
		}
	}
	return false
}

func TestWaitsFor(t *testing.T) {
	jobs := map[string]gatedJob{"b": {Needs: "a"}, "c": {Needs: []any{"x", "b"}}, "d": {}}
	tests := []struct {
		job  string
		want bool
	}{{job: "b", want: true}, {job: "c", want: true}, {job: "d"}, {job: "a"}}
	for _, tt := range tests {
		t.Run(tt.job, func(t *testing.T) {
			if got := waitsFor(jobs, tt.job, "a"); got != tt.want {
				t.Errorf("waitsFor(%s, a) = %t, want %t", tt.job, got, tt.want)
			}
		})
	}
}

// TestCIWorkflowGate pins what the classifier and the plan are given: the full
// history, the permission to ask for earlier runs, and the event.
func TestCIWorkflowGate(t *testing.T) {
	job := readWorkflowJob(t, ciWorkflow, ciGateJob)
	wantPermissions := map[string]string{permissionsContents: "read", "actions": "read"}
	if !maps.Equal(job.Permissions, wantPermissions) {
		t.Errorf("gate permissions = %v, want exactly %v", job.Permissions, wantPermissions)
	}

	checkout := findJobStep(t, job, "the checkout", stepUses("actions/checkout@"))
	requireUnconditional(t, ciWorkflow, checkout)
	wantWith := map[string]string{"persist-credentials": gateFalse, "fetch-depth": "0", "filter": "blob:none"}
	if !maps.Equal(checkout.step.With, wantWith) {
		t.Errorf("checkout with %v, want %v", checkout.step.With, wantWith)
	}
	classifier := classifierOf(t, ciWorkflow, ciGateJob)
	if checkout.index > classifier.index {
		t.Error("the classifier runs before the checkout")
	}

	plan := findJobStep(t, job, "the plan", stepWithID(golemCIPlanStep))
	if plan.step.Shell != gateShell {
		t.Errorf("the plan step's shell is %q, want %s", plan.step.Shell, gateShell)
	}
	wantEnv := map[string]string{
		"DOCS_ONLY": "${{ steps." + docsOnlyStepID + ".outputs.docs_only }}",
		"PUBLISH":   "${{ steps.g.outputs.publish }}",
		"LINK_CHECK": "${{ github.event_name == 'pull_request' || " +
			"github.event_name == 'workflow_dispatch' }}",
		"MAIN_PULL_REQUEST": "${{ " + ciMainPullRequestIf + " }}",
	}
	if !maps.Equal(plan.step.Env, wantEnv) {
		t.Errorf("plan env = %v, want %v", plan.step.Env, wantEnv)
	}
}
