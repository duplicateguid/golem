//go:build integration && linux

package integration

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// reusable-static-checks.yml runs in other repositories, whose checkout is
// their own tree, so its docs-only
// classifier cannot live in .github/scripts. These tests therefore execute the
// workflow's own `run:` block, extracted from the YAML, against a stubbed `gh`.

const (
	staticChecksWorkflow = "reusable-static-checks.yml"
	docsOnlyStepID       = "docs-only"
)

// stubGH emulates `gh api --paginate <endpoint> --jq <expr>`: it records the
// endpoint, fails when STUB_GH_FAIL is set, and otherwise applies the real jq
// expression to the fixture page, exactly as gh applies --jq per page.
const stubGH = `#!/usr/bin/env bash
set -euo pipefail
expr=""
endpoint=""
while [ $# -gt 0 ]; do
  case "$1" in
    --jq) expr="$2"; shift 2 ;;
    api|--paginate) shift ;;
    *) endpoint="$1"; shift ;;
  esac
done
printf '%s\n' "$endpoint" > "$STUB_GH_CALLS"
if [ -n "${STUB_GH_FAIL:-}" ]; then
  echo "HTTP 502: Bad Gateway" >&2
  exit 1
fi
jq -r "$expr" "$STUB_GH_FIXTURE"
`

type workflowStep struct {
	ID              string            `yaml:"id"`
	If              string            `yaml:"if"`
	Run             string            `yaml:"run"`
	Env             map[string]string `yaml:"env"`
	ContinueOnError bool              `yaml:"continue-on-error"`
}

type staticChecksDoc struct {
	Jobs map[string]struct {
		Steps []workflowStep `yaml:"steps"`
	} `yaml:"jobs"`
}

func staticChecksSteps(t *testing.T) []workflowStep {
	t.Helper()

	path := filepath.Join(repoRootForGuards(t), ".github", "workflows", staticChecksWorkflow)
	var doc staticChecksDoc
	if err := yaml.Unmarshal([]byte(readFile(t, path)), &doc); err != nil {
		t.Fatalf("parsing %s: %v", path, err)
	}
	job, ok := doc.Jobs["static-checks"]
	if !ok {
		t.Fatalf("%s has no static-checks job", staticChecksWorkflow)
	}
	return job.Steps
}

func findStep(t *testing.T, steps []workflowStep, id string) workflowStep {
	t.Helper()

	for _, step := range steps {
		if step.ID == id {
			return step
		}
	}
	t.Fatalf("%s has no step with id %q", staticChecksWorkflow, id)
	return workflowStep{}
}

type docsOnlyRun struct {
	docsOnly string
	stdout   string
	endpoint string
}

// runDocsOnlyStep executes the classifier with bash -e (the Actions `shell:
// bash` flags) and returns the docs_only output it wrote to GITHUB_OUTPUT.
func runDocsOnlyStep(t *testing.T, script, fixture string, ghFails bool, prNumber, changedFiles string) docsOnlyRun {
	t.Helper()

	dir := t.TempDir()
	binDir := filepath.Join(dir, "bin")
	if err := os.Mkdir(binDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(binDir, "gh"), []byte(stubGH), 0o700); err != nil { //nolint:gosec // test stub must be executable
		t.Fatal(err)
	}
	fixturePath := filepath.Join(dir, "files.json")
	if err := os.WriteFile(fixturePath, []byte(fixture), 0o600); err != nil {
		t.Fatal(err)
	}
	scriptPath := filepath.Join(dir, "step.sh")
	if err := os.WriteFile(scriptPath, []byte(script), 0o600); err != nil {
		t.Fatal(err)
	}
	outputPath := filepath.Join(dir, "github_output")
	callsPath := filepath.Join(dir, "calls")

	cmd := exec.Command("bash", "--noprofile", "--norc", "-e", "-o", "pipefail", scriptPath)
	cmd.Env = append(os.Environ(),
		"PATH="+binDir+string(os.PathListSeparator)+os.Getenv("PATH"),
		"GITHUB_OUTPUT="+outputPath,
		"GH_TOKEN=test-token",
		"REPOSITORY=duplicateguid/example",
		"PR_NUMBER="+prNumber,
		"CHANGED_FILES="+changedFiles,
		"STUB_GH_FIXTURE="+fixturePath,
		"STUB_GH_CALLS="+callsPath,
	)
	if ghFails {
		cmd.Env = append(cmd.Env, "STUB_GH_FAIL=1")
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("classifier step exited non-zero: %v\n%s", err, out)
	}

	result := docsOnlyRun{stdout: string(out)}
	for _, line := range strings.Split(readFileOrEmpty(t, outputPath), "\n") {
		if value, ok := strings.CutPrefix(line, "docs_only="); ok {
			result.docsOnly = value
		}
	}
	result.endpoint = strings.TrimSpace(readFileOrEmpty(t, callsPath))
	return result
}

