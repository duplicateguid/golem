package harness

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// rootSkipLedger is every place a unit or integration test checks for uid 0, by
// module-relative file and enclosing function, with how many checks it makes.
//
// Each entry marks a test, or a helper used by tests, that stops asserting its
// permission-based failure under uid 0, because chmod does not bind root. CI
// runs the unit suite as uid 0, so in CI every entry below is a test
// that did not run. That is accepted, but it must be counted and reviewed, not
// grow silently. A new entry needs a reason chmod is unavoidable; the preferred
// fix is a failure that binds every uid (ENOTDIR, EISDIR, a missing parent, or
// an injected seam). See docs/content/docs/development/testing.md.
var rootSkipLedger = map[string]int{
	"internal/builder/artifacts_test.go:TestCopyBuildArtifacts_StatPermissionError":                         1,
	"internal/builder/artifacts_test.go:TestCopyDir_MkdirAllSubdirError":                                    1,
	"internal/builder/artifacts_test.go:TestCopyDir_ReadOnlyDest":                                           1,
	"internal/builder/artifacts_test.go:TestCopyDir_UnreadableFile":                                         1,
	"internal/builder/docker_test.go:TestDiscoverDockerfiles_PermissionError":                               1,
	"internal/builder/docker_test.go:TestFindOne_DirectPathParseError":                                      1,
	"internal/builder/golang_test.go:TestCopyPath_DirUnreadableSubdir":                                      1,
	"internal/builder/golang_test.go:TestCopyPath_ReadOnlyDestDir":                                          1,
	"internal/builder/golang_test.go:TestCopyPath_UnreadableSourceFile":                                     1,
	"internal/builder/golang_test.go:TestRewriteCoverageIfNeeded_ReadError":                                 1,
	"internal/builder/golang_test.go:TestRewriteCoveragePaths_ReadOnlyFile":                                 1,
	"internal/config/config_test.go:TestConfigWriteTarget_ProbesExistingFile":                               1,
	"internal/config/config_test.go:TestEnsureConfigDir_EnvSelectedDirIsNotRedirected":                      1,
	"internal/config/config_test.go:TestEnsureConfigDir_ExplicitDirIsNotRedirected":                         1,
	"internal/config/config_test.go:TestEnsureConfigDir_FailsWhenFallbackUnwritable":                        1,
	"internal/config/config_test.go:TestEnsureConfigDir_FallbackOnlyOnLinux":                                1,
	"internal/config/config_test.go:TestEnsureConfigDir_FallsBackFromUnwritableXDG":                         1,
	"internal/config/config_test.go:TestInitConfig_SafeWriteConfigError":                                    1,
	"internal/config/config_test.go:TestSecureConfigFile_ReportsChmodFailure":                               1,
	"internal/config/config_test.go:TestWarnIfConfigDirReadOnly":                                            1,
	"internal/config/config_test.go:TestDirUsable_PermissionModes":                                          1,
	"internal/config/config_unreadable_test.go:TestInitConfig_UnreadableConfigIsFatalAndWritesNothing":      1,
	"internal/config/config_unreadable_test.go:TestInitConfig_UnreadableConfigIsNotSilentlyRunWithDefaults": 1,
	"internal/eject/defaults_commands_test.go:layoutUnreadable":                                             1,
	"internal/generators/apply_mandatory_failure_test.go:TestApplyMandatoryPlanReportsWriteFailure":         1,
	"internal/generators/apply_mandatory_failure_test.go:unreadableRepo":                                    1,
	"internal/generators/ci_orchestrator_generator_test.go:TestCIOrchestratorGenerateReadOnlyRoot":          1,
	"internal/generators/docs_generator_test.go:TestDocsGeneratorScaffoldReadOnlyRoot":                      1,
	"internal/generators/generator_failure_test.go:TestGeneratorsSurfaceWriteFailures":                      1,
	"internal/generators/generator_failure_test.go:TestTaskfileGenerateSurfacesMergeWriteFailure":           1,
	"internal/generators/generator_failure_test.go:unreadableArtifact":                                      1,
	"internal/generators/generators_test.go:TestGitignoreWriteError":                                        1,
	"internal/generators/generators_test.go:TestInjectDependsOnLabelsWriteError":                            1,
	"internal/generators/ghpages_workflow_generator_test.go:TestGHPagesWorkflowGeneratorReadOnlyRoot":       1,
	"internal/generators/gitignore_generator_test.go:TestGitignoreGeneratorReadOnlyRoot":                    1,
	"internal/generators/go_version_test.go:TestRewriteGoDirectiveWriteError":                               1,
	"internal/generators/side_effect_failure_test.go:TestDocsGenerateSurfacesWriteFailures":                 1,
	"internal/generators/side_effect_failure_test.go:TestEnsureADRCSSSurfacesAnUnreadableStylesheet":        1,
	"internal/generators/side_effect_failure_test.go:TestSeedChartOverridesSurfacesWriteFailures":           1,
	"internal/generators/update_failure_test.go:TestDetectCIMigrationSurfacesAnUnreadableWorkflow":          1,
	"internal/generators/write_failure_test.go:TestAddKeepMarkerReportsFailures":                            1,
	"internal/generators/write_failure_test.go:TestApplyDecisionsAbortsOnFailure":                           1,
	"internal/updater/reexec_coverage_test.go:TestReexec_NonExecutableReturnsError":                         1,
	"internal/validate/security_coverage_test.go:TestScanSecurity_SarifDirCreationFailure":                  1,
	"tests/integration/config_dir_unreadable_test.go:TestUnreadableDefaultConfigDirFallsBackToHome":         1,
	// Not a skip: this ledger's own report of a uid-0 run.
	"tests/harness/rootskip_ledger_test.go:TestRootSkipLedger": 1,
}

