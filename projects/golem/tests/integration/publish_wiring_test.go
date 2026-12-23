//go:build integration && linux

package integration

import (
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// Guards for publishing the images and the golem-common chart to ghcr.io with
// the run's own GITHUB_TOKEN: only the publishing callers grant packages:
// write, each publish has a ref guard independent of ci.yaml's gate, the token
// is handed only to the steps listed here, and the chart publish is wired under
// the same gate.

const (
	ciWorkflow          = "ci.yaml"
	publishChartFile    = "publish_chart.yml"
	publishChartJob     = "publish_chart"
	publishRefGuard     = "Refuse to publish from a non-release ref"
	publishChartStep    = "Publish golem-common chart"
	publishChartScript  = "publish-chart.sh"
	publishGateIf       = "needs.gate.outputs.publish == 'true'"
	runToken            = "${{ secrets.GITHUB_TOKEN }}"
	buildDockerJob      = "build_docker"
	validateDockerJob   = "validate_docker"
	publishBuildStep    = "Build Docker images (publish)"
	chartOCIRepository  = "oci://ghcr.io/duplicateguid/golem/charts"
	chartDir            = "helm-charts/golem-common"
	permissionsContents = "contents"
	permissionsPackages = "packages"
)

// runTokenExpression matches both spellings of the run's own token.
var runTokenExpression = regexp.MustCompile(`secrets\.GITHUB_TOKEN|github\.token`)

// publishPermissions is what every image or chart publishing job, and its
// caller, must grant: write to packages, and contents no wider than read.
var publishPermissions = map[string]string{permissionsContents: "read", permissionsPackages: "write"}

type ciCallerJob struct {
	If          string            `yaml:"if"`
	Needs       any               `yaml:"needs"`
	Uses        string            `yaml:"uses"`
	With        map[string]string `yaml:"with"`
	Permissions map[string]string `yaml:"permissions"`
}

func readCICallerJob(t *testing.T, name string) ciCallerJob {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(repoRootForGuards(t), ".github", "workflows", ciWorkflow))
	if err != nil {
		t.Fatal(err)
	}
	var ci struct {
		Jobs map[string]ciCallerJob `yaml:"jobs"`
	}
	if err := yaml.Unmarshal(raw, &ci); err != nil {
		t.Fatalf("parsing %s: %v", ciWorkflow, err)
	}
	job, ok := ci.Jobs[name]
	if !ok {
		t.Fatalf("missing job %q in %s", name, ciWorkflow)
	}
	return job
}

func requirePublishPermissions(t *testing.T, where string, got map[string]string) {
	t.Helper()
	if !maps.Equal(got, publishPermissions) {
		t.Errorf("%s: permissions %v, want exactly %v", where, got, publishPermissions)
	}
}

// TestPublishPermissionsAreGrantedByTheCaller pins packages: write on the
// publishing callers: a called workflow cannot hold a permission its caller did
// not grant. build_docker.yml declares none of its own, so it inherits from
// whichever caller ran it.
func TestPublishPermissionsAreGrantedByTheCaller(t *testing.T) {
	requirePublishPermissions(t, ciWorkflow+" "+buildDockerJob, readCICallerJob(t, buildDockerJob).Permissions)
	requirePublishPermissions(t, ciWorkflow+" "+publishChartJob, readCICallerJob(t, publishChartJob).Permissions)
	requirePublishPermissions(t, publishChartFile+" publish", readWorkflowJob(t, publishChartFile, "publish").Permissions)
	if got := readWorkflowJob(t, buildDockerWorkflow, "build").Permissions; got != nil {
		t.Errorf("%s build: declares permissions %v; it must inherit the caller's, or the read-only caller is rejected",
			buildDockerWorkflow, got)
	}
}

// TestOnlyThePublishingDockerCallerCanWritePackages: a pull request's own code
// runs in build_docker.yml and can read its job's token, so only the caller
// behind the publish gate may grant a write. Exactly one of the two callers
// runs, after the same jobs.
func TestOnlyThePublishingDockerCallerCanWritePackages(t *testing.T) {
	publish := readCICallerJob(t, buildDockerJob)
	validate := readCICallerJob(t, validateDockerJob)
	uses := "$/.github/workflows/" + buildDockerWorkflow
	for name, job := range map[string]ciCallerJob{buildDockerJob: publish, validateDockerJob: validate} {
		if job.Uses != uses {
			t.Errorf("%s %s: uses %q, want %q", ciWorkflow, name, job.Uses, uses)
		}
	}
	if got := normalizeSpace(publish.If); got != publishGateIf {
		t.Errorf("%s %s: if %q, want %q", ciWorkflow, buildDockerJob, got, publishGateIf)
	}
	if got, want := normalizeSpace(validate.If), strings.Replace(publishGateIf, "==", "!=", 1); got != want {
		t.Errorf("%s %s: if %q, want %q", ciWorkflow, validateDockerJob, got, want)
	}
	if got := validate.With["publish"]; got != "false" {
		t.Errorf("%s %s: publish input %q, want false", ciWorkflow, validateDockerJob, got)
	}
	readOnly := map[string]string{permissionsContents: "read"}
	if !maps.Equal(validate.Permissions, readOnly) {
		t.Errorf("%s %s: permissions %v, want exactly %v", ciWorkflow, validateDockerJob, validate.Permissions, readOnly)
	}
	if p, v := releasePluginNeeds(publish.Needs), releasePluginNeeds(validate.Needs); !slices.Equal(p, v) {
		t.Errorf("%s: %s needs %v but %s needs %v", ciWorkflow, buildDockerJob, p, validateDockerJob, v)
	}
	for _, dependent := range []string{publishChartJob, "publish_release"} {
		needs := releasePluginNeeds(readCICallerJob(t, dependent).Needs)
		if !slices.Contains(needs, buildDockerJob) || slices.Contains(needs, validateDockerJob) {
			t.Errorf("%s %s: needs %v must include %s and not %s, which is skipped when publishing",
				ciWorkflow, dependent, needs, buildDockerJob, validateDockerJob)
		}
	}
}

