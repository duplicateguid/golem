package generators

import (
	"testing"
)

// This file guards the shared ExpectedFile constructor against the failure mode
// that twice broke the same seam within a week: a field that is
// added to the struct and then quietly not carried at the construction site.
//
// Both fixes threaded a new field through expectedFileFor, and they fail in
// OPPOSITE directions if dropped, which is exactly why neither can be trusted to
// a reviewer's eye:
//
//   - Mode's zero value is WriteModeCreate — a real, load-bearing choice. An
//     omitted Mode silently reclassifies every managed file as an untouchable
//     user scaffold seed, so the mandatory apply path stops overwriting and
//     `--fail-on-drift` goes quiet. It fails CLOSED and looks like success.
//   - Reference's zero value is nil, which means "derive the reference from
//     Content" — the earlier behaviour, in which a merge-mode artifact's
//     expected body is a function of its actual body and no managed section can
//     ever be found to have drifted. It fails OPEN and also looks like success.
//
// Neither omission breaks a build, and neither is visible in a diff of the
// struct. The only thing that catches it is asserting the projection carries
// every field, from a real render plan rather than a hand-built literal.

// TestExpectedFileForCarriesTheWriteContract asserts the projection preserves
// both the write mode and the pristine reference. A merge-mode artifact must not
// arrive at drift detection claiming to be a create-mode seed, and must not
// arrive without the reference that makes its sections diffable.
func TestExpectedFileForCarriesTheWriteContract(t *testing.T) {
	cases := []struct {
		name string
		file RenderedFile
	}{
		{
			name: "merge-mode artifact with a reference",
			file: RenderedFile{
				Path:      gitignoreFile,
				Content:   []byte("artifacts/\n"),
				Mode:      WriteModeMerge,
				Kind:      KindGitignore,
				Reference: []ManagedSection{{Name: "entries", Version: "5", Content: "artifacts/\n"}},
			},
		},
		{
			name: "overwrite-guarded artifact with no reference",
			file: RenderedFile{
				Path:    ".github/workflows/ci.yaml",
				Content: []byte("name: ci\n"),
				Mode:    WriteModeOverwriteGuarded,
				Kind:    "workflow",
			},
		},
		{
			name: "create-mode scaffold seed",
			file: RenderedFile{
				Path:    "docs/hugo.toml",
				Content: []byte("title = 'x'\n"),
				Mode:    WriteModeCreate,
				Kind:    KindDocs,
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := expectedFileFor(tc.file)
			if got.Mode != tc.file.Mode {
				t.Errorf("Mode = %s, want %s — an ExpectedFile that loses its write mode "+
					"claims to be a create-mode scaffold seed", got.Mode, tc.file.Mode)
			}
			if len(got.Reference) != len(tc.file.Reference) {
				t.Errorf("Reference has %d section(s), want %d — an ExpectedFile that loses its "+
					"reference derives expected content from actual content",
					len(got.Reference), len(tc.file.Reference))
			}
			if got.Path != tc.file.Path || string(got.Content) != string(tc.file.Content) {
				t.Errorf("projection = %+v, want path/content from %+v", got, tc.file)
			}
		})
	}
}

// TestExpectedOutputCarriesModeAndReferenceForRealArtifacts drives the same
// property through the real render plan, so a regression in RenderPlan itself —
// not just in the projection — is caught. The two named artifacts are the ones
// whose behaviour each field decides: a merge-mode file that must carry a
// reference, and a create-mode seed that must not be reported as drift.
func TestExpectedOutputCarriesModeAndReferenceForRealArtifacts(t *testing.T) {
	_, ctx := buildDetectedRepo(t)
	files, err := ExpectedOutputForContext(ctx)
	if err != nil {
		t.Fatalf("ExpectedOutputForContext: %v", err)
	}

	var sawMerge, sawCreate bool
	for i := range files {
		switch files[i].Mode {
		case WriteModeMerge:
			if len(ParseManagedSections(string(files[i].Content), MarkerStyleForFilename(files[i].Path))) == 0 {
				continue
			}
			sawMerge = true
			if len(files[i].Reference) == 0 {
				t.Errorf("%s is a sectioned merge-mode artifact with no Reference", files[i].Path)
			}
		case WriteModeCreate:
			sawCreate = true
		case WriteModeOverwriteGuarded:
			// Carries no reference by design; Content is the template render.
		}
	}
	if !sawMerge {
		t.Error("no sectioned merge-mode artifact in the plan; the Reference half of this check is vacuous")
	}
	if !sawCreate {
		t.Error("no create-mode artifact in the plan; the Mode half of this check is vacuous")
	}
}
