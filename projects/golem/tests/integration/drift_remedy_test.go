//go:build integration && linux

package integration

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"udit.ca/golem/tests/harness"
)

// The drift preflight names the commands that resolve the drift it found.
// With --fail-on-drift every command fails until the drift is gone, so a
// printed remedy that does not clear it leaves a CI that has opted into the
// gate failing for good. These tests run each printed remedy through the real
// binary and require the gate to pass afterwards.

// printedRemedyRe captures each command the drift message names.
var printedRemedyRe = regexp.MustCompile("`(gol [^`]+)`")

// driftGateEnv re-enables the preflight the integration runner disables, so
// the drift check runs. It is appended last, so it is the effective value.
var driftGateEnv = []string{"GOLEM_SKIP_PREFLIGHT=0"}

// driftRemedyCase is one drifted workspace and the remedies to try on it.
type driftRemedyCase struct {
	name string
	// setup writes the drifted workspace into root.
	setup func(t *testing.T, root string)
	// printed lists the commands the drift message must name, in order.
	printed []string
	// remedies lists, for each independent attempt, the printed commands run
	// in sequence from a fresh copy of the workspace.
	remedies [][]string
}

// The cases are built by the binary under test rather than taken from a
// release's tree: a release's stale task bodies upgrade only under a CLI whose
// version is ordered after it, which a `dev` build is not. The upgrade of a
// release's tree is covered by the unit tier (TestUpdateUpgradesReleasedTaskfile).
func TestPrintedDriftRemediesClearDrift(t *testing.T) {
	const (
		refresh         = "gol generate all --update"
		updateWorkspace = "gol update workspace"
	)
	cases := []driftRemedyCase{
		{
			name:     "managed gitignore entry removed",
			setup:    generatedWithoutGitignoreEntry,
			printed:  []string{updateWorkspace},
			remedies: [][]string{{updateWorkspace}, {refresh}},
		},
		{
			name: "gitignore entry removed and a file deleted",
			setup: func(t *testing.T, root string) {
				generatedWithoutGitignoreEntry(t, root)
				if err := os.Remove(filepath.Join(root, ".github", "workflows", "documentation.yaml")); err != nil {
					t.Fatalf("removing a generated file: %v", err)
				}
			},
			printed:  []string{updateWorkspace},
			remedies: [][]string{{updateWorkspace}},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for _, sequence := range tc.remedies {
				root := driftedWorkspace(t, tc)
				for _, remedy := range sequence {
					runRemedy(t, root, remedy)
				}
				if out, code := runDriftGate(t, root); code != 0 {
					t.Fatalf("drift remains after %v (exit %d):\n%s", sequence, code, out)
				}
			}
		})
	}
}

// driftedWorkspace sets up tc's workspace and checks the gate fails on it,
// printing exactly tc.printed.
func driftedWorkspace(t *testing.T, tc driftRemedyCase) string {
	t.Helper()
	root := filepath.Join(t.TempDir(), harness.FixtureRepoName)
	tc.setup(t, root)
	commitAll(t, root)
	out, code := runDriftGate(t, root)
	if code == 0 {
		t.Fatalf("the gate passed before any remedy:\n%s", out)
	}
	var printed []string
	for _, m := range printedRemedyRe.FindAllStringSubmatch(out, -1) {
		printed = append(printed, m[1])
	}
	if strings.Join(printed, "|") != strings.Join(tc.printed, "|") {
		t.Fatalf("printed remedies = %q, want %q:\n%s", printed, tc.printed, out)
	}
	return root
}

// runDriftGate runs a command that performs nothing but the drift check, with
// the gate on.
func runDriftGate(t *testing.T, root string) (string, int) {
	t.Helper()
	return runGolemEnv(t, root, driftGateEnv, "version", "--fail-on-drift")
}

// runRemedy runs a printed remedy. update workspace reviews its changes in a
// terminal, so the non-interactive run accepts them with --yes, as a user
// accepting every suggestion would.
func runRemedy(t *testing.T, root, remedy string) {
	t.Helper()
	args := strings.Fields(strings.TrimPrefix(remedy, "gol "))
	if remedy == "gol update workspace" {
		args = append(args, "--yes")
	}
	if out, code := runGolemWithExit(t, root, args...); code != 0 {
		t.Fatalf("%s exited %d:\n%s", remedy, code, out)
	}
}

// writeReleaseInputs writes the fixture repository the release fixtures were
// generated from, with nothing generated.
func writeReleaseInputs(t *testing.T, root string) {
	t.Helper()
	for rel, content := range harness.FixtureRepoInputs {
		path := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("mkdir for %s: %v", rel, err)
		}
		writeFile(t, path, content)
	}
}

// generatedWithoutGitignoreEntry generates the fixture repository with the
// binary under test, then deletes one entry from the managed .gitignore block.
func generatedWithoutGitignoreEntry(t *testing.T, root string) {
	t.Helper()
	writeReleaseInputs(t, root)
	commitAll(t, root)
	if out, code := runGolemWithExit(t, root, "generate", "all"); code != 0 {
		t.Fatalf("generate all exited %d:\n%s", code, out)
	}
	path := filepath.Join(root, ".gitignore")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading .gitignore: %v", err)
	}
	const entry = "artifacts/\n"
	if !strings.Contains(string(data), entry) {
		t.Fatalf("the generated .gitignore has no %q entry:\n%s", entry, data)
	}
	writeFile(t, path, strings.Replace(string(data), entry, "", 1))
}

// commitAll makes root a git repository whose every file is committed.
func commitAll(t *testing.T, root string) {
	t.Helper()
	for _, args := range [][]string{
		{"init", "-q"},
		{"add", "-A"},
		{"-c", "user.email=test@test.com", "-c", "user.name=test", "-c", "commit.gpgSign=false", "commit", "-q", "--allow-empty", "-m", "fixture"},
	} {
		cmd := exec.Command("git", args...)
		cmd.Dir = root
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
}

// TestFilesGolemDidNotGenerateAreNotDrift runs the gate on repositories golem
// wrote nothing, or nothing of the file in question, in.
func TestFilesGolemDidNotGenerateAreNotDrift(t *testing.T) {
	cases := []struct {
		name  string
		setup func(t *testing.T, root string)
	}{
		{name: "never generated", setup: writeReleaseInputs},
		{
			name: "hand-written workflow",
			setup: func(t *testing.T, root string) {
				writeReleaseInputs(t, root)
				dir := filepath.Join(root, ".github", "workflows")
				if err := os.MkdirAll(dir, 0o755); err != nil {
					t.Fatalf("mkdir: %v", err)
				}
				writeFile(t, filepath.Join(dir, "ci.yaml"), "name: ci\non: [push]\n")
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := filepath.Join(t.TempDir(), harness.FixtureRepoName)
			tc.setup(t, root)
			commitAll(t, root)
			if out, code := runDriftGate(t, root); code != 0 {
				t.Fatalf("the drift gate failed (exit %d):\n%s", code, out)
			}
		})
	}
}