// runTokenUse is one place a job hands a step the run's token.
type runTokenUse struct{ step, field string }

// jobRunTokenUses lists every env, with and run field of the job that names
// the run's token. Job and workflow env reach every step and are reported
// under an empty step name.
func jobRunTokenUses(workflow workflowFile, job workflowJob) map[runTokenUse]string {
	uses := map[runTokenUse]string{}
	record := func(step, prefix string, values map[string]string) {
		for name, value := range values {
			if runTokenExpression.MatchString(value) {
				uses[runTokenUse{step, prefix + name}] = value
			}
		}
	}
	record("", "workflow env.", workflow.Env)
	record("", "job env.", job.Env)
	for _, s := range job.Steps {
		record(s.label(), "env.", s.Env)
		record(s.label(), "with.", s.With)
		record(s.label(), "", map[string]string{"run": s.Run})
	}
	return uses
}

// TestPublishRunTokenIsHandedOnlyToListedSteps: the token is passed to the step
// that pushes in env (never argv), and otherwise only to the steps listed here,
// which need it to download releases.
func TestPublishRunTokenIsHandedOnlyToListedSteps(t *testing.T) {
	cases := []struct {
		file, job string
		want      map[runTokenUse]string
	}{
		{buildDockerWorkflow, "build", map[runTokenUse]string{
			{runnerPublishStep, "env.CI_ARTIFACTORY_PAT"}: runToken,
			{"Install Task", "with.repo-token"}:           runToken,
			{"Setup golem", "with.github-token"}:          "${{ secrets.GOLEM_TOKEN || github.token }}",
		}},
		{publishChartFile, "publish", map[runTokenUse]string{
			{publishChartStep, "env.REGISTRY_TOKEN"}: runToken,
		}},
	}
	for _, tc := range cases {
		got := jobRunTokenUses(readWorkflowFile(t, tc.file), readWorkflowJob(t, tc.file, tc.job))
		if !maps.Equal(got, tc.want) {
			t.Errorf("%s %s: the run token is handed to %v, want exactly %v", tc.file, tc.job, got, tc.want)
		}
	}
	raw, err := os.ReadFile(filepath.Join(repoRootForGuards(t), ".github", "workflows", buildDockerWorkflow))
	if err != nil {
		t.Fatal(err)
	}
	for _, stale := range []string{"REGISTRY_PAT", "REGISTRY_USR"} {
		if strings.Contains(string(raw), stale) {
			t.Errorf("%s still reads %s; images publish with the run's GITHUB_TOKEN", buildDockerWorkflow, stale)
		}
	}
}

func TestJobRunTokenUses(t *testing.T) {
	job := workflowJob{
		Env: map[string]string{"A": runToken, "B": "${{ github.actor }}"},
		Steps: []jobStep{
			{Name: "s", With: map[string]string{"token": "${{ github.token }}"}},
			{Name: "r", Run: "echo ${{ secrets.GITHUB_TOKEN }}"},
		},
	}
	want := map[runTokenUse]string{
		{"", "job env.A"}:   runToken,
		{"s", "with.token"}: "${{ github.token }}",
		{"r", "run"}:        "echo ${{ secrets.GITHUB_TOKEN }}",
	}
	if got := jobRunTokenUses(workflowFile{}, job); !maps.Equal(got, want) {
		t.Fatalf("jobRunTokenUses() = %v, want %v", got, want)
	}
}

// TestChartPublishIsSerialised: two runs on main must not both find the
// version absent and push it, and a queued publish must not cancel a running one.
func TestChartPublishIsSerialised(t *testing.T) {
	var doc struct {
		Jobs map[string]struct {
			Concurrency map[string]any `yaml:"concurrency"`
		} `yaml:"jobs"`
	}
	raw := readFile(t, filepath.Join(repoRootForGuards(t), ".github", "workflows", publishChartFile))
	if err := yaml.Unmarshal([]byte(raw), &doc); err != nil {
		t.Fatalf("parsing %s: %v", publishChartFile, err)
	}
	want := map[string]any{"group": "publish-chart", "cancel-in-progress": false}
	if got := doc.Jobs["publish"].Concurrency; !maps.Equal(got, want) {
		t.Errorf("%s publish: concurrency %v, want exactly %v", publishChartFile, got, want)
	}
}

