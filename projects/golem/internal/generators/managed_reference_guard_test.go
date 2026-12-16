package generators

import (
	"strings"
	"testing"
)

// This file covers the RenderPlan guard that stops a defect class
// from being reintroduced: a WriteModeMerge generator whose Content carries
// `golem:generated` sections must declare the pristine Reference those sections
// are diffed against.
//
// It is deliberately driven through the REAL RenderPlan with an adversarial
// generator injected, not by calling validateMergeReference with a hand-made
// argument. A guard is two claims — that it rejects the bad shape, and that the
// production path can reach it — and only the second one is load-bearing here.
// This package has already shipped one guard that could never see its own
// trigger (isDangerousRemovalTarget), and the bug being fixed is itself a
// mechanism that is present, documented and structurally unable to fire. A unit
// test of the predicate alone would reproduce exactly that shape.

// referencelessMergeGenerator is the adversary: it renders a merge-mode file
// wrapped in managed section markers and declares no Reference, which is
// precisely how taskfile.yml, sonar-project.properties and .gitignore each
// acquired decorative markers whose bodies could never be found to have drifted.
type referencelessMergeGenerator struct{ path string }

func (referencelessMergeGenerator) Name() string        { return "Referenceless Merge" }
func (referencelessMergeGenerator) Description() string { return "adversary for the reference guard" }
func (referencelessMergeGenerator) Requires() []string  { return nil }
func (referencelessMergeGenerator) Detect(string) bool  { return true }
func (referencelessMergeGenerator) SetConfirmed(bool)   {}
func (referencelessMergeGenerator) Prompt() error       { return nil }
func (referencelessMergeGenerator) Generate(string) error {
	return nil
}

func (g referencelessMergeGenerator) Render(string) ([]RenderedFile, error) {
	content := blockDoc("entries", "5", "artifacts/\n")
	return []RenderedFile{newRenderedFile(g.path, []byte(content), WriteModeMerge, KindGitignore)}, nil
}

// referencedMergeGenerator is the same generator done right: it declares the
// pristine body of its managed block. It exists so the guard cannot be satisfied
// by a rule that rejects every merge-mode file.
type referencedMergeGenerator struct{ path string }

func (referencedMergeGenerator) Name() string          { return "Referenced Merge" }
func (referencedMergeGenerator) Description() string   { return "well-formed merge-mode generator" }
func (referencedMergeGenerator) Requires() []string    { return nil }
func (referencedMergeGenerator) Detect(string) bool    { return true }
func (referencedMergeGenerator) SetConfirmed(bool)     {}
func (referencedMergeGenerator) Prompt() error         { return nil }
func (referencedMergeGenerator) Generate(string) error { return nil }

func (g referencedMergeGenerator) Render(string) ([]RenderedFile, error) {
	content := blockDoc("entries", "5", "artifacts/\n")
	file := newRenderedFile(g.path, []byte(content), WriteModeMerge, KindGitignore)
	file.Reference = []ManagedSection{{Name: "entries", Version: "5", Content: "artifacts/\n"}}
	return []RenderedFile{file}, nil
}

// markerlessMergeGenerator emits a merge-mode file with no managed sections at
// all. It must pass: a file that claims no sections is making no promise the
// guard has to enforce.
type markerlessMergeGenerator struct{ path string }

func (markerlessMergeGenerator) Name() string          { return "Markerless Merge" }
func (markerlessMergeGenerator) Description() string   { return "merge-mode file with no sections" }
func (markerlessMergeGenerator) Requires() []string    { return nil }
func (markerlessMergeGenerator) Detect(string) bool    { return true }
func (markerlessMergeGenerator) SetConfirmed(bool)     {}
func (markerlessMergeGenerator) Prompt() error         { return nil }
func (markerlessMergeGenerator) Generate(string) error { return nil }

func (g markerlessMergeGenerator) Render(string) ([]RenderedFile, error) {
	return []RenderedFile{newRenderedFile(g.path, []byte("artifacts/\n"), WriteModeMerge, KindGitignore)}, nil
}

// withPlanGenerators runs fn with RenderPlan resolving exactly the given
// generators, restoring the real registry afterwards.
func withPlanGenerators(t *testing.T, gens []Generator, fn func()) {
	t.Helper()
	original := planGeneratorsFn
	planGeneratorsFn = func(*WizardContext) []Generator { return gens }
	defer func() { planGeneratorsFn = original }()
	fn()
}

// TestRenderPlanRejectsMergeSectionsWithoutReference proves the guard fires on
// the production path, with the real RenderPlan doing the rejecting.
func TestRenderPlanRejectsMergeSectionsWithoutReference(t *testing.T) {
	root, ctx := buildDetectedRepo(t)
	_ = root

	withPlanGenerators(t, []Generator{referencelessMergeGenerator{path: ".gitignore"}}, func() {
		plan, err := RenderPlan(ctx)
		if err == nil {
			t.Fatalf("RenderPlan accepted a merge-mode file with markers and no Reference (%d files); "+
				"the guard cannot be reached from the production path", len(plan))
		}
		for _, want := range []string{"Referenceless Merge", ".gitignore", "Reference", "merge result"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("error %q is missing %q", err.Error(), want)
			}
		}
	})
}

// TestRenderPlanAcceptsWellFormedMergeGenerators covers the shapes the guard
// must let through, so it cannot be satisfied by a rule that rejects everything.
func TestRenderPlanAcceptsWellFormedMergeGenerators(t *testing.T) {
	cases := []struct {
		name string
		gen  Generator
	}{
		{"merge with a declared reference", referencedMergeGenerator{path: ".gitignore"}},
		{"merge with no managed sections", markerlessMergeGenerator{path: ".gitignore"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, ctx := buildDetectedRepo(t)
			withPlanGenerators(t, []Generator{tc.gen}, func() {
				plan, err := RenderPlan(ctx)
				if err != nil {
					t.Fatalf("RenderPlan rejected a well-formed generator: %v", err)
				}
				if len(plan) != 1 {
					t.Fatalf("plan has %d files, want 1", len(plan))
				}
			})
		})
	}
}

// TestEveryRealMergeGeneratorDeclaresAReference is the standing check on the
// shipped set: whatever the guard does, the three merge-mode artifacts must
// actually carry a reference, or their markers are decorative again.
func TestEveryRealMergeGeneratorDeclaresAReference(t *testing.T) {
	_, ctx := buildDetectedRepo(t)
	plan, err := RenderPlan(ctx)
	if err != nil {
		t.Fatalf("RenderPlan: %v", err)
	}

	found := make(map[string]bool)
	for i := range plan {
		if plan[i].Mode != WriteModeMerge {
			continue
		}
		if len(ParseManagedSections(string(plan[i].Content), MarkerStyleForFilename(plan[i].Path))) == 0 {
			continue
		}
		found[plan[i].Path] = true
		if len(plan[i].Reference) == 0 {
			t.Errorf("%s renders managed sections in merge mode but declares no Reference", plan[i].Path)
		}
	}
	for _, want := range []string{sonarPropertiesFile, gitignoreFile} {
		if !found[want] {
			t.Errorf("%s was not rendered as a sectioned merge-mode artifact; the check is vacuous for it", want)
		}
	}
}
