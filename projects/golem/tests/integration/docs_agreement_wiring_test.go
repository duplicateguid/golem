//go:build integration && linux

package integration

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

const docsAgreementPackage = "./tests/integration/docsagreement/"

// The doc-agreement guards run on docs-only PRs only because ci.yaml calls
// docs-link-check.yml, which runs their package. This pins the facts that
// arrangement rests on, so undoing any one of them fails here instead of
// silently returning the guards to "runs everywhere except on docs edits":
//
//   - the places that state the docs-only rule, the classifiers of ci.yaml,
//     golem-ci.yaml and pr-conventions.yml, give the same answer;
//   - ci.yaml starts on every pull request, calls docs-link-check.yml and
//     counts it in `CI result`, and nothing else runs that workflow;
//   - one of its steps runs the docsagreement package with the tag it needs,
//     unconditionally and without swallowing its failure;
//   - the removed-vocabulary sweep is in that package, since a docs page or
//     the README is where a removed command most often comes back;
//   - the package still needs no golem binary, since that job builds none.
func TestDocsOnlyWorkflowRunsTheDocAgreementGuards(t *testing.T) {
	root := repoRootForGuards(t)
	var workflow docsWorkflow
	path := filepath.Join(root, ".github", "workflows", docsLinkCheckWorkflow)
	if err := yaml.Unmarshal([]byte(readFile(t, path)), &workflow); err != nil {
		t.Fatalf("parsing %s: %v", path, err)
	}
	dir := filepath.Join(root, "projects", "golem", filepath.FromSlash(docsAgreementPackage))

	t.Run("ci.yaml classifies as golem-ci.yaml does", requireSameClassifier)
	t.Run("states one docs-only rule", requireOneDocsOnlyRule)
	t.Run("counts towards CI result", func(t *testing.T) { requireDocsCheckCounted(t, workflow) })
	t.Run("runs the package", func(t *testing.T) { requireRunsDocsAgreement(t, workflow.Jobs) })
	t.Run("sweeps removed vocabulary", func(t *testing.T) { requireSweepInDocsAgreement(t, dir) })
	t.Run("needs no golem binary", func(t *testing.T) { requireNoGolemBin(t, dir) })
}

const docsLinkCheckWorkflow = "docs-link-check.yml"

// docsWorkflow is the subset of docs-link-check.yml the wiring test reads.
type docsWorkflow struct {
	On   map[string]any         `yaml:"on"`
	Jobs map[string]workflowJob `yaml:"jobs"`
}

// requireSameClassifier fails unless ci.yaml's classifier is golem-ci.yaml's,
// so that the tests of the latter's behaviour hold for both.
func requireSameClassifier(t *testing.T) {
	own := classifierOf(t, ciWorkflow, ciGateJob).step
	reusable := classifierStep(t)
	if own.Run != reusable.Run {
		t.Errorf("%s and %s classify with different scripts", ciWorkflow, golemCIWorkflow)
	}
	if !maps.Equal(own.Env, reusable.Env) {
		t.Errorf("classifier env: %s has %v, %s has %v", ciWorkflow, own.Env, golemCIWorkflow, reusable.Env)
	}
	// golem-ci.yaml sets the shell for all its steps; ci.yaml does it here.
	if own.Shell != gateShell {
		t.Errorf("%s: the classifier's shell is %q, want %s", ciWorkflow, own.Shell, gateShell)
	}
	if own.ContinueOnError != true {
		t.Errorf("%s: the classifier must set continue-on-error so a crash runs everything", ciWorkflow)
	}
}

