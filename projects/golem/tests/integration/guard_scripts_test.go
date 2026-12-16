//go:build integration && linux

package integration

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/tests/harness"
)

// The guards under test live in .github/scripts at the repository root, which
// is outside the directory mounted into the build container, so they cannot be
// exercised by the unit suite. They are covered here instead, and the location
// of the repository root is supplied explicitly by GOLEM_REPO_ROOT (set by
// tasks/integration.yml for both the host and containerised runs).
//
// Resolution deliberately FAILS rather than skips when the root cannot be
// found. These tests guard controls whose whole failure mode is passing while
// the property sits unprotected; a guard test that silently skips itself would
// reproduce the very defect it exists to prevent.

// repoRootForGuards returns the repository root that holds .github/scripts.
// The resolution rules live in harness.RepoRoot so the docs-agreement package,
// which runs without a golem binary, resolves the root the same way.
func repoRootForGuards(t *testing.T) string {
	t.Helper()
	return harness.RepoRoot(t)
}

// guardScript returns the absolute path of a guard script in .github/scripts.
func guardScript(t *testing.T, name string) string {
	t.Helper()

	path := filepath.Join(repoRootForGuards(t), ".github", "scripts", name)
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("guard script %s not found: %v", name, err)
	}
	return path
}

// runGuard executes a guard script and reports its combined output and whether
// it failed. The scripts are invoked through bash so that a read-only mount
// without the execute bit still works.
func runGuard(t *testing.T, script string, args ...string) (string, bool) {
	t.Helper()

	cmd := exec.Command("bash", append([]string{script}, args...)...)
	out, err := cmd.CombinedOutput()
	return string(out), err != nil
}

const (
	taskAlwaysRunsScript = "assert-task-always-runs.sh"

	// Shape of build-cli once: `generates:` with no `sources:`, which
	// go-task does not fingerprint at all. It runs every time by accident.
	generatesOnlyTaskfile = `version: "3"
tasks:
  build-cli:
    desc: Builds the CLI
    generates:
      - artifacts/projects/golem
    cmds:
      - cmd: echo build
`

	// The accident switched off: adding `sources:` makes the task skippable.
	fingerprintedTaskfile = `version: "3"
tasks:
  build-cli:
    desc: Builds the CLI
    sources:
      - projects/golem/**/*.go
    generates:
      - artifacts/projects/golem
    cmds:
      - cmd: echo build
`

	// The guarded shape: the up-to-date check is disabled explicitly, so the
	// `sources:` line above is inert rather than fatal.
	guardedTaskfile = `version: "3"
tasks:
  build-cli:
    desc: Builds the CLI
    method: none
    sources:
      - projects/golem/**/*.go
    generates:
      - artifacts/projects/golem
    cmds:
      - cmd: echo build
`
)

