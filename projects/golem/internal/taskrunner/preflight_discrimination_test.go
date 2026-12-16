package taskrunner

import (
	"os"
	"path/filepath"
	"testing"
)

// These tests were added after a mutation audit found that CheckTaskExists was
// executed at 99.6% statement coverage while three of its load-bearing
// properties could be removed without any test failing. Each test below records
// the exact mutation it was verified against, because a test that cannot fail
// is indistinguishable from one that can until someone tries.

// markerTaskBin installs a fake `task` whose OUTPUT DEPENDS ON ITS WORKING
// DIRECTORY: it reads the task name from a "marker" file in the current
// directory. That dependency is the whole point — it is what makes cmd.Dir
// observable to a test.
//
// The pre-existing TestCheckTaskExists_CmdDir asserts cmd.Dir with a fake that
// echoes the same JSON no matter where it runs, so the property it is named for
// is invisible through the fixture it uses to observe it. Deleting BOTH
// `cmd.Dir = dir` assignments in CheckTaskExists left the package green.
func markerTaskBin(t *testing.T, script string) {
	t.Helper()
	fakeTaskBin(t, script)
}

// writeMarker creates the cwd-sensitive marker the fake `task` reads.
func writeMarker(t *testing.T, dir, name string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "marker"), []byte(name), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestCheckTaskExists_RunsInDir pins that BOTH `task` invocations run in the
// caller's dir rather than the test process's working directory.
//
// Two subtests are required because the two assignments are on independent
// paths and neither alone is observable:
//
//   - MUTANT-DIR-JSON (delete `cmd.Dir = dir` at the --json invocation): caught
//     only by "json branch", and only because the text fallback is arranged to
//     return a non-matching listing. If the fallback instead FAILED, the
//     fail-open `return nil` would rescue the mutant and the subtest would pass.
//   - MUTANT-DIR-TEXT (delete `cmd.Dir = dir` at the text invocation): caught
//     only by "text fallback", since the JSON branch would otherwise answer
//     first and never reach it.
//
// Both mutations were confirmed to fail this test and to leave the rest of the
// package green.
func TestCheckTaskExists_RunsInDir(t *testing.T) {
	// Reports the marker as a task in JSON, and a task that never matches in
	// text mode. The text mode must SUCCEED and not match: if it exited
	// non-zero, CheckTaskExists' fail-open path would return nil and hide a
	// broken JSON invocation.
	const jsonReadsCwd = `#!/bin/sh
name=$(cat ./marker 2>/dev/null || echo NO-MARKER)
if echo "$@" | grep -q -- '--json'; then
  printf '{"tasks":{"%s":{"name":"%s"}}}\n' "$name" "$name"
  exit 0
fi
echo "* never-matches: text listing"
`
	// Fails the JSON probe outright so resolution must fall through to text,
	// where the marker is read.
	const textReadsCwd = `#!/bin/sh
if echo "$@" | grep -q -- '--json'; then exit 1; fi
name=$(cat ./marker 2>/dev/null || echo NO-MARKER)
echo "* ${name}: text listing"
`

	tests := []struct {
		name   string
		script string
	}{
		{name: "json branch", script: jsonReadsCwd},
		{name: "text fallback", script: textReadsCwd},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			markerTaskBin(t, tt.script)
			dir := t.TempDir()
			writeMarker(t, dir, "mytask")

			// Resolves only if `task` ran inside dir and saw the marker.
			if err := CheckTaskExists(dir, "mytask"); err != nil {
				t.Fatalf("expected mytask to resolve from dir, got %v", err)
			}

			// The negative half: the same fake in a dir with NO marker must
			// report the task missing. Without it, a CheckTaskExists that
			// unconditionally returned nil would satisfy the assertion above.
			if err := CheckTaskExists(t.TempDir(), "mytask"); err == nil {
				t.Fatal("expected an error when the dir has no marker, got nil")
			}
		})
	}
}

// TestCheckTaskExists_RequiresExactName pins the two guards that stop a task
// name from matching a DIFFERENT task that merely contains it: the `%q`
// quoting on the JSON path and the `name == taskName` comparison on the text
// path.
//
// Both survived mutation at 99.6% coverage, and both are load-bearing. With
// either removed, CheckTaskExists(dir, "build") returns nil against a taskfile
// that defines only "build-all" — a false "the task exists" that lets preflight
// pass and defers the failure to the run, where the error is worse.
//
// This is the same substring-collision class seen before, where a `FileExists(`
// search matched inside `overrideFileExists(` and inflated a call-site count.
//
// Verified against:
//   - MUTANT-JSON-UNQUOTED: `strings.Contains(string(out), taskName)` in place
//     of the fmt.Sprintf("%q", taskName) form — caught by "json substring".
//   - MUTANT-TEXT-PREFIX: `strings.HasPrefix(name, taskName)` in place of
//     `name == taskName` — caught by "text substring".
func TestCheckTaskExists_RequiresExactName(t *testing.T) {
	// Offers only "build-all" over JSON; text mode succeeds with a listing that
	// also offers only "build-all".
	const jsonBuildAll = `#!/bin/sh
if echo "$@" | grep -q -- '--json'; then
  echo '{"tasks":{"build-all":{"name":"build-all"}}}'
  exit 0
fi
echo "* build-all: build everything"
`
	// Forces the text path by failing the JSON probe.
	const textBuildAll = `#!/bin/sh
if echo "$@" | grep -q -- '--json'; then exit 1; fi
echo "* build-all: build everything"
`

	tests := []struct {
		name   string
		script string
	}{
		{name: "json substring", script: jsonBuildAll},
		{name: "text substring", script: textBuildAll},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fakeTaskBin(t, tt.script)
			dir := t.TempDir()

			// "build" is a prefix of the only defined task, "build-all".
			if err := CheckTaskExists(dir, "build"); err == nil {
				t.Fatal(`expected "build" to be reported missing when only "build-all" is defined, got nil`)
			}

			// The control: the task that IS defined must still resolve, so the
			// assertion above cannot be satisfied by a blanket rejection.
			if err := CheckTaskExists(dir, "build-all"); err != nil {
				t.Fatalf("expected build-all to resolve, got %v", err)
			}
		})
	}
}
