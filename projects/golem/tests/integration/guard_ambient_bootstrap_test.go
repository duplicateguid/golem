//go:build integration && linux

package integration

import (
	"path/filepath"
	"strings"
	"testing"
)

const ambientBootstrapScript = "assert-bootstrap-not-from-path.sh"

// TestAssertBootstrapNotFromPath exercises the guard against synthetic
// taskfiles. Each "want failure" case is a shape that would silently restore
// the ambient compiler described above: the build would still succeed and no
// output would change, which is precisely why a review comment is not enough.
func TestAssertBootstrapNotFromPath(t *testing.T) {
	script := guardScript(t, ambientBootstrapScript)

	tests := []struct {
		name        string
		taskfile    string
		wantFailure bool
		wantOutput  string
	}{
		{
			name: "pinned bootstrap",
			taskfile: `version: "3"
tasks:
  build-cli:
    cmds:
      - cmd: "{{.GOLEM_BOOTSTRAP}}" build go golem
`,
		},
		{
			name: "bare golem invocation",
			taskfile: `version: "3"
tasks:
  build-cli:
    cmds:
      - cmd: gol build go golem
`,
			wantFailure: true,
			wantOutput:  "AMBIENT BOOTSTRAP COMPILER",
		},
		{
			name: "bare gol-dev invocation",
			taskfile: `version: "3"
tasks:
  build-cli:
    cmds:
      - cmd: gol-dev build go golem
`,
			wantFailure: true,
			wantOutput:  "AMBIENT BOOTSTRAP COMPILER",
		},
		{
			name: "bare invocation hidden in a shell variable",
			taskfile: `version: "3"
tasks:
  build-cli:
    cmds:
      - cmd: |
          ARGS="gol build go golem"
          $ARGS
`,
			wantFailure: true,
			wantOutput:  "AMBIENT BOOTSTRAP COMPILER",
		},
		{
			name: "bare plugin invocation",
			taskfile: `version: "3"
tasks:
  build-plugin:
    cmds:
      - cmd: |
          gol build plugin report --verbose
`,
			wantFailure: true,
			wantOutput:  "AMBIENT BOOTSTRAP COMPILER",
		},
		{
			name: "comment describing the old form",
			taskfile: `version: "3"
tasks:
  build-cli:
    # This used to run ` + "`gol build go golem`" + `, resolving PATH.
    cmds:
      - cmd: "{{.GOLEM_BOOTSTRAP}}" build go golem
`,
		},
		{
			name: "desc mentioning the old form",
			taskfile: `version: "3"
tasks:
  build-cli:
    desc: Replaces the old golem build go invocation
    cmds:
      - cmd: "{{.GOLEM_BOOTSTRAP}}" build go golem
`,
		},
		{
			name: "artifact path is not an invocation",
			taskfile: `version: "3"
tasks:
  install:
    cmds:
      - cmd: cp artifacts/projects/golem/gol build/output/golem
`,
		},
		{
			name: "trailing golem argument is not an invocation",
			taskfile: `version: "3"
tasks:
  build-cli:
    cmds:
      - cmd: |
          echo "Running: $BOOTSTRAP build go golem $*"
          "$BOOTSTRAP" build go golem "$@"
`,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "taskfile.yml")
			writeFile(t, path, tc.taskfile)

			out, failed := runGuard(t, script, path)

			if failed != tc.wantFailure {
				t.Fatalf("guard failure = %v, want %v\noutput:\n%s", failed, tc.wantFailure, out)
			}
			if tc.wantOutput != "" && !strings.Contains(out, tc.wantOutput) {
				t.Fatalf("output does not mention %q\noutput:\n%s", tc.wantOutput, out)
			}
		})
	}
}

// TestAssertBootstrapNotFromPathFailsClosed pins the behaviour that matters
// most when the guard itself is what breaks: an unusable input must fail, never
// pass quietly. ENOTDIR is used rather than chmod because CI runs as uid 0,
// where chmod produces no permission error at all.
func TestAssertBootstrapNotFromPathFailsClosed(t *testing.T) {
	script := guardScript(t, ambientBootstrapScript)

	regularFile := filepath.Join(t.TempDir(), "not-a-dir")
	writeFile(t, regularFile, "")

	tests := []struct {
		name string
		args []string
	}{
		{name: "no arguments", args: nil},
		{name: "too many arguments", args: []string{"a", "b"}},
		{name: "missing taskfile", args: []string{filepath.Join(t.TempDir(), "absent.yml")}},
		{name: "unreadable path under a regular file", args: []string{filepath.Join(regularFile, "taskfile.yml")}},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if _, failed := runGuard(t, script, tc.args...); !failed {
				t.Fatal("guard passed on an unusable input; it must fail closed")
			}
		})
	}
}

// TestRepositoryBuildTasksUsePinnedBootstrap is the guard applied to the real
// root taskfile. It fails on any commit where a build task resolves the CLI
// through PATH — the state this repository was once in, where
// /usr/bin/gol was rewritten by whichever worktree ran `task replace-cli`
// last and the compiler could change midway through a verification run.
func TestRepositoryBuildTasksUsePinnedBootstrap(t *testing.T) {
	script := guardScript(t, ambientBootstrapScript)
	taskfile := filepath.Join(repoRootForGuards(t), "taskfile.yml")

	out, failed := runGuard(t, script, taskfile)
	if failed {
		t.Fatalf("root taskfile compiles the CLI with a PATH-resolved golem:\n%s", out)
	}
}
