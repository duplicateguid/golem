package generators

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/builder"
	"gopkg.in/yaml.v3"
)

// This file covers the write-time side effects that sit outside the RenderPlan
// seam — the docs scaffold, the ADR stylesheet reconciliation, chart-override
// seeding and the Dockerfile rewrite. They are not part of the read-only plan,
// so nothing else in the suite reaches their failure branches, yet each one
// writes into a user's repo.

// TestDocsGenerateSurfacesWriteFailures pins that both arms of the docs
// generator report a write failure. The scaffold arm runs on a fresh repo and
// the update arm on one that already has docs/, and they write through different
// helpers, so one covering the other is not enough.
func TestDocsGenerateSurfacesWriteFailures(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("running as root: permission bits are not enforced")
	}
	tests := []struct {
		name  string
		setup func(t *testing.T, root string)
	}{
		{
			name:  "scaffolding a fresh repo",
			setup: func(t *testing.T, root string) {},
		},
		{
			name: "updating an existing docs tree",
			setup: func(t *testing.T, root string) {
				writeRepoFile(t, root, filepath.Join("docs", "hugo.toml"), "title = 'docs'\n")
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			tt.setup(t, root)
			restore := makeTreeReadOnly(t, root)
			defer restore()

			gen := NewDocsGenerator()
			gen.SetConfirmed(true)
			if err := gen.Generate(root); err == nil {
				t.Fatal("Generate succeeded against a read-only tree")
			}
		})
	}
}

// TestEnsureADRCSSSurfacesAnUnreadableStylesheet pins that a custom.css golem
// cannot read aborts rather than being treated as "sentinel absent", which would
// append the ADR block to a file whose contents are unknown.
func TestEnsureADRCSSSurfacesAnUnreadableStylesheet(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("running as root: mode 0000 is still readable")
	}
	root := t.TempDir()
	rel := filepath.Join("docs", "assets", "css", "custom.css")
	writeRepoFile(t, root, rel, "body { color: red; }\n")
	path := filepath.Join(root, rel)
	if err := os.Chmod(path, 0o000); err != nil {
		t.Fatalf("chmod: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, 0o644) })

	err := NewDocsGenerator().ensureADRCSS(root)
	if err == nil {
		t.Fatal("ensureADRCSS succeeded on an unreadable stylesheet")
	}
	if !strings.Contains(err.Error(), "custom.css") {
		t.Errorf("error %q does not name the stylesheet", err)
	}
}

// TestEnsureADRCSSIsIdempotent pins that a stylesheet already carrying the ADR
// block is left byte-identical. Appending a second copy would compound on every
// run and is the kind of drift `update workspace` would then keep re-reporting.
func TestEnsureADRCSSIsIdempotent(t *testing.T) {
	root := t.TempDir()
	rel := filepath.Join("docs", "assets", "css", "custom.css")
	existing := "body { color: red; }\n/* " + adrCSSSentinel + " */\n"
	writeRepoFile(t, root, rel, existing)

	if err := NewDocsGenerator().ensureADRCSS(root); err != nil {
		t.Fatalf("ensureADRCSS: %v", err)
	}
	if got := readRepoFile(t, root, rel); got != existing {
		t.Errorf("stylesheet was rewritten:\n got %q\nwant %q", got, existing)
	}
}

// TestSeedChartOverridesSurfacesWriteFailures pins that a failure to create the
// override root is reported rather than swallowed.
func TestSeedChartOverridesSurfacesWriteFailures(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("running as root: permission bits are not enforced")
	}
	const wantSub = "creating chart-overrides directory"

	root := t.TempDir()
	restore := makeTreeReadOnly(t, root)
	defer restore()

	ctx := NewWizardContext(root)
	ctx.Charts = []string{"my-chart"}
	err := NewTaskfileGenerator(ctx).seedChartOverrides(root)
	if err == nil {
		t.Fatal("seedChartOverrides succeeded against a read-only tree")
	}
	if !strings.Contains(err.Error(), wantSub) {
		t.Errorf("error %q does not mention %q", err, wantSub)
	}
}

// TestInjectMergeSummaryIsIdempotent pins that a taskfile which already carries
// a merge summary does not accumulate a second one. The summary is a head
// comment, so a duplicate would survive every subsequent round trip and show up
// as permanent drift.
func TestInjectMergeSummaryIsIdempotent(t *testing.T) {
	var doc yaml.Node
	src := "version: '3'\n\ntasks:\n  build:\n    cmds:\n      - echo build\n"
	if err := yaml.Unmarshal([]byte(src), &doc); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	tasksNode := findMappingValue(doc.Content[0], "tasks")
	if tasksNode == nil {
		t.Fatal("fixture has no tasks mapping")
	}

	injectMergeSummary(tasksNode, []string{"build"}, nil)
	first := tasksNode.Content[0].HeadComment
	if first == "" {
		t.Fatal("no summary was injected on the first pass")
	}

	injectMergeSummary(tasksNode, []string{"build"}, nil)
	if got := tasksNode.Content[0].HeadComment; got != first {
		t.Errorf("a second summary was injected:\n got %q\nwant %q", got, first)
	}
}

// TestRewriteDockerfileCopyPathsSurfacesAnUnreadableDockerfile pins that a
// Dockerfile golem cannot read is an error rather than a silent skip. A skipped
// rewrite leaves COPY instructions pointing outside the build context, so the
// generated staging task produces an image that cannot build.
func TestRewriteDockerfileCopyPathsSurfacesAnUnreadableDockerfile(t *testing.T) {
	// A directory at the Dockerfile path cannot be read (EISDIR) by any uid,
	// unlike a mode-0000 file, which root reads anyway.
	path := filepath.Join(t.TempDir(), "containers", "svc", "Dockerfile")
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	err := RewriteDockerfileCopyPaths(path, []builder.ExternalCopySource{{RepoPath: "shared/x", StagedPath: "x"}})
	if err == nil {
		t.Fatal("RewriteDockerfileCopyPaths succeeded on an unreadable Dockerfile")
	}
	if !strings.Contains(err.Error(), "Dockerfile") {
		t.Errorf("error %q does not name the Dockerfile", err)
	}
}