func TestAssertTaskAlwaysRuns(t *testing.T) {
	script := guardScript(t, taskAlwaysRunsScript)

	tests := []struct {
		name        string
		taskfile    string
		tasks       []string
		wantFailure bool
		wantOutput  string
	}{
		{
			name:        "method none declared",
			taskfile:    guardedTaskfile,
			tasks:       []string{"build-cli"},
			wantFailure: false,
			wantOutput:  "declares method: none",
		},
		{
			name:        "fingerprinted without method none",
			taskfile:    fingerprintedTaskfile,
			tasks:       []string{"build-cli"},
			wantFailure: true,
			wantOutput:  "TASK IS SKIPPABLE",
		},
		{
			name:        "generates only without method none",
			taskfile:    generatesOnlyTaskfile,
			tasks:       []string{"build-cli"},
			wantFailure: true,
			wantOutput:  "TASK IS SKIPPABLE",
		},
		{
			name: "explicit checksum method",
			taskfile: `version: "3"
tasks:
  build-cli:
    method: checksum
    sources:
      - a
    generates:
      - b
    cmds:
      - cmd: echo build
`,
			tasks:       []string{"build-cli"},
			wantFailure: true,
			wantOutput:  "TASK IS SKIPPABLE",
		},
		{
			name:        "guarded task absent",
			taskfile:    guardedTaskfile,
			tasks:       []string{"sync-instructions"},
			wantFailure: true,
			wantOutput:  "GUARDED TASK NOT FOUND",
		},
		{
			name: "method none outside the tasks section does not count",
			taskfile: `version: "3"
vars:
  build-cli:
    method: none
tasks:
  build-cli:
    generates:
      - b
    cmds:
      - cmd: echo build
`,
			tasks:       []string{"build-cli"},
			wantFailure: true,
			wantOutput:  "TASK IS SKIPPABLE",
		},
		{
			name: "method none on a sibling task does not count",
			taskfile: `version: "3"
tasks:
  sync-instructions:
    method: none
    cmds:
      - cmd: echo sync
  build-cli:
    generates:
      - b
    cmds:
      - cmd: echo build
`,
			tasks:       []string{"build-cli"},
			wantFailure: true,
			wantOutput:  "TASK IS SKIPPABLE",
		},
		{
			name: "every named task is checked, not just the first",
			taskfile: `version: "3"
tasks:
  sync-instructions:
    method: none
    cmds:
      - cmd: echo sync
  build-cli:
    generates:
      - b
    cmds:
      - cmd: echo build
`,
			tasks:       []string{"sync-instructions", "build-cli"},
			wantFailure: true,
			wantOutput:  "TASK IS SKIPPABLE: build-cli",
		},
		{
			name: "all named tasks guarded",
			taskfile: `version: "3"
tasks:
  sync-instructions:
    method: none
    cmds:
      - cmd: echo sync
  build-cli:
    method: none
    generates:
      - b
    cmds:
      - cmd: echo build
`,
			tasks:       []string{"sync-instructions", "build-cli"},
			wantFailure: false,
			wantOutput:  "declares method: none",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "taskfile.yml")
			writeFile(t, path, tc.taskfile)

			out, failed := runGuard(t, script, append([]string{path}, tc.tasks...)...)

			if failed != tc.wantFailure {
				t.Fatalf("guard failure = %v, want %v\noutput:\n%s", failed, tc.wantFailure, out)
			}
			if !strings.Contains(out, tc.wantOutput) {
				t.Errorf("output does not contain %q\noutput:\n%s", tc.wantOutput, out)
			}
		})
	}
}

func TestAssertTaskAlwaysRunsFailsClosed(t *testing.T) {
	script := guardScript(t, taskAlwaysRunsScript)

	tests := []struct {
		name       string
		args       []string
		wantOutput string
	}{
		{
			name:       "unreadable taskfile",
			args:       []string{filepath.Join(t.TempDir(), "absent.yml"), "build-cli"},
			wantOutput: "cannot read taskfile",
		},
		{
			name:       "no task named",
			args:       []string{filepath.Join(t.TempDir(), "absent.yml")},
			wantOutput: "usage:",
		},
		{
			name:       "no arguments",
			args:       nil,
			wantOutput: "usage:",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			out, failed := runGuard(t, script, tc.args...)

			if !failed {
				t.Fatalf("guard passed on %s; it must fail closed\noutput:\n%s", tc.name, out)
			}
			if !strings.Contains(out, tc.wantOutput) {
				t.Errorf("output does not contain %q\noutput:\n%s", tc.wantOutput, out)
			}
		})
	}
}

// TestRepositoryTasksAlwaysRun applies the guard to the real root taskfile.
// The synthetic cases above prove the guard detects a violation; this one
// proves this repository is not currently violating it.
func TestRepositoryTasksAlwaysRun(t *testing.T) {
	script := guardScript(t, taskAlwaysRunsScript)
	taskfile := filepath.Join(repoRootForGuards(t), "taskfile.yml")

	out, failed := runGuard(t, script, taskfile, "build-cli")
	if failed {
		t.Fatalf("root taskfile has a skippable guarded task:\n%s", out)
	}
}