// TestRootSkipLedger makes the tests that stand down under uid 0 visible and
// counted. It fails when a root check is added, moved or removed without the
// ledger changing with it, so every change to the set of tests CI does not run
// shows up in review. When this run is itself uid 0 it also lists them, so the
// verbose log of a root run says which assertions it did not make.
func TestRootSkipLedger(t *testing.T) {
	root := moduleRoot(t)
	got, err := findRootGuards(root)
	if err != nil {
		t.Fatalf("scan %s: %v", root, err)
	}

	for _, line := range ledgerDiff(rootSkipLedger, got) {
		t.Error(line)
	}
	if t.Failed() {
		t.Log("update rootSkipLedger in this file, and prefer a failure that binds uid 0 (see testing.md)")
	}

	if os.Geteuid() == 0 {
		t.Logf("running as uid 0: %d root checks in %d places skip their permission-based assertions in this run:\n%s",
			sum(got), len(got), strings.Join(sortedKeys(got), "\n"))
	}
}

// TestFindRootGuards pins the scanner itself on a synthetic module, so the
// ledger cannot pass because the scan stopped finding anything.
func TestFindRootGuards(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{
		"a/a_test.go": "package a\nimport \"os\"\n" +
			"func TestA(t *T) { if os.Geteuid() == 0 { t.Skip() } }\n" +
			"func helper() bool { return 0 != os.Getuid() }\n" +
			"var guarded = os.Geteuid() == 0\n",
		"a/a.go":                "package a\nimport \"os\"\nfunc prod() bool { return os.Geteuid() == 0 }\n",
		"a/testdata/x_test.go":  "package x\nimport \"os\"\nfunc TestX() { _ = os.Geteuid() == 0 }\n",
		"b/b_test.go":           "package b\nimport \"os\"\nfunc TestB() { _ = os.Geteuid() == 1000 }\n",
		"artifacts/c/c_test.go": "package c\nimport \"os\"\nfunc TestC() { _ = os.Geteuid() == 0 }\n",
	}
	for rel, content := range files {
		path := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatalf("write %s: %v", rel, err)
		}
	}

	got, err := findRootGuards(dir)
	if err != nil {
		t.Fatalf("findRootGuards: %v", err)
	}
	want := map[string]int{
		"a/a_test.go:TestA":           1,
		"a/a_test.go:helper":          1,
		"a/a_test.go:(package scope)": 1,
	}
	if diff := ledgerDiff(want, got); len(diff) != 0 {
		t.Errorf("findRootGuards mismatch:\n%s", strings.Join(diff, "\n"))
	}
}

