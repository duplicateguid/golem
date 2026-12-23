package cmd

// Tests for the `update workspace` applied-change disclosure.
//
// `Applied N suggested change(s).` named no file at any verbosity, and that one
// line is what made eleven silent destructions invisible. The non-`--yes` path
// already computes and prints the exact list, and the same command's mandatory
// path already discloses correctly ("⚠ <path>: replaced with the current golem
// template"). These tests hold the `--yes` path to the same convention, and —
// so the disclosure cannot drift into announcing work it did not do — require
// the names printed to be exactly the files whose bytes changed on disk.

import (
	"bytes"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/generators"
	"github.com/spf13/cobra"
)

// TestPrintAppliedSummaryNamesFiles asserts the summary line lists every applied
// path rather than only counting them.
func TestPrintAppliedSummaryNamesFiles(t *testing.T) {
	var buf bytes.Buffer
	printAppliedSummary(&buf, generators.UpdateWorkspaceResult{
		HasDrift:   true,
		DriftCount: 2,
		Review: generators.ReviewResult{
			Applied:  []string{"docs/content/docs/getting-started/_index.md", "taskfile.yml"},
			Accepted: []string{"docs/content/docs/getting-started/_index.md", "taskfile.yml"},
		},
	})

	out := buf.String()
	for _, want := range []string{
		"Applied 2 suggested change(s)",
		"docs/content/docs/getting-started/_index.md",
		"taskfile.yml",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("summary %q missing %q", out, want)
		}
	}
}

// TestUpdateWorkspaceYesDisclosesExactlyWhatItWrote runs the real orchestration
// over a real generated repo and requires the paths named in the summary to be
// exactly the set of files whose bytes changed. A count without names hides
// destruction; names without a matching write announce work that did not
// happen. Both are failures here.
func TestUpdateWorkspaceYesDisclosesExactlyWhatItWrote(t *testing.T) {
	root := generatedFixtureRepo(t)

	// Force at least one suggested change: a guarded artifact edited away from
	// its template is reconciled by the `--yes` path.
	const guarded = "docs/archetypes/default.md"
	writeFixtureFile(t, root, guarded, "# locally edited\n")

	before := snapshotFiles(t, root)

	out := runUpdateWorkspaceIn(t, root)

	changed := changedPaths(t, root, before)
	named := namedPaths(out)

	if len(changed) == 0 {
		t.Fatal("fixture produced no writes; the disclosure assertion would be vacuous")
	}
	assertSamePaths(t, "disclosed vs. written", named, changed)
}

// runUpdateWorkspaceIn drives the command body against root with --yes and no
// TTY, returning everything it printed — the command's own writer plus stdout,
// where the mandatory path emits its "⚠ <path>: replaced…" disclosure.
func runUpdateWorkspaceIn(t *testing.T, root string) string {
	t.Helper()
	swapFunc(t, &updateWorkspaceGetwdFn, func() (string, error) { return root, nil })
	swapFunc(t, &updateWorkspaceIsCIFn, func() bool { return false })
	swapFunc(t, &updateWorkspaceIsTTYFn, func() bool { return false })
	swapFunc(t, &updateWorkspaceAssumeYes, true)

	var buf bytes.Buffer
	cmd := &cobra.Command{Use: "workspace"}
	cmd.SetOut(&buf)
	stdout := captureStdout(t, func() {
		if err := runUpdateWorkspace(cmd, nil); err != nil {
			t.Errorf("runUpdateWorkspace: %v", err)
		}
	})
	return buf.String() + "\n" + stdout
}

