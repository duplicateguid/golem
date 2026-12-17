package harness

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"testing"
)

// The suites that run gol leave /tmp/Test* directories behind unless their
// TestMain turns tool telemetry off. See DisableToolTelemetry.
func TestSuiteTestMainsDisableToolTelemetry(t *testing.T) {
	for _, suite := range []string{"integration", "golden", "e2e"} {
		t.Run(suite, func(t *testing.T) {
			// The suites are siblings of this package's directory.
			testMain := findTestMain(t, filepath.Join("..", suite))
			if !callsDisableToolTelemetry(testMain) {
				t.Errorf("TestMain of tests/%s does not call harness.DisableToolTelemetry()", suite)
			}
		})
	}
}

// findTestMain returns the TestMain declared in dir's test files. It parses
// them, so their build tags do not hide them.
func findTestMain(t *testing.T, dir string) *ast.FuncDecl {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(dir, "*_test.go"))
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range files {
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range file.Decls {
			if fn, ok := decl.(*ast.FuncDecl); ok && fn.Recv == nil && fn.Name.Name == "TestMain" {
				return fn
			}
		}
	}
	t.Fatalf("no TestMain in %s", dir)
	return nil
}

func callsDisableToolTelemetry(fn *ast.FuncDecl) bool {
	found := false
	ast.Inspect(fn, func(n ast.Node) bool {
		if call, ok := n.(*ast.CallExpr); ok && isDisableToolTelemetry(call) {
			found = true
		}
		return !found
	})
	return found
}

func isDisableToolTelemetry(call *ast.CallExpr) bool {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "DisableToolTelemetry" {
		return false
	}
	pkg, ok := sel.X.(*ast.Ident)
	return ok && pkg.Name == "harness"
}
