package generators

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Golem derives a managed-section name from a project directory name three
// times, by three incompatible rules:
//
//  1. EMIT — wrapTaskfileSections writes `# golem:generated build-<name> <ver>`
//  2. READ (marker) — classifyLine tokenises on WHITESPACE, so the name is the
//     first field
//  3. READ (task key) — managedTaskKeyLine splits the YAML key line at the
//     FIRST COLON
//
// For a name containing a space the three disagree and `eject task` offers
// `build-my` for a project called `my api` — a task that does not exist, which
// then gets FABRICATED as a duplicate on eject. For a name containing a colon
// the task is emitted with NO markers at all: invisible to drift, absent from
// eject, permanently unmanaged. Both failures are silent.
//
// The fix is direction (1) from the issue: reject a name that cannot round-trip,
// naming the directory. Direction (2) — quoting the name in the marker grammar —
// would change the on-disk marker format for every existing repository, which is
// a migration rather than a fix.
//
// REJECTION, NOT SANITISATION, is the reason this file has no "collides after
// normalisation" hazard: `a b` and `a-b` cannot converge on one task name if
// `a b` never becomes a task name at all. TestRejectionCannotCollideTwoProjects
// asserts that structurally rather than leaving it incidental.
//
// Asserted failing without the production change: every reject row
// below returned nil, and TestUnrepresentableProjectNameIsRejectedAtRender
// rendered a plan successfully for `projects/my api` and `projects/a:b`.

// TestValidateProjectName is the name-grammar matrix, one row per case in
// a measured table plus the boundary cases it implies.
func TestValidateProjectName(t *testing.T) {
	tests := []struct {
		name    string
		project string
		wantErr bool
		reason  string
	}{
		// Representable — these must keep working.
		{name: "plain ascii", project: "api"},
		{name: "hyphenated", project: "my-api"},
		{name: "underscored", project: "my_api"},
		{name: "dotted", project: "api.v2"},
		{name: "hidden directory", project: ".hidden"},
		{name: "unicode letters", project: "café-service"},
		{name: "digits", project: "api2"},

		// Measured failures.
		{name: "space truncates the marker name", project: "my api", wantErr: true, reason: "space"},
		{name: "colon splits the task key", project: "a:b", wantErr: true, reason: "colon"},
		{name: "single quotes force YAML quoting", project: "'quoted'", wantErr: true},
		{name: "double quotes force YAML quoting", project: `"dquoted"`, wantErr: true},
		{name: "brackets force YAML quoting", project: "[bracket]", wantErr: true},
		{name: "braces force YAML quoting", project: "{brace}", wantErr: true},
		{name: "ampersand is a YAML anchor", project: "&amp", wantErr: true},
		{name: "percent is a YAML directive", project: "%pct", wantErr: true},
		{name: "hash starts a comment", project: "#comment", wantErr: true},
		{name: "bang is a YAML tag", project: "!bang", wantErr: true},
		{name: "an end-marker lookalike", project: "golem:generated-end x", wantErr: true},
		{name: "embedded newline", project: "a\nb", wantErr: true},
		{name: "tab", project: "a\tb", wantErr: true},

		// Boundaries the matrix implies.
		{name: "empty", project: "", wantErr: true},
		{name: "leading space", project: " api", wantErr: true},
		{name: "trailing space", project: "api ", wantErr: true},
		{name: "only punctuation", project: "...", wantErr: true},
		{name: "only separators", project: "---", wantErr: true},
		{name: "leading hyphen reads as a flag", project: "-api", wantErr: true},
		{name: "current directory", project: ".", wantErr: true},
		{name: "parent directory", project: "..", wantErr: true},
		{name: "path separator", project: "a/b", wantErr: true},
		{name: "shell substitution", project: "$(whoami)", wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateProjectName(tc.project)
			if tc.wantErr && err == nil {
				t.Fatalf("ValidateProjectName(%q) = nil, want an error", tc.project)
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("ValidateProjectName(%q) = %v, want nil", tc.project, err)
			}
			if tc.wantErr && !strings.Contains(err.Error(), tc.project) {
				t.Errorf("error %q does not name the offending directory %q", err, tc.project)
			}
		})
	}
}

