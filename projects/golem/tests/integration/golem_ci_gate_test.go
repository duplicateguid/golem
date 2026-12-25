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

	"gopkg.in/yaml.v3"
)

// golem-ci.yaml decides in its detect job which jobs a run needs, and its
// `CI result` job, the check rulesets require, holds the run to that plan.
// These tests execute the workflow's own `run:` blocks, extracted from the
// YAML, and pin the expressions that connect them.

const (
	golemCIWorkflow   = "golem-ci.yaml"
	golemCIDetectJob  = "detect"
	ciResultJob       = "ci-result"
	ciResultCheckName = "CI result"
	golemCIPlanStep   = "plan"

	gateTrue  = "true"
	gateFalse = "false"

	eventPullRequest = "pull_request"
	eventPush        = "push"
	zeroSHA          = "0000000000000000000000000000000000000000"

	gateDefaultBranch = "main"
	gateRepository    = "octo/app"
	gateWorkflowRef   = gateRepository + "/.github/workflows/ci.yaml@refs/heads/" + gateDefaultBranch
	gatePassedRuns    = "1"
)

// golemCIPlannedJobs are the jobs the plan step decides on.
var golemCIPlannedJobs = []string{
	"build-projects", "build-docker", "build-helm", "publish-helm", "publish-release", "docs", "docs-validate",
}

func stepWithID(id string) func(jobStep) bool {
	return func(s jobStep) bool { return s.ID == id }
}

// runGateScript runs a step's script with the flags of `shell: bash` and
// returns what it wrote to GITHUB_OUTPUT, its log and its error.
func runGateScript(t *testing.T, step jobStep, dir string, env map[string]string) (map[string]string, string, error) {
	t.Helper()
	if strings.Contains(step.Run, "${{") {
		t.Fatalf("step %q interpolates ${{ }} inside run:; pass values through env:", step.label())
	}
	temp := t.TempDir()
	script := filepath.Join(temp, "step.sh")
	if err := os.WriteFile(script, []byte(step.Run), 0o600); err != nil {
		t.Fatal(err)
	}
	output := filepath.Join(temp, "github_output")
	cmd := exec.Command("bash", "--noprofile", "--norc", "-e", "-o", "pipefail", script)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GITHUB_OUTPUT="+output, "RUNNER_TEMP="+temp)
	for key := range step.Env {
		if _, ok := env[key]; !ok {
			env[key] = ""
		}
	}
	for key, value := range env {
		if _, ok := step.Env[key]; !ok {
			t.Fatalf("step %q does not declare env %s", step.label(), key)
		}
		cmd.Env = append(cmd.Env, key+"="+value)
	}
	log, err := cmd.CombinedOutput()
	outputs := map[string]string{}
	for _, line := range strings.Split(readFileOrEmpty(t, output), "\n") {
		if key, value, ok := strings.Cut(line, "="); ok {
			outputs[key] = value
		}
	}
	return outputs, string(log), err
}

// gateRepo is a git repository the classifier runs in.
type gateRepo struct {
	t   *testing.T
	dir string
}

func newGateRepo(t *testing.T) gateRepo {
	t.Helper()
	r := gateRepo{t: t, dir: t.TempDir()}
	r.git("init", "-q", "-b", "main")
	return r
}

