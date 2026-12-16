//go:build integration && linux

package integration

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// Workflow guards decode the YAML into these types rather than grepping the
// file. A string search is satisfied by a comment, by a step behind `if:
// false`, or by a step whose failure `continue-on-error` swallows; decoding
// the step is what tells a step that runs and gates from one that only exists.

// jobStep is every field of a step that decides whether it runs, whether
// its failure fails the job, and what it does.
type jobStep struct {
	Name             string            `yaml:"name"`
	ID               string            `yaml:"id"`
	If               string            `yaml:"if"`
	ContinueOnError  any               `yaml:"continue-on-error"`
	Shell            string            `yaml:"shell"`
	Uses             string            `yaml:"uses"`
	With             map[string]string `yaml:"with"`
	Env              map[string]string `yaml:"env"`
	WorkingDirectory string            `yaml:"working-directory"`
	Run              string            `yaml:"run"`
}

// workflowJob is the subset of a job the guards read.
type workflowJob struct {
	If          string            `yaml:"if"`
	Permissions map[string]string `yaml:"permissions"`
	Env         map[string]string `yaml:"env"`
	Steps       []jobStep         `yaml:"steps"`
}

// workflowFile is the subset of a workflow file the guards read.
type workflowFile struct {
	Env  map[string]string      `yaml:"env"`
	Jobs map[string]workflowJob `yaml:"jobs"`
}

// continuesOnError reports whether the step's failure may leave its job green.
// Anything but an absent or literal false value counts, including an
// expression, which can evaluate to true.
func (s jobStep) continuesOnError() bool {
	return s.ContinueOnError != nil && s.ContinueOnError != false
}

// label names the step in a failure message.
func (s jobStep) label() string {
	if s.Name != "" {
		return s.Name
	}
	if s.Uses != "" {
		return s.Uses
	}
	return s.ID
}

// commands returns the step's run: script as the commands it executes.
func (s jobStep) commands() []string {
	return scriptCommands(s.Run)
}

// readWorkflowFile decodes .github/workflows/<file>.
func readWorkflowFile(t *testing.T, file string) workflowFile {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(repoRootForGuards(t), ".github", "workflows", file))
	if err != nil {
		t.Fatal(err)
	}
	var workflow workflowFile
	if err := yaml.Unmarshal(raw, &workflow); err != nil {
		t.Fatalf("parsing %s: %v", file, err)
	}
	return workflow
}

// readWorkflowJob decodes one job of .github/workflows/<file>.
func readWorkflowJob(t *testing.T, file, job string) workflowJob {
	t.Helper()
	j, ok := readWorkflowFile(t, file).Jobs[job]
	if !ok {
		t.Fatalf("missing job %q in %s", job, file)
	}
	return j
}

type indexedStep struct {
	index int
	step  jobStep
}

// findJobStep returns the single step of job that match accepts. Zero matches and
// several both fail: a guard pinned to "the" step must not silently pick one.
func findJobStep(t *testing.T, job workflowJob, what string, match func(jobStep) bool) indexedStep {
	t.Helper()
	found := indexedStep{index: -1}
	for i, s := range job.Steps {
		if !match(s) {
			continue
		}
		if found.index >= 0 {
			t.Fatalf("more than one step is %s: %q (index %d) and %q (index %d)",
				what, found.step.label(), found.index, s.label(), i)
		}
		found = indexedStep{index: i, step: s}
	}
	if found.index < 0 {
		t.Fatalf("no step is %s", what)
	}
	return found
}

func stepNamed(name string) func(jobStep) bool {
	return func(s jobStep) bool { return s.Name == name }
}

func stepUses(prefix string) func(jobStep) bool {
	return func(s jobStep) bool { return strings.HasPrefix(s.Uses, prefix) }
}

// requireUnconditional fails unless the step runs whenever its job does and
// its failure fails the job.
func requireUnconditional(t *testing.T, where string, s indexedStep) {
	t.Helper()
	if s.step.If != "" {
		t.Errorf("%s: step %q only runs `if: %s`; it must run on every run of its job", where, s.step.label(), s.step.If)
	}
	requireFailsTheJob(t, where, s)
}

// requireFailsTheJob fails when the step sets continue-on-error.
func requireFailsTheJob(t *testing.T, where string, s indexedStep) {
	t.Helper()
	if s.step.continuesOnError() {
		t.Errorf("%s: step %q sets continue-on-error: %v, so its failure cannot stop the job",
			where, s.step.label(), s.step.ContinueOnError)
	}
}

// requireBefore fails unless first runs before second in the same job.
func requireBefore(t *testing.T, where string, first, second indexedStep) {
	t.Helper()
	if first.index >= second.index {
		t.Errorf("%s: step %q (index %d) must run before %q (index %d)",
			where, first.step.label(), first.index, second.step.label(), second.index)
	}
}

// scriptCommands splits a run: script into the commands it executes: comment
// and blank lines are dropped, backslash-continued lines are joined, and each
// command is trimmed. Text that survives only in a comment is therefore not a
// command.
func scriptCommands(run string) []string {
	var cmds []string
	var pending strings.Builder
	for _, raw := range strings.Split(run, "\n") {
		line := strings.TrimSpace(raw)
		if pending.Len() == 0 && (line == "" || strings.HasPrefix(line, "#")) {
			continue
		}
		if cont, ok := strings.CutSuffix(line, `\`); ok {
			_, _ = pending.WriteString(cont)
			_, _ = pending.WriteString(" ")
			continue
		}
		_, _ = pending.WriteString(line)
		cmds = append(cmds, strings.Join(strings.Fields(pending.String()), " "))
		pending.Reset()
	}
	if pending.Len() > 0 {
		cmds = append(cmds, strings.Join(strings.Fields(pending.String()), " "))
	}
	return cmds
}

// hasCommand reports whether cmds holds a command equal to want.
func hasCommand(cmds []string, want string) bool {
	for _, c := range cmds {
		if c == want {
			return true
		}
	}
	return false
}

// commandsMention reports whether any command contains fragment.
func commandsMention(cmds []string, fragment string) bool {
	for _, c := range cmds {
		if strings.Contains(c, fragment) {
			return true
		}
	}
	return false
}

func TestScriptCommands(t *testing.T) {
	cases := []struct {
		name string
		run  string
		want []string
	}{
		{name: "empty", run: ""},
		{name: "comments and blanks dropped", run: "# docker run x\n\n  echo hi  \n", want: []string{"echo hi"}},
		{name: "continuation joined", run: "docker run --rm \\\n  --user 1 \\\n  img arg\n", want: []string{"docker run --rm --user 1 img arg"}},
		{name: "comment inside a continuation is kept", run: "a \\\n# b\nc\n", want: []string{"a # b", "c"}},
		{name: "trailing continuation", run: "a \\", want: []string{"a"}},
		{name: "indented comment", run: "    # set -euo pipefail\nset -e\n", want: []string{"set -e"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := scriptCommands(tc.run)
			if strings.Join(got, "\n") != strings.Join(tc.want, "\n") || len(got) != len(tc.want) {
				t.Fatalf("scriptCommands(%q) = %q, want %q", tc.run, got, tc.want)
			}
		})
	}
}
