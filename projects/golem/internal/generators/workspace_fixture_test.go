package generators

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/tests/harness"
)

// updateCLIVersion is the CLI version the upgrade tests run as.
const updateCLIVersion = "5.1.0"

// pinnedGoVersion is the Go version recorded in the docs/go.mod of the
// previous-name fixture. The workspace helpers pin the target and local Go to it
// so a fresh generate matches that tree regardless of the ambient toolchain.
const pinnedGoVersion = "go1.27.1"

// pinGoVersions fixes targetGoVersionFn and localGoVersionFn to target and
// local until the test ends.
func pinGoVersions(t *testing.T, target, local string) {
	t.Helper()
	origTarget, origLocal := targetGoVersionFn, localGoVersionFn
	targetGoVersionFn = func() string { return target }
	localGoVersionFn = func() (string, error) { return local, nil }
	t.Cleanup(func() { targetGoVersionFn, localGoVersionFn = origTarget, origLocal })
}

// previousNameFiles returns the files of the previous-name fixture, keyed by
// slash-separated path.
func previousNameFiles(t *testing.T) map[string]string {
	t.Helper()
	path := filepath.Join("..", "..", filepath.FromSlash(harness.PreviousNameFixture))
	files, err := harness.ReadWorkspaceArchive(path)
	if err != nil {
		t.Fatalf("reading the previous-name fixture: %v", err)
	}
	return files
}

// previousNameWorkspace writes the previous-name fixture repository and returns
// its root.
func previousNameWorkspace(t *testing.T) string {
	t.Helper()
	pinGoVersions(t, pinnedGoVersion, pinnedGoVersion)
	root := filepath.Join(t.TempDir(), harness.FixtureRepoName)
	if err := harness.WriteRepoFiles(root, previousNameFiles(t)); err != nil {
		t.Fatalf("writing the previous-name workspace: %v", err)
	}
	return root
}

// freshWorkspace generates the fixture repository from scratch as cliVersion
// would, and returns its root.
func freshWorkspace(t *testing.T, cliVersion string) string {
	t.Helper()
	pinGoVersions(t, pinnedGoVersion, pinnedGoVersion)
	root := filepath.Join(t.TempDir(), harness.FixtureRepoName)
	if err := harness.WriteRepoFiles(root, harness.FixtureRepoInputs); err != nil {
		t.Fatalf("writing the fixture repository: %v", err)
	}
	ctx := NewWizardContext(root)
	ctx.MajorVersion = ParseMajorVersion(cliVersion)
	ctx.CLIVersion = cliVersion
	plan, err := RenderPlan(ctx)
	if err != nil {
		t.Fatalf("RenderPlan: %v", err)
	}
	if _, err := WritePlan(root, plan, true); err != nil {
		t.Fatalf("WritePlan: %v", err)
	}
	return root
}

// assertSameTree fails unless got holds exactly the files and bytes want does.
func assertSameTree(t *testing.T, want, got string) {
	t.Helper()
	wantTree, gotTree := snapshotTree(t, want), snapshotTree(t, got)
	for _, rel := range unionSortedNames(wantTree, gotTree) {
		w, inWant := wantTree[rel]
		g, inGot := gotTree[rel]
		switch {
		case !inWant:
			t.Errorf("%s: not in a fresh generate", rel)
		case !inGot:
			t.Errorf("%s: missing after update", rel)
		case w != g:
			t.Errorf("%s differs from a fresh generate:\n%s", rel, changedLines(g, w))
		}
	}
}

// changedLines renders the lines that differ between actual and expected, one
// per line, prefixed `-` (only in actual) or `+` (only in expected).
func changedLines(actual, expected string) string {
	var b strings.Builder
	for _, l := range LineDiff(actual, expected) {
		switch l.Op {
		case DiffDelete:
			b.WriteString("- " + l.Text + "\n")
		case DiffInsert:
			b.WriteString("+ " + l.Text + "\n")
		case DiffEqual:
			// Context is omitted: the differing lines identify the fault.
		}
	}
	return b.String()
}

// TestPreviousNameFixtureIsComplete guards the fixture: a test starting from it
// starts from a whole generated repository.
func TestPreviousNameFixtureIsComplete(t *testing.T) {
	root := previousNameWorkspace(t)
	for _, rel := range []string{taskfileFile, gitignoreFile, sonarPropertiesFile, CIWorkflowPath, "docs/hugo.toml"} {
		if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(rel))); err != nil {
			t.Errorf("the fixture workspace has no %s: %v", rel, err)
		}
	}
}

func TestProvenanceStamper(t *testing.T) {
	const (
		name    = "install-charts"
		current = "    cmds: [new]\n"
		edited  = "    cmds: [mine]\n"
	)
	known := map[string]string{name: current}
	staleStamp := contentStamp(edited, "5.1.0")
	tests := []struct {
		name   string
		onDisk string
		body   string
		want   string
	}{
		{"unstamped current body is stamped as this CLI", "", current, contentStamp(current, "5.2.0")},
		{"unstamped CRLF current body is recognised", "", strings.ReplaceAll(current, "\n", "\r\n"), contentStamp(current, "5.2.0")},
		{"unstamped edited body stays unstamped", "", edited, ""},
		{"a stamp on disk for another body is replaced for a template body", staleStamp, current, contentStamp(current, "5.2.0")},
		{"a stamp on disk for an edited body is kept", staleStamp, edited, staleStamp},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			src := "tasks:\n  " + name + ":\n    # golem:generated " + name + " 5"
			if tc.onDisk != "" {
				src += " " + tc.onDisk
			}
			src += "\n" + tc.body + "    # golem:generated-end " + name + "\n"
			stamp := provenanceStamper(known, []byte(src), "5.2.0")
			if got := stamp(name, tc.body); got != tc.want {
				t.Fatalf("stamp = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestWithRenderedStamp(t *testing.T) {
	body := "    desc: x\n"
	certifying := contentStamp(body, "5.0.0")
	own := contentStamp(body, "5.1.0")
	tests := []struct {
		name     string
		hash     string
		rendered string
		want     string
	}{
		{"unstamped adopts a certifying render stamp", "", certifying, certifying},
		{"unstamped ignores a render stamp for another body", "", contentStamp("    desc: y\n", "5.0.0"), ""},
		{"unstamped with no render stamp stays unstamped", "", "", ""},
		{"a stamp on disk always wins", own, certifying, own},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := withRenderedStamp(ManagedSection{Name: "t", Content: body, Hash: tc.hash}, tc.rendered)
			if got.Hash != tc.want {
				t.Fatalf("Hash = %q, want %q", got.Hash, tc.want)
			}
		})
	}
}