func (r gateRepo) git(args ...string) string {
	r.t.Helper()
	full := append([]string{"-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false"}, args...)
	cmd := exec.Command("git", full...)
	cmd.Dir = r.dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		r.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// commit writes the paths, commits everything and returns the commit.
func (r gateRepo) commit(paths ...string) string {
	r.t.Helper()
	for _, p := range paths {
		full := filepath.Join(r.dir, p)
		if err := os.MkdirAll(filepath.Dir(full), 0o750); err != nil {
			r.t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte("content of "+p+"\n"), 0o600); err != nil {
			r.t.Fatal(err)
		}
	}
	r.git("add", "-A")
	r.git("commit", "-q", "--allow-empty", "-m", "change")
	return r.git("rev-parse", "HEAD")
}

func pullRequestEnv(base, head string) map[string]string {
	return map[string]string{
		"EVENT_NAME": eventPullRequest, "PR_BASE_SHA": base, "PR_HEAD_SHA": head,
		"PR_BASE_REF": gateDefaultBranch, "DEFAULT_BRANCH": gateDefaultBranch,
	}
}

func pushEnv(before, after, forced string) map[string]string {
	return map[string]string{
		"EVENT_NAME": eventPush, "PUSH_BEFORE_SHA": before, "PUSH_AFTER_SHA": after, "PUSH_FORCED": forced,
	}
}

// stubRunsAPI puts a gh first on PATH that prints answer and exits with status, and
// sets the run context the classifier queries with. It returns the file the stub
// appends its arguments to.
func stubRunsAPI(t *testing.T, answer string, status int) string {
	t.Helper()
	dir := t.TempDir()
	calls := filepath.Join(dir, "calls")
	script := fmt.Sprintf("#!/bin/sh\nprintf '%%s\\n' \"$*\" >> '%s'\nprintf '%%s\\n' '%s'\nexit %d\n", calls, answer, status)
	//nolint:gosec // the stub has to be executable
	if err := os.WriteFile(filepath.Join(dir, "gh"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	setRunContext(t, gateWorkflowRef)
	return calls
}

func setRunContext(t *testing.T, workflowRef string) {
	t.Helper()
	t.Setenv("GITHUB_WORKFLOW_REF", workflowRef)
	t.Setenv("GITHUB_REPOSITORY", gateRepository)
	t.Setenv("GITHUB_REF_NAME", gateDefaultBranch)
}

func classifierStep(t *testing.T) jobStep {
	t.Helper()
	return findJobStep(t, readWorkflowJob(t, golemCIWorkflow, golemCIDetectJob), "the classifier", stepWithID(docsOnlyStepID)).step
}

func requireDocsOnly(t *testing.T, dir string, env map[string]string, want string) {
	t.Helper()
	outputs, log, err := runGateScript(t, classifierStep(t), dir, env)
	if err != nil {
		t.Fatalf("classifier exited non-zero: %v\n%s", err, log)
	}
	if got := outputs["docs_only"]; got != want {
		t.Fatalf("docs_only = %q, want %q\n%s", got, want, log)
	}
}

func TestGolemCIDocsOnlyByPath(t *testing.T) {
	tests := []struct {
		name  string
		paths []string
		want  string
	}{
		{name: "docs only", paths: []string{"docs/content/a.md", "docs/img/b.png"}, want: gateTrue},
		{name: "root markdown", paths: []string{"README.md"}, want: gateTrue},
		{name: "docs and root markdown", paths: []string{"CHANGELOG.md", "docs/x.md"}, want: gateTrue},
		{name: "path with a newline in docs", paths: []string{"docs/a\nsrc.go"}, want: gateTrue},
		{name: "nested markdown", paths: []string{"projects/foo/README.md"}, want: gateFalse},
		{name: "docs and code", paths: []string{"docs/a.md", "projects/x/main.go"}, want: gateFalse},
		{name: "version file", paths: []string{"version.yaml"}, want: gateFalse},
		{name: "prefix of docs", paths: []string{"docsite/a.md"}, want: gateFalse},
		{name: "nested docs", paths: []string{"projects/docs/a.md"}, want: gateFalse},
		{name: "newline hiding code", paths: []string{"src\nREADME.md/x"}, want: gateFalse},
		{name: "nothing changed", want: gateFalse},
	}
	stubRunsAPI(t, gatePassedRuns, 0)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := newGateRepo(t)
			base := repo.commit("seed.go")
			head := repo.commit(tt.paths...)
			requireDocsOnly(t, repo.dir, pullRequestEnv(base, head), tt.want)
			requireDocsOnly(t, repo.dir, pushEnv(base, head, gateFalse), tt.want)
		})
	}
}