// generatedFixtureRepo builds a detectable repo under a temp dir and generates
// every golem-managed artifact into it, leaving the tree a `gol generate
// all` would produce.
func generatedFixtureRepo(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	writeFixtureFile(t, root, filepath.Join("projects", "api", "go.mod"), "module api\n\ngo 1.23\n")
	writeFixtureFile(t, root, filepath.Join("helm-charts", "my-chart", "Chart.yaml"),
		"apiVersion: v2\nname: my-chart\nversion: 0.1.0\n")
	writeFixtureFile(t, root, filepath.Join("images", "svc", "Dockerfile"), "FROM scratch\n")

	ctx := generators.NewWizardContext(root)
	ctx.MajorVersion = "5"
	plan, err := generators.RenderPlan(ctx)
	if err != nil {
		t.Fatalf("RenderPlan: %v", err)
	}
	if _, err := generators.WritePlan(root, plan, false); err != nil {
		t.Fatalf("WritePlan: %v", err)
	}
	return root
}

// writeFixtureFile writes a repo-relative file, creating parents.
func writeFixtureFile(t *testing.T, root, rel, content string) {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatalf("mkdir for %s: %v", rel, err)
	}
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatalf("write %s: %v", rel, err)
	}
}

// snapshotFiles records the content of every file under root, keyed by
// repo-relative slash path.
func snapshotFiles(t *testing.T, root string) map[string]string {
	t.Helper()
	snap := make(map[string]string)
	err := filepath.Walk(root, func(path string, info os.FileInfo, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if info.IsDir() {
			return nil
		}
		rel, relErr := filepath.Rel(root, path)
		if relErr != nil {
			return relErr
		}
		data, readErr := os.ReadFile(path)
		if readErr != nil {
			return readErr
		}
		snap[filepath.ToSlash(rel)] = string(data)
		return nil
	})
	if err != nil {
		t.Fatalf("snapshot %s: %v", root, err)
	}
	return snap
}

// changedPaths returns the repo-relative paths whose bytes differ from before.
func changedPaths(t *testing.T, root string, before map[string]string) []string {
	t.Helper()
	after := snapshotFiles(t, root)
	var changed []string
	for rel, content := range after {
		if prev, ok := before[rel]; !ok || prev != content {
			changed = append(changed, rel)
		}
	}
	for rel := range before {
		if _, ok := after[rel]; !ok {
			changed = append(changed, rel)
		}
	}
	sort.Strings(changed)
	return changed
}

// namedPaths extracts the repo-relative paths the run disclosed, from the two
// existing conventions: the "  • <path>" bullet used by the suggested list and
// the "⚠ <path>: replaced…" line used by the mandatory path.
func namedPaths(out string) []string {
	var paths []string
	for _, line := range strings.Split(out, "\n") {
		if name, ok := disclosedPath(strings.TrimSpace(line)); ok {
			paths = append(paths, name)
		}
	}
	sort.Strings(paths)
	return paths
}

// disclosedPath returns the path a single disclosure line names, if any.
func disclosedPath(line string) (string, bool) {
	switch {
	case strings.HasPrefix(line, "•"):
		name := strings.TrimSpace(strings.TrimPrefix(line, "•"))
		if idx := strings.Index(name, " ("); idx >= 0 {
			name = name[:idx]
		}
		return name, name != ""
	case strings.HasPrefix(line, "⚠"):
		name := strings.TrimSpace(strings.TrimPrefix(line, "⚠"))
		idx := strings.Index(name, ":")
		if idx < 0 {
			return "", false
		}
		return name[:idx], idx > 0
	default:
		return "", false
	}
}

// assertSamePaths asserts two path sets are equal, reporting both directions:
// an undisclosed write is silent destruction, a disclosed non-write is a false
// claim.
func assertSamePaths(t *testing.T, label string, disclosed, written []string) {
	t.Helper()
	inDisclosed := make(map[string]bool, len(disclosed))
	for _, p := range disclosed {
		inDisclosed[p] = true
	}
	inWritten := make(map[string]bool, len(written))
	for _, p := range written {
		inWritten[p] = true
	}
	for _, p := range written {
		if !inDisclosed[p] {
			t.Errorf("%s: wrote %q without naming it", label, p)
		}
	}
	for _, p := range disclosed {
		if !inWritten[p] {
			t.Errorf("%s: named %q but did not write it", label, p)
		}
	}
}
