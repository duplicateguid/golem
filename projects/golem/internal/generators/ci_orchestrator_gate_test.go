package generators

import (
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

const (
	gateSetVersionJob = "set_version"
	gateResultJob     = "ci_result"
	gateResultCheck   = "CI result"
	gateAlways        = "${{ always() }}"
	gateRunBuild      = "run_build"
	gateRunPublish    = "run_publish"
	permissionActions = "actions"
)

// gatedJobs maps each stage job of the ejected ci.yaml to the plan output that
// starts it and that `CI result` holds it to.
var gatedJobs = map[string]string{
	"build_projects":  gateRunBuild,
	"build_docker":    gateRunBuild,
	"build_helm":      gateRunBuild,
	"publish_helm":    gateRunPublish,
	"publish_release": gateRunPublish,
}

type gatedWorkflow struct {
	On   map[string]map[string]any `yaml:"on"`
	Jobs map[string]struct {
		Name        string            `yaml:"name"`
		If          string            `yaml:"if"`
		Needs       any               `yaml:"needs"`
		Outputs     map[string]string `yaml:"outputs"`
		Permissions map[string]string `yaml:"permissions"`
		Steps       []struct {
			Env map[string]string `yaml:"env"`
		} `yaml:"steps"`
	} `yaml:"jobs"`
}

func parseGatedWorkflow(t *testing.T, content string) gatedWorkflow {
	t.Helper()
	var doc gatedWorkflow
	if err := yaml.Unmarshal([]byte(content), &doc); err != nil {
		t.Fatalf("rendered ci.yaml is not valid YAML: %v\n%s", err, content)
	}
	return doc
}

// A paths filter stops the whole run, so a required check would stay pending.
func TestCITemplatesStartOnEveryChange(t *testing.T) {
	thin, err := RenderThinCIWorkflow()
	if err != nil {
		t.Fatal(err)
	}
	renders := map[string]string{"thin": thin}
	for _, shape := range ciShapeMatrix() {
		renders["ejected/"+shape.name] = renderFatCI(t, shape.context(t))
	}
	for name, content := range renders {
		t.Run(name, func(t *testing.T) {
			on := parseGatedWorkflow(t, content).On
			for _, event := range []string{"push", "pull_request"} {
				filters, ok := on[event]
				if !ok {
					t.Errorf("no %s trigger", event)
				}
				for _, filter := range []string{"paths", "paths-ignore"} {
					if _, found := filters[filter]; found {
						t.Errorf("%s trigger has a %s filter", event, filter)
					}
				}
			}
		})
	}
}

// TestFatCIResultCoversEveryJob pins the wiring of the ejected gate for every
// repo shape: every stage starts from the plan, and the result job needs it and
// judges it.
func TestFatCIResultCoversEveryJob(t *testing.T) {
	for _, shape := range ciShapeMatrix() {
		t.Run(shape.name, func(t *testing.T) {
			doc := parseGatedWorkflow(t, renderFatCI(t, shape.context(t)))
			assertPlanJob(t, doc)
			assertResultJob(t, doc)
			results := resultLines(t, doc)
			needs := normalizeNeeds(doc.Jobs[gateResultJob].Needs)
			stages := 0
			for name := range doc.Jobs {
				if name == gateSetVersionJob || name == gateResultJob {
					continue
				}
				stages++
				assertGatedJob(t, doc, name, needs, results)
			}
			if len(results) != stages {
				t.Errorf("RESULTS judges %d jobs, want %d: %q", len(results), stages, results)
			}
			if len(needs) != stages+1 || !contains(needs, gateSetVersionJob) {
				t.Errorf("%s needs = %v, want %s and every stage", gateResultJob, needs, gateSetVersionJob)
			}
		})
	}
}

func assertPlanJob(t *testing.T, doc gatedWorkflow) {
	t.Helper()
	job := doc.Jobs[gateSetVersionJob]
	for _, output := range []string{gateRunBuild, gateRunPublish} {
		if want := "${{ steps.plan.outputs." + output + " }}"; job.Outputs[output] != want {
			t.Errorf("output %s = %q, want %q", output, job.Outputs[output], want)
		}
	}
	// The classifier asks the API which commits already passed.
	if got := job.Permissions[permissionActions]; got != "read" {
		t.Errorf("%s permissions.actions = %q, want read", gateSetVersionJob, got)
	}
}

func assertResultJob(t *testing.T, doc gatedWorkflow) {
	t.Helper()
	result, ok := doc.Jobs[gateResultJob]
	if !ok {
		t.Fatalf("no %s job", gateResultJob)
	}
	if result.Name != gateResultCheck {
		t.Errorf("name = %q; rulesets require %q", result.Name, gateResultCheck)
	}
	if result.If != gateAlways {
		t.Errorf("if = %q, want %q: a skipped required check counts as passed", result.If, gateAlways)
	}
}

func resultLines(t *testing.T, doc gatedWorkflow) []string {
	t.Helper()
	steps := doc.Jobs[gateResultJob].Steps
	if len(steps) != 1 {
		t.Fatalf("%s has %d steps, want 1", gateResultJob, len(steps))
	}
	return strings.Split(strings.TrimSpace(steps[0].Env["RESULTS"]), "\n")
}

func assertGatedJob(t *testing.T, doc gatedWorkflow, name string, needs, results []string) {
	t.Helper()
	output, ok := gatedJobs[name]
	if !ok {
		t.Errorf("job %q is not covered by these tests", name)
		return
	}
	job := doc.Jobs[name]
	planned := "needs." + gateSetVersionJob + ".outputs." + output
	if want := planned + " == 'true'"; job.If != want {
		t.Errorf("job %q runs if %q, want %q", name, job.If, want)
	}
	if !contains(normalizeNeeds(job.Needs), gateSetVersionJob) {
		t.Errorf("job %q reads the plan without needing %s", name, gateSetVersionJob)
	}
	if !contains(needs, name) {
		t.Errorf("%s does not need %q", gateResultJob, name)
	}
	line := name + " ${{ " + planned + " }} ${{ needs." + name + ".result }}"
	if !slices.Contains(results, line) {
		t.Errorf("RESULTS has no line %q: %q", line, results)
	}
}