func TestGolemCIDocsOnlyByHistory(t *testing.T) {
	repo := newGateRepo(t)
	root := repo.commit("src/seed.go")
	docs := repo.commit("docs/a.md")

	repo.git("checkout", "-q", "-b", "renamed", root)
	repo.git("config", "diff.renames", gateTrue)
	repo.git("rm", "-q", "--cached", "src/seed.go")
	if err := os.Remove(filepath.Join(repo.dir, "src/seed.go")); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(repo.dir, "docs"), 0o750); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(repo.dir, "docs/seed.go"), "content of src/seed.go\n")
	renamed := repo.commit()

	repo.git("checkout", "-q", "-b", "code", root)
	code := repo.commit("src/other.go")
	codeThenDocs := repo.commit("docs/b.md")

	repo.git("checkout", "-q", "--orphan", "unrelated")
	unrelated := repo.commit("docs/c.md")

	// Two branches that merged each other have two merge bases.
	repo.git("checkout", "-q", "-B", "left", docs)
	repo.git("merge", "-q", "-m", "m", code)
	left := repo.commit("docs/left.md")
	repo.git("checkout", "-q", "-B", "right", code)
	repo.git("merge", "-q", "-m", "m", docs)
	right := repo.commit("docs/right.md")

	stubRunsAPI(t, gatePassedRuns, 0)
	retargeted := pullRequestEnv(code, docs)
	retargeted["PR_BASE_REF"] = "feature"
	noDefault := pullRequestEnv(code, docs)
	noDefault["DEFAULT_BRANCH"] = ""
	noBranches := pullRequestEnv(code, docs)
	noBranches["PR_BASE_REF"], noBranches["DEFAULT_BRANCH"] = "", ""

	tests := []struct {
		name string
		env  map[string]string
		want string
	}{
		{name: "code moved into docs", env: pullRequestEnv(root, renamed), want: gateFalse},
		{name: "earlier commit of the pull request has code", env: pullRequestEnv(root, codeThenDocs), want: gateFalse},
		{name: "base moved on with code", env: pullRequestEnv(code, docs), want: gateTrue},
		{name: "last commit of the push is docs", env: pushEnv(root, codeThenDocs, gateFalse), want: gateFalse},
		{name: "push of docs on code", env: pushEnv(code, codeThenDocs, gateFalse), want: gateTrue},
		{name: "pull request into another branch", env: retargeted, want: gateFalse},
		{name: "default branch unknown", env: noDefault, want: gateFalse},
		{name: "both branches unknown", env: noBranches, want: gateFalse},
		{name: "forced push", env: pushEnv(root, docs, gateTrue), want: gateFalse},
		{name: "push without a forced flag", env: pushEnv(root, docs, ""), want: gateFalse},
		{name: "push that drops commits", env: pushEnv(code, docs, gateFalse), want: gateFalse},
		{name: "new branch", env: pushEnv(zeroSHA, docs, gateFalse), want: gateFalse},
		{name: "deleted branch", env: pushEnv(root, zeroSHA, gateFalse), want: gateFalse},
		{name: "missing base", env: pullRequestEnv("", docs), want: gateFalse},
		{name: "base not in the clone", env: pullRequestEnv(strings.Repeat("a", 40), docs), want: gateFalse},
		{name: "no merge base", env: pullRequestEnv(root, unrelated), want: gateFalse},
		{name: "two merge bases", env: pullRequestEnv(left, right), want: gateFalse},
		{name: "manual run", env: map[string]string{"EVENT_NAME": "workflow_dispatch"}, want: gateFalse},
		{name: "merge queue", env: map[string]string{"EVENT_NAME": "merge_group"}, want: gateFalse},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) { requireDocsOnly(t, repo.dir, tt.env, tt.want) })
	}

	t.Run("shallow clone", func(t *testing.T) {
		shallow := filepath.Join(t.TempDir(), "clone")
		repo.git("clone", "-q", "--depth", "2", "--branch", "main", "file://"+repo.dir, shallow)
		repo.git("-C", shallow, "fetch", "-q", "--depth", "1", "origin", "code")
		requireDocsOnly(t, shallow, pullRequestEnv(root, docs), gateFalse)
	})
	t.Run("not a repository", func(t *testing.T) {
		requireDocsOnly(t, t.TempDir(), pullRequestEnv(root, docs), gateFalse)
	})
}

