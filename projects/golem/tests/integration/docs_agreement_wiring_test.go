//go:build integration && linux

package integration

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

const docsAgreementPackage = "./tests/integration/docsagreement/"

// The doc-agreement guards run on docs-only PRs only because
// docs-link-check.yml runs their package. This pins the facts that
// arrangement rests on, so undoing any one of them fails here instead of
// silently returning the guards to "runs everywhere except on docs edits":
//
//   - docs-link-check.yml triggers on exactly the paths ci.yaml ignores, so
//     every pull request runs the guards in one workflow or the other;
//   - one of its steps runs the docsagreement package with the tag it needs,
//     unconditionally and without swallowing its failure;
//   - the removed-vocabulary sweep is in that package, since a docs page or
//     the README is where a removed command most often comes back;
//   - the package still needs no golem binary, since that job builds none.
func TestDocsOnlyWorkflowRunsTheDocAgreementGuards(t *testing.T) {
	root := repoRootForGuards(t)
	var workflow docsWorkflow
	path := filepath.Join(root, ".github", "workflows", "docs-link-check.yml")
	if err := yaml.Unmarshal([]byte(readFile(t, path)), &workflow); err != nil {
		t.Fatalf("parsing %s: %v", path, err)
	}
	dir := filepath.Join(root, "projects", "golem", filepath.FromSlash(docsAgreementPackage))

	t.Run("triggers on what ci.yaml ignores", func(t *testing.T) {
		got := slices.Sorted(slices.Values(workflow.On.PullRequest.Paths))
		if ignored := ciIgnoredPaths(t, root); len(ignored) == 0 || !slices.Equal(got, ignored) {
			t.Fatalf("docs-link-check.yml pull_request.paths = %q, want ci.yaml's pull_request.paths-ignore %q; "+
				"a pull request touching only the difference runs no doc guard at all", got, ignored)
		}
	})
	t.Run("runs the package", func(t *testing.T) { requireRunsDocsAgreement(t, workflow.Jobs) })
	t.Run("sweeps removed vocabulary", func(t *testing.T) { requireSweepInDocsAgreement(t, dir) })
	t.Run("needs no golem binary", func(t *testing.T) { requireNoGolemBin(t, dir) })
}

// docsWorkflow is the subset of docs-link-check.yml the wiring test reads.
type docsWorkflow struct {
	On struct {
		PullRequest struct {
			Paths []string `yaml:"paths"`
		} `yaml:"pull_request"`
	} `yaml:"on"`
	Jobs map[string]workflowJob `yaml:"jobs"`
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
		where := "docs-link-check.yml job " + name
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
	t.Fatalf("no step in docs-link-check.yml runs `go test -tags=integration %s` as a whole command; "+
		"the doc-agreement guards would not run on docs-only PRs", docsAgreementPackage)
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

// ciIgnoredPaths returns ci.yaml's pull_request paths-ignore, sorted.
func ciIgnoredPaths(t *testing.T, root string) []string {
	t.Helper()
	var ci struct {
		On struct {
			PullRequest struct {
				PathsIgnore []string `yaml:"paths-ignore"`
			} `yaml:"pull_request"`
		} `yaml:"on"`
	}
	path := filepath.Join(root, ".github", "workflows", "ci.yaml")
	if err := yaml.Unmarshal([]byte(readFile(t, path)), &ci); err != nil {
		t.Fatalf("parsing %s: %v", path, err)
	}
	return slices.Sorted(slices.Values(ci.On.PullRequest.PathsIgnore))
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
