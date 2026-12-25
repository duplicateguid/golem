//go:build integration && linux

package integration

import (
	"maps"
	"testing"

	"gopkg.in/yaml.v3"

	"udit.ca/golem/internal/generators"
)

// The ci.yaml `gol eject ci` writes carries its own copy of the gate in
// golem-ci.yaml. The classifier has to stay an exact copy, so that the
// behaviour tests of golem-ci.yaml speak for it too; the plan and the verdict
// are run here.

const (
	ejectedPlanJob   = "set_version"
	ejectedResultJob = "ci_result"
)

func ejectedCIJob(t *testing.T, name string) workflowJob {
	t.Helper()
	generator := generators.NewCIOrchestratorGenerator(&generators.WizardContext{
		Projects:   []string{"api"},
		Containers: []string{"runner"},
		Charts:     []string{"my-chart"},
		Mapping:    generators.ArtifactMapping{},
	})
	files, err := generator.RenderEject(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 1 {
		t.Fatalf("RenderEject returned %d files, want 1", len(files))
	}
	var workflow workflowFile
	if err := yaml.Unmarshal(files[0].Content, &workflow); err != nil {
		t.Fatal(err)
	}
	job, ok := workflow.Jobs[name]
	if !ok {
		t.Fatalf("the ejected ci.yaml has no job %q", name)
	}
	return job
}

func TestEjectedCIClassifierIsTheReviewedOne(t *testing.T) {
	got := findJobStep(t, ejectedCIJob(t, ejectedPlanJob), "the classifier", stepWithID(docsOnlyStepID)).step
	want := classifierStep(t)
	if got.Run != want.Run {
		t.Errorf("run: differs from %s:\n%s", golemCIWorkflow, got.Run)
	}
	if !maps.Equal(got.Env, want.Env) {
		t.Errorf("env = %v, want %v", got.Env, want.Env)
	}
	if got.ContinueOnError != want.ContinueOnError {
		t.Errorf("continue-on-error = %v, want %v", got.ContinueOnError, want.ContinueOnError)
	}
}

func TestEjectedCIPlan(t *testing.T) {
	step := findJobStep(t, ejectedCIJob(t, ejectedPlanJob), "the plan", stepWithID(golemCIPlanStep))
	requireUnconditional(t, ejectedPlanJob, step)

	tests := []struct {
		name        string
		docsOnly    string
		defaultPush string
		wantBuild   string
		wantPublish string
	}{
		{name: "pull request", docsOnly: gateFalse, defaultPush: gateFalse, wantBuild: gateTrue, wantPublish: gateFalse},
		{name: "docs-only pull request", docsOnly: gateTrue, defaultPush: gateFalse, wantBuild: gateFalse, wantPublish: gateFalse},
		{name: "push", docsOnly: gateFalse, defaultPush: gateTrue, wantBuild: gateTrue, wantPublish: gateTrue},
		{name: "docs-only push", docsOnly: gateTrue, defaultPush: gateTrue, wantBuild: gateFalse, wantPublish: gateFalse},
		{name: "classifier crashed", defaultPush: gateTrue, wantBuild: gateTrue, wantPublish: gateTrue},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			outputs, log, err := runGateScript(t, step.step, t.TempDir(), map[string]string{
				"DOCS_ONLY": tt.docsOnly, "DEFAULT_BRANCH_PUSH": tt.defaultPush,
			})
			if err != nil {
				t.Fatalf("plan failed: %v\n%s", err, log)
			}
			want := map[string]string{"run_build": tt.wantBuild, "run_publish": tt.wantPublish}
			if !maps.Equal(outputs, want) {
				t.Errorf("outputs = %v, want %v", outputs, want)
			}
		})
	}
}

func TestEjectedCIResult(t *testing.T) {
	step := findJobStep(t, ejectedCIJob(t, ejectedResultJob), "the verdict",
		func(s jobStep) bool { return s.Run != "" })
	requireFailsTheJob(t, ejectedResultJob, step)

	const success = "success"
	tests := []struct {
		name    string
		plan    string
		results string
		wantErr bool
	}{
		{name: "planned jobs succeeded", plan: success, results: "a true success\nb false skipped\n"},
		{name: "everything skipped by the gate", plan: success, results: "a false skipped\nb false skipped\n"},
		{name: "failure", plan: success, results: "a true failure\nb false skipped\n", wantErr: true},
		{name: "failure in the last job", plan: success, results: "a true success\nb true failure\n", wantErr: true},
		{name: "cancelled", plan: success, results: "a true cancelled\n", wantErr: true},
		{name: "planned but skipped", plan: success, results: "a true skipped\n", wantErr: true},
		{name: "unplanned but failed", plan: success, results: "a false failure\n", wantErr: true},
		{name: "plan missing", plan: success, results: "a  skipped\n", wantErr: true},
		{name: "plan job failed", plan: "failure", results: "a  skipped\n", wantErr: true},
		{name: "plan job cancelled", plan: "cancelled", results: "a  skipped\n", wantErr: true},
		{name: "plan job skipped", plan: "skipped", results: "a false skipped\n", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, log, err := runGateScript(t, step.step, t.TempDir(),
				map[string]string{"SET_VERSION_RESULT": tt.plan, "RESULTS": tt.results})
			if (err != nil) != tt.wantErr {
				t.Fatalf("error = %v, want error %v\n%s", err, tt.wantErr, log)
			}
		})
	}
}