func TestGolemCIDocsOnlyPushNeedsAPassedRun(t *testing.T) {
	repo := newGateRepo(t)
	before := repo.commit("seed.go")
	after := repo.commit("docs/a.md")
	env := func() map[string]string { return pushEnv(before, after, gateFalse) }

	tests := []struct {
		name   string
		answer string
		status int
		want   string
	}{
		{name: "one passed run", answer: gatePassedRuns, want: gateTrue},
		{name: "several passed runs", answer: "12", want: gateTrue},
		{name: "no passed run", answer: "0", want: gateFalse},
		{name: "API error", answer: gatePassedRuns, status: 1, want: gateFalse},
		{name: "garbage", answer: "<html>", want: gateFalse},
		{name: "null", answer: "null", want: gateFalse},
		{name: "empty", want: gateFalse},
		{name: "gh exits as not found", status: 127, want: gateFalse},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stubRunsAPI(t, tt.answer, tt.status)
			requireDocsOnly(t, repo.dir, env(), tt.want)
		})
	}

	t.Run("queries this workflow, commit and branch", func(t *testing.T) {
		calls := stubRunsAPI(t, gatePassedRuns, 0)
		requireDocsOnly(t, repo.dir, env(), gateTrue)
		want := "api --method GET repos/" + gateRepository + "/actions/workflows/ci.yaml/runs" +
			" -f head_sha=" + before + " -f event=push -f branch=" + gateDefaultBranch +
			" -f status=success --jq .total_count\n"
		if got := readFile(t, calls); got != want {
			t.Errorf("gh was called with %q, want %q", got, want)
		}
	})
	t.Run("no workflow ref", func(t *testing.T) {
		calls := stubRunsAPI(t, gatePassedRuns, 0)
		setRunContext(t, "")
		requireDocsOnly(t, repo.dir, env(), gateFalse)
		if got := readFileOrEmpty(t, calls); got != "" {
			t.Errorf("gh was called with %q, want no call", got)
		}
	})
	t.Run("gh not installed", func(t *testing.T) {
		bin := t.TempDir()
		for _, tool := range []string{"bash", "git"} {
			path, err := exec.LookPath(tool)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(path, filepath.Join(bin, tool)); err != nil {
				t.Fatal(err)
			}
		}
		t.Setenv("PATH", bin)
		setRunContext(t, gateWorkflowRef)
		requireDocsOnly(t, repo.dir, env(), gateFalse)
	})
	t.Run("a pull request asks nothing", func(t *testing.T) {
		calls := stubRunsAPI(t, "0", 1)
		requireDocsOnly(t, repo.dir, pullRequestEnv(before, after), gateTrue)
		if got := readFileOrEmpty(t, calls); got != "" {
			t.Errorf("gh was called with %q, want no call", got)
		}
	})
}

// A submodule marked `ignore = all` is left out of diff-tree unless told
// otherwise, which would hide a bump of it behind a documentation change.
func TestGolemCIDocsOnlySeesIgnoredSubmodules(t *testing.T) {
	const submodule = "lib"
	repo := newGateRepo(t)
	// An empty directory is how git keeps a submodule that is not checked out.
	if err := os.Mkdir(filepath.Join(repo.dir, submodule), 0o750); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(repo.dir, ".gitmodules"),
		"[submodule \"lib\"]\n\tpath = lib\n\turl = ./lib.git\n\tignore = all\n")
	bump := func(sha string) {
		repo.git("update-index", "--add", "--cacheinfo", "160000,"+sha+","+submodule)
	}
	bump(strings.Repeat("1", 40))
	base := repo.commit()
	bump(strings.Repeat("2", 40))
	writeFile(t, filepath.Join(repo.dir, "README.md"), "docs\n")
	repo.git("add", "README.md")
	repo.git("commit", "-q", "-m", "bump")
	head := repo.git("rev-parse", "HEAD")

	requireDocsOnly(t, repo.dir, pullRequestEnv(base, head), gateFalse)
}

