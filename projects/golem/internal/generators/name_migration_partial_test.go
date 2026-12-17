package generators

import (
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
)

const (
	partialFirst  = workflowsDir + "a.yaml"
	partialSecond = workflowsDir + "b.yaml"
	partialThird  = workflowsDir + "c.yaml"
)

// partialWorkspace holds three workflows, migrated in this order: one that lacks
// a secret once moved, one moved with something to check, and one that cannot
// be moved.
func partialWorkspace(t *testing.T) string {
	t.Helper()
	return writeRepo(t, map[string]string{
		partialFirst: call("{old}-build-projects.yaml@v1",
			"    permissions:\n      actions: write\n      contents: read\n"),
		partialSecond: ejectedHead + oldVersionJob + publishJob,
		partialThird:  call("{old}-sonar-scan.yaml@v1", ""),
	})
}

func incompletePaths(migration NameMigration) []string {
	var paths []string
	for _, w := range migration.Incomplete {
		paths = append(paths, w.Path)
	}
	return paths
}

// A migration that stops part-way still says what the workflows it moved lack,
// and claims nothing about those it did not reach.
func TestUpdateWorkspaceReportsAPartialMigration(t *testing.T) {
	root := partialWorkspace(t)
	boom := errors.New("boom")
	swapRename(t, "b.yaml", boom)
	var out strings.Builder

	res, err := UpdateWorkspace(root, updateCLIVersion, UpdateWorkspaceOptions{Out: &out})

	if !errors.Is(err, boom) {
		t.Fatalf("err = %v, want %v", err, boom)
	}
	if got := incompletePaths(res.NameMigration); !slices.Equal(got, []string{partialFirst}) {
		t.Errorf("incomplete = %v, want %s", got, partialFirst)
	}
	var unmoved []string
	for _, w := range res.NameMigration.Unmoved {
		unmoved = append(unmoved, w.Path)
	}
	if !slices.Equal(unmoved, []string{partialThird}) {
		t.Errorf("unmoved = %v, want %s", unmoved, partialThird)
	}
	assertContains(t, out.String(), partialThird+": still calls")
	assertNotContains(t, out.String(), partialSecond)
}

// Nothing is said to have moved until it has.
func TestUpdateWorkspaceReportsMovedWorkflowsAfterWritingThem(t *testing.T) {
	root := partialWorkspace(t)
	var out strings.Builder
	var early string
	swapUpdateSeam(t, &nameMigrationRenameFn, func(from, to string) error {
		early += out.String()
		return os.Rename(from, to)
	})

	if _, err := UpdateWorkspace(root, updateCLIVersion, UpdateWorkspaceOptions{Out: &out}); err != nil {
		t.Fatalf("UpdateWorkspace: %v", err)
	}

	if early != "" {
		t.Errorf("reported before writing:\n%s", early)
	}
	assertContains(t, out.String(), partialSecond+": moved to the Golem reusable workflows")
}