// TestFindRootGuards_UnparsableFile pins that a test file the scanner cannot
// parse is an error, not a file with no guards in it.
func TestFindRootGuards_UnparsableFile(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "bad_test.go"), []byte("package bad\nfunc {"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	if _, err := findRootGuards(dir); err == nil {
		t.Error("findRootGuards on an unparsable file = nil error, want one")
	}
}

// moduleRoot returns the nearest ancestor of the working directory holding a
// go.mod: projects/golem locally, /app in the build container.
func moduleRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("no go.mod above the working directory")
		}
		dir = parent
	}
}

// skippedScanDirs are directories whose Go files are not this module's tests:
// fixtures, build output and vendored or generated trees.
var skippedScanDirs = map[string]bool{
	".git": true, "artifacts": true, "testdata": true, "vendor": true, "node_modules": true,
}

// findRootGuards returns every uid-0 comparison in the _test.go files under
// root, keyed "relative/path_test.go:Function".
func findRootGuards(root string) (map[string]int, error) {
	found := map[string]int{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path != root && skippedScanDirs[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, "_test.go") {
			return nil
		}
		return addFileGuards(found, root, path)
	})
	return found, err
}

// addFileGuards parses one test file and records its uid-0 comparisons by
// enclosing top-level declaration.
func addFileGuards(found map[string]int, root, path string) error {
	file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.SkipObjectResolution)
	if err != nil {
		return fmt.Errorf("parse %s: %w", path, err)
	}
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return err
	}
	for _, decl := range file.Decls {
		if n := countRootChecks(decl); n > 0 {
			found[filepath.ToSlash(rel)+":"+declName(decl)] += n
		}
	}
	return nil
}

// declName names a top-level declaration for the ledger.
func declName(decl ast.Decl) string {
	if fn, ok := decl.(*ast.FuncDecl); ok {
		return fn.Name.Name
	}
	return "(package scope)"
}

// countRootChecks counts the comparisons of os.Geteuid() or os.Getuid() with
// the literal 0, in either order and with == or !=, inside node.
func countRootChecks(node ast.Node) int {
	n := 0
	ast.Inspect(node, func(x ast.Node) bool {
		bin, ok := x.(*ast.BinaryExpr)
		if !ok || (bin.Op != token.EQL && bin.Op != token.NEQ) {
			return true
		}
		if (isUIDCall(bin.X) && isZero(bin.Y)) || (isZero(bin.X) && isUIDCall(bin.Y)) {
			n++
		}
		return true
	})
	return n
}

// isUIDCall reports whether expr is a call to os.Geteuid or os.Getuid.
func isUIDCall(expr ast.Expr) bool {
	call, ok := expr.(*ast.CallExpr)
	if !ok {
		return false
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	pkg, ok := sel.X.(*ast.Ident)
	return ok && pkg.Name == "os" && (sel.Sel.Name == "Geteuid" || sel.Sel.Name == "Getuid")
}

// isZero reports whether expr is the integer literal 0.
func isZero(expr ast.Expr) bool {
	lit, ok := expr.(*ast.BasicLit)
	return ok && lit.Kind == token.INT && lit.Value == "0"
}

// ledgerDiff describes every difference between the ledger and what the scan
// found, one line per place, in a stable order.
func ledgerDiff(want, got map[string]int) []string {
	var lines []string
	for _, key := range sortedKeys(union(want, got)) {
		switch w, g := want[key], got[key]; {
		case w == 0:
			lines = append(lines, fmt.Sprintf("new root check not in the ledger: %s (%d)", key, g))
		case g == 0:
			lines = append(lines, fmt.Sprintf("ledger entry no longer found: %s", key))
		case w != g:
			lines = append(lines, fmt.Sprintf("%s: %d root checks, ledger says %d", key, g, w))
		}
	}
	return lines
}

// union returns a map holding every key of a and b.
func union(a, b map[string]int) map[string]int {
	out := make(map[string]int, len(a)+len(b))
	for k, v := range a {
		out[k] = v
	}
	for k := range b {
		if _, ok := out[k]; !ok {
			out[k] = 0
		}
	}
	return out
}

// sortedKeys returns m's keys in order.
func sortedKeys(m map[string]int) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// sum totals m's values.
func sum(m map[string]int) int {
	total := 0
	for _, v := range m {
		total += v
	}
	return total
}
