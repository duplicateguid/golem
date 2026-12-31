//go:build integration && linux

package integration

import (
	"path"
	"strings"
	"testing"
)

// The in-repo build jobs run on ubuntu-latest, not the golem-runner image, so a
// required tool is on PATH only once a step of the job installs it. Core's
// preflight hard-fails a gated command in CI when its tool is missing
// ("required tools missing: task"), so every gated command must come after the
// step that installs its tool. These guards pin that order.

const (
	installTaskStep = "Install Task"
	installSyftStep = "Install Syft"
	golBinary       = "gol"
)

// requiredInstallSteps returns the install steps a command needs before it
// runs, following core's operation map (cmd/preflight_operations.go): `build`
// and `publish` need task, `build sbom` needs syft, `task` is task itself.
func requiredInstallSteps(cmd string) []string {
	fields := strings.Fields(cmd)
	if len(fields) == 0 {
		return nil
	}
	if fields[0] == "task" {
		return []string{installTaskStep}
	}
	if path.Base(fields[0]) != golBinary || len(fields) < 2 {
		return nil
	}
	switch fields[1] {
	case "publish", "test", "deploy":
		return []string{installTaskStep}
	case "build":
		return buildInstallSteps(fields[2:])
	default:
		return nil
	}
}

func buildInstallSteps(rest []string) []string {
	if len(rest) == 0 {
		return []string{installTaskStep}
	}
	switch rest[0] {
	case "sbom":
		return []string{installSyftStep}
	case "plugin-descriptor":
		return nil
	default:
		return []string{installTaskStep}
	}
}

func TestRequiredInstallSteps(t *testing.T) {
	cases := []struct {
		cmd  string
		want []string
	}{
		{`gol build go golem --binary-name gol`, []string{installTaskStep}},
		{`gol build projects "golem-$PLUGIN_NAME"`, []string{installTaskStep}},
		{`gol build`, []string{installTaskStep}},
		{`./artifacts/projects/golem/gol build sbom --repo`, []string{installSyftStep}},
		{`gol publish images --registry x`, []string{installTaskStep}},
		{`task build-cli-cover GO_BUILD_PULL=missing`, []string{installTaskStep}},
		{`gol build plugin-descriptor`, nil},
		{`gol plugin install semver`, nil},
		{`gol version`, nil},
		{`gol`, nil},
		{`echo gol build`, nil},
		{``, nil},
	}
	for _, tc := range cases {
		got := requiredInstallSteps(tc.cmd)
		if strings.Join(got, ",") != strings.Join(tc.want, ",") {
			t.Errorf("requiredInstallSteps(%q) = %v, want %v", tc.cmd, got, tc.want)
		}
	}
}

// TestGatedCommandsRunAfterTheirToolIsInstalled is the guard for the CI
// failure where build_golem.yml installed task after `gol build go` had
// already failed preflight for want of it.
func TestGatedCommandsRunAfterTheirToolIsInstalled(t *testing.T) {
	jobs := []struct{ file, job string }{
		{"build_golem.yml", "build"},
		{"build_plugin.yaml", "build"},
		{"build_docker.yml", "build"},
	}
	for _, j := range jobs {
		t.Run(j.file, func(t *testing.T) {
			job := readWorkflowJob(t, j.file, j.job)
			checked := requireToolsInstalledFirst(t, j.file, job)
			if checked == 0 {
				t.Fatalf("%s: no gated command found; the guard would check nothing", j.file)
			}
		})
	}
}

// e2eSuiteGatedSteps names the steps whose `go test` drives `gol build
// python|pnpm` through GOLEM_BIN with CI=true: preflight gates those on task
// although no `gol` appears in the step's script.
var e2eSuiteGatedSteps = []struct{ file, job, step string }{
	{integrationWorkflow, "python_e2e", "Run python e2e suite against the real image"},
	{integrationWorkflow, "pnpm_e2e", "Run pnpm e2e suite against the real image"},
	{integrationWorkflow, "blood_e2e", "Run blood e2e suite against the real image"},
}

const integrationWorkflow = "integration_tests.yml"

// TestE2ESuitesRunAfterTaskIsInstalled is the guard for the e2e jobs, which
// ran `gol build` with no task on PATH and failed preflight.
func TestE2ESuitesRunAfterTaskIsInstalled(t *testing.T) {
	for _, e := range e2eSuiteGatedSteps {
		t.Run(e.job, func(t *testing.T) {
			job := readWorkflowJob(t, e.file, e.job)
			suite := findJobStep(t, job, "named "+e.step, stepNamed(e.step))
			install := findJobStep(t, job, "named "+installTaskStep, stepNamed(installTaskStep))
			where := e.file + ": " + e.job
			requireBefore(t, where, install, suite)
			requireInstallRunsWhenGated(t, where, install, suite)
		})
	}
}

// TestIntegrationJobInstallsTaskFirst covers the integration job, whose
// real-task eject cases need task on PATH before the suite runs.
func TestIntegrationJobInstallsTaskFirst(t *testing.T) {
	const suiteStep = "Run integration tests"
	job := readWorkflowJob(t, integrationWorkflow, "integration")
	suite := findJobStep(t, job, "named "+suiteStep, stepNamed(suiteStep))
	install := findJobStep(t, job, "named "+installTaskStep, stepNamed(installTaskStep))
	requireBefore(t, integrationWorkflow, install, suite)
	requireInstallRunsWhenGated(t, integrationWorkflow, install, suite)
}

// requireInstallRunsWhenGated fails unless the install step runs whenever the
// gated step does: unconditionally when the gated step is, or under the very
// same `if:` otherwise. Either way its failure must fail the job.
func requireInstallRunsWhenGated(t *testing.T, where string, install, gated indexedStep) {
	t.Helper()
	if install.step.If != "" && install.step.If != gated.step.If {
		t.Errorf("%s: step %q runs `if: %s` but %q runs `if: %s`; the install must run whenever the gated step does",
			where, install.step.label(), install.step.If, gated.step.label(), gated.step.If)
	}
	requireFailsTheJob(t, where, install)
}

// requireToolsInstalledFirst checks every gated command of job against the
// install step it needs and returns how many commands it checked.
func requireToolsInstalledFirst(t *testing.T, where string, job workflowJob) int {
	t.Helper()
	checked := 0
	for i, s := range job.Steps {
		for _, cmd := range s.commands() {
			for _, install := range requiredInstallSteps(cmd) {
				first := findJobStep(t, job, "named "+install, stepNamed(install))
				gated := indexedStep{index: i, step: s}
				requireBefore(t, where+": "+cmd, first, gated)
				requireInstallRunsWhenGated(t, where+": "+cmd, first, gated)
				checked++
			}
		}
	}
	return checked
}
