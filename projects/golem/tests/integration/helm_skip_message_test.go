//go:build integration && linux

package integration

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/tests/harness"
)

// When helm is absent the merge-equivalence tier skips, and the skip message
// names the command that runs it anyway. That message is the whole difference
// between an honest skip and the silent one — it is what a
// developer who hits the skip locally actually acts on.
//
// It shipped naming `task test:helm-equivalence`, a namespace this repo does not
// have. Following it produced:
//
//	task: Task "test:helm-equivalence" does not exist
//
// An escape hatch that names a non-existent target is worse than no escape
// hatch: it reads as verified, so the developer doubts their setup rather than
// the message. The same class as a comment pointing one hop off target.
//
// Nothing connected the message to the taskfile — one is a Go string, the other
// is YAML in another tree — so the name was free to be wrong from the moment it
// was written, and was. This test is that connection.
//
// It deliberately reads BOTH sides rather than restating either: the expected
// name comes out of the Go source, the available names come out of taskfile.yml.
// A test that hard-coded "helm-equivalence" would just be a third copy of the
// string, and the third copy can be wrong too.
//
// It fails rather than skips when a file cannot be read, for the reason
// guard_scripts_test.go gives: a drift check that quietly skips itself is the
// defect it exists to prevent.
//
// Verified against two mutations, one per direction, because a guard that only
// catches one side is half a guard:
//
//	MUTANT-MSG-STALE     const restored to "task test:helm-equivalence"
//	                     (the value that actually shipped) -> FAIL. This is the
//	                     defect reproduced, not a hypothetical.
//	MUTANT-TASK-RENAMED  taskfile.yml `helm-equivalence:` renamed to
//	                     `helm-equiv:` -> FAIL. This is the future case: the
//	                     message goes stale without anyone touching the message.
//
// Do not "simplify" this by comparing against a literal "helm-equivalence".
// That makes the test a third copy of the string, and a third copy can be wrong
// in exactly the way the first one was.

// topLevelTaskRe matches a top-level task key in taskfile.yml: exactly two
// spaces of indentation under `tasks:`, then a name, then a colon. Deeper
// indentation is a task's properties (desc, cmds), not a task name.
var topLevelTaskRe = regexp.MustCompile(`(?m)^  ([a-zA-Z0-9_:-]+):`)

// nextTopLevelKeyRe matches the first line of the next top-level YAML key: any
// line that starts with neither whitespace nor a comment.
var nextTopLevelKeyRe = regexp.MustCompile(`(?m)^[^\s#]`)

// tasksSection returns the body of the top-level `tasks:` key in taskfile.yml,
// bounded at BOTH ends. Scoping matters: `vars:` and `includes:` use the same
// two-space indentation, so matching the whole file would let a *variable*
// named helm-equivalence satisfy a guard about a *task*. That is the same
// wrong-thing-matched defect this file exists to catch, one level up — and it
// applies just as much to a `vars:` block declared AFTER `tasks:`, which YAML
// and go-task both allow, so the section ends at the next top-level key.
func tasksSection(t *testing.T, taskfile []byte, path string) []byte {
	t.Helper()

	marker := []byte("\ntasks:\n")
	idx := bytes.Index(taskfile, marker)
	if idx < 0 {
		t.Fatalf("no top-level `tasks:` key in %s", path)
	}
	section := taskfile[idx+len(marker):]
	if next := nextTopLevelKeyRe.FindIndex(section); next != nil {
		return section[:next[0]]
	}
	return section
}

// TestTasksSectionIsBoundedByTopLevelKeys pins the scoping tasksSection claims:
// a two-space key outside `tasks:` — before or after it — is never a task.
func TestTasksSectionIsBoundedByTopLevelKeys(t *testing.T) {
	cases := []struct {
		name     string
		taskfile string
		want     []string
	}{
		{
			name:     "vars before tasks",
			taskfile: "version: \"3\"\nvars:\n  helm-equivalence: x\ntasks:\n  build:\n    cmds: []\n",
			want:     []string{"build"},
		},
		{
			name:     "vars after tasks",
			taskfile: "version: \"3\"\ntasks:\n  build:\n    cmds: []\nvars:\n  helm-equivalence: x\n",
			want:     []string{"build"},
		},
		{
			name:     "comment and blank line inside tasks",
			taskfile: "tasks:\n  build:\n    cmds: []\n\n# section\n  test:\n    cmds: []\n",
			want:     []string{"build", "test"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var got []string
			for _, m := range topLevelTaskRe.FindAllSubmatch(tasksSection(t, []byte("\n"+tc.taskfile), tc.name), -1) {
				got = append(got, string(m[1]))
			}
			if strings.Join(got, ",") != strings.Join(tc.want, ",") {
				t.Fatalf("tasks = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestSkipMessageNamesARealTask(t *testing.T) {
	root := repoRootForGuards(t)

	command := harness.HelmEquivalenceTask(t, root)

	// The const holds a full command ("task helm-equivalence"); the taskfile
	// declares only the name.
	name := strings.TrimSpace(strings.TrimPrefix(command, "task "))
	if name == command {
		t.Fatalf("helmEquivalenceTask = %q, want a command beginning with %q", command, "task ")
	}

	taskfilePath := filepath.Join(root, "taskfile.yml")
	taskfile, err := os.ReadFile(taskfilePath) //nolint:gosec // path derived from the repo root
	if err != nil {
		t.Fatalf("reading %s: %v", taskfilePath, err)
	}

	declared := make(map[string]bool)
	for _, m := range topLevelTaskRe.FindAllSubmatch(tasksSection(t, taskfile, taskfilePath), -1) {
		declared[string(m[1])] = true
	}
	if len(declared) == 0 {
		t.Fatalf("no top-level tasks parsed out of %s; the guard cannot check anything", taskfilePath)
	}

	if !declared[name] {
		t.Fatalf("the helm-equivalence skip message tells developers to run %q, "+
			"but taskfile.yml declares no task named %q.\n"+
			"A developer who hits the skip and follows that instruction gets "+
			"`task: Task %q does not exist`, which reads as a broken checkout "+
			"rather than a wrong message. Fix the const or the taskfile so they agree.",
			command, name, name)
	}
}