// TestPublishRefGuards runs each publish's own ref guard, which must agree
// with ci.yaml's gate independently of it.
func TestPublishRefGuards(t *testing.T) {
	docker := readWorkflowJob(t, buildDockerWorkflow, "build")
	dockerGuard := findJobStep(t, docker, "the image ref guard", stepNamed(publishRefGuard))
	for _, name := range []string{publishBuildStep, runnerPublishStep} {
		publish := findJobStep(t, docker, "an image publish step", stepNamed(name))
		requireBefore(t, buildDockerWorkflow, dockerGuard, publish)
		if publish.step.If != dockerGuard.step.If {
			t.Errorf("%s: guard runs `if: %s` but %q runs `if: %s`; the guard must run whenever it does",
				buildDockerWorkflow, dockerGuard.step.If, name, publish.step.If)
		}
	}
	chart := readWorkflowJob(t, publishChartFile, "publish")
	chartGuard := findJobStep(t, chart, "the chart ref guard", stepNamed(publishRefGuard))
	requireUnconditional(t, publishChartFile, chartGuard)
	requireBefore(t, publishChartFile, chartGuard, findJobStep(t, chart, "the chart publish", stepNamed(publishChartStep)))

	for _, file := range []string{buildDockerWorkflow, publishChartFile} {
		job := docker
		if file == publishChartFile {
			job = chart
		}
		guard := findJobStep(t, job, "the ref guard", stepNamed(publishRefGuard)).step
		if guard.Shell != releaseStepShell || guard.continuesOnError() {
			t.Fatalf("%s: ref guard must declare shell: bash and fail the job", file)
		}
		if guard.Env["PUBLISH_REF"] != "${{ github.ref }}" {
			t.Fatalf("%s: ref guard binds PUBLISH_REF to %q, want ${{ github.ref }}", file, guard.Env["PUBLISH_REF"])
		}
		runRefGuardCases(t, file, guard.Run)
	}
}

func runRefGuardCases(t *testing.T, file, script string) {
	t.Helper()
	for ref, pass := range map[string]bool{
		"refs/heads/main": true, "refs/heads/master": false, "refs/heads/feature/main": false,
		"refs/pull/1/merge": false, "refs/tags/v1": false, "": false,
	} {
		cmd := exec.Command("bash", "-c", script)
		cmd.Dir = t.TempDir()
		cmd.Env = append(os.Environ(), "PUBLISH_REF="+ref)
		out, err := cmd.CombinedOutput()
		if (err == nil) != pass {
			t.Errorf("%s ref %q: success = %t, want %t\n%s", file, ref, err == nil, pass, out)
		}
	}
}

// TestChartPublishWiring pins the chart publish: under the image publish's
// gate, helm from the toolchain manifest, and the script pointed at the chart
// and the OCI repository the rule message and READMEs name.
func TestChartPublishWiring(t *testing.T) {
	caller := readCICallerJob(t, publishChartJob)
	if caller.Uses != "$/.github/workflows/"+publishChartFile {
		t.Errorf("%s %s: uses %q, want $/.github/workflows/%s", ciWorkflow, publishChartJob, caller.Uses, publishChartFile)
	}
	if normalizeSpace(caller.If) != publishGateIf {
		t.Errorf("%s %s: if %q, want %q", ciWorkflow, publishChartJob, caller.If, publishGateIf)
	}
	if !slices.Contains(releasePluginNeeds(caller.Needs), "gate") {
		t.Errorf("%s %s: needs %v must include gate", ciWorkflow, publishChartJob, caller.Needs)
	}
	if got := readCICallerJob(t, buildDockerJob).With["publish"]; got != "${{ "+publishGateIf+" }}" {
		t.Errorf("%s %s: publish input %q no longer matches the chart gate %q", ciWorkflow, buildDockerJob, got, publishGateIf)
	}

	job := readWorkflowJob(t, publishChartFile, "publish")
	helm := findJobStep(t, job, "the helm provisioning", stepNamed("Provision helm from the toolchain manifest"))
	publish := findJobStep(t, job, "the chart publish", stepNamed(publishChartStep))
	requireBefore(t, publishChartFile, helm, publish)
	requireUnconditional(t, publishChartFile, publish)
	want := ".github/scripts/" + publishChartScript + " " + chartDir + " " + chartOCIRepository
	if cmds := publish.step.commands(); len(cmds) != 1 || cmds[0] != want {
		t.Errorf("%s: %q runs %q, want %q", publishChartFile, publishChartStep, cmds, want)
	}
}
