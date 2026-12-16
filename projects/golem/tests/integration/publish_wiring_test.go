//go:build integration && linux

package integration

import (
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// Guards for publishing the images and the golem-common chart to ghcr.io with
// the run's own GITHUB_TOKEN: the caller grants packages: write, each publish
// has a ref guard independent of ci.yaml's gate, the token reaches only the
// step that publishes, and the chart publish is wired under the same gate.

const (
	ciWorkflow          = "ci.yaml"
	publishChartFile    = "publish_chart.yml"
	publishChartJob     = "publish_chart"
	publishRefGuard     = "Refuse to publish from a non-release ref"
	publishChartStep    = "Publish golem-common chart"
	publishChartScript  = "publish-chart.sh"
	publishGateIf       = "needs.gate.outputs.publish == 'true'"
	runToken            = "${{ secrets.GITHUB_TOKEN }}"
	runTokenName        = "GITHUB_TOKEN"
	publishBuildStep    = "Build Docker images (publish)"
	chartOCIRepository  = "oci://ghcr.io/duplicateguid/golem/charts"
	chartDir            = "charts/golem-common"
	permissionsContents = "contents"
	permissionsPackages = "packages"
)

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

// TestPublishPermissionsAreGrantedByTheCaller pins packages: write on both
// sides of each call: a called workflow cannot hold a permission its caller
// did not grant, so either side alone leaves the push unauthenticated.
func TestPublishPermissionsAreGrantedByTheCaller(t *testing.T) {
	requirePublishPermissions(t, ciWorkflow+" build_docker", readCICallerJob(t, "build_docker").Permissions)
	requirePublishPermissions(t, buildDockerWorkflow+" build", readWorkflowJob(t, buildDockerWorkflow, "build").Permissions)
	requirePublishPermissions(t, ciWorkflow+" "+publishChartJob, readCICallerJob(t, publishChartJob).Permissions)
	requirePublishPermissions(t, publishChartFile+" publish", readWorkflowJob(t, publishChartFile, "publish").Permissions)
}

// TestPublishRunTokenReachesOnlyThePublishStep: the token is the run's own
// GITHUB_TOKEN, passed in env (never argv) to the one step that pushes.
func TestPublishRunTokenReachesOnlyThePublishStep(t *testing.T) {
	cases := []struct{ file, job, step, envVar string }{
		{buildDockerWorkflow, "build", runnerPublishStep, "CI_ARTIFACTORY_PAT"},
		{publishChartFile, "publish", publishChartStep, "REGISTRY_TOKEN"},
	}
	for _, tc := range cases {
		where := tc.file + " " + tc.job
		job := readWorkflowJob(t, tc.file, tc.job)
		publish := findJobStep(t, job, "the publish step", stepNamed(tc.step))
		if got := publish.step.Env[tc.envVar]; got != runToken {
			t.Errorf("%s: %q binds %s to %q, want %s", where, tc.step, tc.envVar, got, runToken)
		}
		if strings.Contains(publish.step.Run, runTokenName) {
			t.Errorf("%s: %q names the token in its script, where it reaches argv or logs", where, tc.step)
		}
		for name, value := range job.Env {
			if strings.Contains(value, runTokenName) {
				t.Errorf("%s: job env %s exposes the token to every step", where, name)
			}
		}
		for i, s := range job.Steps {
			if i == publish.index {
				continue
			}
			for name, value := range s.Env {
				if strings.Contains(value, runTokenName) {
					t.Errorf("%s: step %q env %s also receives the token", where, s.label(), name)
				}
			}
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
	if caller.Uses != "./.github/workflows/"+publishChartFile {
		t.Errorf("%s %s: uses %q, want ./.github/workflows/%s", ciWorkflow, publishChartJob, caller.Uses, publishChartFile)
	}
	if normalizeSpace(caller.If) != publishGateIf {
		t.Errorf("%s %s: if %q, want %q", ciWorkflow, publishChartJob, caller.If, publishGateIf)
	}
	if !slices.Contains(releasePluginNeeds(caller.Needs), "gate") {
		t.Errorf("%s %s: needs %v must include gate", ciWorkflow, publishChartJob, caller.Needs)
	}
	if got := readCICallerJob(t, "build_docker").With["publish"]; got != "${{ "+publishGateIf+" }}" {
		t.Errorf("%s build_docker: publish input %q no longer matches the chart gate %q", ciWorkflow, got, publishGateIf)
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
