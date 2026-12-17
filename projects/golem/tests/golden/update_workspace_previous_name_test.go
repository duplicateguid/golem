//go:build golden && linux

package golden

import (
	"bytes"
	"io/fs"
	"maps"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/generators"
	"github.com/duplicateguid/golem/projects/golem/tests/harness"
)

// previousNameGoldenDir holds every file `update workspace --yes` writes when it
// migrates the previous-name fixture.
const previousNameGoldenDir = "testdata/update-workspace-previous-name"

// originMasterRef is the remote-tracking ref of a master default branch.
const originMasterRef = "refs/remotes/origin/master"

// previousNameUserFiles are the fixture files the user wrote: they mention the
// previous name and must come through unchanged.
var previousNameUserFiles = []string{"README.md", ".github/workflows/nightly.yaml"}

// TestUpdateWorkspaceMigratesPreviousNameGolden migrates a repository generated
// under the tool's previous name, end to end, and pins every file it writes.
func TestUpdateWorkspaceMigratesPreviousNameGolden(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), harness.FixtureRepoName)
	before := previousNameFiles(t)
	if err := harness.WriteRepoFiles(dir, before); err != nil {
		t.Fatalf("write fixture: %v", err)
	}
	repoFixture{}.commit(t, dir)
	// The fixture's workflows trigger on master, so origin's default branch is.
	gitIn(t, dir, "update-ref", originMasterRef, "HEAD")
	gitIn(t, dir, "symbolic-ref", "refs/remotes/origin/HEAD", originMasterRef)
	disableGoTelemetry(t, dir)

	out := updateWorkspaceYes(t, dir)
	after := trackedFiles(t, dir)
	written := writtenFiles(before, after)

	assertNoPreviousName(t, after)
	for _, rel := range written {
		if !strings.Contains(out, rel) {
			t.Errorf("update changed %s without naming it:\n%s", rel, out)
		}
	}
	compareGoldenDir(t, previousNameGoldenDir, after, written)

	again := updateWorkspaceYes(t, dir)
	if strings.Contains(again, "Migrated ") {
		t.Errorf("a second run migrates again:\n%s", again)
	}
	if rerun := writtenFiles(after, trackedFiles(t, dir)); len(rerun) != 0 {
		t.Errorf("a second run changed %v", rerun)
	}
}

// gitIn runs git with args in dir.
func gitIn(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

// updateWorkspaceYes runs `update workspace --yes` in dir and returns its
// output.
func updateWorkspaceYes(t *testing.T, dir string) string {
	t.Helper()
	out, exitCode := runGolemWithStubs(t, dir, nil, "update", "workspace", "--yes")
	if exitCode != 0 {
		t.Fatalf("gol update workspace exited with %d:\n%s", exitCode, out)
	}
	return out
}

// trackedFiles reads every file under dir outside .git and the harness's own
// .config, keyed by slash-separated path.
func trackedFiles(t *testing.T, dir string) map[string]string {
	t.Helper()
	files := make(map[string]string)
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if name := d.Name(); name == ".git" || name == ".config" {
				return fs.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		files[filepath.ToSlash(rel)] = string(readFileBytes(t, path))
		return nil
	})
	if err != nil {
		t.Fatalf("walk %s: %v", dir, err)
	}
	return files
}

// writtenFiles lists, sorted, the files of after that are new or differ from
// before.
func writtenFiles(before, after map[string]string) []string {
	var written []string
	for _, rel := range slices.Sorted(maps.Keys(after)) {
		if old, ok := before[rel]; !ok || old != after[rel] {
			written = append(written, rel)
		}
	}
	return written
}

// assertNoPreviousName requires every file but the user's own to be free of the
// previous name, in its path and its content.
func assertNoPreviousName(t *testing.T, files map[string]string) {
	t.Helper()
	for rel, content := range files {
		if slices.Contains(previousNameUserFiles, rel) {
			continue
		}
		if strings.Contains(strings.ToLower(rel+"\n"+content), generators.PreviousName) {
			t.Errorf("%s still carries the previous name:\n%s", rel, content)
		}
	}
}

// compareGoldenDir compares the written files with the golden tree at goldenDir,
// which must hold exactly those files. With -update it rewrites the tree.
func compareGoldenDir(t *testing.T, goldenDir string, files map[string]string, written []string) {
	t.Helper()
	if *update {
		for _, rel := range written {
			writeGolden(t, filepath.Join(goldenDir, rel), normalizeGolden([]byte(files[rel])))
		}
		return
	}
	golden := slices.Sorted(maps.Keys(trackedFiles(t, goldenDir)))
	if !slices.Equal(golden, written) {
		t.Fatalf("written files = %v, golden files = %v", written, golden)
	}
	for _, rel := range written {
		got := normalizeGolden([]byte(files[rel]))
		want := normalizeGolden(readFileBytes(t, filepath.Join(goldenDir, rel)))
		if !bytes.Equal(got, want) {
			t.Errorf("%s drifted from golden:\n%s", rel, diffText(want, got))
		}
	}
}
