//go:build integration && linux

package integration

// removed-vocabulary:allow-file — this guard has to name what it forbids.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/generators"
)

// A `golem:keep` marker is written once, by whichever release generated the
// file, and is then never rewritten — that is the whole point of the marker.
// Detection matches only the machine-readable [generators.GolemKeepMarker]
// prefix and deliberately ignores the human-readable prose that follows it,
// which is what lets the prose be reworded without orphaning older files. The
// cost of that design is that the prose is frozen at whatever the writing
// release emitted and can only ever be corrected by an explicit edit.
//
// 18 workflow files in this repository were written by a v4 golem and name the
// REMOVED `gol init` command. The generator itself was corrected by
// an earlier cleanup, so nothing newly generated is stale; only the checked-in files are.
// This guard is what keeps them corrected once they have been.
//
// The expected prose is READ FROM THE GENERATOR CONSTANT, never restated as a
// literal here. A test carrying its own copy of the sentence would assert that
// two hardcoded strings match each other and would keep passing after the
// generator's wording moved on — which is the same class of defect as the stale
// prose it is meant to catch.
//
// Asserted failing without the accompanying file edits: 18 files
// reported, each carrying "golem init will not overwrite this file".

// wantKeepMarkerWorkflows is the number of workflow files known to carry a
// line-1 keep marker. There were 18; the seven review-*.yaml workflows
// were since retired in favour of the central Rigel bot, and the
// weekly-blog-post workflow was removed, leaving 11.
//
// This count is asserted as a FLOOR, and it is the instrument check for this
// whole file. A sweep that globs nothing and a sweep that finds nothing stale
// produce byte-identical output — both report zero offenders and pass. Pinning
// the size of the population makes the two distinguishable: if the glob breaks,
// if the directory moves, or if the repository root resolves somewhere without
// workflows, the count collapses and the test fails loudly instead of passing
// vacuously.
const wantKeepMarkerWorkflows = 11

// TestWorkflowKeepMarkersNameACurrentCommand asserts that every checked-in
// workflow carrying a keep marker states the CURRENT generator prose verbatim.
//
// It asserts the exact expected sentence rather than merely the absence of
// "gol init". Absence alone is satisfied by a file that names some other
// removed command, or by a file whose marker was deleted outright.
func TestWorkflowKeepMarkersNameACurrentCommand(t *testing.T) {
	marked := markedWorkflows(t)

	if len(marked) < wantKeepMarkerWorkflows {
		t.Fatalf("found %d workflow files carrying %q, want at least %d; "+
			"the sweep did not reach the workflow population it is meant to guard, "+
			"so a zero-offender result here would be meaningless",
			len(marked), generators.GolemKeepMarker, wantKeepMarkerWorkflows)
	}

	var stale []string
	for _, wf := range marked {
		if wf.firstLine != generators.GolemKeepLine {
			stale = append(stale, wf.name+": "+wf.firstLine)
		}
	}
	if len(stale) > 0 {
		t.Errorf("%d of %d keep-marked workflows do not state the current generator prose %q:\n  %s",
			len(stale), len(marked), generators.GolemKeepLine, strings.Join(stale, "\n  "))
	}
}

// TestKeepMarkerProseNamesNoRemovedCommand asserts that the generator's own
// prose — the sentence every future file will carry — names no command removed
// now. It is the upstream half of the guard: correcting the 18 files is
// pointless if the generator starts writing stale prose again.
//
// The positive control is the point of the second subtest. The stale-prose
// predicate returns "clean" both for text that is genuinely current and for a
// predicate that has stopped matching anything at all, so it is exercised
// against a known-stale sentence to prove it can still report a hit.
func TestKeepMarkerProseNamesNoRemovedCommand(t *testing.T) {
	removed := []string{"gol init"}

	t.Run("current prose is clean", func(t *testing.T) {
		for _, cmd := range removed {
			if strings.Contains(generators.GolemKeepLine, cmd) {
				t.Errorf("generator keep-marker prose %q names removed command %q",
					generators.GolemKeepLine, cmd)
			}
		}
	})

	t.Run("positive control: the predicate still matches stale prose", func(t *testing.T) {
		staleSample := generators.GolemKeepMarker + " \u2014 gol init will not overwrite this file"
		matched := false
		for _, cmd := range removed {
			if strings.Contains(staleSample, cmd) {
				matched = true
			}
		}
		if !matched {
			t.Fatalf("the stale-prose predicate did not match the known-stale sentence %q; "+
				"the clean verdict above is therefore not evidence of anything",
				staleSample)
		}
	})
}

// keepMarkedWorkflow is one checked-in workflow carrying a line-1 keep marker.
type keepMarkedWorkflow struct {
	name      string
	firstLine string
}

// markedWorkflows returns every workflow file under .github/workflows whose
// first line carries the keep marker.
func markedWorkflows(t *testing.T) []keepMarkedWorkflow {
	t.Helper()

	dir := filepath.Join(repoRootForGuards(t), ".github", "workflows")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("cannot read %s: %v", dir, err)
	}

	var marked []keepMarkedWorkflow
	for _, e := range entries {
		if e.IsDir() || !isWorkflowFile(e.Name()) {
			continue
		}
		first := firstLineOf(t, filepath.Join(dir, e.Name()))
		if strings.HasPrefix(strings.TrimSpace(first), generators.GolemKeepMarker) {
			marked = append(marked, keepMarkedWorkflow{name: e.Name(), firstLine: first})
		}
	}
	return marked
}

// isWorkflowFile reports whether name is a workflow manifest by extension.
func isWorkflowFile(name string) bool {
	return strings.HasSuffix(name, ".yml") || strings.HasSuffix(name, ".yaml")
}

// firstLineOf returns the first line of the file at path, without its newline.
func firstLineOf(t *testing.T, path string) string {
	t.Helper()

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("cannot read %s: %v", path, err)
	}
	content := string(data)
	if idx := strings.IndexByte(content, '\n'); idx >= 0 {
		return strings.TrimRight(content[:idx], "\r")
	}
	return content
}
