package generators

import (
	"strings"
	"testing"
)

// Comments written in the blocks the migration removes are the user's, and stay.
func TestMoveEjectedVersionJobKeepsComments(t *testing.T) {
	job := strings.NewReplacer(
		"      image: "+oldRunnerImage+"\n",
		"      # pinned for the arm runners\n      image: "+oldRunnerImage+"  # bump with the CLI\n"+
			"      # see the release notes\n",
		"        shell: bash\n",
		"        # the checkout is mounted\n        shell: bash  # not sh\n",
	).Replace(oldVersionJob)

	file, got := planCI(t, t.TempDir(), releaseWorkflow, previous(ejectedHead+job))

	if file.unmoved != nil {
		t.Fatalf("unmoved = %+v", file.unmoved)
	}
	for _, want := range []string{
		"      # pinned for the arm runners\n      # bump with the CLI\n      # see the release notes\n",
		"        # the checkout is mounted\n        # not sh\n",
	} {
		assertContains(t, got, want)
	}
	assertNotContains(t, got, "container:")
	assertNotContains(t, got, "safe.directory")
}