// requireOneDocsOnlyRule runs ci.yaml's classifier and pr-conventions.yml's on
// the same changes.
func requireOneDocsOnlyRule(t *testing.T) {
	own := classifierOf(t, ciWorkflow, ciGateJob).step
	conventions := findStep(t, staticChecksSteps(t), docsOnlyStepID)
	tests := []struct {
		name  string
		paths []string
		want  string
	}{
		{name: "docs only", paths: []string{"docs/content/a.md", "docs/img/b.png"}, want: gateTrue},
		{name: "root markdown", paths: []string{"README.md"}, want: gateTrue},
		{name: "docs and root markdown", paths: []string{"CHANGELOG.md", "docs/x.md"}, want: gateTrue},
		{name: "nested markdown", paths: []string{"projects/foo/README.md"}, want: gateFalse},
		{name: "docs and code", paths: []string{"docs/a.md", "projects/x/main.go"}, want: gateFalse},
		{name: "version file", paths: []string{"version.yaml"}, want: gateFalse},
		{name: "prefix of docs", paths: []string{"docsite/a.md"}, want: gateFalse},
		{name: "nested docs", paths: []string{"projects/docs/a.md"}, want: gateFalse},
		{name: "nothing changed", want: gateFalse},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := newGateRepo(t)
			base := repo.commit("seed.go")
			head := repo.commit(tt.paths...)
			outputs, log, err := runGateScript(t, own, repo.dir, pullRequestEnv(base, head))
			if err != nil {
				t.Fatalf("%s: %v\n%s", ciWorkflow, err, log)
			}
			if got := outputs["docs_only"]; got != tt.want {
				t.Errorf("%s: docs_only = %q, want %q\n%s", ciWorkflow, got, tt.want, log)
			}
			listed := runDocsOnlyStep(t, conventions.Run, changedFilesFixture(t, tt.paths), false,
				"42", strconv.Itoa(len(tt.paths)))
			if listed.docsOnly != tt.want {
				t.Errorf("%s: docs_only = %q, want %q\n%s", staticChecksWorkflow, listed.docsOnly, tt.want, listed.stdout)
			}
		})
	}
}

// changedFilesFixture is the pull request files API's answer for paths.
func changedFilesFixture(t *testing.T, paths []string) string {
	t.Helper()
	files := make([]map[string]string, 0, len(paths))
	for _, path := range paths {
		files = append(files, map[string]string{"filename": path})
	}
	raw, err := json.Marshal(files)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// requireDocsCheckCounted fails unless every pull request starts ci.yaml, which
// calls docs-link-check.yml. That the call is planned on a docs-only pull
// request and judged by `CI result` is TestCIWorkflowPlan's and
// TestCIResultCoversEveryJob's.
func requireDocsCheckCounted(t *testing.T, workflow docsWorkflow) {
	var ci struct {
		On map[string]map[string]any `yaml:"on"`
	}
	path := filepath.Join(repoRootForGuards(t), ".github", "workflows", ciWorkflow)
	if err := yaml.Unmarshal([]byte(readFile(t, path)), &ci); err != nil {
		t.Fatalf("parsing %s: %v", path, err)
	}
	for _, event := range []string{eventPullRequest, eventPush} {
		filters, ok := ci.On[event]
		if !ok {
			t.Errorf("%s does not start on %s", ciWorkflow, event)
		}
		for _, filter := range []string{"paths", "paths-ignore"} {
			if _, found := filters[filter]; found {
				t.Errorf("%s: %s has %s; `CI result` must report on every run", ciWorkflow, event, filter)
			}
		}
	}
	if events := slices.Collect(maps.Keys(workflow.On)); !slices.Equal(events, []string{"workflow_call"}) {
		t.Errorf("%s starts on %v; a run outside %s does not count towards `CI result`",
			docsLinkCheckWorkflow, events, ciWorkflow)
	}
	if got, want := readGatedJobs(t, ciWorkflow)[ciDocsLinkCheckJob].Uses,
		"$/.github/workflows/"+docsLinkCheckWorkflow; got != want {
		t.Errorf("%s job %s uses %q, want %q", ciWorkflow, ciDocsLinkCheckJob, got, want)
	}
}

// requireRunsDocsAgreement fails unless some step runs the docsagreement
// package, unconditionally, from the module root.
func requireRunsDocsAgreement(t *testing.T, jobs map[string]workflowJob) {
	t.Helper()
	for name, job := range jobs {
		i := slices.IndexFunc(job.Steps, runsDocsAgreement)
		if i < 0 {
			continue
		}
		where := docsLinkCheckWorkflow + " job " + name
		if job.If != "" {
			t.Errorf("%s only runs `if: %s`", where, job.If)
		}
		step := indexedStep{index: i, step: job.Steps[i]}
		requireUnconditional(t, where, step)
		if step.step.WorkingDirectory != "projects/golem" {
			t.Errorf("%s: step %q runs in %q, want projects/golem", where, step.step.label(), step.step.WorkingDirectory)
		}
		return
	}
	t.Fatalf("no step in %s runs `go test -tags=integration %s` as a whole command; "+
		"the doc-agreement guards would not run on docs-only PRs", docsLinkCheckWorkflow, docsAgreementPackage)
}

// requireSweepInDocsAgreement fails unless the removed-vocabulary sweep is in
// the package the docs-only job runs: a docs page or the README is where a
// removed command most often comes back.
func requireSweepInDocsAgreement(t *testing.T, dir string) {
	t.Helper()
	const sweep = "func TestNoHandWrittenSourceNamesARemovedCommand("
	for _, body := range docsAgreementTestFiles(t, dir) {
		if strings.Contains(body, sweep) {
			return
		}
	}
	t.Fatalf("%s no longer holds the removed-vocabulary sweep; a docs-only or README pull request "+
		"could reintroduce a removed command and merge green", docsAgreementPackage)
}

// requireNoGolemBin fails when a test in dir needs a golem binary, which the
// docs-only job does not build.
func requireNoGolemBin(t *testing.T, dir string) {
	t.Helper()
	for name, body := range docsAgreementTestFiles(t, dir) {
		for _, forbidden := range []string{"func TestMain", "MustResolveGolemBin", "GOLEM_BIN"} {
			if strings.Contains(body, forbidden) {
				t.Errorf("%s mentions %q; the docs-only job has no golem binary, "+
					"so a guard needing one belongs in the integration package", name, forbidden)
			}
		}
	}
}

// runsDocsAgreement reports whether the step runs the whole docsagreement
// package as a whole command: `go test`, the integration tag, no flag that
// selects a subset of the tests, the package, and nothing chained after it
// that could hide its failure.
func runsDocsAgreement(s jobStep) bool {
	for _, c := range s.commands() {
		if strings.ContainsAny(c, ";&|") {
			continue
		}
		fields := strings.Fields(c)
		if len(fields) < 2 || fields[0] != "go" || fields[1] != "test" {
			continue
		}
		if slices.Contains(fields, "-tags=integration") && fields[len(fields)-1] == docsAgreementPackage &&
			!slices.ContainsFunc(fields, selectsTests) {
			return true
		}
	}
	return false
}

// testSelectingFlags are go test flags that can make it exit 0 having run no
// guard: `-run '^$'`, `-skip .`, `-list .`, `-c`, `-n`, `-exec true`, and
// `-short` for a guard that skips under it.
var testSelectingFlags = []string{"run", "skip", "list", "short", "c", "n", "exec"}

// selectsTests reports whether a go test argument is one of
// testSelectingFlags, with or without go test's optional "test." prefix.
func selectsTests(arg string) bool {
	name, _, _ := strings.Cut(strings.TrimLeft(arg, "-"), "=")
	name = strings.TrimPrefix(name, "test.")
	return strings.HasPrefix(arg, "-") && slices.Contains(testSelectingFlags, name)
}

// docsAgreementTestFiles returns the body of every test file in dir, by name.
func docsAgreementTestFiles(t *testing.T, dir string) map[string]string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{}
	for _, entry := range entries {
		if strings.HasSuffix(entry.Name(), "_test.go") {
			files[entry.Name()] = readFile(t, filepath.Join(dir, entry.Name()))
		}
	}
	if len(files) == 0 {
		t.Fatalf("no test files in %s", dir)
	}
	return files
}

