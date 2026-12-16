//go:build integration && linux

package docsagreement

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/tests/harness"
)

// The deploy CLI reference documents Helm's merge semantics — deep-merged maps,
// wholesale list replacement, `key: null` deleting a subtree — and names the
// helm version those semantics were verified against. That claim is only worth
// anything while the named version is the version Golem actually ships and CI
// actually tests, and nothing structural connected the two: the page is prose
// and the pin is YAML in another tree, so a routine pin bump would leave the
// page confidently asserting a verification that no longer happened.
//
// This test is that connection. It lives in the integration tier because the
// documentation sits at the repository root, outside the directory mounted into
// the build container, so the unit suite cannot read it — and in this package,
// rather than the integration package, so the docs-only workflow can run it
// without a golem binary (see doc.go).
//
// It fails rather than skips when the root cannot be found, for the same reason
// guard_scripts_test.go does: a drift check that quietly skips itself is the
// defect it exists to prevent.
//
// Verified against MUTANT-VERSION-COLLISION: rewriting the page's v3.16.3 to
// v3.16.30 fails. It did NOT fail before containsWholeToken — the original
// strings.Contains accepted a page naming a version the manifest does not pin,
// which is precisely the drift this test claims to catch. The same collision
// had already been caught and fixed in provision-helm.sh's pin comparison; it
// shipped here, in Go, in the same pull request.

// helmPinFromManifest returns the helm version pinned by the toolchain
// manifest (projects/golem-tools/manifest/aqua.yaml), e.g. "v3.16.3". The pin
// is read rather than restated so this test cannot drift from the manifest in
// the same way the docs drifted from the pin.
func helmPinFromManifest(t *testing.T) string {
	t.Helper()
	return harness.ToolchainManifestPin(t, "helm/helm")
}

func TestDeployDocsNameThePinnedHelmVersion(t *testing.T) {
	root := harness.RepoRoot(t)
	page := filepath.Join(root, "docs", "content", "docs", "cli-reference", "deploy.md")

	raw, err := os.ReadFile(page) //nolint:gosec // path derived from the repo root
	if err != nil {
		t.Fatalf("reading %s: %v", page, err)
	}
	content := string(raw)

	pinned := helmPinFromManifest(t)

	tests := []struct {
		name string
		// want is the substring the page must contain.
		want string
		// why explains what breaks when it is missing, so a failure tells the
		// reader what to do rather than only what is absent.
		why string
	}{
		{
			name: "names the pinned helm version",
			want: pinned,
			why: "the merge-semantics note must name the helm version aqua.yaml pins, " +
				"because that is the version CI verifies the equivalence tests against. " +
				"If the pin has moved, re-run `task helm-equivalence` against the new " +
				"version and update the note — do not simply edit the number, or the " +
				"page will claim a verification that never happened",
		},
		{
			name: "points at the equivalence tests",
			want: "internal/chartprofile",
			why: "the note's guarantee is that a Helm behaviour change fails those tests; " +
				"naming them is what lets a reader check that claim",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if !containsWholeToken(content, tc.want) {
				t.Fatalf("docs/content/docs/cli-reference/deploy.md does not contain %q.\n%s",
					tc.want, tc.why)
			}
		})
	}
}

// containsWholeToken is harness.ContainsWholeToken; see its doc for why plain
// strings.Contains is the wrong test here. That collision already shipped once in
// this file, and in provision-helm.sh's pin comparison in the same pull request.
var containsWholeToken = harness.ContainsWholeToken

// The deploy reference tells the reader to run the equivalence tier themselves,
// and names the task to do it with. That was a THIRD copy of a name that had
// already been wrong once: an earlier fix corrected the skip message, which said
// `task test:helm-equivalence` against a repo with no such namespace, and added
// a const plus a guard tying that const to taskfile.yml — but the docs page
// restated the name independently and nothing checked it. It happened to be
// right. Nothing made it stay right.
//
// A page instructing a reader to run a non-existent task fails the same way the
// skip message did, and worse: the reader has no skip in front of them to
// suggest the instruction is the thing at fault.
//
// So this derives the expected name from the same const the skip message uses,
// rather than asserting a literal. The rule the whole episode taught: the fix
// for two representations of one truth is not to make the second one correct,
// it is to stop there being a second one.
//
// Verified against two mutations:
//
//	MUTANT-DOCS-STALE-TASK   the page's `task helm-equivalence` rewritten to
//	                         `task test:helm-equivalence`, the exact wrong name
//	                         that shipped in the skip message -> FAIL.
//	MUTANT-CONST-TRUNCATED   the const shortened to "task helm-equiv" with the
//	                         page left alone -> FAIL, but only since
//	                         containsWholeToken. Under strings.Contains this
//	                         mutation PASSED, because the shorter name sits
//	                         inside the longer one. That survival is what
//	                         exposed the collision above.
func TestDeployDocsNameTheEquivalenceTask(t *testing.T) {
	root := harness.RepoRoot(t)
	page := filepath.Join(root, "docs", "content", "docs", "cli-reference", "deploy.md")

	raw, err := os.ReadFile(page) //nolint:gosec // path derived from the repo root
	if err != nil {
		t.Fatalf("reading %s: %v", page, err)
	}

	command := harness.HelmEquivalenceTask(t, root)
	if !containsWholeToken(string(raw), command) {
		t.Fatalf("docs/content/docs/cli-reference/deploy.md does not name %q.\n"+
			"The page tells the reader to run the equivalence tier on demand, so it must "+
			"name the task that actually does it — read from the helmEquivalenceTask const, "+
			"not restated, so the page cannot drift from the skip message the way the skip "+
			"message drifted from the taskfile.", command)
	}
}
