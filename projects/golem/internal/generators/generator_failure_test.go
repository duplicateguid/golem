package generators

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// This file covers what the generators do when the working tree fights back:
// an artifact they cannot read, and a tree they cannot write. Both matter to the
// seam. Render feeds RenderPlan, so a read error that Render swallows would
// make `update workspace` diff against a fabricated "empty" file and propose
// deleting the user's content; a write error that Generate swallows would report
// a successful generation that never landed.

// unreadableArtifact makes rel exist but be unreadable, which is what a
// permission problem looks like to a generator. It is distinct from "absent",
// which every generator treats as "create it".
func unreadableArtifact(t *testing.T, root, rel string) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("running as root: mode 0000 is still readable")
	}
	writeRepoFile(t, root, rel, "existing content\n")
	path := filepath.Join(root, rel)
	if err := os.Chmod(path, 0o000); err != nil {
		t.Fatalf("chmod %s: %v", rel, err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, 0o644) })
}

// mergeGenerator is the pair of halves every merge generator exposes: the
// read-only Render that feeds RenderPlan and the writing Generate. They share a
// content path, so both are driven against each fixture.
type mergeGenerator interface {
	Render(root string) ([]RenderedFile, error)
	Generate(root string) error
	SetConfirmed(bool)
}

// TestGeneratorsSurfaceUnreadableArtifacts pins that both halves of every
// merge generator refuse to proceed on an artifact they cannot read. Render is
// the half that matters most: it is the RenderPlan seam, and treating an
// unreadable file as empty would make the merge propose wiping it.
func TestGeneratorsSurfaceUnreadableArtifacts(t *testing.T) {
	tests := []struct {
		name   string
		rel    string
		newGen func(ctx *WizardContext) mergeGenerator
	}{
		{
			name:   "gitignore",
			rel:    gitignoreFile,
			newGen: func(ctx *WizardContext) mergeGenerator { return NewGitignoreGenerator(ctx) },
		},
		{
			name:   "sonar",
			rel:    sonarPropertiesFile,
			newGen: func(ctx *WizardContext) mergeGenerator { return NewSonarGenerator(ctx) },
		},
		{
			name:   "taskfile",
			rel:    taskfileFile,
			newGen: func(ctx *WizardContext) mergeGenerator { return NewTaskfileGenerator(ctx) },
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root, ctx := buildDetectedRepo(t)
			unreadableArtifact(t, root, tt.rel)
			gen := tt.newGen(ctx)
			gen.SetConfirmed(true)

			files, err := gen.Render(root)
			if err == nil {
				t.Fatalf("Render succeeded on an unreadable %s and returned %d files", tt.rel, len(files))
			}
			if !errors.Is(err, os.ErrPermission) {
				t.Errorf("Render error = %v, want a permission error", err)
			}
			if files != nil {
				t.Errorf("Render returned %d files alongside an error", len(files))
			}

			if err := gen.Generate(root); err == nil {
				t.Error("Generate succeeded on an unreadable artifact")
			}
		})
	}
}

// TestGeneratorsSurfaceWriteFailures pins that a generator whose write fails
// says so. Reporting success would leave `gol generate` claiming a repo was
// provisioned when nothing landed.
func TestGeneratorsSurfaceWriteFailures(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("running as root: permission bits are not enforced")
	}
	tests := []struct {
		name     string
		generate func(ctx *WizardContext, root string) error
	}{
		{
			name: "gitignore",
			generate: func(ctx *WizardContext, root string) error {
				g := NewGitignoreGenerator(ctx)
				g.SetConfirmed(true)
				return g.Generate(root)
			},
		},
		{
			name: "sonar",
			generate: func(ctx *WizardContext, root string) error {
				g := NewSonarGenerator(ctx)
				g.SetConfirmed(true)
				return g.Generate(root)
			},
		},
		{
			name: "taskfile creating a fresh file",
			generate: func(ctx *WizardContext, root string) error {
				g := NewTaskfileGenerator(ctx)
				g.SetConfirmed(true)
				return g.Generate(root)
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root, ctx := buildDetectedRepo(t)
			restore := makeTreeReadOnly(t, root)
			defer restore()
			if err := tt.generate(ctx, root); err == nil {
				t.Fatal("Generate succeeded against a read-only tree")
			}
		})
	}
}

// TestTaskfileGenerateSurfacesMergeWriteFailure covers the merge arm of Generate
// specifically: a taskfile that already exists and does need changes, in a tree
// that cannot be written. The create arm and the merge arm write through
// different call sites, so one covering the other is not enough.
func TestTaskfileGenerateSurfacesMergeWriteFailure(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("running as root: permission bits are not enforced")
	}
	root, ctx := buildDetectedRepo(t)
	writeRepoFile(t, root, taskfileFile, "version: '3'\n\ntasks:\n  hello:\n    cmds:\n      - echo hi\n")
	restore := makeTreeReadOnly(t, root)
	defer restore()

	g := NewTaskfileGenerator(ctx)
	g.SetConfirmed(true)
	if err := g.Generate(root); err == nil {
		t.Fatal("Generate succeeded merging into a read-only taskfile")
	}
}

// TestTaskfileRenderSurfacesUnparseableYAML pins that a taskfile golem cannot
// parse aborts the render rather than being silently replaced by a skeleton,
// which would drop every task the user wrote.
func TestTaskfileRenderSurfacesUnparseableYAML(t *testing.T) {
	root, ctx := buildDetectedRepo(t)
	writeRepoFile(t, root, taskfileFile, "version: '3'\ntasks:\n  build:\n   - : : not yaml\n")

	g := NewTaskfileGenerator(ctx)
	g.SetConfirmed(true)
	if _, err := g.Render(root); err == nil {
		t.Fatal("Render succeeded on an unparseable taskfile")
	}
	if err := g.Generate(root); err == nil {
		t.Fatal("Generate succeeded on an unparseable taskfile")
	}
	// The unparseable file must still be on disk, untouched.
	if got := readRepoFile(t, root, taskfileFile); !strings.Contains(got, "not yaml") {
		t.Errorf("the unparseable taskfile was rewritten: got %q", got)
	}
}

// TestRepoFromRemoteDegenerateForms extends the existing remote-URL table with
// the shapes that yield no name at all. The result becomes sonar.projectKey, so
// a remote golem cannot parse must produce an empty key that the caller can
// detect, not a fragment of the URL.
func TestRepoFromRemoteDegenerateForms(t *testing.T) {
	tests := []struct {
		name   string
		remote string
		want   string
	}{
		{name: "trailing slash", remote: "https://github.com/owner/repo/", want: "repo"},
		{name: "surrounding whitespace", remote: "  https://github.com/owner/repo\n", want: "repo"},
		{name: "whitespace only", remote: "   \n"},
		{name: "no separator at all", remote: "repo"},
		{name: "only a separator", remote: "/"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := repoFromRemote(tt.remote); got != tt.want {
				t.Errorf("repoFromRemote(%q) = %q, want %q", tt.remote, got, tt.want)
			}
		})
	}
}