func TestGolemCIPlan(t *testing.T) {
	step := findJobStep(t, readWorkflowJob(t, golemCIWorkflow, golemCIDetectJob), "the plan", stepWithID(golemCIPlanStep))
	requireUnconditional(t, golemCIWorkflow, step)

	pullRequest := map[string]string{"PULL_REQUEST": gateTrue, "DEFAULT_BRANCH_PUSH": gateFalse}
	push := map[string]string{"PULL_REQUEST": gateFalse, "DEFAULT_BRANCH_PUSH": gateTrue}
	tests := []struct {
		name      string
		event     map[string]string
		overrides map[string]string
		want      []string
		wantErr   bool
	}{
		{name: "pull request", event: pullRequest, want: []string{"build-projects", "build-docker", "build-helm", "docs-validate"}},
		{name: "docs-only pull request", event: pullRequest, overrides: map[string]string{"DOCS_ONLY": gateTrue}, want: []string{"docs-validate"}},
		{name: "push", event: push, want: []string{"build-projects", "build-docker", "build-helm", "publish-helm", "publish-release", "docs"}},
		{name: "docs-only push", event: push, overrides: map[string]string{"DOCS_ONLY": gateTrue}, want: []string{"docs"}},
		{name: "classifier crashed", event: pullRequest, overrides: map[string]string{"DOCS_ONLY": ""},
			want: []string{"build-projects", "build-docker", "build-helm", "docs-validate"}},
		{name: "publish off", event: push, overrides: map[string]string{"PUBLISH": gateFalse}, want: []string{"build-projects", "build-docker", "build-helm"}},
		{name: "docs off", event: pullRequest, overrides: map[string]string{"DOCS": gateFalse}, want: []string{"build-projects", "build-docker", "build-helm"}},
		{name: "projects only", event: push, overrides: map[string]string{"HAS_CONTAINERS": gateFalse, "HAS_CHARTS": gateFalse, "HAS_DOCS": gateFalse},
			want: []string{"build-projects", "publish-release"}},
		{name: "shape missing", event: push, overrides: map[string]string{"HAS_PROJECTS": ""}, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := map[string]string{
				"DOCS_ONLY": gateFalse, "HAS_PROJECTS": gateTrue, "HAS_CONTAINERS": gateTrue, "HAS_CHARTS": gateTrue,
				"HAS_DOCS": gateTrue, "PUBLISH": gateTrue, "DOCS": gateTrue,
			}
			for _, extra := range []map[string]string{tt.event, tt.overrides} {
				for key, value := range extra {
					env[key] = value
				}
			}
			outputs, log, err := runGateScript(t, step.step, t.TempDir(), env)
			if (err != nil) != tt.wantErr {
				t.Fatalf("error = %v, want error %v\n%s", err, tt.wantErr, log)
			}
			if tt.wantErr {
				return
			}
			for _, job := range golemCIPlannedJobs {
				want := gateFalse
				if slices.Contains(tt.want, job) {
					want = gateTrue
				}
				if got := outputs["run-"+job]; got != want {
					t.Errorf("run-%s = %q, want %q", job, got, want)
				}
			}
		})
	}
}

