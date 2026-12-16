package generators

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// This file covers the remaining error propagations of the update-workspace
// orchestration and a handful of pure-function edges. The orchestration matters
// because it runs unattended: an error swallowed anywhere in the phase chain
// leaves `gol update workspace` reporting a clean reconciliation of a repo it
// never managed to inspect.

// unparseableTaskfileRepo builds a repo whose taskfile cannot be parsed, which
// is the cheapest deterministic way to make RenderPlan fail with real
// generators. Every consumer of the plan must surface it.
func unparseableTaskfileRepo(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	writeRepoFile(t, root, filepath.Join("projects", "api", "go.mod"), "module api\n\ngo 1.23\n")
	writeRepoFile(t, root, taskfileFile, "version: '3'\ntasks:\n  build:\n   - : : not yaml\n")
	return root
}

// TestPlanConsumersSurfaceARenderFailure pins that every public entrypoint built
// on RenderPlan reports a render failure instead of degrading to an empty plan.
// An empty plan reads as "nothing is managed", which would make drift report a
// clean repo and update-workspace do nothing at all.
func TestPlanConsumersSurfaceARenderFailure(t *testing.T) {
	tests := []struct {
		name string
		run  func(root string) error
	}{
		{
			name: "ExpectedOutputByPath",
			run: func(root string) error {
				_, err := ExpectedOutputByPath(root, "5.0.0")
				return err
			},
		},
		{
			name: "manifestClassifierFor",
			run: func(root string) error {
				_, err := manifestClassifierFor(root, "5.0.0")
				return err
			},
		},
		{
			name: "renderPathKinds",
			run: func(root string) error {
				_, err := renderPathKinds(root, "5.0.0")
				return err
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := tt.run(unparseableTaskfileRepo(t)); err == nil {
				t.Fatal("want an error when the plan cannot be rendered, got nil")
			}
		})
	}
}

// TestSuggestedPhaseSurfacesFailures pins that the suggested-review phase aborts
// on either of its two setup steps. Both run before any prompt, so a swallowed
// error here would present the user a review built from partial data.
func TestSuggestedPhaseSurfacesFailures(t *testing.T) {
	classifierErr := errors.New("classifier exploded")
	migrationErr := errors.New("ci migration exploded")
	tests := []struct {
		name string
		want error
		seam func(t *testing.T)
	}{
		{
			name: "the classifier cannot be built",
			want: classifierErr,
			seam: func(t *testing.T) {
				swapUpdateSeam(t, &updateClassifierFn, func(string, string) (SuggestedClassifier, error) {
					return nil, classifierErr
				})
			},
		},
		{
			name: "the CI migration probe fails",
			want: migrationErr,
			seam: func(t *testing.T) {
				swapUpdateSeam(t, &updateClassifierFn, func(string, string) (SuggestedClassifier, error) {
					return SuggestedAll, nil
				})
				swapUpdateSeam(t, &updateDetectCIMigrationFn, func(string) (SuggestedChange, bool, error) {
					return SuggestedChange{}, false, migrationErr
				})
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.seam(t)
			report := &DriftReport{Files: []FileDrift{{
				Path:     "out.yaml",
				State:    DriftModified,
				Expected: []byte("expected\n"),
				Actual:   []byte("drifted\n"),
			}}}
			res, err := suggestedPhase(t.TempDir(), "5.0.0", report, UpdateWorkspaceOptions{}, UpdateWorkspaceResult{})
			if !errors.Is(err, tt.want) {
				t.Fatalf("suggestedPhase error = %v, want %v", err, tt.want)
			}
			if len(res.Review.Applied) != 0 {
				t.Errorf("want no applied changes on failure, got %v", res.Review.Applied)
			}
		})
	}
}

// TestDetectCIMigrationSurfacesAnUnreadableWorkflow pins that an unreadable CI
// workflow is an error, not "no migration available". Treating it as absent
// would silently skip the fat→thin migration on exactly the repos where
// something is already wrong.
func TestDetectCIMigrationSurfacesAnUnreadableWorkflow(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("running as root: mode 0000 is still readable")
	}
	root := t.TempDir()
	writeRepoFile(t, root, CIWorkflowPath, "name: ci\n")
	path := filepath.Join(root, filepath.FromSlash(CIWorkflowPath))
	if err := os.Chmod(path, 0o000); err != nil {
		t.Fatalf("chmod: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, 0o644) })

	_, ok, err := DetectCIMigration(root)
	if err == nil {
		t.Fatal("want an error for an unreadable CI workflow, got nil")
	}
	if !errors.Is(err, os.ErrPermission) {
		t.Errorf("error = %v, want a permission error", err)
	}
	if ok {
		t.Error("a failed probe reported a migration as available")
	}
}

// TestParseCISchemaRejectsUnusableStamps enumerates the shapes that must all
// degrade to "legacy, unstamped" rather than to a wrong schema number. The
// schema decides whether the fat→thin migration is offered, so a misparse either
// hides the migration or offers it against an already-thin file.
func TestParseCISchemaRejectsUnusableStamps(t *testing.T) {
	tests := []struct {
		name   string
		line   string
		want   int
		wantOk bool
	}{
		{name: "well formed", line: "# golem:keep ci-schema=2", want: 2, wantOk: true},
		{name: "not a keep marker", line: "# just a comment", want: CISchemaLegacy},
		{name: "keep marker with no stamp", line: "# golem:keep", want: CISchemaLegacy},
		{name: "malformed stamp", line: "# golem:keep ci-schema=two", want: CISchemaLegacy},
		{name: "empty line", line: "", want: CISchemaLegacy},
		{
			// Matches the digit pattern but overflows int, so the conversion
			// fails after the regex succeeds.
			name: "stamp too large to represent",
			line: "# golem:keep ci-schema=99999999999999999999999",
			want: CISchemaLegacy,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := ParseCISchema(tt.line)
			if got != tt.want || ok != tt.wantOk {
				t.Errorf("ParseCISchema(%q) = (%d, %v), want (%d, %v)", tt.line, got, ok, tt.want, tt.wantOk)
			}
		})
	}
}