func TestStaticChecksDocsOnlyClassifier(t *testing.T) {
	step := findStep(t, staticChecksSteps(t), docsOnlyStepID)
	if strings.Contains(step.Run, "${{") {
		t.Fatalf("step %q interpolates ${{ }} inside run:; pass values through env:", docsOnlyStepID)
	}

	tests := []struct {
		name         string
		fixture      string
		ghFails      bool
		prNumber     string
		changedFiles string
		want         string
	}{
		{
			name:         "docs only",
			fixture:      `[{"filename":"docs/content/a.md"},{"filename":"docs/img/b.png"}]`,
			changedFiles: "2",
			want:         "true",
		},
		{
			name:         "root README only",
			fixture:      `[{"filename":"README.md"}]`,
			changedFiles: "1",
			want:         "true",
		},
		{
			name:         "docs and root markdown",
			fixture:      `[{"filename":"CHANGELOG.md"},{"filename":"docs/x.md"}]`,
			changedFiles: "2",
			want:         "true",
		},
		{
			name:         "rename within docs",
			fixture:      `[{"filename":"docs/new.md","previous_filename":"docs/old.md","status":"renamed"}]`,
			changedFiles: "1",
			want:         "true",
		},
		{
			name:         "nested README is not root-level markdown",
			fixture:      `[{"filename":"projects/foo/README.md"}]`,
			changedFiles: "1",
			want:         "false",
		},
		{
			name:         "mixed docs and code",
			fixture:      `[{"filename":"docs/a.md"},{"filename":"projects/golem/main.go"}]`,
			changedFiles: "2",
			want:         "false",
		},
		{
			name:         "version.yaml only",
			fixture:      `[{"filename":"version.yaml"}]`,
			changedFiles: "1",
			want:         "false",
		},
		{
			name:         "rename from code into docs",
			fixture:      `[{"filename":"docs/x","previous_filename":"src/x","status":"renamed"}]`,
			changedFiles: "1",
			want:         "false",
		},
		{
			name:         "path merely prefixed docs",
			fixture:      `[{"filename":"docsite/a.md"}]`,
			changedFiles: "1",
			want:         "false",
		},
		{
			name:         "empty list",
			fixture:      `[]`,
			changedFiles: "0",
			want:         "false",
		},
		{
			name:         "API failure",
			fixture:      `[{"filename":"docs/a.md"}]`,
			ghFails:      true,
			changedFiles: "1",
			want:         "false",
		},
		{
			name:         "unparseable filename with newline",
			fixture:      `[{"filename":"docs/a\nsrc/b"}]`,
			changedFiles: "1",
			want:         "false",
		},
		{
			name:         "newline forging a previous_filename record",
			fixture:      `[{"filename":"README.md\nP\tdocs/x"}]`,
			changedFiles: "1",
			want:         "false",
		},
		{
			name:         "control character in previous_filename",
			fixture:      `[{"filename":"docs/x","previous_filename":"docs/a\rsrc/b"}]`,
			changedFiles: "1",
			want:         "false",
		},
		{
			name:         "listing truncated against changed_files",
			fixture:      `[{"filename":"docs/a.md"}]`,
			changedFiles: "3001",
			want:         "false",
		},
		{
			name:         "missing changed_files",
			fixture:      `[{"filename":"docs/a.md"}]`,
			changedFiles: "",
			want:         "false",
		},
		{
			name:         "missing PR number",
			fixture:      `[{"filename":"docs/a.md"}]`,
			prNumber:     "-",
			changedFiles: "1",
			want:         "false",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			prNumber := tt.prNumber
			switch prNumber {
			case "":
				prNumber = "42"
			case "-":
				prNumber = ""
			}
			got := runDocsOnlyStep(t, step.Run, tt.fixture, tt.ghFails, prNumber, tt.changedFiles)
			if got.docsOnly != tt.want {
				t.Fatalf("docs_only = %q, want %q\n%s", got.docsOnly, tt.want, got.stdout)
			}
			if tt.want == "true" && !strings.Contains(got.stdout, "::notice") {
				t.Errorf("a skipped check must log a ::notice::; got:\n%s", got.stdout)
			}
			if tt.want == "false" && strings.Contains(got.stdout, "::notice") {
				t.Errorf("a running check must not log the skip notice; got:\n%s", got.stdout)
			}
			calledOrMust := got.endpoint != "" || tt.want == "true"
			if calledOrMust && got.endpoint != "repos/duplicateguid/example/pulls/42/files" {
				t.Errorf("gh called with endpoint %q", got.endpoint)
			}
		})
	}
}

// TestStaticChecksVersionCheckGatedOnDocsOnly pins the wiring: the version
// check must consult the classifier, the classifier must never be fatal, and
// the other checks must not be exempted.
func TestStaticChecksVersionCheckGatedOnDocsOnly(t *testing.T) {
	steps := staticChecksSteps(t)
	gate := "steps." + docsOnlyStepID + ".outputs.docs_only != 'true'"

	for _, step := range steps {
		switch step.ID {
		case "version-check":
			if !strings.Contains(step.If, gate) {
				t.Errorf("version-check if: %q does not contain %q", step.If, gate)
			}
		case docsOnlyStepID:
			if !step.ContinueOnError {
				t.Errorf("step %q must set continue-on-error so a crash runs the check instead of failing the job", docsOnlyStepID)
			}
			for _, key := range []string{"GH_TOKEN", "REPOSITORY", "PR_NUMBER", "CHANGED_FILES"} {
				if step.Env[key] == "" {
					t.Errorf("step %q is missing env %s", docsOnlyStepID, key)
				}
			}
		default:
			if strings.Contains(step.If, docsOnlyStepID) {
				t.Errorf("step %q must not be exempted on docs-only PRs", step.ID)
			}
		}
	}
}