func TestGolemCIResult(t *testing.T) {
	step := findJobStep(t, readWorkflowJob(t, golemCIWorkflow, ciResultJob), "the verdict",
		func(s jobStep) bool { return s.Run != "" }).step

	tests := []struct {
		name    string
		detect  string
		results string
		wantErr bool
	}{
		{name: "planned jobs succeeded", detect: "success", results: "a true success\nb false skipped\n"},
		{name: "everything skipped by the gate", detect: "success", results: "a false skipped\nb false skipped\n"},
		{name: "failure", detect: "success", results: "a true failure\nb false skipped\n", wantErr: true},
		{name: "failure in the last job", detect: "success", results: "a true success\nb true failure\n", wantErr: true},
		{name: "cancelled", detect: "success", results: "a true cancelled\n", wantErr: true},
		{name: "planned but skipped", detect: "success", results: "a true skipped\n", wantErr: true},
		{name: "unplanned but failed", detect: "success", results: "a false failure\n", wantErr: true},
		{name: "plan missing", detect: "success", results: "a  skipped\n", wantErr: true},
		{name: "detect failed", detect: "failure", results: "a  skipped\n", wantErr: true},
		{name: "detect cancelled", detect: "cancelled", results: "a  skipped\n", wantErr: true},
		{name: "detect skipped", detect: "skipped", results: "a false skipped\n", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, log, err := runGateScript(t, step, t.TempDir(), map[string]string{"DETECT_RESULT": tt.detect, "RESULTS": tt.results})
			if (err != nil) != tt.wantErr {
				t.Fatalf("error = %v, want error %v\n%s", err, tt.wantErr, log)
			}
		})
	}
}

// TestGolemCIResultCoversEveryJob pins the wiring: every job is planned,
// started from its plan, needed by the result job and judged by it.
func TestGolemCIResultCoversEveryJob(t *testing.T) {
	var doc struct {
		Jobs map[string]struct {
			Name    string            `yaml:"name"`
			If      string            `yaml:"if"`
			Needs   any               `yaml:"needs"`
			Outputs map[string]string `yaml:"outputs"`
		} `yaml:"jobs"`
	}
	path := filepath.Join(repoRootForGuards(t), ".github", "workflows", golemCIWorkflow)
	if err := yaml.Unmarshal([]byte(readFile(t, path)), &doc); err != nil {
		t.Fatal(err)
	}
	result := doc.Jobs[ciResultJob]
	if result.Name != ciResultCheckName {
		t.Errorf("the result job is named %q; rulesets require %q", result.Name, ciResultCheckName)
	}
	if !regexp.MustCompile(`^\$\{\{ always\(\) \}\}$`).MatchString(result.If) {
		t.Errorf("the result job runs if %q, want always() alone: a skipped required check counts as passed", result.If)
	}
	step := findJobStep(t, readWorkflowJob(t, golemCIWorkflow, ciResultJob), "the verdict",
		func(s jobStep) bool { return s.Run != "" })
	requireFailsTheJob(t, golemCIWorkflow, step)
	if !usesAlways.MatchString(step.step.If) {
		t.Errorf("the verdict step runs if %q, want always()", step.step.If)
	}
	needs, _ := result.Needs.([]any)
	if !slices.Contains(needs, any(golemCIDetectJob)) {
		t.Errorf("the result job does not need %s", golemCIDetectJob)
	}

	for name, job := range doc.Jobs {
		if name == golemCIDetectJob || name == ciResultJob {
			continue
		}
		if !slices.Contains(golemCIPlannedJobs, name) {
			t.Errorf("job %q is not covered by these tests", name)
		}
		planned := "needs.detect.outputs.run-" + name
		if !strings.Contains(job.If, planned+" == 'true'") {
			t.Errorf("job %q runs if %q, which does not follow the plan", name, job.If)
		}
		if got, want := doc.Jobs[golemCIDetectJob].Outputs["run-"+name], "${{ steps.plan.outputs.run-"+name+" }}"; got != want {
			t.Errorf("detect output run-%s = %q, want %q", name, got, want)
		}
		if !slices.Contains(needs, any(name)) {
			t.Errorf("the result job does not need %q", name)
		}
		line := name + " ${{ " + planned + " }} ${{ needs." + name + ".result }}\n"
		if !strings.Contains(step.step.Env["RESULTS"], line) {
			t.Errorf("RESULTS has no line %q", strings.TrimSpace(line))
		}
	}
}
