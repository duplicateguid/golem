//go:build integration && linux

package integration

import (
	"path/filepath"
	"regexp"
	"testing"
)

// checkoutPinRe matches a pinned actions/checkout step; group 1 is the ref.
var checkoutPinRe = regexp.MustCompile(`uses:\s*actions/checkout@(\S+)`)

// checkoutPins returns the files under root matching any of globs that use each
// actions/checkout ref, keyed by ref.
func checkoutPins(t *testing.T, root string, globs ...string) map[string][]string {
	t.Helper()
	pins := map[string][]string{}
	for _, glob := range globs {
		paths, err := filepath.Glob(filepath.Join(root, glob))
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range paths {
			rel, err := filepath.Rel(root, p)
			if err != nil {
				t.Fatal(err)
			}
			for _, m := range checkoutPinRe.FindAllStringSubmatch(readRepoText(t, root, rel), -1) {
				pins[m[1]] = append(pins[m[1]], rel)
			}
		}
	}
	if len(pins) == 0 {
		t.Fatalf("no actions/checkout step under %v; this guard checked nothing", globs)
	}
	return pins
}

// TestTemplateCheckoutPinMatchesRepository holds the actions/checkout pin the
// generators write to the one this repository's workflows use.
func TestTemplateCheckoutPinMatchesRepository(t *testing.T) {
	root := repoRootForGuards(t)
	repo := checkoutPins(t, root,
		filepath.Join(contractWorkflowsDir, "*.yml"), filepath.Join(contractWorkflowsDir, "*.yaml"))
	if len(repo) != 1 {
		t.Fatalf("the workflows pin actions/checkout at several refs: %v", repo)
	}
	for ref, files := range checkoutPins(t, root, filepath.Join(contractTemplatesDir, "*", "*.tmpl")) {
		if _, ok := repo[ref]; !ok {
			t.Errorf("%v pin actions/checkout at %s, want the workflows' pin %v", files, ref, repo)
		}
	}
}