// TestWrapBlockSectionTerminatesTheBody pins that the emitted block always ends
// with the end marker on its own line, whatever the body's trailing newline
// looks like. A run-together body and end marker would produce a marker the
// parser cannot see, silently un-managing the section.
func TestWrapBlockSectionTerminatesTheBody(t *testing.T) {
	tests := []struct {
		name string
		body string
	}{
		{name: "body already terminated", body: "a/\nb/\n"},
		{name: "body without a trailing newline", body: "a/\nb/"},
		{name: "single line without a trailing newline", body: "a/"},
		{name: "empty body", body: ""},
		{name: "whitespace-only body without a newline", body: "   "},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := wrapBlockSection(MarkerStyleHash, "", "entries", "v1", tt.body)
			if !strings.HasSuffix(got, SectionEndMarker(MarkerStyleHash, "entries")+"\n") {
				t.Fatalf("block does not end with the end marker on its own line: %q", got)
			}
			sections := ParseManagedSections(got, MarkerStyleHash)
			if len(sections) != 1 {
				t.Fatalf("got %d parsed sections, want 1, from %q", len(sections), got)
			}
			if sections[0].Name != "entries" || sections[0].Version != "v1" {
				t.Errorf("round trip lost the stamp: %+v", sections[0])
			}
		})
	}
}

// TestWrapTaskfileSectionsWithoutManagedTasks pins that a repo where golem owns
// nothing is returned byte-identically. Emitting markers around nothing would
// claim ownership of a taskfile golem does not manage.
func TestWrapTaskfileSectionsWithoutManagedTasks(t *testing.T) {
	const content = "version: '3'\n\ntasks:\n  mine:\n    cmds:\n      - echo hi\n"
	got := wrapTaskfileSections([]byte(content), map[string]bool{}, "v1", nil)
	if string(got) != content {
		t.Errorf("content was rewritten with no managed tasks:\n got %q\nwant %q", got, content)
	}
	if got := wrapTaskfileSections([]byte(content), nil, "v1", nil); string(got) != content {
		t.Errorf("nil managed set rewrote the content: %q", got)
	}
}

// TestIsTaskBodyLine pins the indent rule that decides where a managed task's
// body ends, which is where the end marker is placed. Getting it wrong wraps a
// sibling task inside another task's markers.
func TestIsTaskBodyLine(t *testing.T) {
	tests := []struct {
		name string
		line string
		want bool
	}{
		{name: "deeper indent is body", line: "    cmds:\n", want: true},
		{name: "task key indent is not body", line: "  build:\n"},
		{name: "sibling comment at key indent is not body", line: "  # note\n"},
		{name: "blank separator is not body", line: "\n"},
		{name: "empty string is not body", line: ""},
		{name: "crlf blank separator is not body", line: "\r\n"},
		{name: "top level key is not body", line: "version: '3'\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := isTaskBodyLine(tt.line); got != tt.want {
				t.Errorf("isTaskBodyLine(%q) = %v, want %v", tt.line, got, tt.want)
			}
		})
	}
}

// TestLocalGoVersionRejectsUnusableToolchains pins that a go binary which fails
// or answers with nothing yields an error rather than an empty version string.
// The version is stamped into the generated docs go.mod, so an empty one would
// emit a go.mod with a bare `go` directive.
func TestLocalGoVersionRejectsUnusableToolchains(t *testing.T) {
	tests := []struct {
		name   string
		script string
	}{
		{name: "go exits non-zero", script: "#!/bin/sh\nexit 1\n"},
		{name: "go answers with nothing", script: "#!/bin/sh\nprintf ''\n"},
		{name: "go answers with whitespace", script: "#!/bin/sh\nprintf '  \\n'\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			fake := filepath.Join(dir, "go")
			if err := os.WriteFile(fake, []byte(tt.script), 0o755); err != nil {
				t.Fatalf("write fake go: %v", err)
			}
			// Prepending is not enough: the real toolchain must not be found.
			t.Setenv("PATH", dir)

			v, err := localGoVersion()
			if err == nil {
				t.Fatalf("localGoVersion succeeded with %q", v)
			}
			if v != "" {
				t.Errorf("localGoVersion returned %q alongside an error", v)
			}
		})
	}
}
