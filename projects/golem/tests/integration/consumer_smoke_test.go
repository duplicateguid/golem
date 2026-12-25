//go:build integration && linux

package integration

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// The consumer-smoke workflows call golem-ci.yaml and assert the conclusion of
// each of its jobs with assert-job-conclusions.sh. A docs-only run happens only
// on a real docs-only pull request, so these tests run the script and the
// `scope` step here, and hold the assertions to the jobs golem-ci.yaml has.

const (
	assertScript    = ".github/scripts/assert-job-conclusions.sh"
	assertJob       = "assert_stages"
	smokeCallJob    = "golem_ci"
	smokeScopeJob   = "scope"
	scopeOutput     = "docs-only"
	wantSuccess     = "success"
	wantSkipped     = "skipped"
	smokeJobDivider = " / "
)

// stubJobsAPI puts a gh first on PATH that prints the jobs listing and exits
// with status.
func stubJobsAPI(t *testing.T, listing string, status int) {
	t.Helper()
	dir := t.TempDir()
	answer := filepath.Join(dir, "jobs")
	writeFile(t, answer, listing)
	script := fmt.Sprintf("#!/bin/sh\ncat '%s'\nexit %d\n", answer, status)
	//nolint:gosec // the stub has to be executable
	if err := os.WriteFile(filepath.Join(dir, "gh"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("GITHUB_REPOSITORY", gateRepository)
	t.Setenv("GITHUB_RUN_ID", "1")
	t.Setenv("GITHUB_RUN_ATTEMPT", "1")
}

func TestAssertJobConclusions(t *testing.T) {
	const listing = "c / build\tskipped\n" +
		"c / docs\tskipped\n" +
		"c / docs-validate / build\tsuccess\n" +
		"c / docs-validate / deploy\tskipped\n" +
		"c / test / a\tsuccess\n" +
		"c / test / b\tfailure\n" +
		"c / image\tcancelled\n" +
		"c / running\tnone\n"

	tests := []struct {
		name    string
		args    []string
		status  int
		wantErr bool
	}{
		{name: "skipped", args: []string{"c / build=skipped"}},
		{name: "called workflow with a skipped job", args: []string{"c / docs-validate=success"}},
		{name: "a longer name is another job", args: []string{"c / docs=skipped"}},
		{name: "several", args: []string{"c / build=skipped", "c / docs-validate=success"}},
		{name: "one job failed", args: []string{"c / test=success"}, wantErr: true},
		{name: "a failed job is not skipped", args: []string{"c / test=skipped"}, wantErr: true},
		{name: "cancelled is not success", args: []string{"c / image=success"}, wantErr: true},
		{name: "cancelled is not skipped", args: []string{"c / image=skipped"}, wantErr: true},
		{name: "unfinished", args: []string{"c / running=success"}, wantErr: true},
		{name: "succeeded where a skip was wanted", args: []string{"c / docs-validate=skipped"}, wantErr: true},
		{name: "skipped where success was wanted", args: []string{"c / build=success"}, wantErr: true},
		{name: "unknown job", args: []string{"c / gone=skipped"}, wantErr: true},
		{name: "an earlier mismatch is kept", args: []string{"c / gone=success", "c / build=skipped"}, wantErr: true},
		{name: "unknown expectation", args: []string{"c / image=cancelled"}, wantErr: true},
		{name: "no expectations", wantErr: true},
		{name: "API error", args: []string{"c / build=skipped"}, status: 1, wantErr: true},
	}
	script := filepath.Join(repoRootForGuards(t), assertScript)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stubJobsAPI(t, listing, tt.status)
			log, err := exec.Command(script, tt.args...).CombinedOutput()
			if (err != nil) != tt.wantErr {
				t.Fatalf("error = %v, want error %v\n%s", err, tt.wantErr, log)
			}
		})
	}
}

var smokeExpectation = regexp.MustCompile(`['"]` + smokeCallJob + smokeJobDivider + `([^=]+)=([^'"]+)['"]`)