func TestRunsDocsAgreement(t *testing.T) {
	pkg := docsAgreementPackage
	cases := []struct {
		run  string
		want bool
	}{
		{run: "go test -tags=integration -count=1 -v " + pkg, want: true},
		{run: "# go test -tags=integration " + pkg},
		{run: "go test -tags=integration " + pkg + " || true"},
		{run: "go test " + pkg},
		{run: "go test -run '^$' -tags=integration " + pkg},
		{run: "go test -tags=integration -run=TestNothing " + pkg},
		{run: "go test -tags=integration -skip . " + pkg},
		{run: "go test -tags=integration --list . " + pkg},
		{run: "go test -tags=integration -short " + pkg},
		{run: "go test -tags=integration -test.run=^$ " + pkg},
		{run: "go test -tags=integration -c " + pkg},
		{run: "go test -tags=integration -exec true " + pkg},
		{run: "go test -tags=integration " + pkg + " || true " + pkg},
		{run: "go test -tags=integration ./other/; echo " + pkg},
	}
	for _, tc := range cases {
		t.Run(tc.run, func(t *testing.T) {
			if got := runsDocsAgreement(jobStep{Run: tc.run}); got != tc.want {
				t.Fatalf("runsDocsAgreement(%q) = %t, want %t", tc.run, got, tc.want)
			}
		})
	}
}