// TestUnrepresentableProjectNameIsRejectedAtRender asserts the rejection reaches
// every consumer through the one shared choke point.
//
// RenderPlan is the single path `gol generate all`, `gol eject task`
// (cmd/eject planFn), drift detection and `update workspace` all render through,
// so validating there is what makes the two enumerations — generators'
// listSubdirs and internal/eject's ProjectDirs — incapable of disagreeing. A
// validator wired into only one of them would hold on only one of the paths.
func TestUnrepresentableProjectNameIsRejectedAtRender(t *testing.T) {
	tests := []struct {
		name    string
		project string
		wantErr bool
	}{
		{name: "valid project renders", project: "api"},
		{name: "space is rejected", project: "my api", wantErr: true},
		{name: "colon is rejected", project: "a:b", wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			writeProjectFixture(t, root, tc.project)

			ctx := NewWizardContext(root)
			ctx.MajorVersion = "5"
			_, err := RenderPlan(ctx)

			if !tc.wantErr {
				if err != nil {
					t.Fatalf("RenderPlan for %q = %v, want success", tc.project, err)
				}
				return
			}
			if err == nil {
				t.Fatalf("RenderPlan for %q succeeded; an unrepresentable name must be rejected", tc.project)
			}
			if !strings.Contains(err.Error(), tc.project) {
				t.Errorf("error %q does not name the offending directory %q", err, tc.project)
			}
		})
	}
}

// TestRepresentableProjectRoundTripsThroughMarkers is the preservation guard on
// the other side of the rejection: a name golem accepts must actually produce a
// task key and matching markers that agree with each other.
//
// This is what makes the rejection meaningful rather than merely restrictive —
// The invariant is that every offered task name is a real key, and that has
// two halves.
//
// This test PASSES before the production change: `api` was never broken. It is a
// preservation guard, not a bug reproduction, and is counted as such.
func TestRepresentableProjectRoundTripsThroughMarkers(t *testing.T) {
	root := t.TempDir()
	writeProjectFixture(t, root, "café-service")

	ctx := NewWizardContext(root)
	ctx.MajorVersion = "5"
	gen := NewTaskfileGenerator(ctx)
	gen.confirmed = true
	if err := gen.Generate(root); err != nil {
		t.Fatalf("Generate: %v", err)
	}

	content, err := os.ReadFile(filepath.Join(root, "taskfile.yml"))
	if err != nil {
		t.Fatalf("read taskfile: %v", err)
	}
	got := string(content)

	for _, want := range []string{
		"  build-café-service:",
		"# golem:generated build-café-service 5",
		"# golem:generated-end build-café-service",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("taskfile missing %q\n---\n%s", want, got)
		}
	}
}

// TestRejectionCannotCollideTwoProjects is the collision guard.
//
// The hazard it rules out belongs to the road not taken: a fix that SANITISED
// `my api` into `my-api` would map two distinct project directories onto one
// task name, replacing a visibly broken task with a silently shadowed one —
// strictly worse, because the first is reported and the second is not.
//
// Rejection cannot do that, and this asserts the property rather than trusting
// the argument: with both directories present, the unrepresentable one is
// refused by name and the representable one remains individually valid, so no
// merge is possible.
func TestRejectionCannotCollideTwoProjects(t *testing.T) {
	root := t.TempDir()
	writeProjectFixture(t, root, "my api")
	writeProjectFixture(t, root, "my-api")

	ctx := NewWizardContext(root)
	ctx.MajorVersion = "5"
	_, err := RenderPlan(ctx)
	if err == nil {
		t.Fatal("RenderPlan succeeded with an unrepresentable project present; " +
			"the two names would have to share one task name")
	}
	if !strings.Contains(err.Error(), "my api") {
		t.Errorf("error %q does not name the unrepresentable directory", err)
	}

	if err := ValidateProjectName("my-api"); err != nil {
		t.Errorf("the representable sibling was rejected too: %v; "+
			"rejection must be per-name, never a collision between two names", err)
	}
}

// writeProjectFixture creates projects/<name>/go.mod under root, plus the
// version.yaml every render requires.
func writeProjectFixture(t *testing.T, root, name string) {
	t.Helper()

	versionPath := filepath.Join(root, "version.yaml")
	if _, err := os.Stat(versionPath); os.IsNotExist(err) {
		if writeErr := os.WriteFile(versionPath, []byte("major: 1\nminor: 0\npatch: 0\n"), 0o644); writeErr != nil {
			t.Fatalf("write version.yaml: %v", writeErr)
		}
	}

	dir := filepath.Join(root, "projects", name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Skipf("filesystem rejected project directory %q: %v", name, err)
	}
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/a\n\ngo 1.24\n"), 0o644); err != nil {
		t.Fatalf("write go.mod: %v", err)
	}
}