// smokeExpectations reads what a smoke workflow asserts, keyed by the name of
// the golem-ci.yaml job.
func smokeExpectations(t *testing.T, file string) map[string]string {
	t.Helper()
	step := findJobStep(t, readWorkflowJob(t, file, assertJob), "the assertion",
		func(s jobStep) bool { return s.Run != "" })
	requireFailsTheJob(t, file, step)
	if !strings.HasPrefix(step.step.Run, assertScript+" ") {
		t.Fatalf("%s runs %q, want %s", file, step.step.Run, assertScript)
	}
	expected := map[string]string{}
	for _, match := range smokeExpectation.FindAllStringSubmatch(step.step.Run, -1) {
		expected[match[1]] = match[2]
	}
	return expected
}

// golemCIJobNames are the names GitHub shows for golem-ci.yaml's jobs.
func golemCIJobNames(t *testing.T) []string {
	t.Helper()
	var names []string
	for id, job := range readGatedJobs(t, golemCIWorkflow) {
		if job.Name != "" {
			id = job.Name
		}
		names = append(names, id)
	}
	slices.Sort(names)
	return names
}

func TestConsumerSmokeAssertsEveryJob(t *testing.T) {
	for _, file := range []string{contractSmokeWorkflow, contractDocsWorkflow} {
		t.Run(file, func(t *testing.T) {
			expected := smokeExpectations(t, file)
			var asserted []string
			for name := range expected {
				asserted = append(asserted, name)
			}
			slices.Sort(asserted)
			if want := golemCIJobNames(t); !slices.Equal(asserted, want) {
				t.Errorf("%s asserts %q, want every job of %s: %q", file, asserted, golemCIWorkflow, want)
			}
			if got := expected[ciResultCheckName]; got != wantSuccess {
				t.Errorf("%s wants %q to be %q, want %q", file, ciResultCheckName, got, wantSuccess)
			}
		})
	}
}

// The docs-only expectations must be the plan golem-ci.yaml makes for a
// docs-only pull request.
func TestConsumerSmokeDocsExpectsTheGate(t *testing.T) {
	expected := smokeExpectations(t, contractDocsWorkflow)
	for _, job := range golemCIPlannedJobs {
		want := wantSkipped
		if job == "docs-validate" {
			want = wantSuccess
		}
		if got := expected[job]; got != want {
			t.Errorf("%s wants %s to be %q, want %q", contractDocsWorkflow, job, got, want)
		}
	}
}

// The `scope` step must agree with golem-ci.yaml's classifier, or a docs-only
// pull request is not smoke tested, or a mixed one fails the assertions.
func TestConsumerSmokeScopeAgreesWithTheClassifier(t *testing.T) {
	step := findJobStep(t, readWorkflowJob(t, contractDocsWorkflow, smokeScopeJob), "the scope",
		func(s jobStep) bool { return s.Run != "" }).step
	tests := []struct {
		name  string
		paths []string
		want  string
	}{
		{name: "docs only", paths: []string{"docs/content/a.md", "docs/img/b.png"}, want: gateTrue},
		{name: "root markdown", paths: []string{"README.md"}, want: gateTrue},
		{name: "nested markdown", paths: []string{"projects/foo/README.md"}, want: gateFalse},
		{name: "docs and code", paths: []string{"docs/a.md", "projects/x/main.go"}, want: gateFalse},
		{name: "prefix of docs", paths: []string{"docsite/a.md"}, want: gateFalse},
		{name: "newline hiding code", paths: []string{"src\nREADME.md/x"}, want: gateFalse},
		{name: "nothing changed", want: gateFalse},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := newGateRepo(t)
			base := repo.commit("seed.go")
			head := repo.commit(tt.paths...)
			outputs, log, err := runGateScript(t, step, repo.dir, map[string]string{"BASE_SHA": base, "HEAD_SHA": head})
			if err != nil {
				t.Fatalf("scope exited non-zero: %v\n%s", err, log)
			}
			if got := outputs[scopeOutput]; got != tt.want {
				t.Errorf("%s = %q, want %q", scopeOutput, got, tt.want)
			}
			requireDocsOnly(t, repo.dir, pullRequestEnv(base, head), tt.want)
		})
	}
}
